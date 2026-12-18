package reflection

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/push"
)

type fakeReviewer struct {
	snapshot   Snapshot
	candidates []ReviewCandidate
	err        error
}

func (f *fakeReviewer) Review(_ context.Context, snapshot Snapshot, _ int) ([]ReviewCandidate, error) {
	f.snapshot = snapshot
	if f.err != nil {
		return nil, f.err
	}
	return f.candidates, nil
}

func serviceTestConfig(t *testing.T) (*config.Config, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "cook"), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{
		DataRoot:        root,
		Provider:        "main",
		Model:           "main",
		MemoryDir:       t.TempDir(),
		MemoryStrictLog: true,
		CustomProviders: []config.CustomProvider{{
			ID:      "reflect",
			API:     config.APIOpenAICompletions,
			BaseURL: "http://127.0.0.1:1/v1",
			APIKey:  "test",
			Models:  []config.ModelMeta{{ID: "small"}},
		}},
		MemoryReflectionEnabled:         true,
		MemoryReflectionProvider:        "reflect",
		MemoryReflectionModel:           "small",
		MemoryReflectionTimeout:         5 * time.Second,
		MemoryReflectionMaxCandidates:   3,
		MemoryReflectionSessionCooldown: 10 * time.Minute,
		MemoryReflectionDailyBudget:     50,
		MemoryReflectionResultTTL:       10 * time.Minute,
		MemoryReflectionResultCacheSize: 8,
		MemoryPersonalMaxChars:          400,
		MemoryProjectMaxChars:           400,
		ProjectLessonsMaxChars:          800,
		MemoryProposalMaxPending:        100,
	}
	config.Set(cfg)
	paths.ResetCache()
	t.Cleanup(paths.ResetCache)
	return cfg, root
}

func testIdentity() identity.Identity {
	return identity.Identity{
		Channel:        "telegram",
		ConversationID: "chat-1",
		PrincipalID:    "user-1",
	}
}

func testInput(taskID string) RecordInput {
	id := testIdentity()
	return RecordInput{
		TaskID:      taskID,
		SessionKey:  id.SessionKey(),
		Source:      "telegram",
		Identity:    id,
		Project:     "cook",
		UserText:    "不是这样，请调整记录，番茄后放",
		ReplyText:   "已完成调整；以后记录时番茄后放。",
		Outcome:     OutcomeSuccess,
		BaseSignals: []Signal{SignalUserCorrection},
		Recipient:   &push.Recipient{Source: push.SourceTelegram, UserID: "chat-1"},
	}
}

func testService(now func() time.Time, reviewer Reviewer) *Service {
	s := newService(now)
	s.newReviewer = func(*config.Config) (Reviewer, error) { return reviewer, nil }
	s.logf = func(string) {}
	return s
}

func pendingProposalFiles(t *testing.T, cfg *config.Config) []memory.Proposal {
	t.Helper()
	dir := filepath.Join(cfg.MemoryDir, "proposals", "pending")
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		t.Fatal(err)
	}
	var out []memory.Proposal
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var p memory.Proposal
		if err := json.Unmarshal(raw, &p); err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func processRecordedJob(t *testing.T, s *Service, cfg *config.Config, jobID string, in RecordInput) {
	t.Helper()
	delivery := s.record(in, chooseSignal(in.BaseSignals), cfg)
	if delivery == nil {
		t.Fatal("expected a delivery token")
	}
	entry, ok := s.cache.take(delivery)
	if !ok {
		t.Fatal("delivery token was not present in the cache")
	}
	s.process(reviewJob{id: jobID, entry: entry})
}

