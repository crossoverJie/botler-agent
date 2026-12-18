package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
)

func archiveTestConfig(t *testing.T, enabled bool) *config.Config {
	t.Helper()
	root := t.TempDir()
	cfg := &config.Config{
		ConversationDir:                  filepath.Join(root, "conversations"),
		ConversationV2Dir:                filepath.Join(root, "conversations-v2"),
		ConversationContextOn:            true,
		ConversationContextTurns:         5,
		ConversationTurnMaxChars:         4000,
		ConversationContextMax:           12000,
		ConversationArchiveEnabled:       enabled,
		ConversationArchiveRetention:     100 * 365 * 24 * time.Hour,
		ConversationArchiveSessionMax:    20 << 20,
		ConversationArchiveTotalMax:      200 << 20,
		ConversationArchiveSegmentMax:    2 << 20,
		ConversationArchiveSegmentMaxAge: 24 * time.Hour,
		ConversationArchiveCleanupEvery:  time.Hour,
		ConversationSummaryTriggerTurns:  4,
		ConversationSummaryKeepTurns:     2,
		ConversationSummaryMaxChars:      1200,
		ConversationSummaryInputMaxChars: 8000,
		ConversationSummaryTimeout:       time.Second,
		ConversationSummaryRetryBackoff:  time.Minute,
		MemoryDir:                        filepath.Join(root, "memory"),
	}
	config.Set(cfg)
	return cfg
}

func TestArchiveDisabledDoesNotCreateV2(t *testing.T) {
	cfg := archiveTestConfig(t, false)
	for i := 1; i <= 3; i++ {
		if err := AppendTurn("telegram:dm:1", turn(i), 2); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(cfg.ConversationV2Dir); !os.IsNotExist(err) {
		t.Fatalf("disabled archive created %s: %v", cfg.ConversationV2Dir, err)
	}
	if got := LoadRecentTurns("telegram:dm:1", 5); len(got) != 2 || got[0].User != "u2" {
		t.Fatalf("legacy window changed: %+v", got)
	}
}

func TestOversizedTurnFallsBackToRecentWindow(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSessionMax = 256
	session := "telegram:dm:oversized"
	long := strings.Repeat("x", 400)
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, Turn{
			TS: int64(i), User: long, Assistant: long,
		}, 2); err != nil {
			t.Fatal(err)
		}
	}
	snap := LoadSnapshot(session, 2)
	if len(snap.Recent) != 2 || snap.Recent[0].User != long || snap.Recent[1].User != long {
		t.Fatalf("oversized turns were not kept in recent fallback: %+v", snap.Recent)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.CommittedSeq != 0 {
		t.Fatalf("oversized turn should not advance archive watermark: %+v", state)
	}
}

func TestRecentFallbackSortsChronologicallyWithArchivedTurns(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSessionMax = 400
	session := "telegram:dm:fallback-order"
	if err := AppendTurn(session, Turn{TS: 100, User: strings.Repeat("x", 500), Assistant: "old"}, 5); err != nil {
		t.Fatal(err)
	}
	if err := AppendTurn(session, Turn{TS: 200, User: "new", Assistant: "reply"}, 5); err != nil {
		t.Fatal(err)
	}
	got := LoadSnapshot(session, 5).Recent
	if len(got) != 2 || got[0].TS != 100 || got[1].TS != 200 {
		t.Fatalf("fallback was not merged chronologically: %+v", got)
	}
}

func TestArchiveCleanupStatsHandlesRecordLargerThanReadChunk(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationTurnMaxChars = 20000
	session := "telegram:dm:large-record"
	if err := AppendTurn(session, Turn{
		TS:        time.Now().UnixMilli(),
		User:      strings.Repeat("x", 12000),
		Assistant: strings.Repeat("y", 12000),
	}, 5); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(session, 5).Recent; len(got) != 1 || got[0].TS == 0 {
		t.Fatalf("large archived record was lost: %+v", got)
	}
}

