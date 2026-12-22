package main

import (
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

var chatMarkdownOptions = markdown.Options{
	PreserveLineBreaks: true,
	Reveal: &markdown.Reveal{
		Unit:    markdown.ByWord,
		CatchUp: 400 * time.Millisecond,
		Fade:    300 * time.Millisecond,
	},
}

var (
	chatRowStyle    = s.Of(s.Width(s.Fill), s.Padding(8, 18))
	chatColumnStyle = s.Of(s.Width(s.Fill), s.MaxWidth(840), s.Gap(6))
	userCardStyle   = s.Of(s.Padding(10, 14), s.Radius(12), s.MaxWidth(680), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(cardShadow))
	assistantCardStyle = s.Of(s.Width(s.Fill), s.Gap(5))
	dateSeparatorStyle = s.Of(s.Width(s.Fill), s.Justify(s.Center), s.Padding(8, 0))

	composerOuterStyle = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Padding(12, 18), s.NoShrink(true))
	composerCardStyle  = s.Of(s.Width(s.Fill), s.MaxWidth(840), s.Gap(8), s.Padding(10, 12), s.Radius(12),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Shadow(cardShadow),
		s.NoShrink(true), s.FocusWithin(s.BorderColor(s.Palette.Accent)))
	composerInputStyle = s.Of(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0), s.MaxHeight(160),
		s.Background(s.Transparent), s.BorderWidth(0), s.Padding(4, 6), s.Radius(8))
	composerToolbarStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.NoShrink(true))
	composerHintStyle    = s.Of(s.FontSize(11), s.TextColor(textFaint), s.SingleLine(true))
	attachmentStyle      = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(4, 6), s.Radius(10),
		s.Background(s.Palette.SurfaceHover), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
)

func (a *desktopApp) chatView() {
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.streaming.Peek() {
			a.cancelActive()
		}
	})
	ui.Column().Style(pageColumn).Children(func() {
		ui.Show(func() bool { return a.chatError.Get() != "" }, func() {
			banner(a.chatError, "Dismiss", func() { a.chatError.Set("") })
		})
		ui.Show(func() bool {
			return !a.isOnline() && len(a.messages.Get()) > 0
		}, func() {
			banner("Backend is offline. Showing the most recent 200 cached text messages.", "Reconnect", a.connect)
		})
		ui.Box().Style(pageBody).Children(func() {
			ui.Show(func() bool { return len(a.messages.Get()) == 0 }, func() {
				a.chatEmptyState()
			}, func() {
				ui.Show(a.timelineHasMore, func() {
					ui.Row().Style(loadOlderBar, s.NoShrink(true)).Children(func() {
						ui.Button("Load older messages").OnClick(a.loadOlderTimeline)
					})
				})
				a.chatList = ui.List(a.messages, func(m *chatMessage) string { return m.id }, a.messageRow).
					RowStyle(s.Padding(0)).
					Style(s.Grow(1), s.MinHeight(0)).
					Label("Conversation")
				log.Printf("[desktop] chat list mounted: messages=%d hasMore=%v scrollLatest=%v",
					len(a.messages.Peek()), a.timelineHasMore.Peek(), a.scrollLatestOnce)
				if a.scrollLatestOnce {
					a.scrollLatestOnce = false
					scrolled := false
					ui.AfterFrame(func() {
						if scrolled {
							return
						}
						scrolled = true
						a.scrollToLatest()
					})
				}
			})
		})
		a.composerView()
	})
}

func (a *desktopApp) chatEmptyState() {
	ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Show(func() bool {
			return a.isOnline() && !a.archiveEnabled.Get()
		}, func() {
			emptyStateView(icons.chat, "Conversation archive is off",
				"Set CONVERSATION_ARCHIVE_ENABLED=1 on the backend to persist Telegram, WeChat, and desktop turns.", "", nil)
		}, func() {
			emptyStateView(icons.chat, "No conversation history yet",
				"Messages from every personal channel will appear here in one timeline.", "", nil)
		})
	})
}