func TestReflectionCreatesPendingPersonalMemoryProposal(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateMemory,
		Content:   "用户偏好番茄后放。",
		Evidence:  "番茄后放",
		Rationale: "以后记录烹饪步骤时可以沿用。",
	}}}
	s := testService(time.Now, reviewer)
	processRecordedJob(t, s, cfg, "job-memory", testInput("task-memory"))

	proposals := pendingProposalFiles(t, cfg)
	if len(proposals) != 1 {
		t.Fatalf("expected one pending proposal, got %d", len(proposals))
	}
	p := proposals[0]
	if p.State != memory.ProposalPending || p.Source != memory.ProposalSourceReflection ||
		p.Provenance.Trust != "model" || p.Payload.Operation == nil ||
		p.Provenance.SourceTaskID != "task-memory" ||
		p.Payload.Operation.Action != "add" || p.Payload.Operation.Content != "用户偏好番茄后放。" {
		t.Fatalf("unexpected reflection proposal: %+v", p)
	}
	if p.Target.Namespace == nil || p.Target.Namespace.Scope != memory.ScopePersonal {
		t.Fatalf("reflection memory candidate must default to the owner's private scope: %+v", p.Target)
	}
	if reviewer.snapshot.UserText == "" || reviewer.snapshot.ReplyText == "" {
		t.Fatalf("reviewer snapshot is incomplete: %+v", reviewer.snapshot)
	}
}

func TestReflectionProjectLessonProposesWholeFileWithoutWritingIt(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateProjectLesson,
		Project:   "cook",
		Content:   "- 记录步骤时把番茄放在后面",
		Evidence:  "番茄后放",
		Rationale: "这是可复用的记录规则。",
	}}}
	s := testService(time.Now, reviewer)
	processRecordedJob(t, s, cfg, "job-lesson", testInput("task-lesson"))

	proposals := pendingProposalFiles(t, cfg)
	if len(proposals) != 1 {
		t.Fatalf("expected one project lesson proposal, got %d", len(proposals))
	}
	p := proposals[0]
	if p.Kind != memory.ProposalKindProjectLesson || p.Payload.Content != "- 记录步骤时把番茄放在后面\n" ||
		p.Payload.BaseExists || p.Payload.BaseSHA256 == "" || p.Payload.ContentSHA256 == "" {
		t.Fatalf("project lesson payload must contain the complete candidate and base hash: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(cfg.MemoryDir, "projects", "cook.md")); !os.IsNotExist(err) {
		t.Fatalf("reflection must not change the managed project-lessons file before approval: %v", err)
	}
}

func TestReflectionDeduplicatesAndDoesNotResurrect(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateProjectLesson,
		Project:   "cook",
		Content:   "记录步骤时把番茄放在后面",
		Evidence:  "番茄后放",
		Rationale: "可复用规则。",
	}}}
	s := testService(clock, reviewer)
	processRecordedJob(t, s, cfg, "job-1", testInput("task-1"))
	now = now.Add(11 * time.Minute)
	processRecordedJob(t, s, cfg, "job-2", testInput("task-2"))
	if got := len(pendingProposalFiles(t, cfg)); got != 1 {
		t.Fatalf("same project lesson must not enqueue twice, got %d", got)
	}

	reviewer.candidates = []ReviewCandidate{{
		Kind:      CandidateMemory,
		Content:   "用户偏好番茄后放。",
		Evidence:  "番茄后放",
		Rationale: "以后记录时有用。",
	}}
	now = now.Add(11 * time.Minute)
	processRecordedJob(t, s, cfg, "job-3", testInput("task-3"))
	if got := len(pendingProposalFiles(t, cfg)); got != 2 {
		t.Fatalf("expected the memory proposal to be added, got %d", got)
	}
	// Rejecting the proposal creates no memory tombstone, so exact suppression is tested by adding
	// an explicit tombstone through the store in memory package tests. Here, re-running the same
	// completed job ID must remain budget/check-idempotent.
	now = now.Add(11 * time.Minute)
	processRecordedJob(t, s, cfg, "job-3", testInput("task-4"))
	if got := len(pendingProposalFiles(t, cfg)); got != 2 {
		t.Fatalf("checked job/candidate must not create another proposal, got %d", got)
	}
}

func TestRejectedReflectionCandidateIsNotAutomaticallyResubmitted(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateProjectLesson,
		Project:   "cook",
		Content:   "记录步骤时把番茄放在后面",
		Evidence:  "番茄后放",
		Rationale: "可复用规则。",
	}}}
	s := testService(clock, reviewer)
	processRecordedJob(t, s, cfg, "job-reject-1", testInput("task-reject-1"))
	proposals := pendingProposalFiles(t, cfg)
	if len(proposals) != 1 {
		t.Fatalf("expected one pending proposal, got %d", len(proposals))
	}
	if _, err := memory.RejectProposal(memory.Access{Identity: testIdentity()}, proposals[0].ID, "not useful"); err != nil {
		t.Fatal(err)
	}
	now = now.Add(11 * time.Minute)
	processRecordedJob(t, s, cfg, "job-reject-2", testInput("task-reject-2"))
	if got := len(pendingProposalFiles(t, cfg)); got != 0 {
		t.Fatalf("a rejected reflection rule must not be resubmitted automatically, got %d", got)
	}
}