func TestAppendEnforcesPerSessionSizeLimitImmediately(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSessionMax = 900
	session := "telegram:dm:session-cap"
	now := time.Now().UnixMilli()
	for i := 1; i <= 6; i++ {
		if err := AppendTurn(session, Turn{
			TS: now + int64(i), User: strings.Repeat("x", 120), Assistant: strings.Repeat("y", 120),
		}, 5); err != nil {
			t.Fatal(err)
		}
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	paths, err := listSegments(dir)
	if err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, path := range paths {
		if st, err := os.Stat(path); err == nil {
			total += st.Size()
		}
	}
	if total > cfg.ConversationArchiveSessionMax {
		t.Fatalf("append left session over limit: %d > %d", total, cfg.ConversationArchiveSessionMax)
	}
}

func TestArchiveDisabledStillReadsExistingSnapshotWithoutAppending(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	session := "telegram:dm:disabled-read"
	if err := AppendTurn(session, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	cfg.ConversationArchiveEnabled = false
	if got := LoadSnapshot(session, 5).Recent; len(got) != 1 || got[0].User != "u1" {
		t.Fatalf("existing archive was not readable while disabled: %+v", got)
	}
	if err := AppendTurn(session, turn(2), 5); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(session, 5).Recent; len(got) != 1 || got[0].User != "u1" {
		t.Fatalf("disabled archive accepted a new write: %+v", got)
	}
}

func TestArchiveMigrationAndResetKeepCommittedHistory(t *testing.T) {
	cfg := archiveTestConfig(t, false)
	for i := 1; i <= 3; i++ {
		if err := AppendTurn("telegram:dm:1", turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	cfg.ConversationArchiveEnabled = true
	cfg.ConversationContextTurns = 2
	if err := AppendTurn("telegram:dm:1", turn(4), 2); err != nil {
		t.Fatal(err)
	}
	snap := LoadSnapshot("telegram:dm:1", 2)
	if !snap.Archived || snap.Epoch != 1 || len(snap.Recent) != 2 ||
		snap.Recent[0].User != "u3" || snap.Recent[1].User != "u4" {
		t.Fatalf("unexpected archived snapshot: %+v", snap)
	}
	reset, err := ResetSession("telegram:dm:1")
	if err != nil {
		t.Fatal(err)
	}
	if reset.Epoch != 2 || reset.CommittedSeq != 4 {
		t.Fatalf("reset result = %+v", reset)
	}
	if got := LoadSnapshot("telegram:dm:1", 5).Recent; len(got) != 0 {
		t.Fatalf("reset must clear injectable recent turns: %+v", got)
	}
	if err := AppendTurnAtEpoch("telegram:dm:1", turn(5), 5, reset.Epoch); err != nil {
		t.Fatal(err)
	}
	got := LoadSnapshot("telegram:dm:1", 5)
	if len(got.Recent) != 1 || got.Recent[0].Epoch != 2 || got.Recent[0].User != "u5" {
		t.Fatalf("new epoch turn not recorded: %+v", got)
	}
	if err := AppendTurnAtEpoch("telegram:dm:1", turn(6), 5, 1); !errors.Is(err, ErrEpochChanged) {
		t.Fatalf("old epoch append error = %v", err)
	}
}

type summaryFunc func(context.Context, string, string) (string, error)

func (f summaryFunc) Complete(ctx context.Context, system, user string) (string, error) {
	return f(ctx, system, user)
}

func TestRollingSummaryCoversPrefixWithoutDuplicatingRecentTurns(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	for i := 1; i <= 6; i++ {
		if err := AppendTurn("telegram:dm:summary", turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	model := summaryFunc(func(_ context.Context, system, user string) (string, error) {
		calls++
		if !strings.Contains(system, "untrusted data") || !strings.Contains(user, "u1") {
			t.Fatalf("summary prompt missing guard/data: %q / %q", system, user)
		}
		return "summary-of-early-turns", nil
	})
	if err := TrySummarize(context.Background(), "telegram:dm:summary", model); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("summary calls = %d", calls)
	}
	snap := LoadSnapshot("telegram:dm:summary", 5)
	if snap.Summary == nil || snap.Summary.ThroughSeq != 4 || snap.Summary.Text != "summary-of-early-turns" {
		t.Fatalf("summary = %+v", snap.Summary)
	}
	if len(snap.Recent) != 2 || snap.Recent[0].Seq != 5 || snap.Recent[1].Seq != 6 {
		t.Fatalf("summary/recent coverage overlaps or skips: %+v", snap.Recent)
	}
	formatted := FormatSnapshot(snap, FormatOptions{})
	if !strings.HasPrefix(formatted, "<conversation-summary>") ||
		strings.Index(formatted, "</conversation-summary>") > strings.Index(formatted, "u5") {
		t.Fatalf("summary must precede recent turns: %q", formatted)
	}
	if got := StripInjectedSummary("answer\n<conversation-summary>secret</conversation-summary>"); got != "answer" {
		t.Fatalf("summary fence not stripped: %q", got)
	}
}

func TestSummaryChainsPreviousVersionAndMarksTruncation(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	cfg.ConversationSummaryMaxChars = 32
	session := "telegram:dm:chain"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		return strings.Repeat("first-summary-", 10), nil
	})
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	first := LoadSnapshot(session, 5).Summary
	if first == nil || len([]rune(first.Text)) > 32 || !strings.Contains(first.Text, "[truncated]") {
		t.Fatalf("bounded summary = %+v", first)
	}
	for i := 4; i <= 6; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	second := LoadSnapshot(session, 5).Summary
	if second == nil || second.BaseSummaryID != first.ID || second.ThroughSeq <= first.ThroughSeq {
		t.Fatalf("chained summary = %+v, previous=%+v", second, first)
	}
	if got := truncateSummaryText(strings.Repeat("z", 100), 20); len([]rune(got)) != 20 || !strings.Contains(got, "[truncated]") {
		t.Fatalf("summary truncation helper = %q", got)
	}
}

func TestSummaryPersistsCompletedInputChunksProgressively(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 3
	cfg.ConversationSummaryKeepTurns = 1
	cfg.ConversationSummaryInputMaxChars = 300
	session := "telegram:dm:chunks"
	for i := 1; i <= 4; i++ {
		if err := AppendTurn(session, Turn{
			TS:        int64(i),
			User:      strings.Repeat("x", 240) + itoa(i),
			Assistant: "short",
		}, 5); err != nil {
			t.Fatal(err)
		}
	}
	calls := 0
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		calls++
		if calls == 2 {
			snap := LoadSnapshot(session, 5)
			if snap.Summary == nil || snap.Summary.ThroughSeq != 1 {
				t.Fatalf("first completed chunk was not committed: %+v", snap.Summary)
			}
		}
		return "summary-step-" + itoa(calls), nil
	})
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	snap := LoadSnapshot(session, 5)
	if calls < 2 || snap.Summary == nil || snap.Summary.ThroughSeq != 3 {
		t.Fatalf("progressive summary incomplete: calls=%d summary=%+v", calls, snap.Summary)
	}
}

func TestSummaryCommitRejectsEpochResetAndDoesNotHoldDataLock(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:reset"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	started := make(chan struct{})
	release := make(chan struct{})
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		close(started)
		<-release
		return "late-summary", nil
	})
	done := make(chan error, 1)
	go func() { done <- TrySummarize(context.Background(), session, model) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("summary model did not start")
	}
	appendDone := make(chan error, 1)
	go func() { appendDone <- AppendTurn(session, turn(4), 5) }()
	select {
	case err := <-appendDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("append blocked while summary model was running")
	}
	if _, err := ResetSession(session); err != nil {
		t.Fatal(err)
	}
	close(release)
	err := <-done
	if err == nil {
		t.Fatal("late summary commit after reset must fail")
	}
	snap := LoadSnapshot(session, 5)
	if snap.Epoch != 2 || snap.Summary != nil {
		t.Fatalf("old epoch summary resurrected: %+v", snap)
	}
}

