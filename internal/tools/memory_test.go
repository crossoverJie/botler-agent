package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/memory"
)

func setupMemoryTools(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "cook"), 0o755); err != nil {
		t.Fatal(err)
	}
	config.Set(&config.Config{
		DataRoot:               root,
		MemoryDir:              filepath.Join(t.TempDir(), "memory"),
		MemoryGlobalMaxChars:   40,
		MemoryPersonalMaxChars: 40,
		MemoryProjectMaxChars:  40,
		MemoryPrincipalAliases: map[string]string{"telegram:7": "owner"},
	})
}

func cliIdentity() identity.Identity {
	return identity.Identity{Channel: "cli", PrincipalID: "local"}
}

func TestMemoryToolSchemaRespectsWriteGate(t *testing.T) {
	ro := string(MemoryTool(false).Schema())
	if strings.Contains(ro, `"add"`) || strings.Contains(ro, `"patch"`) || strings.Contains(ro, `"remove"`) {
		t.Fatalf("read-only schema must not expose writes: %s", ro)
	}
	if !strings.Contains(ro, `"list"`) || !strings.Contains(ro, `"read"`) {
		t.Fatalf("read-only schema must expose list/read: %s", ro)
	}
	rw := string(MemoryTool(true).Schema())
	for _, a := range []string{`"add"`, `"patch"`, `"remove"`, `"list"`, `"read"`} {
		if !strings.Contains(rw, a) {
			t.Fatalf("write schema missing %s: %s", a, rw)
		}
	}
	if !strings.Contains(MemoryTool(true).Description(), "staged") {
		t.Fatal("write description must mention staging")
	}
	if !strings.Contains(MemoryTool(false).Description(), "Read-only") {
		t.Fatal("read-only description must say so")
	}
}

func TestMemoryToolRequiresTaskContext(t *testing.T) {
	setupMemoryTools(t)
	SetTaskContext(nil)
	t.Cleanup(func() { SetTaskContext(nil) })
	_, err := MemoryTool(true).Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"list"}]}`))
	if err == nil {
		t.Fatal("expected error without task context")
	}
}

func TestMemoryToolStageAndRead(t *testing.T) {
	setupMemoryTools(t)
	SetTaskContext(&TaskContext{Identity: cliIdentity(), TaskID: "task-1", MemoryWrite: true})
	t.Cleanup(func() { SetTaskContext(nil) })
	tool := MemoryTool(true)

	res, err := tool.Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"喜欢咖啡"}]}`))
	if err != nil {
		t.Fatalf("add failed: %v", err)
	}
	if !strings.Contains(res.Text, "NOT saved yet") || !strings.Contains(res.Text, "Staged") || strings.Contains(res.Text, "喜欢咖啡") {
		t.Fatalf("staged reply = %q", res.Text)
	}
	// staged write is not visible to list before commit
	list, err := tool.Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"list"}]}`))
	if err != nil || !strings.Contains(list.Text, "entries=0") {
		t.Fatalf("list before commit = %q err=%v", list.Text, err)
	}
	if _, err := memory.CommitPending("task-1"); err != nil {
		t.Fatal(err)
	}
	list, err = tool.Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"list"}]}`))
	if err != nil || !strings.Contains(list.Text, "喜欢咖啡") || !strings.Contains(list.Text, ":v1]") {
		t.Fatalf("list after commit = %q err=%v", list.Text, err)
	}
	var listed struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(`{"id":"x"}`), &listed)
	// read by id
	id := extractID(t, list.Text)
	read, err := tool.Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"read","id":"`+id+`"}]}`))
	if err != nil || !strings.Contains(read.Text, "喜欢咖啡") {
		t.Fatalf("read = %q err=%v", read.Text, err)
	}
}

func extractID(t *testing.T, text string) string {
	t.Helper()
	start := strings.Index(text, "[")
	end := strings.Index(text, ":v")
	if start == -1 || end == -1 {
		t.Fatalf("no id in %q", text)
	}
	return text[start+1 : end]
}

func TestMemoryToolWriteGateRejectsOrdinaryTask(t *testing.T) {
	setupMemoryTools(t)
	SetTaskContext(&TaskContext{Identity: cliIdentity(), TaskID: "task-2", MemoryWrite: false})
	t.Cleanup(func() { SetTaskContext(nil) })
	_, err := MemoryTool(true).Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"x"}]}`))
	if err == nil || !strings.Contains(err.Error(), "explicit memory requests") {
		t.Fatalf("expected write gate error, got %v", err)
	}
	// The read-only tool also rejects writes.
	SetTaskContext(&TaskContext{Identity: cliIdentity(), TaskID: "task-2", MemoryWrite: true})
	_, err = MemoryTool(false).Execute(context.Background(), json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"x"}]}`))
	if err == nil {
		t.Fatal("read-only tool must reject writes")
	}
}

func TestMemoryToolBudgetFailureTerminalAfterThree(t *testing.T) {
	setupMemoryTools(t)
	SetTaskContext(&TaskContext{Identity: cliIdentity(), TaskID: "task-3", MemoryWrite: true})
	t.Cleanup(func() { SetTaskContext(nil) })
	tool := MemoryTool(true)
	big := strings.Repeat("长", 100)
	args := json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"` + big + `"}]}`)
	for i := 1; i <= 2; i++ {
		_, err := tool.Execute(context.Background(), args)
		if err == nil || !memory.IsBudgetError(err) {
			t.Fatalf("attempt %d expected budget error, got %v", i, err)
		}
	}
	_, err := tool.Execute(context.Background(), args)
	if err == nil || !strings.Contains(err.Error(), "STOP") {
		t.Fatalf("third consecutive failure must be terminal, got %v", err)
	}
}