func TestReflectionModelFailureDoesNotMarkJobChecked(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	failing := &fakeReviewer{err: errReviewModelFailed}
	s := testService(clock, failing)
	processRecordedJob(t, s, cfg, "job-retry", testInput("task-retry"))
	if got := len(pendingProposalFiles(t, cfg)); got != 0 {
		t.Fatalf("failed model call must not create proposals, got %d", got)
	}

	// A failed call consumes the call budget/cooldown but not the permanent checked set. After
	// the cooldown, the same job can succeed.
	now = now.Add(11 * time.Minute)
	s.newReviewer = func(*config.Config) (Reviewer, error) {
		return &fakeReviewer{candidates: []ReviewCandidate{{
			Kind:      CandidateMemory,
			Content:   "用户偏好番茄后放。",
			Evidence:  "番茄后放",
			Rationale: "以后记录时有用。",
		}}}, nil
	}
	processRecordedJob(t, s, cfg, "job-retry", testInput("task-retry-2"))
	if got := len(pendingProposalFiles(t, cfg)); got != 1 {
		t.Fatalf("retry after a transient model failure must still work, got %d", got)
	}
}

func TestReflectionDisabledOrMissingModelCopiesNoText(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	cfg.MemoryReflectionEnabled = false
	s := testService(time.Now, &fakeReviewer{})
	if got := recordCompletion(s, testInput("disabled"), cfg); got != nil {
		t.Fatalf("disabled reflection must not create a delivery token: %+v", got)
	}
	if len(s.cache.entries) != 0 || s.workerStarted {
		t.Fatal("disabled reflection must keep no text or background worker")
	}

	cfg.MemoryReflectionEnabled = true
	cfg.MemoryReflectionProvider = ""
	if got := recordCompletion(s, testInput("missing-model"), cfg); got != nil {
		t.Fatalf("missing reflection model must not create a delivery token: %+v", got)
	}
	if len(s.cache.entries) != 0 || s.workerStarted {
		t.Fatal("missing model config must keep no text or background worker")
	}
}

func TestReflectionExcludesGroupSchedulerAndCLI(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	s := testService(time.Now, &fakeReviewer{})
	group := testInput("group")
	group.Identity.IsGroup = true
	group.SessionKey = group.Identity.SessionKey()
	scheduler := testInput("scheduler")
	scheduler.Source = "scheduler"
	scheduler.Identity = identity.Identity{Channel: "scheduler", PrincipalID: "scheduler", ConversationID: "scheduler"}
	scheduler.SessionKey = scheduler.Identity.SessionKey()
	cli := testInput("cli")
	cli.Source = "cli"
	cli.Identity = identity.Identity{Channel: "cli", PrincipalID: "local"}
	cli.SessionKey = ""
	for _, input := range []RecordInput{group, scheduler, cli} {
		if got := recordCompletion(s, input, cfg); got != nil {
			t.Fatalf("excluded source must not be cached: %+v", input)
		}
	}
	if len(s.cache.entries) != 0 {
		t.Fatal("excluded sources must not populate the completion cache")
	}
}

func TestPeriodicSampleAndMetadataOnlyNotification(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	cfg.MemoryReflectionPeriodicEvery = 2
	cfg.MemoryReflectionNotify = true
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateMemory,
		Content:   "用户偏好番茄后放。",
		Evidence:  "番茄后放",
		Rationale: "以后记录时有用。",
	}}}
	s := testService(clock, reviewer)
	notified := 0
	s.notify = func(_ context.Context, _ push.Recipient, count int) error {
		notified = count
		return nil
	}
	first := testInput("periodic-1")
	first.BaseSignals = nil
	if got := recordCompletion(s, first, cfg); got != nil {
		t.Fatal("first periodic completion must not trigger")
	}
	second := testInput("periodic-2")
	second.BaseSignals = nil
	delivery := recordCompletion(s, second, cfg)
	if delivery == nil || delivery.Signal != SignalPeriodicSample {
		t.Fatalf("second periodic completion must trigger: %+v", delivery)
	}
	entry, _ := s.cache.take(delivery)
	s.process(reviewJob{id: "job-periodic", entry: entry})
	if notified != 1 {
		t.Fatalf("notification must report only the created count, got %d", notified)
	}
}