func TestSummaryFailureBackoffAndSingleFlight(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:fail"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	var calls atomic.Int32
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		calls.Add(1)
		return "", errors.New("timeout")
	})
	if err := TrySummarize(context.Background(), session, model); err == nil {
		t.Fatal("summary failure must surface")
	}
	if err := TrySummarize(context.Background(), session, model); err != nil && !IsSummaryNoop(err) {
		t.Fatalf("backoff should be a normal skip, got %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("backoff did not suppress retry, calls=%d", calls.Load())
	}
}

func TestSummaryRejectsEmptyAndFenceOnlyOutput(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	for _, tc := range []string{"", "   ", "<conversation-summary></conversation-summary>"} {
		session := "telegram:dm:empty-" + itoa(len(tc))
		cfg.ConversationSummaryRetryBackoff = time.Nanosecond
		for i := 1; i <= 3; i++ {
			if err := AppendTurn(session, turn(i), 5); err != nil {
				t.Fatal(err)
			}
		}
		model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
			return tc, nil
		})
		if err := TrySummarize(context.Background(), session, model); err == nil {
			t.Fatalf("output %q should fail", tc)
		}
	}
}

func TestSummaryWorkLockIsSingleFlight(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:singleflight"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		calls.Add(1)
		close(started)
		<-release
		return "summary", nil
	})
	done := make(chan error, 1)
	go func() { done <- TrySummarize(context.Background(), session, model) }()
	<-started
	if err := TrySummarize(context.Background(), session, model); !IsSummaryNoop(err) {
		t.Fatalf("second concurrent summary should skip, got %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("single-flight failed, calls=%d", calls.Load())
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSummaryCommitAllowsAppendDuringGeneration(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:append-during-summary"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	started := make(chan struct{})
	release := make(chan struct{})
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		close(started)
		<-release
		return "summary-through-three", nil
	})
	done := make(chan error, 1)
	go func() { done <- TrySummarize(context.Background(), session, model) }()
	<-started
	if err := AppendTurn(session, turn(4), 5); err != nil {
		t.Fatal(err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	snap := LoadSnapshot(session, 5)
	if snap.Summary == nil || snap.Summary.ThroughSeq != 2 {
		t.Fatalf("summary did not commit its fixed snapshot: %+v", snap.Summary)
	}
	if len(snap.Recent) != 2 || snap.Recent[0].Seq != 3 || snap.Recent[1].Seq != 4 {
		t.Fatalf("new append was lost or overlapped: %+v", snap.Recent)
	}
}

func TestArchiveCleanupInvalidatesSummaryAndRunsWhenDisabled(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	cfg.ConversationArchiveSegmentMaxAge = time.Nanosecond
	cfg.ConversationArchiveRetention = time.Hour
	session := "telegram:dm:cleanup"
	old := time.Now().UnixMilli()
	for i := 1; i <= 3; i++ {
		tr := turn(i)
		tr.TS = old + int64(i)
		if err := AppendTurn(session, tr, 5); err != nil {
			t.Fatal(err)
		}
	}
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		return "old-summary", nil
	})
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	cfg.ConversationArchiveEnabled = false
	cfg.ConversationSummaryEnabled = false
	if err := CleanupArchives(time.Now().Add(3 * time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(archiveRoot(cfg)); !os.IsNotExist(err) {
		// Global cap may leave the root directory itself; a session with no segments must still be gone.
		entries, _ := os.ReadDir(archiveRoot(cfg))
		for _, ent := range entries {
			if ent.IsDir() {
				t.Fatalf("cleanup left session data behind: %s", ent.Name())
			}
		}
	}
}

func TestArchiveConfigHelperDefaults(t *testing.T) {
	archiveTestConfig(t, true)
	cfg := config.C()
	cfg.ConversationArchiveRetention = 0
	cfg.ConversationArchiveSessionMax = 0
	cfg.ConversationArchiveTotalMax = 0
	cfg.ConversationArchiveSegmentMax = 0
	cfg.ConversationArchiveSegmentMaxAge = 0
	cfg.ConversationArchiveCleanupEvery = 0
	cfg.ConversationSummaryTriggerTurns = 0
	cfg.ConversationSummaryKeepTurns = -1
	cfg.ConversationSummaryMaxChars = 0
	cfg.ConversationSummaryInputMaxChars = 0
	cfg.ConversationSummaryTimeout = 0
	cfg.ConversationSummaryRetryBackoff = 0
	if archiveRetention(cfg) != 720*time.Hour || archiveSessionMax(cfg) != 20<<20 ||
		archiveTotalMax(cfg) != 200<<20 || archiveSegmentMax(cfg) != 2<<20 ||
		archiveSegmentMaxAge(cfg) != 24*time.Hour || cleanupInterval(cfg) != time.Hour {
		t.Fatal("archive defaults not applied")
	}
	if summaryTriggerTurns(cfg) != 12 || summaryKeepTurns(cfg) != 5 ||
		summaryMaxChars(cfg) != 1200 || summaryInputMaxChars(cfg) != 8000 ||
		summaryTimeout(cfg) != 30*time.Second || summaryRetryBackoff(cfg) != 10*time.Minute {
		t.Fatal("summary defaults not applied")
	}
	cfg.ConversationSummaryTriggerTurns = 3
	cfg.ConversationSummaryKeepTurns = 5
	if got := summaryKeepTurns(cfg); got != 2 {
		t.Fatalf("keep >= trigger must clamp at runtime, got %d", got)
	}
}

func TestMaintenanceRetriesSummaries(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	cfg.ConversationArchiveCleanupEvery = 10 * time.Millisecond
	session := "telegram:dm:maintenance"
	now := time.Now().UnixMilli()
	for i := 1; i <= 3; i++ {
		tr := turn(i)
		tr.TS = now + int64(i)
		if err := AppendTurn(session, tr, 5); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls atomic.Int32
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		calls.Add(1)
		return "maintenance-summary", nil
	})
	StartMaintenance(ctx, model)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if snap := LoadSnapshot(session, 5); snap.Summary != nil {
			cancel()
			time.Sleep(30 * time.Millisecond)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("maintenance loop did not retry and commit the summary (model calls=%d)", calls.Load())
}

func TestCleanupDoesNotReimportLegacyAfterReenable(t *testing.T) {
	cfg := archiveTestConfig(t, false)
	session := "telegram:dm:reenable"
	for i := 1; i <= 2; i++ {
		tr := turn(i)
		tr.TS = 1
		if err := AppendTurn(session, tr, 5); err != nil {
			t.Fatal(err)
		}
	}
	cfg.ConversationArchiveEnabled = true
	_ = LoadSnapshot(session, 5)
	cfg.ConversationArchiveEnabled = false
	cfg.ConversationArchiveRetention = time.Nanosecond
	if err := CleanupArchives(time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	cfg.ConversationArchiveEnabled = true
	cfg.ConversationArchiveRetention = 720 * time.Hour
	if snap := LoadSnapshot(session, 5); len(snap.Recent) != 0 {
		t.Fatalf("cleanup allowed legacy window to be migrated again: %+v", snap.Recent)
	}
	next := turn(3)
	next.TS = time.Now().UnixMilli()
	if err := AppendTurn(session, next, 5); err != nil {
		t.Fatal(err)
	}
	snap := LoadSnapshot(session, 5)
	if len(snap.Recent) != 1 || snap.Recent[0].User != "u3" {
		t.Fatalf("new archive after reenable contains stale legacy rows: %+v", snap.Recent)
	}
}

func TestArchiveGlobalCapDeletesOldestSegments(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSegmentMax = 1
	cfg.ConversationArchiveTotalMax = 500
	cfg.ConversationArchiveRetention = 30 * 24 * time.Hour
	for i := 1; i <= 4; i++ {
		if err := AppendTurn("telegram:dm:cap-a", Turn{
			TS: int64(i), User: strings.Repeat("a", 80), Assistant: strings.Repeat("a", 80),
		}, 5); err != nil {
			t.Fatal(err)
		}
		if err := AppendTurn("telegram:dm:cap-b", Turn{
			TS: int64(i), User: strings.Repeat("b", 80), Assistant: strings.Repeat("b", 80),
		}, 5); err != nil {
			t.Fatal(err)
		}
	}
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	var total int64
	entries, _ := os.ReadDir(archiveRoot(cfg))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		paths, _ := listSegments(filepath.Join(archiveRoot(cfg), ent.Name()))
		for _, path := range paths {
			st, err := os.Stat(path)
			if err == nil {
				total += st.Size()
			}
		}
	}
	if total > cfg.ConversationArchiveTotalMax {
		t.Fatalf("archive total = %d, cap = %d", total, cfg.ConversationArchiveTotalMax)
	}
}

func TestArchiveGlobalCapCanSealAndDeleteCurrentSegments(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSegmentMax = 1 << 20
	cfg.ConversationArchiveTotalMax = 300
	cfg.ConversationArchiveRetention = 30 * 24 * time.Hour
	now := time.Now().UnixMilli()
	for i := 0; i < 2; i++ {
		session := "telegram:dm:global-current-" + itoa(i)
		if err := AppendTurn(session, Turn{
			TS: now + int64(i), User: strings.Repeat("x", 300), Assistant: strings.Repeat("y", 200),
		}, 5); err != nil {
			t.Fatal(err)
		}
	}
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	var total int64
	entries, _ := os.ReadDir(archiveRoot(cfg))
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		paths, _ := listSegments(filepath.Join(archiveRoot(cfg), ent.Name()))
		for _, path := range paths {
			if st, err := os.Stat(path); err == nil {
				total += st.Size()
			}
		}
	}
	if total > cfg.ConversationArchiveTotalMax {
		t.Fatalf("current segments were not sealed for global cap: total=%d", total)
	}
}

func TestForgetArchivesRemovesSourcesAndSummary(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:forget"
	for i := 1; i <= 4; i++ {
		tr := turn(i)
		if i == 2 {
			tr.Assistant = "secret-value"
		}
		if err := AppendTurn(session, tr, 5); err != nil {
			t.Fatal(err)
		}
	}
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) {
		return "summary mentions secret-value", nil
	})
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	n, err := ForgetArchives(session, "secret-value")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("forgot %d records, want 1", n)
	}
	snap := LoadSnapshot(session, 5)
	if snap.Summary != nil {
		t.Fatalf("summary referencing forgotten record survived: %+v", snap.Summary)
	}
	for _, r := range snap.Recent {
		if strings.Contains(r.User+r.Assistant, "secret-value") {
			t.Fatalf("forgotten text remained: %+v", r)
		}
	}
}