func (a *desktopApp) messageRow(message *chatMessage, row ui.ListRow) {
	label := dayLabel(message.createdAt)
	ui.Row().Style(chatRowStyle, s.Justify(s.Center)).Children(func() {
		ui.Column().Style(chatColumnStyle).Children(func() {
			if label != "" {
				ui.Show(func() bool {
					messages := a.messages.Peek()
					index := row.Index()
					if index < 0 || index >= len(messages) {
						return false
					}
					return index == 0 || dayLabel(messages[index-1].createdAt) != label
				}, func() {
					ui.Row().Style(dateSeparatorStyle).Children(func() {
						ui.Text(label).Style(smallFaintStyle)
					})
				})
			}
			if message.role == "user" {
				a.userMessageView(message)
				return
			}
			a.assistantMessageView(message)
		})
	})
}

func (a *desktopApp) userMessageView(message *chatMessage) {
	ui.Row().Style(s.Width(s.Fill), s.Justify(s.End)).Children(func() {
		ui.Column().Style(s.Gap(4), s.Align(s.End), s.MaxWidth(680)).Children(func() {
			if meta := messageMeta(message); meta != "" {
				ui.Text(meta).Style(smallFaintStyle)
			}
			ui.Text(message.text).Selectable().Style(userCardStyle)
		})
	})
}

