package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
)

const (
	notificationTaskGroup = "botler-tasks"
	notificationBodyRunes = 140
)

// desktopNotification is one system notification the desktop wants to show.
type desktopNotification struct {
	ID       string
	Title    string
	Subtitle string
	Body     string
	OnClick  func()
}

// desktopNotifier is the native notification and Dock badge seam. Tests inject
// a fake; production uses mygoNotifier once the application is ready.
type desktopNotifier interface {
	Notify(desktopNotification)
	SetBadge(int)
	Clear()
}

type mygoNotifier struct{}

var (
	notifyFallbackLogged sync.Once
	notifyDeniedLogged   sync.Once
	// runNotificationCommand is replaced in tests for the osascript fallback.
	runNotificationCommand = func(name string, args ...string) error {
		return exec.Command(name, args...).Run()
	}
)

func (mygoNotifier) Notify(n desktopNotification) {
	if !mygo.NotificationsSupported() {
		notifyWithoutBundle(n)
		return
	}
	note := mygo.NewNotification(mygo.NotificationOptions{
		ID:       n.ID,
		Title:    n.Title,
		Subtitle: n.Subtitle,
		Body:     n.Body,
		Group:    notificationTaskGroup,
	})
	if n.OnClick != nil {
		note.OnClick(n.OnClick)
	}
	go func() {
		err := note.ShowContext(context.Background())
		switch {
		case err == nil:
		case errors.Is(err, mygo.ErrNotificationsDenied):
			notifyDeniedLogged.Do(func() {
				log.Printf("[desktop] notifications are disabled in system settings")
			})
		default:
			log.Printf("[desktop] notification failed: %v", err)
		}
	}()
}

// notifyWithoutBundle shows a notification when the app runs outside a bundle,
// where macOS refuses UNUserNotificationCenter. A plain go build has no app
// bundle, so development launches fall back to osascript. Clicking the
// fallback notification cannot invoke OnClick.
func notifyWithoutBundle(n desktopNotification) {
	if runtime.GOOS != "darwin" {
		notifyFallbackLogged.Do(func() {
			log.Printf("[desktop] system notifications are not available in this launch")
		})
		return
	}
	notifyFallbackLogged.Do(func() {
		log.Printf("[desktop] app is not packaged; showing notifications through osascript")
	})
	script := macNotificationScript(n)
	go func() {
		if err := runNotificationCommand("osascript", "-e", script); err != nil {
			log.Printf("[desktop] fallback notification failed: %v", err)
		}
	}()
}

// macNotificationScript builds the AppleScript shown by the fallback path.
// Body and title come from replies, so quotes and backslashes are escaped.
func macNotificationScript(n desktopNotification) string {
	script := fmt.Sprintf("display notification %s with title %s", appleScriptString(n.Body), appleScriptString(n.Title))
	if n.Subtitle != "" {
		script += " subtitle " + appleScriptString(n.Subtitle)
	}
	return script
}

func appleScriptString(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `"`, `\"`)
	return `"` + value + `"`
}

func (mygoNotifier) SetBadge(n int) {
	mygo.App.SetBadgeCount(n)
}

func (mygoNotifier) Clear() {
	mygo.ClearNotifications()
}

// appFrontmost reports whether the app and main window are in front. Tests
// replace it through frontmostFn; without a window the app is not in front.
func (a *desktopApp) appFrontmost() bool {
	if a.frontmostFn != nil {
		return a.frontmostFn()
	}
	if a.win == nil || a.win.IsDestroyed() {
		return false
	}
	return a.win.IsVisible() && a.win.IsFocused() && mygo.App.IsActive()
}

// viewingChat reports whether the reader is looking at the chat page in the
// foreground, in which case a finished reply needs no notification.
func (a *desktopApp) viewingChat() bool {
	if a.terminalOpen != nil && a.terminalOpen.Peek() {
		return false
	}
	if a.nav == nil || a.nav.Peek() != "chat" {
		return false
	}
	return a.appFrontmost()
}

