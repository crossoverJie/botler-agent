package scheduler

import (
	"context"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/conversation"
)

func enableTimelineArchive(t *testing.T) *Engine {
	t.Helper()
	c := newTestConfig(t)
	c.ConversationArchiveEnabled = true
	c.ConversationV2Dir = filepath.Join(t.TempDir(), "conversations-v2")
	return &Engine{lastFire: map[string]int64{}}
}

func timelineItems(t *testing.T) []conversation.TimelineItem {
	t.Helper()
	page, err := conversation.TimelineBefore("", 20)
	if err != nil {
		t.Fatalf("TimelineBefore: %v", err)
	}
	return page.Items
}

func TestFireRecordsTimelineTurnWithPromptAndReply(t *testing.T) {
	e := enableTimelineArchive(t)
	stubDispatch(t, func(_ context.Context, _, _, _ string) FireResult {
		return FireResult{Text: "喝了", Status: "success"}
	}, nil)

	entry := Schedule{ID: "drink", Enabled: true, Timezone: "UTC", Message: "该喝水了", Project: "notes", At: "08:00"}
	e.fire(context.Background(), entry, 0)

	items := timelineItems(t)
	if len(items) != 2 {
		t.Fatalf("timeline items = %d, want 2: %+v", len(items), items)
	}
	user, assistant := items[0], items[1]
	if user.Role != "user" || user.Text != "该喝水了" {
		t.Fatalf("user item = %+v, want the schedule prompt", user)
	}
	if assistant.Role != "assistant" || assistant.Text != "喝了" {
		t.Fatalf("assistant item = %+v, want the reply", assistant)
	}
	for _, item := range items {
		if item.Source != "scheduler" || item.Status != "success" || item.Project != "notes" {
			t.Fatalf("item = %+v, want scheduler/success/notes", item)
		}
		if !strings.HasPrefix(item.TaskID, "schedule:drink:") {
			t.Fatalf("taskID = %q, want schedule:drink:<ms>", item.TaskID)
		}
	}
}

func TestFireRecordsFailedTimelineTurn(t *testing.T) {
	e := enableTimelineArchive(t)
	stubDispatch(t, func(_ context.Context, _, _, _ string) FireResult {
		return FireResult{Text: "⚠️ boom", Status: "error"}
	}, nil)

	entry := Schedule{ID: "fail", Enabled: true, Timezone: "UTC", Message: "run it", At: "08:00"}
	e.fire(context.Background(), entry, 0)

	items := timelineItems(t)
	if len(items) != 2 {
		t.Fatalf("timeline items = %d, want 2: %+v", len(items), items)
	}
	if items[1].Role != "assistant" || items[1].Text != "⚠️ boom" || items[1].Status != "error" {
		t.Fatalf("assistant item = %+v, want the failed reply with status error", items[1])
	}
}

func TestFireRecordsScriptPromptInTimeline(t *testing.T) {
	e := enableTimelineArchive(t)
	stubDispatch(t, nil, func(_ context.Context, _, _ string, _ []string, _ *bool) FireResult {
		return FireResult{Text: "built", Status: "success"}
	})

	entry := Schedule{ID: "build", Enabled: true, Timezone: "UTC", Script: "notes/scripts/build.py",
		ScriptArgs: []string{"--all"}, At: "02:00"}
	e.fire(context.Background(), entry, 0)

	items := timelineItems(t)
	if len(items) != 2 {
		t.Fatalf("timeline items = %d, want 2: %+v", len(items), items)
	}
	if items[0].Text != "run notes/scripts/build.py --all" {
		t.Fatalf("prompt = %q, want script invocation", items[0].Text)
	}
	if items[1].Text != "built" {
		t.Fatalf("assistant = %q, want built", items[1].Text)
	}
}

func TestFireRecordsOnlyFinalRetryOutcomeInTimeline(t *testing.T) {
	e := enableTimelineArchive(t)
	var calls atomic.Int32
	stubDispatch(t, func(_ context.Context, _, _, _ string) FireResult {
		if calls.Add(1) == 1 {
			return FireResult{Text: "bad json", Status: "validation-failed"}
		}
		return FireResult{Text: "ok", Status: "success"}
	}, nil)
	if _, err := SaveSchedules([]Schedule{{ID: "retry1", Enabled: true, Timezone: "UTC", Message: "m",
		At: "08:00", Retry: &Retry{Max: 1, BackoffMs: 0}}}); err != nil {
		t.Fatalf("SaveSchedules: %v", err)
	}
	entry, ok := FindSchedule("retry1")
	if !ok {
		t.Fatal("entry not found after save")
	}
	e.fire(context.Background(), entry, 0)

	deadline := time.Now().Add(2 * time.Second)
	for {
		items := timelineItems(t)
		if len(items) == 2 && items[1].Status == "success" {
			if items[1].Text != "ok" {
				t.Fatalf("assistant = %+v, want the retried success", items[1])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeline did not settle on the retried success: %+v", items)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// The failed attempt that was retried must not be recorded.
	for _, item := range timelineItems(t) {
		if item.Status == "validation-failed" {
			t.Fatalf("intermediate retry attempt was recorded: %+v", item)
		}
	}
}

func TestFireSkipsTimelineWhenArchiveDisabled(t *testing.T) {
	newTestConfig(t)
	stubDispatch(t, func(_ context.Context, _, _, _ string) FireResult {
		return FireResult{Text: "ok", Status: "success"}
	}, nil)
	e := &Engine{lastFire: map[string]int64{}}
	entry := Schedule{ID: "off", Enabled: true, Timezone: "UTC", Message: "m", At: "08:00"}
	e.fire(context.Background(), entry, 0)
	if items := timelineItems(t); len(items) != 0 {
		t.Fatalf("archive disabled still produced timeline items: %+v", items)
	}
}
