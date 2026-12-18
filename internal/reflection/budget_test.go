package reflection

import (
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
)

func budgetConfig(t *testing.T) *config.Config {
	t.Helper()
	return &config.Config{
		MemoryDir:                       t.TempDir(),
		MemoryReflectionDailyBudget:     50,
		MemoryReflectionSessionCooldown: 10 * time.Minute,
	}
}

func TestBudgetPersistsDailyCallsCooldownAndCheckedJobs(t *testing.T) {
	cfg := budgetConfig(t)
	cfg.MemoryReflectionDailyBudget = 2
	now := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }
	store := newBudgetStore(clock)

	allowed, err := store.reserve(cfg, "job-1", "session-a")
	if err != nil || !allowed {
		t.Fatalf("first call: allowed=%v err=%v", allowed, err)
	}
	allowed, _ = store.reserve(cfg, "job-2", "session-a")
	if allowed {
		t.Fatal("same session inside cooldown must be skipped")
	}
	allowed, _ = store.reserve(cfg, "job-3", "session-b")
	if !allowed {
		t.Fatal("a different session should use the remaining daily call")
	}
	allowed, _ = store.reserve(cfg, "job-4", "session-c")
	if allowed {
		t.Fatal("daily budget must persist across calls")
	}

	// A fresh store simulates a restart: the daily and session metadata remain effective.
	store = newBudgetStore(clock)
	now = now.Add(11 * time.Minute)
	allowed, err = store.reserve(cfg, "job-5", "session-a")
	if err != nil || allowed {
		t.Fatalf("daily cap must survive restart: allowed=%v err=%v", allowed, err)
	}

	cfg.MemoryReflectionDailyBudget = 0
	allowed, err = store.reserve(cfg, "job-5", "session-a")
	if err != nil || !allowed {
		t.Fatalf("zero budget means unlimited calls: allowed=%v err=%v", allowed, err)
	}
	if err := store.markChecked(cfg, "job-5", 1); err != nil {
		t.Fatal(err)
	}
	store = newBudgetStore(clock)
	allowed, err = store.reserve(cfg, "job-5", "session-new")
	if err != nil {
		t.Fatal(err)
	}
	if allowed {
		t.Fatal("a successfully parsed job must stay checked across restart")
	}
}

func TestPeriodicCounterPersists(t *testing.T) {
	cfg := budgetConfig(t)
	cfg.MemoryReflectionPeriodicEvery = 2
	store := newBudgetStore(nil)
	due, err := store.noteQualified(cfg)
	if err != nil || due {
		t.Fatalf("first completion: due=%v err=%v", due, err)
	}
	store = newBudgetStore(nil)
	due, err = store.noteQualified(cfg)
	if err != nil || !due {
		t.Fatalf("second completion after restart must sample: due=%v err=%v", due, err)
	}
}
