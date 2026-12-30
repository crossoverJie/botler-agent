package main

import (
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

type fakeNotifier struct {
	notes   []desktopNotification
	badges  []int
	cleared int
}

func (f *fakeNotifier) Notify(n desktopNotification) {
	f.notes = append(f.notes, n)
}

func (f *fakeNotifier) SetBadge(n int) {
	f.badges = append(f.badges, n)
}

func (f *fakeNotifier) Clear() {
	f.cleared++
}

func (f *fakeNotifier) lastBadge() int {
	if len(f.badges) == 0 {
		return -1
	}
	return f.badges[len(f.badges)-1]
}

func testAssistantMessage(taskID string) *chatMessage {
	return &chatMessage{
		id:       "local:" + taskID + ":assistant",
		role:     "assistant",
		source:   "desktop",
		taskID:   taskID,
		text:     ui.NewSignal(""),
		done:     ui.NewSignal(false),
		status:   ui.NewSignal(""),
		revealed: ui.NewSignal(false),
		bitmaps:  valueSignal([]chatImage{}),
	}
}

func TestTaskCompletionNotifiesWithDockBadgeWhenChatNotVisible(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	fake := &fakeNotifier{}
	app.notifier = fake
	app.frontmostFn = func() bool { return false }
	assistant := testAssistantMessage("task-1")
	app.pending["task-1"] = assistant
	app.messages.Set([]*chatMessage{assistant})

	app.finishTask(desktopclient.TaskSnapshot{
		TaskID: "task-1",
		Status: "completed",
		Text:   "  记账完成\n已写入  ",
	}, assistant)

	if len(fake.notes) != 1 {
		t.Fatalf("notifications = %d, want 1", len(fake.notes))
	}
	note := fake.notes[0]
	if note.ID != "botler-task-task-1" || note.Title != "Botler" || note.Subtitle != "Reply ready" {
		t.Fatalf("notification = %+v", note)
	}
	if note.Body != "记账完成 已写入" {
		t.Fatalf("notification body = %q", note.Body)
	}
	if fake.lastBadge() != 1 || app.unreadCount.Peek() != 1 {
		t.Fatalf("badge=%d signal=%d, want 1", fake.lastBadge(), app.unreadCount.Peek())
	}
	if !app.unreadTasks["task-1"] {
		t.Fatal("task was not marked unread")
	}

	// Finishing the same task again must not notify twice.
	app.finishTask(desktopclient.TaskSnapshot{TaskID: "task-1", Status: "completed", Text: "again"}, assistant)
	if len(fake.notes) != 1 || fake.lastBadge() != 1 {
		t.Fatalf("duplicate finish notified: notes=%d badge=%d", len(fake.notes), fake.lastBadge())
	}
}

func TestTaskCompletionStaysQuietWhileViewingChat(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	fake := &fakeNotifier{}
	app.notifier = fake
	app.frontmostFn = func() bool { return true }
	assistant := testAssistantMessage("task-2")
	app.pending["task-2"] = assistant
	app.messages.Set([]*chatMessage{assistant})

	app.finishTask(desktopclient.TaskSnapshot{TaskID: "task-2", Status: "completed", Text: "done"}, assistant)

	if len(fake.notes) != 0 || len(fake.badges) != 0 || app.unreadCount.Peek() != 0 {
		t.Fatalf("reply completed while viewing chat notified: notes=%d badges=%v unread=%d",
			len(fake.notes), fake.badges, app.unreadCount.Peek())
	}
}

func TestFailedTaskNotifiesButCancelledTaskDoesNot(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	fake := &fakeNotifier{}
	app.notifier = fake
	app.frontmostFn = func() bool { return false }

	failed := testAssistantMessage("task-failed")
	app.pending["task-failed"] = failed
	app.messages.Set([]*chatMessage{failed})
	app.finishTask(desktopclient.TaskSnapshot{
		TaskID: "task-failed",
		Status: "failed",
		Error:  "model timeout",
	}, failed)
	if len(fake.notes) != 1 || fake.notes[0].Subtitle != "Task failed" || fake.notes[0].Body != "model timeout" {
		t.Fatalf("failed task notification = %+v", fake.notes)
	}
	if fake.lastBadge() != 1 {
		t.Fatalf("badge after failure = %d, want 1", fake.lastBadge())
	}

	cancelled := testAssistantMessage("task-cancelled")
	app.pending["task-cancelled"] = cancelled
	app.messages.Set([]*chatMessage{cancelled})
	app.finishTask(desktopclient.TaskSnapshot{
		TaskID: "task-cancelled",
		Status: "failed",
		Reason: "cancelled",
	}, cancelled)
	if len(fake.notes) != 1 || fake.lastBadge() != 1 {
		t.Fatalf("cancelled task notified: notes=%d badge=%d", len(fake.notes), fake.lastBadge())
	}
}

func TestUnreadRepliesClearWhenReturningToChat(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	fake := &fakeNotifier{}
	app.notifier = fake
	app.frontmostFn = func() bool { return false }

	for _, id := range []string{"task-a", "task-b"} {
		assistant := testAssistantMessage(id)
		app.pending[id] = assistant
		app.messages.Set([]*chatMessage{assistant})
		app.finishTask(desktopclient.TaskSnapshot{TaskID: id, Status: "completed", Text: "reply " + id}, assistant)
	}
	if fake.lastBadge() != 2 || app.unreadCount.Peek() != 2 {
		t.Fatalf("badge=%d signal=%d, want 2", fake.lastBadge(), app.unreadCount.Peek())
	}

	app.frontmostFn = func() bool { return true }
	app.maybeMarkAllRead()
	if app.unreadCount.Peek() != 0 || fake.lastBadge() != 0 {
		t.Fatalf("unread not cleared: signal=%d badge=%d", app.unreadCount.Peek(), fake.lastBadge())
	}
	if fake.cleared != 1 {
		t.Fatalf("notifications cleared %d times, want 1", fake.cleared)
	}
}

func TestNotificationClickFocusesChatAndClearsUnread(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	fake := &fakeNotifier{}
	app.notifier = fake
	app.frontmostFn = func() bool { return false }
	app.nav.Set("activity")

	assistant := testAssistantMessage("task-click")
	app.pending["task-click"] = assistant
	app.messages.Set([]*chatMessage{assistant})
	app.finishTask(desktopclient.TaskSnapshot{TaskID: "task-click", Status: "completed", Text: "ready"}, assistant)
	if len(fake.notes) != 1 || fake.notes[0].OnClick == nil {
		t.Fatalf("notification has no click handler: %+v", fake.notes)
	}

	fake.notes[0].OnClick()
	if app.nav.Peek() != "chat" {
		t.Fatalf("nav after notification click = %q, want chat", app.nav.Peek())
	}
	if app.unreadCount.Peek() != 0 || fake.lastBadge() != 0 {
		t.Fatalf("unread not cleared on click: signal=%d badge=%d", app.unreadCount.Peek(), fake.lastBadge())
	}
}

func TestNotificationPreviewCollapsesAndTruncates(t *testing.T) {
	got := notificationPreview("  line one\n\nline two  ")
	if got != "line one line two" {
		t.Fatalf("preview = %q", got)
	}
	long := notificationPreview(strings.Repeat("字", notificationBodyRunes+20))
	if runes := []rune(long); len(runes) != notificationBodyRunes+1 || !strings.HasSuffix(long, "…") {
		t.Fatalf("long preview runes=%d tail=%q", len(runes), long[len(long)-3:])
	}
	if notificationPreview(" \n\t ") != "" {
		t.Fatal("blank text should preview empty")
	}
}

func TestMacNotificationScriptEscapesText(t *testing.T) {
	script := macNotificationScript(desktopNotification{
		Title:    "Botler",
		Subtitle: "Reply ready",
		Body:     `say "hi" \ ok`,
	})
	want := `display notification "say \"hi\" \\ ok" with title "Botler" subtitle "Reply ready"`
	if script != want {
		t.Fatalf("script = %s\nwant     %s", script, want)
	}
	noSubtitle := macNotificationScript(desktopNotification{Title: "Botler", Body: "done"})
	if strings.Contains(noSubtitle, "subtitle") {
		t.Fatalf("empty subtitle leaked into script: %s", noSubtitle)
	}
}

func TestNotifyWithoutBundleFallsBackToOsascript(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("osascript fallback is macOS only")
	}
	original := runNotificationCommand
	t.Cleanup(func() { runNotificationCommand = original })
	calls := make(chan []string, 1)
	runNotificationCommand = func(name string, args ...string) error {
		calls <- append([]string{name}, args...)
		return nil
	}
	notifyWithoutBundle(desktopNotification{Title: "Botler", Subtitle: "Reply ready", Body: "done"})
	select {
	case got := <-calls:
		if len(got) != 3 || got[0] != "osascript" || got[1] != "-e" {
			t.Fatalf("command = %v", got)
		}
		if got[2] != `display notification "done" with title "Botler" subtitle "Reply ready"` {
			t.Fatalf("script = %q", got[2])
		}
	case <-time.After(time.Second):
		t.Fatal("fallback notification was not run")
	}
}