func (a *desktopApp) assistantMessageView(message *chatMessage) {
	meta := messageMeta(message)
	ui.Column().Style(assistantCardStyle).Children(func() {
		ui.Show(func() bool { return meta != "" || assistantStatus(message) != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
				if meta != "" {
					ui.Text(meta).Style(smallFaintStyle)
				}
				ui.Show(func() bool { return assistantStatus(message) != "" }, func() {
					ui.Text(func() string { return assistantStatus(message) }).Style(s.Dynamic(func() s.Attr {
						color := s.Palette.TextMuted
						raw := messageStatus(message)
						if raw == "failed" || raw == "cancelled" {
							color = s.Palette.Danger
						}
						return s.Of(s.FontSize(11), s.FontWeight(s.Medium), s.TextColor(color))
					}))
				})
			})
		})
		ui.Show(func() bool {
			return message.text.Get() == "" && !message.done.Get()
		}, func() {
			pulse := ui.Loop(900*time.Millisecond, ui.Bounce(ui.EaseInOut))
			ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(s.Palette.TextMuted)).
					Style(ui.LiveOpacity(func() float32 { return 0.35 + 0.65*pulse.Get() }))
				ui.Text("Thinking…").Style(s.FontSize(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		md := markdown.Stream(message.text, message.done, &chatMarkdownOptions)
		_ = md
	})
}

func messageMeta(message *chatMessage) string {
	parts := make([]string, 0, 3)
	if message.source != "" {
		parts = append(parts, message.source)
	}
	if message.project != "" {
		parts = append(parts, message.project)
	}
	if message.createdAt > 0 {
		parts = append(parts, time.UnixMilli(message.createdAt).Local().Format("15:04"))
	}
	return strings.Join(parts, " · ")
}

func messageStatus(message *chatMessage) string {
	if message.status == nil {
		return ""
	}
	return message.status.Get()
}

func assistantStatus(message *chatMessage) string {
	switch raw := messageStatus(message); raw {
	case "", "completed", "ok":
		return ""
	case "failed":
		return "Failed"
	case "cancelled":
		return "Cancelled"
	default:
		return raw
	}
}

func dayLabel(ms int64) string {
	if ms == 0 {
		return ""
	}
	t := time.UnixMilli(ms).Local()
	now := time.Now()
	if t.Year() == now.Year() && t.YearDay() == now.YearDay() {
		return "Today"
	}
	return t.Format("Monday, Jan 2, 2006")
}

func (a *desktopApp) composerView() {
	ui.Column().Style(composerOuterStyle).Children(func() {
		ui.Column().Style(composerCardStyle).Children(func() {
			ui.Show(func() bool { return len(a.attachments.Get()) > 0 }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(6), s.NoShrink(true)).Children(func() {
					ui.For(a.attachments, func(item chatAttachment) string { return item.path }, func(item chatAttachment) {
						ui.Row().Style(attachmentStyle).Children(func() {
							if item.thumb != nil {
								ui.Image(item.thumb).Style(s.Width(32), s.Height(32), s.Radius(6))
							}
							ui.Column().Style(s.Gap(1), s.MaxWidth(160)).Children(func() {
								ui.Text(item.name).Style(s.FontSize(12), s.SingleLine(true))
								ui.Text(item.mimeType).Style(smallFaintStyle).Style(s.SingleLine(true))
							})
							iconButton(icons.close, "Remove "+item.name, func() { a.removeAttachment(item.path) }).
								Style(s.Width(24), s.Height(24))
						})
					})
				})
			})
			ui.Show(func() bool { return !a.isOnline() }, func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.alert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning))
					ui.Text("Sending is disabled while the backend is unreachable.").Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
					ui.Button("Retry").OnClick(a.retryConnection)
				})
			})
			area := ui.TextArea(a.draft).
				Lines(1, 6).
				Placeholder("Message Botler").
				OnTextKey(func(key ui.TextKey) bool {
					if key.Key == ui.KeyEnter && key.Mods == 0 {
						a.sendChat()
						return true
					}
					if key.Key == ui.KeyEscape && a.streaming.Peek() {
						a.cancelActive()
						return true
					}
					return false
				}).
				OnSubmit(a.sendChat)
			area.Label("Message Botler")
			area.Style(composerInputStyle)
			area.FocusRing(false)
			area.Disabled(func() bool { return !a.isOnline() || a.streaming.Get() || a.sending.Get() })
			ui.Row().Style(composerToolbarStyle).Children(func() {
				iconButton(icons.paperclip, "Attach images", a.pickImages).Disabled(func() bool {
					return !a.isOnline() || a.streaming.Get() || a.sending.Get()
				})
				chip(func() string {
					health := a.health.Get()
					if health.Model == "" {
						return "No model connected"
					}
					return health.Provider + "/" + health.Model
				})
				ui.Spacer()
				ui.Text("Enter send · Shift+Enter newline · Esc stop").Style(composerHintStyle)
				ui.Show(a.streaming, func() {
					label := func() string {
						if a.cancelRequested.Get() {
							return "Cancelling…"
						}
						return "Stop"
					}
					btn := ui.Button("").Label(func() string {
						if a.cancelRequested.Get() {
							return "Cancelling…"
						}
						return "Stop task"
					}).OnClick(a.cancelActive).Disabled(func() bool { return a.cancelRequested.Get() })
					btn.Children(func() {
						iconGlyph(icons.stop, 14)
						ui.Text(label).Style(s.NoWrap(true))
					})
				}, func() {
					btn := ui.PrimaryButton("").Label("Send").OnClick(a.sendChat).Disabled(func() bool {
						return !a.isOnline() || a.streaming.Get() || a.sending.Get() ||
							(strings.TrimSpace(a.draft.Get()) == "" && len(a.attachments.Get()) == 0)
					})
					btn.Children(func() {
						iconGlyph(icons.send, 15)
						ui.Text("Send").Style(s.NoWrap(true))
					})
				})
			})
		})
	})
}

