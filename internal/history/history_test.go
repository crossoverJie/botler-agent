package history

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/logs"
)

func historyTestConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{
		MemoryDir:                  filepath.Join(dir, "memory"),
		ConversationDir:            filepath.Join(dir, "conversations"),
		ConversationV2Dir:          filepath.Join(dir, "conversations-v2"),
		ConversationArchiveEnabled: true,
		ConversationContextTurns:   5,
		LogDir:                     filepath.Join(dir, "task-logs"),
		HistorySearchEnabled:       true,
		HistoryMaxDBBytes:          64 << 20,
		HistoryBoundedLikeLimit:    1000,
		TaskLogRetention:           24 * time.Hour,
	}
	previous := config.C()
	config.Set(cfg)
	t.Cleanup(func() { config.Set(previous) })
	return cfg
}

func addHistoryRecord(t *testing.T, cfg *config.Config, id, sourceRef, project, text string, at int64) {
	t.Helper()
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upsertRecord(context.Background(), tx, Record{
		ID: id, SourceType: SourceConversationArchive, SourceRecordID: id,
		SourceRef: sourceRef, Project: project, CreatedAt: at, Epoch: 1, Seq: uint64(at),
		Text: text, OriginalChars: len([]rune(text)),
	}, time.Now().UnixMilli()); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestChineseAndMixedQueryPaths(t *testing.T) {
	cfg := historyTestConfig(t)
	now := time.Now().UnixMilli()
	addHistoryRecord(t, cfg, "one", "telegram-a", "notes", "查询项目进度：咖啡厅和香蕉 docker volume C++ path/src/file.go a_", now)
	addHistoryRecord(t, cfg, "false-positive", "wechat-b", "notes", "项目X目进度", now-1)
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.sql.Exec(`DELETE FROM history_fts`); err != nil {
		t.Fatal(err)
	}
	db.Close()

	for _, query := range []string{"项目进度", "咖啡厅", "查", "a_"} {
		got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: query})
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		if len(got.Results) != 1 || got.Results[0].ID != "one" {
			t.Fatalf("%s: unexpected results %+v", query, got.Results)
		}
	}
	if _, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "!!!"}); err == nil {
		t.Fatal("all-punctuation query should be rejected")
	}
	if _, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: strings.Repeat("x", maxQueryRunes+1)}); err == nil {
		t.Fatal("oversized query should be rejected")
	}

	addHistoryRecord(t, cfg, "mixed", "telegram-b", "other", "项目使用 docker volume、C++ 和 path/src/file.go", now+1)
	for _, query := range []string{"docker volume", "C++", "path/src/file.go", "项目 docker"} {
		got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: query})
		if err != nil || len(got.Results) == 0 {
			t.Fatalf("%s: results=%+v err=%v", query, got.Results, err)
		}
	}
}

func TestGlobalIndexIsSharedAcrossSourcesAndOptionalProjectFilter(t *testing.T) {
	cfg := historyTestConfig(t)
	now := time.Now().UnixMilli()
	addHistoryRecord(t, cfg, "telegram", "telegram:dm:42", "notes", "shared global phrase from telegram", now)
	addHistoryRecord(t, cfg, "wechat", "wechat:dm:wxid", "ledger", "shared global phrase from wechat", now-1)
	addHistoryRecord(t, cfg, "cli-import", "tlog_source", "notes", "shared global phrase from import", now-2)

	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "shared global phrase"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 3 {
		t.Fatalf("global search returned %d records: %+v", len(got.Results), got.Results)
	}
	filtered, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "shared global phrase", Project: "ledger",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(filtered.Results) != 1 || filtered.Results[0].ID != "wechat" {
		t.Fatalf("project filter results: %+v", filtered.Results)
	}
}

