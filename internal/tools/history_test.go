package tools

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	historysearch "github.com/crossoverJie/botler-agent/internal/history"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

func TestHistoryToolSchemaHidesDatabaseScopeIdentifiers(t *testing.T) {
	schema := string(HistoryTool().Schema())
	for _, forbidden := range []string{"scope_id", "sql", "database", "session_key", "principal_id"} {
		if strings.Contains(strings.ToLower(schema), forbidden) {
			t.Fatalf("schema exposes %q: %s", forbidden, schema)
		}
	}
	for _, action := range []string{"search", "context", "range"} {
		if !strings.Contains(schema, `"`+action+`"`) {
			t.Fatalf("schema missing action %q", action)
		}
	}
}

func TestHistoryToolSearchesGlobalIndexWithOptionalProjectFilter(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		MemoryDir:                  filepath.Join(dir, "memory"),
		ConversationDir:            filepath.Join(dir, "conversations"),
		ConversationV2Dir:          filepath.Join(dir, "conversations-v2"),
		ConversationArchiveEnabled: true,
		ConversationContextTurns:   5,
		HistorySearchEnabled:       true,
		HistoryMaxDBBytes:          32 << 20,
		HistoryBoundedLikeLimit:    1000,
		TaskLogRetention:           time.Hour,
	}
	previous := config.C()
	config.Set(cfg)
	t.Cleanup(func() { config.Set(previous) })
	sessionKey := "telegram:dm:42"
	project := "notes"
	if err := conversation.AppendTurnAtEpoch(sessionKey, conversation.Turn{
		TS: time.Now().UnixMilli(), Project: &project, Projects: []string{project},
		User: "tool searchable phrase", Assistant: "tool answer",
	}, 5, 1); err != nil {
		t.Fatal(err)
	}
	if err := historysearch.IndexArchives(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	id := identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}
	SetTaskContext(&TaskContext{Identity: id, Projects: []string{project}, TaskID: "history-tool"})
	t.Cleanup(func() { SetTaskContext(nil) })

	raw, _ := json.Marshal(historysearch.Args{Action: historysearch.ActionSearch, Query: "tool searchable"})
	result, err := HistoryTool().Execute(context.Background(), raw)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, "tool answer") ||
		strings.Contains(result.Text, "telegram:dm:42") ||
		strings.Contains(result.Text, "principal=7") {
		t.Fatalf("unexpected tool result: %s", result.Text)
	}

	filtered, _ := json.Marshal(historysearch.Args{Action: historysearch.ActionSearch, Query: "tool searchable", Project: "other"})
	other, err := HistoryTool().Execute(context.Background(), filtered)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(other.Text, "(no matching records)") {
		t.Fatalf("project filter broadened the result: %s", other.Text)
	}
}