func (a *desktopApp) pickImages() {
	go func() {
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
			Parent:   a.win,
			Title:    "Attach images",
			Multiple: true,
			Filters: []mygo.FileFilter{{
				Name:      "Images",
				MIMETypes: []string{"image/*"},
			}},
		})
		if err != nil || len(paths) == 0 {
			return
		}
		added := make([]chatAttachment, 0, len(paths))
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil || len(data) == 0 || len(data) > 8<<20 {
				continue
			}
			mimeType := http.DetectContentType(data)
			if !strings.HasPrefix(mimeType, "image/") {
				continue
			}
			var thumb *ui.Bitmap
			if bitmap, err := ui.DecodeBitmapScaled(data, 96); err == nil {
				thumb = bitmap
			}
			added = append(added, chatAttachment{
				path:     path,
				name:     filepath.Base(path),
				mimeType: mimeType,
				data:     data,
				thumb:    thumb,
			})
		}
		a.win.Update(func() {
			if len(added) > 0 {
				a.attachments.Update(func(items []chatAttachment) []chatAttachment {
					return append(items, added...)
				})
			}
		})
	}()
}

func (a *desktopApp) removeAttachment(path string) {
	a.attachments.Update(func(items []chatAttachment) []chatAttachment {
		out := items[:0]
		for _, item := range items {
			if item.path != path {
				out = append(out, item)
			}
		}
		return out
	})
}

func (a *desktopApp) sendChat() {
	client := a.client
	if client == nil {
		a.chatError.Set("Backend is offline.")
		return
	}
	if a.streaming.Peek() {
		return
	}
	if a.sending.Peek() {
		return
	}
	text := strings.TrimSpace(a.draft.Peek())
	attachments := append([]chatAttachment(nil), a.attachments.Peek()...)
	if text == "" && len(attachments) == 0 {
		return
	}
	images := make([]desktopclient.ImageInput, 0, len(attachments))
	for _, attachment := range attachments {
		images = append(images, desktopclient.ImageInput{Data: attachment.data, MimeType: attachment.mimeType})
	}
	a.sending.Set(true)
	go func() {
		taskID, err := client.Submit(a.rootCtx, text, "", images)
		a.win.Update(func() {
			a.sending.Set(false)
			if err != nil {
				a.chatError.Set("Could not send: " + err.Error())
				if _, ok := err.(*desktopclient.APIError); !ok {
					a.markOffline(err)
				}
				return
			}
			now := time.Now().UnixMilli()
			user := &chatMessage{
				id:        "local:" + taskID + ":user",
				createdAt: now,
				role:      "user",
				source:    "desktop",
				taskID:    taskID,
				text:      ui.NewSignal(text),
				done:      ui.NewSignal(true),
			}
			assistant := &chatMessage{
				id:        "local:" + taskID + ":assistant",
				createdAt: now + 1,
				role:      "assistant",
				source:    "desktop",
				taskID:    taskID,
				text:      ui.NewSignal(""),
				done:      ui.NewSignal(false),
				status:    ui.NewSignal(""),
			}
			a.draft.Set("")
			a.attachments.Set([]chatAttachment{})
			a.chatError.Set("")
			a.cancelRequested.Set(false)
			a.pending[taskID] = assistant
			a.messages.Update(func(items []*chatMessage) []*chatMessage {
				return append(items, user, assistant)
			})
			a.activeTaskID.Set(taskID)
			a.streaming.Set(true)
			a.scrollToLatest()
			a.streamTask(client, taskID, assistant)
		})
	}()
}

func (a *desktopApp) scrollToLatest() {
	if a.chatList == nil || !a.chatList.Valid() {
		log.Printf("[desktop] chat scrollToLatest skipped: list not mounted")
		return
	}
	count := len(a.messages.Peek())
	if count == 0 {
		return
	}
	first, last := a.chatList.Visible()
	log.Printf("[desktop] chat scrollToLatest: count=%d visible=%d..%d", count, first, last)
	a.chatList.ScrollTo(count-1, s.End)
}

func (a *desktopApp) followStream() {
	if a.chatList == nil || !a.chatList.Valid() {
		return
	}
	count := len(a.messages.Peek())
	if count == 0 {
		return
	}
	if _, last := a.chatList.Visible(); last >= count-1 {
		a.chatList.ScrollTo(count-1, s.End)
	}
}