func TestCursorBindsActionQueryProjectTimeAndLimit(t *testing.T) {
	cfg := historyTestConfig(t)
	for i, id := range []string{"c", "b", "a"} {
		addHistoryRecord(t, cfg, id, "session-a", "notes", "shared phrase", int64(i+1))
	}
	from, to := int64(0), int64(10)
	first, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "shared phrase", Project: "notes", From: &from, To: &to, Limit: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.NextCursor == "" {
		t.Fatal("missing next cursor")
	}
	if _, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "different phrase", Project: "notes", From: &from, To: &to, Limit: 1, Cursor: first.NextCursor,
	}); err == nil {
		t.Fatal("cursor was accepted for a different query")
	}
	if _, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "shared phrase", Project: "other", From: &from, To: &to, Limit: 1, Cursor: first.NextCursor,
	}); err == nil {
		t.Fatal("cursor was accepted for a different project")
	}
	if _, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "shared phrase", Project: "notes", From: &from, To: &to, Limit: 2, Cursor: first.NextCursor,
	}); err == nil {
		t.Fatal("cursor was accepted for a different limit")
	}
	second, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "shared phrase", Project: "notes", From: &from, To: &to, Limit: 1, Cursor: first.NextCursor,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Results) != 1 || second.Results[0].ID == first.Results[0].ID {
		t.Fatalf("cursor paging failed: first=%+v second=%+v", first.Results, second.Results)
	}
}