// notifyTaskFinished shows a system notification and adds a Dock badge for a
// reply that finished while the reader was not looking at Chat.
func (a *desktopApp) notifyTaskFinished(snapshot desktopclient.TaskSnapshot, assistant *chatMessage) {
	if a.viewingChat() {
		return
	}
	if snapshot.Status == "failed" && snapshot.Reason == "cancelled" {
		return
	}
	taskID := snapshot.TaskID
	if taskID == "" && assistant != nil {
		taskID = assistant.taskID
	}
	if taskID == "" {
		taskID = fmt.Sprintf("task-%d", time.Now().UnixNano())
	}
	if a.unreadTasks == nil {
		a.unreadTasks = map[string]bool{}
	}
	if a.unreadTasks[taskID] {
		return
	}
	a.unreadTasks[taskID] = true
	a.syncUnreadState()
	subtitle, body := taskNotificationText(snapshot)
	if a.notifier == nil {
		return
	}
	a.notifier.Notify(desktopNotification{
		ID:       "botler-task-" + taskID,
		Title:    "Botler",
		Subtitle: subtitle,
		Body:     body,
		OnClick: func() {
			a.postMain(func() { a.focusTaskNotification(taskID) })
		},
	})
}

func taskNotificationText(snapshot desktopclient.TaskSnapshot) (string, string) {
	if snapshot.Status == "failed" {
		text := snapshot.Error
		if strings.TrimSpace(text) == "" {
			text = snapshot.Partial
		}
		if preview := notificationPreview(text); preview != "" {
			return "Task failed", preview
		}
		return "Task failed", "The task did not complete."
	}
	if preview := notificationPreview(snapshot.Text); preview != "" {
		return "Reply ready", preview
	}
	return "Reply ready", "The reply is ready."
}

func notificationPreview(text string) string {
	flat := strings.Join(strings.Fields(text), " ")
	if flat == "" {
		return ""
	}
	runes := []rune(flat)
	if len(runes) <= notificationBodyRunes {
		return flat
	}
	return string(runes[:notificationBodyRunes]) + "…"
}

// syncUnreadState pushes the unread count to the Dock badge.
func (a *desktopApp) syncUnreadState() {
	count := len(a.unreadTasks)
	if a.unreadCount != nil {
		a.unreadCount.Set(count)
	}
	if a.notifier != nil {
		a.notifier.SetBadge(count)
	}
}

// markAllRead clears the unread count, the Dock badge and shown notifications.
func (a *desktopApp) markAllRead() {
	if len(a.unreadTasks) == 0 {
		return
	}
	a.unreadTasks = map[string]bool{}
	if a.unreadCount != nil {
		a.unreadCount.Set(0)
	}
	if a.notifier != nil {
		a.notifier.SetBadge(0)
		a.notifier.Clear()
	}
}

// maybeMarkAllRead clears unread replies once the reader is back on Chat with
// the window in front.
func (a *desktopApp) maybeMarkAllRead() {
	if a.viewingChat() {
		a.markAllRead()
	}
}

// focusTaskNotification brings the main window to Chat and scrolls the reply
// of taskID into view.
func (a *desktopApp) focusTaskNotification(taskID string) {
	a.showMainWindow()
	if a.terminalOpen.Peek() {
		a.closeTerminalOnly()
	}
	a.nav.Set("chat")
	a.markAllRead()
	a.scrollToTaskReply(taskID)
}

func (a *desktopApp) scrollToTaskReply(taskID string) {
	if a.chatList == nil || !a.chatList.Valid() {
		return
	}
	messages := a.messages.Peek()
	for i := len(messages) - 1; i >= 0; i-- {
		if messages[i].taskID != taskID {
			continue
		}
		a.timelinePlace = timelinePlace{known: true, atEnd: i == len(messages)-1}
		a.chatList.ScrollTo(i, s.End)
		return
	}
}

// wireNotifications installs the native notifier once the application is ready
// and clears unread state when the user returns to Chat.
func (a *desktopApp) wireNotifications() {
	a.notifier = mygoNotifier{}
	mygo.App.OnDidBecomeActive(func() {
		a.postMain(func() { a.maybeMarkAllRead() })
	})
}
