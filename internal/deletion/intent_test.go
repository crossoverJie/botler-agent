package deletion

import (
	"os"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
)

func TestDeletionIntentCompletesConsumersIndependently(t *testing.T) {
	cfg := &config.Config{MemoryDir: t.TempDir()}
	intent := &Intent{
		SourceType: "conversation_archive",
		RecordIDs:  []string{"r1"},
		SessionRef: "session",
		Consumers: []Consumer{
			{Name: ConsumerConversationSummary},
			{Name: ConsumerHistorySearch},
		},
	}
	path, err := Save(cfg, intent)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("intent mode or stat: mode=%v err=%v", st, err)
	}
	if err := Complete(cfg, path, ConsumerConversationSummary, time.Now()); err != nil {
		t.Fatal(err)
	}
	items, err := List(cfg)
	if err != nil || len(items) != 1 {
		t.Fatalf("pending intents = %+v err=%v", items, err)
	}
	if items[0].Intent.Consumers[0].Done == false || items[0].Intent.Consumers[1].Done {
		t.Fatalf("consumer state = %+v", items[0].Intent.Consumers)
	}
	if err := Complete(cfg, path, ConsumerHistorySearch, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("fully confirmed intent still exists: %v", err)
	}
	if err := Complete(cfg, path, ConsumerHistorySearch, time.Now()); err != nil {
		t.Fatalf("idempotent completion failed: %v", err)
	}
}

func TestImportedTaskLogIDIsStableAndContentSensitive(t *testing.T) {
	a := ImportedTaskLogID("task", "execute", 123, 4, "hash-a")
	b := ImportedTaskLogID("task", "execute", 123, 4, "hash-a")
	c := ImportedTaskLogID("task", "execute", 123, 4, "hash-b")
	if a != b || a == c {
		t.Fatalf("unexpected idempotency ids: %s %s %s", a, b, c)
	}
	if ImportedVisibleText(" user ", " reply ") != "user\n\nreply" {
		t.Fatal("visible text normalization changed")
	}
}