func TestPendingDeletionHidesThenDeletesAndConfirms(t *testing.T) {
	cfg := historyTestConfig(t)
	addHistoryRecord(t, cfg, "delete-me", "session-a", "notes", "secret delete token", 1)
	intent := &deletion.Intent{
		SourceType: SourceConversationArchive,
		SessionRef: "session-a",
		RecordIDs:  []string{"delete-me"},
		SeqRanges:  []deletion.SeqRange{{Epoch: 1, First: 1, Last: 1}},
		Consumers:  []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
	}
	if _, err := deletion.Save(cfg, intent); err != nil {
		t.Fatal(err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "secret delete"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 0 {
		t.Fatalf("pending intent did not hide record: %+v", got.Results)
	}
	if n, err := ProcessDeletionIntents(context.Background(), cfg); err != nil || n != 1 {
		t.Fatalf("process intents: n=%d err=%v", n, err)
	}
	if stored, _ := deletion.List(cfg); len(stored) != 0 {
		t.Fatalf("completed intent remains: %+v", stored)
	}
}

func TestPendingDeletionMatchesSeqRangeAndBatch(t *testing.T) {
	cfg := historyTestConfig(t)
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	tx, err := db.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if err := upsertRecord(context.Background(), tx, Record{
		ID: "batch-record", SourceType: SourceImportedTaskLog, SourceRecordID: "batch-record",
		SourceRef: "batch-source", BatchID: "batch-1", Project: "notes", CreatedAt: 10,
		Text: "hidden by batch", OriginalChars: len("hidden by batch"),
	}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO history_batches
		(batch_id, source_ref, fingerprint, source_deadline, created_at, record_count, source_missing)
		VALUES('batch-1','batch-source','fp',0,1,1,0)`); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	db.Close()

	for _, intent := range []*deletion.Intent{
		{
			SourceType: SourceImportedTaskLog, BatchID: "batch-1",
			Consumers: []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
		},
		{
			SourceType: SourceConversationArchive, SessionRef: "seq-source",
			SeqRanges: []deletion.SeqRange{{Epoch: 1, First: 5, Last: 5}},
			Consumers: []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
		},
	} {
		if _, err := deletion.Save(cfg, intent); err != nil {
			t.Fatal(err)
		}
	}
	addRecordWithSeq(t, cfg, "seq-record", "seq-source", 5, "hidden by sequence range")
	got, err := Query(context.Background(), cfg, Args{
		Action: ActionSearch, Query: "hidden by batch", Project: "notes",
	})
	if err != nil || len(got.Results) != 0 {
		t.Fatalf("batch exclusion did not hide record: %+v err=%v", got.Results, err)
	}
	got, err = Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "hidden by sequence"})
	if err != nil || len(got.Results) != 0 {
		t.Fatalf("sequence exclusion did not hide record: %+v err=%v", got.Results, err)
	}
	if removed, err := ProcessDeletionIntents(context.Background(), cfg); err != nil || removed != 2 {
		t.Fatalf("process structured intents: removed=%d err=%v", removed, err)
	}
}

func addRecordWithSeq(t *testing.T, cfg *config.Config, id, sourceRef string, seq uint64, text string) {
	t.Helper()
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	tx, err := db.sql.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if err := upsertRecord(context.Background(), tx, Record{
		ID: id, SourceType: SourceConversationArchive, SourceRecordID: id, SourceRef: sourceRef,
		Project: "notes", CreatedAt: int64(seq), Epoch: 1, Seq: seq, Text: text,
		OriginalChars: len([]rune(text)),
	}, time.Now().UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

func TestSourceErrorsMarkGlobalIndexDegraded(t *testing.T) {
	cfg := historyTestConfig(t)
	addHistoryRecord(t, cfg, "visible", "session", "notes", "still searchable", 1)
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if db.Path() != DBPath(cfg) {
		t.Fatalf("DB path = %q", db.Path())
	}
	if err := db.recordSourceError(context.Background(), SourceConversationArchive, "broken", errors.New("corrupt archive")); err != nil {
		t.Fatal(err)
	}
	result, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "still searchable"})
	if err != nil || len(result.Results) != 1 || !result.IndexDegraded {
		t.Fatalf("source error did not degrade global status: %+v err=%v", result, err)
	}
	if cursor, err := db.sourceCursor(context.Background(), SourceConversationArchive, "broken"); err != nil || cursor != 0 {
		t.Fatalf("source cursor = %d err=%v", cursor, err)
	}
	if err := db.recordSourceErrorWithCursor(context.Background(), SourceConversationArchive, "broken", 7, nil); err != nil {
		t.Fatal(err)
	}
	if cursor, err := db.sourceCursor(context.Background(), SourceConversationArchive, "broken"); err != nil || cursor != 7 {
		t.Fatalf("updated source cursor = %d err=%v", cursor, err)
	}
	db.Close()
	result, err = Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "still searchable"})
	if err != nil || result.IndexDegraded {
		t.Fatalf("cleared source error remained degraded: %+v err=%v", result, err)
	}
	if !IsUnavailable(ErrSchema) {
		t.Fatal("schema errors must be reported as unavailable")
	}
}

func writeTaskLog(t *testing.T, path string, entries ...logs.TaskLog) []byte {
	t.Helper()
	var body []byte
	for _, entry := range entries {
		line, err := json.Marshal(entry)
		if err != nil {
			t.Fatal(err)
		}
		body = append(body, line...)
		body = append(body, '\n')
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	return body
}

func visibleTaskLog(taskID, user, reply string, at time.Time) logs.TaskLog {
	return logs.TaskLog{
		ID: taskID, TaskID: taskID, Phase: logs.PhaseExecute, Source: "telegram",
		Status: logs.StatusSuccess, StartedAt: at.UnixMilli(), EndedAt: at.UnixMilli(),
		UserMessage: user, ReplyText: reply, Projects: []string{"notes"},
	}
}

func TestTaskLogImportDryRunIdempotencyAndRetentionZero(t *testing.T) {
	cfg := historyTestConfig(t)
	path := filepath.Join(cfg.LogDir, "logs.jsonl")
	writeTaskLog(t, path,
		visibleTaskLog("task-1", "needle unique import", "visible reply", time.Now()),
		logs.TaskLog{ID: "skip-1", TaskID: "skip", Phase: logs.PhaseSelfHeal, Status: logs.StatusSuccess, UserMessage: "skip"},
	)
	dry, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if dry.Accepted != 1 || dry.Skipped != 1 {
		t.Fatalf("dry run report: %+v", dry)
	}
	if Exists(cfg) {
		t.Fatal("dry-run created the history database")
	}
	if _, err := os.Stat(importManifestPath(cfg)); !os.IsNotExist(err) {
		t.Fatal("dry-run created the import manifest")
	}
	if _, err := os.Stat(filepath.Join(historyDir(cfg), "history-scope.key")); !os.IsNotExist(err) {
		t.Fatal("global history created a scope key")
	}

	report, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Accepted != 1 || report.Expired != 0 {
		t.Fatalf("import report: %+v", report)
	}
	again, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if again.Accepted != 0 || again.Duplicate != 1 {
		t.Fatalf("idempotent import report: %+v", again)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "unique import"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Results) != 1 || !strings.Contains(got.Results[0].Text, "visible reply") {
		t.Fatalf("imported search result: %+v", got.Results)
	}

	status := Status(context.Background(), cfg)
	if status.StoreMode != "global" || status.SchemaVersion != 2 || status.Records != 1 {
		t.Fatalf("global status: %+v", status)
	}
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"history_records", "history_batches"} {
		rows, err := db.sql.Query(`PRAGMA table_info(` + table + `)`)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var cid int
			var name, columnType string
			var notNull, primaryKey int
			var defaultValue any
			if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
				t.Fatal(err)
			}
			if name == "scope_id" || name == "imported_anonymous" {
				t.Fatalf("legacy scope column %q remains in %s", name, table)
			}
		}
		rows.Close()
	}
	db.Close()

	cfg.TaskLogRetention = 0
	until := time.Now()
	if _, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{Until: &until}); err == nil {
		t.Fatal("retention=0 accepted an artificial import cutoff")
	}
	zeroPath := filepath.Join(cfg.LogDir, "old.jsonl")
	writeTaskLog(t, zeroPath, visibleTaskLog("task-zero", "retention zero token", "kept", time.Now().Add(-30*24*time.Hour)))
	zero, err := ImportTaskLogs(context.Background(), cfg, zeroPath, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if zero.Accepted != 1 || zero.Expired != 0 {
		t.Fatalf("retention=0 import: %+v", zero)
	}
	found, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "retention zero token"})
	if err != nil || len(found.Results) != 1 {
		t.Fatalf("retention=0 result: %+v err=%v", found.Results, err)
	}
}

func TestChangedImportReplacesBatchWithoutDuplicates(t *testing.T) {
	cfg := historyTestConfig(t)
	path := filepath.Join(cfg.LogDir, "changed.jsonl")
	at := time.Now()
	writeTaskLog(t, path, visibleTaskLog("one", "first import token", "one", at))
	if _, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	writeTaskLog(t, path,
		visibleTaskLog("one", "first import token", "one", at),
		visibleTaskLog("two", "second import token", "two", at),
	)
	report, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if report.Accepted != 1 || report.Duplicate != 1 {
		t.Fatalf("changed import report: %+v", report)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "import token", Limit: 10})
	if err != nil || len(got.Results) != 2 {
		t.Fatalf("changed import records: %+v err=%v", got.Results, err)
	}
}

func TestMountProtectionRootReanchorAndExpiredSourceSync(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(root, "day.jsonl")
	original := writeTaskLog(t, path, visibleTaskLog("one", "mount protected token", "reply", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}

	backup := root + ".old"
	if err := os.Rename(root, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed content\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for ref, source := range manifest.Sources {
		source.Deadline = time.Now().Add(-time.Hour).UnixMilli()
		manifest.Sources[ref] = source
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		t.Fatal(err)
	}
	if err := SyncImportedSources(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "identity changed") {
		t.Fatalf("changed root identity was not paused: %v", err)
	}
	if _, err := ReanchorSource(cfg, root); err == nil {
		t.Fatal("reanchor accepted changed source content")
	}
	if err := os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	if count, err := ReanchorSource(cfg, root); err != nil || count != 1 {
		t.Fatalf("reanchor: count=%d err=%v", count, err)
	}
	if err := SyncImportedSources(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("expired source survived healthy-root sync: %v", err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "mount protected"})
	if err != nil || len(got.Results) != 0 {
		t.Fatalf("expired source remained indexed: %+v err=%v", got.Results, err)
	}
}

func TestReanchorSourceSkipsMissingExpiredSources(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(root, "day.jsonl")
	writeTaskLog(t, path, visibleTaskLog("one", "expired reanchor token", "reply", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	for ref, source := range manifest.Sources {
		source.Deadline = time.Now().Add(-time.Hour).UnixMilli()
		manifest.Sources[ref] = source
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	backup := root + ".old"
	if err := os.Rename(root, backup); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	count, err := ReanchorSource(cfg, root)
	if err != nil || count != 1 {
		t.Fatalf("reanchor expired missing source: count=%d err=%v", count, err)
	}
}

func TestUnexpectedMissingProtectionUsesWholeImportRoot(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	one := filepath.Join(root, "one.jsonl")
	two := filepath.Join(root, "two.jsonl")
	writeTaskLog(t, one, visibleTaskLog("one", "pair token one", "one", time.Now()))
	writeTaskLog(t, two, visibleTaskLog("two", "pair token two", "two", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(one); err != nil {
		t.Fatal(err)
	}
	if err := SyncImportedSources(context.Background(), cfg); err == nil || !strings.Contains(err.Error(), "lost 1 of 2") {
		t.Fatalf("half-missing root was not paused: %v", err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "pair token", Limit: 10})
	if err != nil || len(got.Results) != 2 {
		t.Fatalf("paused deletion changed records: %+v err=%v", got.Results, err)
	}
}

func TestSyncPersistsCompletedManifestChangesBeforeLaterFailure(t *testing.T) {
	cfg := historyTestConfig(t)
	base := t.TempDir()
	rootA := filepath.Join(base, "a-root")
	rootB := filepath.Join(base, "b-root")
	writeTaskLog(t, filepath.Join(rootA, "day.jsonl"), visibleTaskLog("a", "first sync token", "a", time.Now()))
	writeTaskLog(t, filepath.Join(rootB, "day.jsonl"), visibleTaskLog("b", "second sync token", "b", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, rootA, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := ImportTaskLogs(context.Background(), cfg, rootB, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	failingID := ""
	for ref, source := range manifest.Sources {
		source.Deadline = time.Now().Add(-time.Hour).UnixMilli()
		if strings.Contains(source.Path, rootB) {
			for _, ids := range source.BatchRecords {
				if len(ids) > 0 {
					failingID = ids[0]
				}
			}
		}
		manifest.Sources[ref] = source
	}
	if failingID == "" {
		t.Fatal("failed to locate the second source record")
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		t.Fatal(err)
	}
	db, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.sql.Exec(`CREATE TRIGGER fail_second_delete BEFORE DELETE ON history_records
		WHEN OLD.id = '` + failingID + `' BEGIN SELECT RAISE(ABORT, 'forced history delete failure'); END`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := SyncImportedSources(context.Background(), cfg); err == nil {
		t.Fatal("sync unexpectedly succeeded despite forced delete failure")
	}
	after, err := readImportManifest(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.Sources) != 1 {
		t.Fatalf("completed manifest changes were not persisted: %+v", after.Sources)
	}
	for _, source := range after.Sources {
		if !strings.Contains(source.Path, rootB) {
			t.Fatalf("failed source should remain tracked: %+v", source)
		}
	}
}

func TestSingleMissingSourceIsDeletedWhenRootIsHealthy(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(root, "only.jsonl")
	writeTaskLog(t, path, visibleTaskLog("one", "single source token", "reply", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := SyncImportedSources(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "single source"})
	if err != nil || len(got.Results) != 0 {
		t.Fatalf("single missing source remained indexed: %+v err=%v", got.Results, err)
	}
}

func TestRebuildReplaysRecordedBatchesAndRotatesCursorKey(t *testing.T) {
	cfg := historyTestConfig(t)
	path := filepath.Join(cfg.LogDir, "logs.jsonl")
	at := time.Now()
	writeTaskLog(t, path, visibleTaskLog("one", "recorded rebuild token", "one", at))
	if _, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	firstDB, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var oldKey string
	if err := firstDB.sql.QueryRow(`SELECT value FROM history_meta WHERE key='cursor_hmac_key'`).Scan(&oldKey); err != nil {
		t.Fatal(err)
	}
	firstDB.Close()

	writeTaskLog(t, path,
		visibleTaskLog("one", "recorded rebuild token", "one", at),
		visibleTaskLog("new", "not recorded rebuild token", "new", time.Now()),
	)
	if err := Rebuild(context.Background(), cfg); err != nil {
		t.Fatalf("rebuild failed for an appended source: %v", err)
	}
	rebuildDB, err := Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	var newKey string
	if err := rebuildDB.sql.QueryRow(`SELECT value FROM history_meta WHERE key='cursor_hmac_key'`).Scan(&newKey); err != nil {
		t.Fatal(err)
	}
	rebuildDB.Close()
	if oldKey == newKey {
		t.Fatal("rebuild did not rotate the cursor key")
	}
	old, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "recorded rebuild"})
	if err != nil || len(old.Results) != 1 {
		t.Fatalf("recorded batch not replayed: %+v err=%v", old.Results, err)
	}
	unrecorded, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "not recorded rebuild"})
	if err != nil || len(unrecorded.Results) != 0 {
		t.Fatalf("rebuild accepted unrecorded content: %+v err=%v", unrecorded.Results, err)
	}
}

func TestRebuildRefusesUnavailableImportRootAndPreservesIndex(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(root, "day.jsonl")
	writeTaskLog(t, path, visibleTaskLog("one", "rebuild mount token", "reply", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	backup := root + ".unmounted"
	if err := os.Rename(root, backup); err != nil {
		t.Fatal(err)
	}
	if err := Rebuild(context.Background(), cfg); err == nil {
		t.Fatal("rebuild succeeded while the import root was unavailable")
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "rebuild mount token"})
	if err != nil || len(got.Results) != 1 {
		t.Fatalf("unavailable rebuild replaced the live index: %+v err=%v", got.Results, err)
	}
}

func TestRebuildRefusesMissingTrackedSourceAndPreservesIndex(t *testing.T) {
	cfg := historyTestConfig(t)
	root := filepath.Join(t.TempDir(), "logs")
	path := filepath.Join(root, "day.jsonl")
	taskTime := time.Now()
	writeTaskLog(t, path, visibleTaskLog("one", "rebuild missing source token", "reply", taskTime))
	if _, err := ImportTaskLogs(context.Background(), cfg, root, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := Rebuild(context.Background(), cfg); err == nil {
		t.Fatal("rebuild succeeded with a missing tracked source")
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "rebuild missing source"})
	if err != nil || len(got.Results) != 1 {
		t.Fatalf("failed rebuild replaced the live index: %+v err=%v", got.Results, err)
	}
}

func TestArchiveIndexAutoRecallAndStrip(t *testing.T) {
	cfg := historyTestConfig(t)
	cfg.HistoryAutoRecall = true
	sessionKey := "telegram:dm:42"
	project := "notes"
	if err := conversation.AppendTurnAtEpoch(sessionKey, conversation.Turn{
		TS: time.Now().UnixMilli(), Project: &project, Projects: []string{project},
		User: "auto recall telescope phrase", Assistant: "visible archive answer",
	}, 5, 1); err != nil {
		t.Fatal(err)
	}
	if err := IndexArchives(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "visible archive answer"})
	if err != nil || len(got.Results) != 1 {
		t.Fatalf("archive index: %+v err=%v", got.Results, err)
	}
	block := BuildRecallBlock(context.Background(), cfg, "telescope phrase", "notes", 500)
	if !strings.Contains(block, "visible archive answer") || !strings.Contains(block, "<history-context>") {
		t.Fatalf("auto recall block: %q", block)
	}
	if stripped := StripInjectedBlocks("answer\n" + block + "\nend"); stripped != "answer\n\nend" && strings.Contains(stripped, "history-context") {
		t.Fatalf("strip failed: %q", stripped)
	}
}

func TestSchemaLegacyMarkersAndManifestVersionsFailClosed(t *testing.T) {
	t.Run("schema v1", func(t *testing.T) {
		cfg := historyTestConfig(t)
		if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
			t.Fatal(err)
		}
		db, err := sql.Open("sqlite", DBPath(cfg))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`CREATE TABLE history_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
			INSERT INTO history_meta(key,value) VALUES('schema_version','1')`); err != nil {
			t.Fatal(err)
		}
		db.Close()
		if _, err := Open(cfg); !errors.Is(err, ErrSchema) {
			t.Fatalf("schema v1 was not rejected: %v", err)
		}
		if err := Rebuild(context.Background(), cfg); !errors.Is(err, ErrSchema) {
			t.Fatalf("rebuild migrated schema v1: %v", err)
		}
	})
	t.Run("legacy key", func(t *testing.T) {
		cfg := historyTestConfig(t)
		if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(historyDir(cfg), "history-scope.key"), []byte("legacy"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Open(cfg); !errors.Is(err, ErrSchema) {
			t.Fatalf("legacy key was not rejected: %v", err)
		}
	})
	t.Run("manifest version", func(t *testing.T) {
		cfg := historyTestConfig(t)
		if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(importManifestPath(cfg), []byte(`{"sources":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{DryRun: true}); !errors.Is(err, ErrSchema) {
			t.Fatalf("unknown manifest version was not rejected: %v", err)
		}
		if err := Rebuild(context.Background(), cfg); !errors.Is(err, ErrSchema) {
			t.Fatalf("unknown manifest version was accepted by rebuild: %v", err)
		}
	})
}

func TestDeleteProjectHistoryLeavesOtherProjects(t *testing.T) {
	cfg := historyTestConfig(t)
	addHistoryRecord(t, cfg, "notes-record", "session-a", "notes", "project delete token", 2)
	addHistoryRecord(t, cfg, "ledger-record", "session-b", "ledger", "project delete token", 1)
	removed, err := DeleteProjectHistory(context.Background(), cfg, "notes")
	if err != nil {
		t.Fatal(err)
	}
	_ = removed
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "project delete token"})
	if err != nil || len(got.Results) != 1 || got.Results[0].ID != "ledger-record" {
		t.Fatalf("remaining records: %+v err=%v", got.Results, err)
	}
}