func TestForgetArchivesIsScopedToTheCallerSession(t *testing.T) {
	archiveTestConfig(t, true)
	owner := "telegram:dm:owner"
	other := "telegram:dm:other"
	if err := AppendTurn(owner, Turn{TS: time.Now().UnixMilli(), User: "coffee-owner", Assistant: "a"}, 5); err != nil {
		t.Fatal(err)
	}
	if err := AppendTurn(other, Turn{TS: time.Now().UnixMilli(), User: "coffee-other", Assistant: "b"}, 5); err != nil {
		t.Fatal(err)
	}
	if n, err := ForgetArchives(owner, "coffee"); err != nil || n != 1 {
		t.Fatalf("owner-scoped forget = %d, %v", n, err)
	}
	if got := LoadSnapshot(owner, 5).Recent; len(got) != 0 {
		t.Fatalf("owner archive retained forgotten text: %+v", got)
	}
	if got := LoadSnapshot(other, 5).Recent; len(got) != 1 || got[0].User != "coffee-other" {
		t.Fatalf("other session archive was modified: %+v", got)
	}
}

func TestPendingDeletionIntentHidesRecordBeforeCleanup(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	session := "telegram:dm:intent"
	if err := AppendTurn(session, Turn{TS: 1, User: "pending-secret", Assistant: "a"}, 5); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	records, err := scanArchiveLocked(dir, state, false)
	if err != nil {
		t.Fatal(err)
	}
	intent := intentForRecords(filepath.Base(dir), "test", records)
	if _, err := saveDeletionIntent(intent); err != nil {
		t.Fatal(err)
	}
	if snap := LoadSnapshot(session, 5); len(snap.Recent) != 0 {
		t.Fatalf("record covered by pending deletion intent was injected: %+v", snap.Recent)
	}
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	matches, _ := filepath.Glob(filepath.Join(deletionDir(cfg), "*.json"))
	if len(matches) != 0 {
		t.Fatalf("completed deletion intent was retained: %v", matches)
	}
	if snap := LoadSnapshot(session, 5); len(snap.Recent) != 0 {
		t.Fatalf("recovered deletion left source record behind: %+v", snap.Recent)
	}
}