func (a *desktopApp) streamTask(client *desktopclient.Client, taskID string, assistant *chatMessage) {
	go func() {
		err := client.Stream(a.rootCtx, taskID, func(event desktopclient.StreamEvent) {
			a.win.Update(func() {
				switch event.Type {
				case "text.delta":
					assistant.text.Set(event.Text)
					a.followStream()
				case "turn.completed", "turn.failed":
					a.finishTask(event.Snapshot, assistant)
				}
			})
		})
		if err == nil {
			return
		}
		a.recoverTask(client, taskID, assistant, err)
	}()
}

func (a *desktopApp) recoverTask(client *desktopclient.Client, taskID string, assistant *chatMessage, streamErr error) {
	for attempt := 0; attempt < 5; attempt++ {
		if a.rootCtx.Err() != nil {
			return
		}
		snapshot, err := client.Task(a.rootCtx, taskID)
		if err == nil && (snapshot.Status == "completed" || snapshot.Status == "failed") {
			a.win.Update(func() { a.finishTask(snapshot, assistant) })
			return
		}
		if err == nil && snapshot.Status == "running" {
			a.streamTask(client, taskID, assistant)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
	a.win.Update(func() {
		a.streaming.Set(false)
		a.cancelRequested.Set(false)
		a.markOffline(streamErr)
		a.chatError.Set(fmt.Sprintf("Connection lost while streaming task %s. Reconnect to fetch the final result.", taskID))
	})
}

func (a *desktopApp) finishTask(snapshot desktopclient.TaskSnapshot, assistant *chatMessage) {
	if assistant.done.Peek() {
		return
	}
	if snapshot.Status == "completed" {
		text := snapshot.Text
		if len(snapshot.Images) > 0 && text == "" {
			text = strings.Join(snapshot.Images, "\n")
		}
		assistant.text.Set(text)
		assistant.status.Set(snapshot.Result)
	} else if snapshot.Reason == "cancelled" {
		assistant.text.Set(snapshot.Partial)
		assistant.status.Set("cancelled")
	} else {
		text := snapshot.Partial
		if snapshot.Error != "" {
			text = snapshot.Error
		} else if strings.TrimSpace(text) == "" {
			text = "Task failed"
		}
		assistant.text.Set(text)
		assistant.status.Set("failed")
	}
	assistant.done.Set(true)
	taskID := assistant.taskID
	delete(a.pending, taskID)
	a.streaming.Set(false)
	a.activeTaskID.Set("")
	a.cancelRequested.Set(false)
	a.followStream()
	if snapshot.Status == "completed" && a.archiveEnabled.Peek() {
		a.cacheLatestTimeline()
	}
}

func (a *desktopApp) resumeActiveTask() {
	client := a.client
	taskID := a.activeTaskID.Peek()
	if client == nil || taskID == "" {
		return
	}
	assistant := a.pending[taskID]
	if assistant == nil {
		a.activeTaskID.Set("")
		return
	}
	go func() {
		snapshot, err := client.Task(a.rootCtx, taskID)
		a.win.Update(func() {
			if err != nil {
				a.chatError.Set("Could not restore task " + taskID + ": " + err.Error())
				return
			}
			if snapshot.Status == "completed" || snapshot.Status == "failed" {
				a.finishTask(snapshot, assistant)
				return
			}
			a.streaming.Set(true)
			a.streamTask(client, taskID, assistant)
		})
	}()
}

func (a *desktopApp) cancelActive() {
	client := a.client
	taskID := a.activeTaskID.Peek()
	if client == nil || taskID == "" || !a.streaming.Peek() || a.cancelRequested.Peek() {
		return
	}
	a.cancelRequested.Set(true)
	go func() {
		err := client.Cancel(a.rootCtx, taskID)
		if err != nil {
			a.win.Update(func() {
				a.cancelRequested.Set(false)
				a.chatError.Set("Could not cancel task: " + err.Error())
			})
		}
	}()
}