func TestContextAndRangeActions(t *testing.T) {
	cfg := historyTestConfig(t)
	for i, id := range []string{"one", "two", "three"} {
		addHistoryRecord(t, cfg, id, "session-a", "notes", "ordered token "+id, int64(i+1))
	}
	contextResult, err := Query(context.Background(), cfg, Args{Action: ActionContext, RecordID: "two", Before: 1, After: 1})
	if err != nil {
		t.Fatal(err)
	}
	if len(contextResult.Results) != 3 || contextResult.Results[1].ID != "two" {
		t.Fatalf("context results: %+v", contextResult.Results)
	}
	rangeResult, err := Query(context.Background(), cfg, Args{Action: ActionRange, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(rangeResult.Results) != 3 || rangeResult.Results[0].ID != "three" {
		t.Fatalf("range results: %+v", rangeResult.Results)
	}
}

func TestMaintenanceAndRemoveDatabase(t *testing.T) {
	cfg := historyTestConfig(t)
	sessionKey := "telegram:dm:maintenance"
	project := "notes"
	if err := conversation.AppendTurnAtEpoch(sessionKey, conversation.Turn{
		TS: time.Now().UnixMilli(), Project: &project, Projects: []string{project},
		User: "maintenance archive token", Assistant: "answer",
	}, 5, 1); err != nil {
		t.Fatal(err)
	}
	status := Maintain(context.Background(), cfg)
	if !status.Available || status.Records != 1 || status.StoreMode != "global" {
		t.Fatalf("maintenance status: %+v", status)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	StartMaintenance(ctx, cfg, nil)
	if err := RemoveDatabase(cfg); err != nil {
		t.Fatal(err)
	}
	if Exists(cfg) {
		t.Fatal("RemoveDatabase left history.sqlite behind")
	}
}

func TestDeleteSessionHistoryRemovesSourceAndDerivedRows(t *testing.T) {
	cfg := historyTestConfig(t)
	sessionKey := "telegram:dm:delete-session"
	project := "notes"
	if err := conversation.AppendTurnAtEpoch(sessionKey, conversation.Turn{
		TS: time.Now().UnixMilli(), Project: &project, Projects: []string{project},
		User: "session delete token", Assistant: "answer",
	}, 5, 1); err != nil {
		t.Fatal(err)
	}
	if err := IndexArchives(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	before, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "session delete"})
	if err != nil || len(before.Results) != 1 {
		t.Fatalf("before delete: %+v err=%v", before.Results, err)
	}
	removed, err := DeleteSessionHistory(context.Background(), cfg, sessionKey)
	if err != nil || removed != 1 {
		t.Fatalf("delete session: removed=%d err=%v", removed, err)
	}
	after, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "session delete"})
	if err != nil || len(after.Results) != 0 {
		t.Fatalf("after delete: %+v err=%v", after.Results, err)
	}
}