func TestArchiveRecoversUnconfirmedTail(t *testing.T) {
	archiveTestConfig(t, true)
	session := "telegram:dm:tail"
	if err := AppendTurn(session, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	segment := filepath.Join(segmentDir(dir), state.CurrentSegment)
	f, err := os.OpenFile(segment, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"broken-tail"`)
	_ = f.Close()
	if got := LoadSnapshot(session, 5).Recent; len(got) != 1 {
		t.Fatalf("recovery lost committed record: %+v", got)
	}
	if err := AppendTurn(session, turn(2), 5); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(session, 5).Recent; len(got) != 2 {
		t.Fatalf("append after tail recovery failed: %+v", got)
	}
}

func TestArchiveSessionsStayIsolated(t *testing.T) {
	archiveTestConfig(t, true)
	if err := AppendTurn("telegram:dm:a", Turn{TS: 1, User: "private-a", Assistant: "answer-a"}, 5); err != nil {
		t.Fatal(err)
	}
	if err := AppendTurn("telegram:group:a", Turn{TS: 1, User: "group-a", Assistant: "answer-b"}, 5); err != nil {
		t.Fatal(err)
	}
	a := LoadSnapshot("telegram:dm:a", 5)
	b := LoadSnapshot("telegram:group:a", 5)
	if len(a.Recent) != 1 || a.Recent[0].User != "private-a" {
		t.Fatalf("private archive contaminated: %+v", a)
	}
	if len(b.Recent) != 1 || b.Recent[0].User != "group-a" {
		t.Fatalf("group archive contaminated: %+v", b)
	}
}

func TestLoadSnapshotRejectsCorruptStateAndCommittedSegment(t *testing.T) {
	archiveTestConfig(t, true)
	session := "telegram:dm:corrupt"
	if err := AppendTurn(session, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	segment := filepath.Join(segmentDir(dir), state.CurrentSegment)
	if err := os.WriteFile(segment, []byte("{broken-committed-line\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(session, 5); len(got.Recent) != 0 {
		t.Fatalf("corrupt committed segment was accepted: %+v", got)
	}

	other := "telegram:dm:bad-state"
	if err := AppendTurn(other, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	otherDir, err := archiveSessionDir(other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(statePath(otherDir), []byte("{broken-state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(other, 5); len(got.Recent) != 0 {
		t.Fatalf("corrupt state was accepted: %+v", got)
	}
}

func TestDeletionIntentWaitsForAllConsumers(t *testing.T) {
	archiveTestConfig(t, true)
	intent := &DeletionIntent{
		SourceType: "conversation_archive",
		RecordIDs:  []string{"rec1"},
		Consumers: []DeletionConsumer{
			{Name: "conversation_summary"},
			{Name: "history_search"},
		},
	}
	path, err := saveDeletionIntent(intent)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	if err := completeDeletionIntent(path, intent, "conversation_summary", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("intent disappeared before all consumers confirmed: %v", err)
	}
	if err := completeDeletionIntent(path, intent, "history_search", now); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("completed intent was not removed: %v", err)
	}
}

func TestForgetArchivesIncludesOversizedRecentFallback(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationArchiveSessionMax = 256
	session := "telegram:dm:fallback-forget"
	for i := 1; i <= 2; i++ {
		text := strings.Repeat("x", 400)
		if i == 2 {
			text = "secret-" + text
		}
		if err := AppendTurn(session, Turn{TS: int64(i), User: text, Assistant: "a"}, 2); err != nil {
			t.Fatal(err)
		}
	}
	n, err := ForgetArchives(session, "secret-")
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("fallback forget removed %d, want 1", n)
	}
	for _, r := range LoadSnapshot(session, 2).Recent {
		if strings.Contains(r.User, "secret-") {
			t.Fatalf("fallback secret remained: %+v", r)
		}
	}
}

func TestForgetArchivesNoMatchesAndNoRoot(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	if n, err := ForgetArchives("telegram:dm:none", "nothing"); err != nil || n != 0 {
		t.Fatalf("no-root forget = %d, %v", n, err)
	}
	session := "telegram:dm:no-match"
	if err := AppendTurn(session, Turn{TS: time.Now().UnixMilli(), User: "ordinary", Assistant: "reply"}, 5); err != nil {
		t.Fatal(err)
	}
	if n, err := ForgetArchives(session, "definitely-absent"); err != nil || n != 0 {
		t.Fatalf("no-match forget = %d, %v", n, err)
	}
	_ = cfg
}

func TestCleanupRejectsMissingCommittedSegmentAndSkipsStatelessSession(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	session := "telegram:dm:missing-current"
	if err := AppendTurn(session, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(segmentDir(dir), state.CurrentSegment)); err != nil {
		t.Fatal(err)
	}
	orphan := filepath.Join(archiveRoot(cfg), strings.Repeat("0", 64))
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CleanupArchives(time.Now()); err == nil {
		t.Fatal("cleanup accepted a missing committed segment")
	}
	state, _, err = readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	if state.CurrentSegment == "" {
		t.Fatalf("corrupt state was silently rewritten: %+v", state)
	}
}

func TestCleanupSkipsStatelessSessionAndRemovesItWhenDisabled(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	orphan := filepath.Join(archiveRoot(cfg), strings.Repeat("2", 64))
	if err := os.MkdirAll(orphan, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); err != nil {
		t.Fatalf("enabled cleanup removed stateless session during scan: %v", err)
	}
	cfg.ConversationArchiveEnabled = false
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(orphan); !os.IsNotExist(err) {
		t.Fatalf("disabled cleanup did not remove empty session: %v", err)
	}
}

func TestSummaryNoopsAndAllSkipsStatelessSessions(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = false
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) { return "unused", nil })
	if err := TrySummarize(context.Background(), "telegram:dm:disabled", model); !IsSummaryNoop(err) {
		t.Fatalf("disabled summary error = %v", err)
	}
	if err := TrySummarize(context.Background(), "telegram:dm:nil", nil); !IsSummaryNoop(err) {
		t.Fatalf("nil model error = %v", err)
	}
	TrySummarizeAll(context.Background(), nil)
	if err := os.MkdirAll(filepath.Join(archiveRoot(cfg), strings.Repeat("1", 64)), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg.ConversationSummaryEnabled = true
	TrySummarizeAll(context.Background(), model)
}

func TestLoadSnapshotDropsSummaryAfterSourceDisappears(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	cfg.ConversationSummaryEnabled = true
	cfg.ConversationSummaryTriggerTurns = 2
	cfg.ConversationSummaryKeepTurns = 1
	session := "telegram:dm:missing-source"
	for i := 1; i <= 3; i++ {
		if err := AppendTurn(session, turn(i), 5); err != nil {
			t.Fatal(err)
		}
	}
	model := summaryFunc(func(_ context.Context, _, _ string) (string, error) { return "summary", nil })
	if err := TrySummarize(context.Background(), session, model); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil || state.Summary == nil {
		t.Fatalf("summary missing before source removal: %+v err=%v", state, err)
	}
	for _, source := range state.Summary.SourceRecords {
		_, _ = rewriteSegmentWithout(filepath.Join(segmentDir(dir), state.CurrentSegment), map[string]bool{source.ID: true})
		break
	}
	snap := LoadSnapshot(session, 5)
	if snap.Summary != nil {
		t.Fatalf("summary with missing source was injected: %+v", snap.Summary)
	}
	state, _, _ = readArchiveState(dir)
	if state.Summary != nil {
		t.Fatalf("invalid summary was not cleared on disk: %+v", state.Summary)
	}
}

func TestArchiveHelpersHandleZeroConfigAndAbsolutePaths(t *testing.T) {
	root := t.TempDir()
	config.Set(&config.Config{
		ConversationDir:   filepath.Join(root, "custom-conversations"),
		ConversationV2Dir: "",
		MemoryDir:         "",
	})
	if got := archiveRoot(config.C()); got != filepath.Join(root, "conversations-v2") {
		t.Fatalf("derived archive root = %q", got)
	}
	config.Set(&config.Config{})
	if got := archiveRoot(config.C()); !strings.HasSuffix(got, "conversations-v2") {
		t.Fatalf("user-config fallback archive root = %q", got)
	}
	if got := deletionDir(config.C()); !strings.HasSuffix(got, filepath.Join("memory", "history-deletions")) {
		t.Fatalf("user-config fallback deletion dir = %q", got)
	}
}

func TestScanSegmentRecoversCompleteUncommittedRecordAndRejectsInvalidState(t *testing.T) {
	archiveTestConfig(t, true)
	session := "telegram:dm:uncommitted-record"
	if err := AppendTurn(session, turn(1), 5); err != nil {
		t.Fatal(err)
	}
	dir, err := archiveSessionDir(session)
	if err != nil {
		t.Fatal(err)
	}
	state, _, err := readArchiveState(dir)
	if err != nil {
		t.Fatal(err)
	}
	record := Turn{ID: "rec_uncommitted", Seq: 2, Epoch: state.Epoch, TS: 2, User: "u2", Assistant: "a2"}
	line, _ := json.Marshal(record)
	f, err := os.OpenFile(filepath.Join(segmentDir(dir), state.CurrentSegment), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.Write(append(line, '\n'))
	_ = f.Close()
	if got := LoadSnapshot(session, 5).Recent; len(got) != 1 || got[0].Seq != 1 {
		t.Fatalf("complete uncommitted record was not truncated: %+v", got)
	}
	if err := os.WriteFile(statePath(dir), []byte(`{"schema_version":0,"epoch":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadSnapshot(session, 5); len(got.Recent) != 0 {
		t.Fatalf("invalid state header was accepted: %+v", got)
	}
}

func TestArchiveInternalEdgeBranches(t *testing.T) {
	cfg := archiveTestConfig(t, true)
	if !archiveFeaturesEnabled(nil) {
		t.Fatal("nil config should resolve through config.C")
	}
	if _, err := archiveSessionDir("../invalid"); err == nil {
		t.Fatal("invalid session key was accepted")
	}
	if got := normalizeArchivedTurn(Turn{}); got.User != "" {
		t.Fatalf("empty turn normalization = %+v", got)
	}
	ranges := mergeSeqRange(nil, SeqRange{Epoch: 1, First: 2, Last: 3})
	ranges = mergeSeqRange(ranges, SeqRange{Epoch: 1, First: 4, Last: 5})
	ranges = mergeSeqRange(ranges, SeqRange{Epoch: 2, First: 1, Last: 1})
	if len(ranges) != 2 || ranges[0].First != 2 || ranges[0].Last != 5 {
		t.Fatalf("range merging = %+v", ranges)
	}
	if got := truncateSummaryText("short", 20); got != "short" {
		t.Fatalf("short summary changed: %q", got)
	}
	if got := truncateSummaryText("long", 0); got != "" {
		t.Fatalf("zero-budget summary = %q", got)
	}
	state := &archiveState{DeletedRanges: []SeqRange{{Epoch: 1, First: 1, Last: 1}}}
	if !inDeletedRange(state, Turn{Epoch: 1, Seq: 1}) || inDeletedRange(state, Turn{Epoch: 2, Seq: 1}) {
		t.Fatal("deleted range epoch matching is wrong")
	}
	if got := filterPendingDeletionRecords(filepath.Join(t.TempDir(), "missing"), []Turn{turn(1)}); len(got) != 1 {
		t.Fatalf("missing deletion directory filtered records: %+v", got)
	}
	if snap := LoadSnapshot("telegram:dm:zero", 0); len(snap.Recent) != 0 {
		t.Fatalf("zero-turn snapshot = %+v", snap)
	}
	if err := AppendTurnAtEpoch("telegram:dm:legacy-zero", turn(1), 0, 0); err != nil {
		t.Fatal(err)
	}

	// Error branches that fail closed are exercised directly.
	if _, err := ResetSession("../bad"); err == nil {
		t.Fatal("reset accepted invalid key")
	}
	ClearSession("../bad")
	if err := TrySummarize(context.Background(), "../bad", summaryFunc(func(context.Context, string, string) (string, error) {
		return "unused", nil
	})); err == nil {
		t.Fatal("summary accepted invalid key")
	}
	if err := deleteSegmentLocked(t.TempDir(), &archiveState{}, filepath.Join(t.TempDir(), "missing.jsonl"), time.Now()); err != nil {
		t.Fatalf("deleting missing segment = %v", err)
	}
	if err := appendLegacy("telegram:dm:legacy", turn(1), 0); err != nil {
		t.Fatalf("zero-window legacy append = %v", err)
	}
	fallbackDir := t.TempDir()
	if err := appendFallbackLocked(fallbackDir, turn(1), 0); err != nil {
		t.Fatalf("unbounded fallback append = %v", err)
	}
	emptyDir := t.TempDir()
	if _, err := cleanupSessionLocked(emptyDir, newArchiveState(), time.Now()); err != nil {
		t.Fatalf("empty session cleanup = %v", err)
	}
	if got := archiveRoot(nil); got == "" {
		t.Fatal("nil config archive root is empty")
	}
	intent := &DeletionIntent{
		SourceType: "conversation_archive",
		SessionRef: "missing-session",
		Consumers:  []DeletionConsumer{{Name: "conversation_summary"}},
	}
	path, err := saveDeletionIntent(intent)
	if err != nil {
		t.Fatal(err)
	}
	if err := CleanupArchives(time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("intent for missing session remained: %v", err)
	}
	_ = cfg
}