func TestTriggerTimeCooldownAvoidsCachingCompletionText(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	reviewer := &fakeReviewer{candidates: []ReviewCandidate{{
		Kind:      CandidateMemory,
		Content:   "用户偏好番茄后放。",
		Evidence:  "番茄后放",
		Rationale: "以后记录时有用。",
	}}}
	s := testService(clock, reviewer)
	processRecordedJob(t, s, cfg, "job-cool-1", testInput("task-cool-1"))
	if got := recordCompletion(s, testInput("task-cool-2"), cfg); got != nil {
		t.Fatalf("a task inside the session cooldown must not be cached: %+v", got)
	}
	if len(s.cache.entries) != 0 {
		t.Fatal("cooldown skip must not retain request or reply text")
	}
	now = now.Add(11 * time.Minute)
	if got := recordCompletion(s, testInput("task-cool-3"), cfg); got == nil {
		t.Fatal("the same session must be eligible again after cooldown")
	}
}

func TestPeriodicSampleIsNotConsumedDuringCooldown(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	cfg.MemoryReflectionPeriodicEvery = 2
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	s := testService(clock, &fakeReviewer{})
	if allowed, err := s.budget.reserve(cfg, "cooldown-job", testIdentity().SessionKey()); err != nil || !allowed {
		t.Fatalf("seed cooldown reservation: allowed=%v err=%v", allowed, err)
	}

	input := testInput("periodic-cooldown")
	input.BaseSignals = nil
	if got := recordCompletion(s, input, cfg); got != nil {
		t.Fatalf("cooldown task must not trigger periodic sampling: %+v", got)
	}
	now = now.Add(11 * time.Minute)
	first := testInput("periodic-after-cooldown-1")
	first.BaseSignals = nil
	if got := recordCompletion(s, first, cfg); got != nil {
		t.Fatalf("first eligible sample should not be due yet: %+v", got)
	}
	second := testInput("periodic-after-cooldown-2")
	second.BaseSignals = nil
	if got := recordCompletion(s, second, cfg); got == nil || got.Signal != SignalPeriodicSample {
		t.Fatalf("cooldown-skipped task must not consume the periodic counter: %+v", got)
	}
}

func TestSuccessfulReviewAtDeadlineIsApplied(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	cfg.MemoryReflectionTimeout = time.Millisecond
	reviewer := &deadlineSuccessReviewer{}
	s := testService(time.Now, reviewer)
	processRecordedJob(t, s, cfg, "job-deadline-success", testInput("task-deadline-success"))
	if got := len(pendingProposalFiles(t, cfg)); got != 1 {
		t.Fatalf("a successful reviewer result must not be discarded just because the deadline fired: %d", got)
	}
}

type deadlineSuccessReviewer struct{}

func (*deadlineSuccessReviewer) Review(ctx context.Context, _ Snapshot, _ int) ([]ReviewCandidate, error) {
	<-ctx.Done()
	return []ReviewCandidate{{
		Kind:      CandidateMemory,
		Content:   "用户偏好番茄后放。",
		Evidence:  "番茄后放",
		Rationale: "以后记录时有用。",
	}}, nil
}

func TestCanceledReviewLeavesNoProposal(t *testing.T) {
	cfg, _ := serviceTestConfig(t)
	cfg.MemoryReflectionTimeout = time.Millisecond
	cfg.MemoryReflectionSessionCooldown = time.Hour
	reviewer := &blockingReviewer{}
	s := testService(time.Now, reviewer)
	processRecordedJob(t, s, cfg, "job-timeout", testInput("task-timeout"))
	if got := len(pendingProposalFiles(t, cfg)); got != 0 {
		t.Fatalf("timed-out review must not create proposals, got %d", got)
	}
}

type blockingReviewer struct{}

func (*blockingReviewer) Review(ctx context.Context, _ Snapshot, _ int) ([]ReviewCandidate, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}