func TestStatusReportsScopedV1AsUnavailable(t *testing.T) {
	cfg := historyTestConfig(t)
	if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", DBPath(cfg))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE history_meta(key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO history_meta(key,value) VALUES('schema_version','1')`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	status := Status(context.Background(), cfg)
	if status.StoreMode != "global" || status.Available || status.SchemaVersion != 1 || status.LastError == "" {
		t.Fatalf("v1 status was not fail-closed: %+v", status)
	}
}

func TestRebuildRecoversExplicitlyFromCorruptV2Database(t *testing.T) {
	cfg := historyTestConfig(t)
	path := filepath.Join(cfg.LogDir, "logs.jsonl")
	writeTaskLog(t, path, visibleTaskLog("one", "corrupt rebuild token", "one", time.Now()))
	if _, err := ImportTaskLogs(context.Background(), cfg, cfg.LogDir, ImportOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		_ = os.Remove(DBPath(cfg) + suffix)
	}
	if err := os.WriteFile(DBPath(cfg), []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rebuild(context.Background(), cfg); err != nil {
		t.Fatalf("explicit rebuild did not recover corrupt v2: %v", err)
	}
	got, err := Query(context.Background(), cfg, Args{Action: ActionSearch, Query: "corrupt rebuild"})
	if err != nil || len(got.Results) != 1 {
		t.Fatalf("rebuilt record: %+v err=%v", got.Results, err)
	}
}
