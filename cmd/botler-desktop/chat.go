package main

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/version"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/transfer"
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
	composerOuterStyle = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Padding(12, 18), s.NoShrink(true))
	composerCardStyle  = s.Of(s.Width(s.Fill), s.MaxWidth(840), s.Gap(8), s.Padding(10, 12), s.Radius(12),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.NoShrink(true), s.FocusWithin(s.BorderColor(s.Palette.Accent)))
	composerInputStyle = s.Of(s.Width(s.Fill), s.MinWidth(0), s.MinHeight(0), s.MaxHeight(160),
		s.Background(s.Transparent), s.BorderWidth(0), s.Padding(4, 6), s.Radius(8))
	composerToolbarStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.NoShrink(true))
	composerHintStyle    = s.Of(rem(11), s.TextColor(textFaint), s.SingleLine(true))
	attachmentStyle      = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Padding(4, 6), s.Radius(10),
		s.Background(s.Palette.SurfaceHover), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	chatImagesStyle = s.Of(s.Direction(s.Horizontal), s.Wrap(true), s.Gap(6))
)

func (a *desktopApp) chatView() {
	ui.Shortcut(0, ui.KeyEscape, func() {
		if a.streaming.Peek() {
			a.cancelActive()
		}
	})
	ui.Column().Key("page:chat").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		pageHeader("Chat", "Unified timeline across every channel", nil)
		ui.Show(func() bool { return a.chatError.Get() != "" }, func() {
			banner(a.chatError, "Dismiss", func() { a.chatError.Set("") })
		})
		ui.Show(func() bool {
			return !a.isOnline() && len(a.messages.Get()) > 0
		}, func() {
			banner("Backend is offline. Showing the most recent 200 cached text messages.", "Reconnect", a.retryConnection)
		})
		ui.Box().Style(pageBody).Children(func() {
			ui.Show(func() bool { return len(a.messages.Get()) == 0 }, func() {
				a.chatEmptyState()
			}, func() {
				ui.Show(a.timelineHasMore, func() {
					ui.Row().Style(loadOlderBar, s.NoShrink(true)).Children(func() {
						ui.Button(func() string {
							if a.timelineLoading.Get() {
								return "Loading older messages…"
							}
							return "Load older messages"
						}).Disabled(a.timelineLoading).OnClick(a.loadOlderTimeline)
					})
				})
				mount := a.timelineMount + 1
				a.timelineMount = mount
				a.timelineTopRow = 0
				a.dayRailView(mount)
				a.chatList = ui.List(a.messages, func(m *chatMessage) string { return m.id }, a.messageRow).
					RowStyle(s.Padding(0)).
					RowLabel(messageLabel).
					Style(s.Grow(1), s.MinHeight(0)).
					Label("Conversation")
				a.jumpLatestView(mount)
				place := a.timelinePlace
				restored := false
				ui.AfterFrame(func() {
					// The list opens at its top; the frame it lands in
					// the reader's place is the one the context reads.
					if !restored {
						restored = true
						if a.restoreTimelinePlace(mount, place) {
							return
						}
					}
					a.updateTimelineContext(mount)
				})
				log.Printf("[desktop] chat list mounted: messages=%d hasMore=%v place=%+v scrollLatest=%v",
					len(a.messages.Peek()), a.timelineHasMore.Peek(), place, a.scrollLatestOnce)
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
			emptyStateMark(brandBitmap(64), "Conversation archive is off",
				"Set CONVERSATION_ARCHIVE_ENABLED=1 on the backend to persist Telegram, WeChat, and desktop turns.", "", nil)
		}, func() {
			emptyStateMark(brandBitmap(64), "No conversation history yet",
				"Messages from every personal channel will appear here in one timeline.", "", nil)
		})
	})
}

func (a *desktopApp) userMessageView(message *chatMessage) {
	hasImages := func() bool {
		return message.bitmaps != nil && len(message.bitmaps.Get()) > 0
	}
	ui.Show(hasImages, func() {
		ui.Column().Style(userCardStyle).Children(func() {
			ui.Show(func() bool { return strings.TrimSpace(message.text.Get()) != "" }, func() {
				ui.Text(message.text).Selectable()
			})
			a.messageImagesView(message)
		})
	}, func() {
		ui.Text(message.text).Selectable().Style(userCardStyle)
	})
}

// messageImagesView shows the images of a message once they are loaded.
func (a *desktopApp) messageImagesView(message *chatMessage) {
	if message.bitmaps == nil {
		return
	}
	ui.Show(func() bool { return len(message.bitmaps.Get()) > 0 }, func() {
		ui.Row().Style(chatImagesStyle).Children(func() {
			ui.For(message.bitmaps, func(img chatImage) string { return img.key }, func(img chatImage) {
				ui.Image(img.bitmap).Label(chatImageLabel(img)).Role(ui.RoleButton).
					Tooltip("Click to enlarge").
					OnClick(func() { a.openImagePreview(img) }).
					Style(chatImageStyle(img.bitmap))
			})
		})
	})
}

const messageImageMaxSide = 1280

// openImagePreview shows an image of a message enlarged in the lightbox.
func (a *desktopApp) openImagePreview(img chatImage) {
	preview := img
	a.previewImage.Set(&preview)
	a.previewing.Set(true)
}

// previewImageSize fits a bitmap inside the window with room for the
// dialog's header and padding.
func previewImageSize(bitmap *ui.Bitmap, size ui.Size) (float32, float32) {
	w, h := ui.ImageSize(bitmap)
	if w <= 0 || h <= 0 {
		return 0, 0
	}
	maxW := max(size.Width-120, 240)
	maxH := max(size.Height-180, 180)
	scale := min(maxW/w, maxH/h, 1)
	return w * scale, h * scale
}

// imagePreviewView shows the clicked message image enlarged in a modal
// dialog; Escape, the Close button or a click outside closes it.
func (a *desktopApp) imagePreviewView() {
	c := ui.Current()
	ui.DialogBase(a.previewing, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(s.RGBA(0, 0, 0, 0.72)), s.Padding(24))
		img := a.previewImage.Peek()
		if img == nil {
			return
		}
		panel.Style(s.Padding(12), s.Gap(10), s.Radius(12), s.Align(s.Center),
			s.BorderWidth(1), s.BorderColor(tokens.PanelBorder),
			s.Shadow(shadowDialog), motionDialog, dialogEnter, dialogExit)
		surface(panel, tokens.Sheet)
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Text(chatImageLabel(*img)).Style(smallMutedStyle, s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			ui.Text("Esc to close").Style(smallFaintStyle)
			iconButton(icons.close, "Close", func() { a.previewing.Set(false) })
		})
		size := c.Size()
		ui.Image(img.bitmap).Fit(ui.Contain).Label("Enlarged " + chatImageLabel(*img)).
			Style(s.Dynamic(func() s.Attr {
				w, h := previewImageSize(img.bitmap, size.Get())
				return s.Of(s.Width(w), s.Height(h), s.Radius(8))
			}))
	})
}

// chatImageLabel names a message image for assistive technology.
func chatImageLabel(img chatImage) string {
	if strings.HasPrefix(img.key, "paste:") {
		return "Pasted image"
	}
	key := img.key
	if strings.HasPrefix(strings.ToLower(key), "https://") {
		if cut := strings.IndexAny(key, "?#"); cut >= 0 {
			key = key[:cut]
		}
	}
	return filepath.Base(key)
}

// chatImageStyle sizes a message image to fit the message card without
// stretching it.
func chatImageStyle(bitmap *ui.Bitmap) s.Attr {
	const maxW, maxH = float32(360), float32(240)
	w, h := ui.ImageSize(bitmap)
	if w <= 0 || h <= 0 {
		return s.Of(s.MaxWidth(maxW), s.MaxHeight(maxH), s.Radius(8))
	}
	scale := min(maxW/w, maxH/h, 1)
	return s.Of(s.Width(w*scale), s.Height(h*scale), s.Radius(8),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border))
}

func (a *desktopApp) assistantMessageView(message *chatMessage, row ui.ListRow) {
	ui.Column().Style(assistantColumnStyle).Children(func() {
		a.assistantIdentityView(message, row)
		ui.Show(func() bool { return assistantStatus(message) != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Text(func() string { return assistantStatus(message) }).Style(s.Dynamic(func() s.Attr {
					color := s.Palette.TextMuted
					raw := messageStatus(message)
					if raw == "failed" || raw == "cancelled" {
						color = s.Palette.Danger
					}
					return s.Of(rem(11), s.FontWeight(s.Medium), s.TextColor(color))
				}))
			})
		})
		ui.Show(func() bool {
			return message.text.Get() == "" && !message.done.Get()
		}, func() {
			pulse := ui.Loop(900*time.Millisecond, ui.Bounce(ui.EaseInOut))
			ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.Background(s.Palette.TextMuted)).
					Style(ui.LiveOpacity(func() float32 { return 0.35 + 0.65*pulse.Get() }))
				ui.Text(func() string {
					if messageStatus(message) == "sending" {
						return "Sending…"
					}
					return "Thinking…"
				}).Style(rem(12), s.TextColor(s.Palette.TextMuted))
			})
		})
		md := markdown.Stream(message.text, message.done, &chatMarkdownOptions)
		if message.revealed != nil {
			ui.Watch(func() bool { return md.Revealed().Get() }, func(revealed, _ bool) {
				message.revealed.Set(revealed)
			})
		}
		a.messageImagesView(message)
	})
}

func messageStatus(message *chatMessage) string {
	if message.status == nil {
		return ""
	}
	return message.status.Get()
}

// messageDurationMs is the backend execution time shown on a reply, 0 when unknown.
func messageDurationMs(message *chatMessage) int64 {
	if message == nil || message.durationMs == nil {
		return 0
	}
	return message.durationMs.Get()
}

// durationLabel formats a task duration compactly: 12.4s, 1m 05s, 1h 02m.
func durationLabel(ms int64) string {
	if ms <= 0 {
		return ""
	}
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Hour:
		return fmt.Sprintf("%dm %02ds", int(d.Minutes()), int(d.Seconds())%60)
	default:
		return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
	}
}

func assistantStatus(message *chatMessage) string {
	switch messageStatus(message) {
	case "failed", "error":
		return "Failed"
	case "validation-failed":
		return "Validation failed"
	case "cancelled":
		return "Cancelled"
	default:
		return ""
	}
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
								ui.Text(item.name).Style(rem(12), s.SingleLine(true))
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
					ui.Show(a.connectionBusy, func() {
						ui.Spinner().Label("Reconnecting to backend").Style(s.TextColor(tokens.TextMuted))
						ui.Text("Reconnecting to the backend…").Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
					}, func() {
						ui.Icon(icons.alert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning))
						ui.Text("Sending is disabled while the backend is unreachable.").Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
						ui.Button("Retry").OnClick(a.retryConnection)
					})
				})
			})
			a.quickMessagesBarView()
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
			a.composerInput = area
			area.Label("Message Botler")
			area.OnFocus(func(focused bool) { a.composerFocused.Set(focused) })
			area.Style(composerInputStyle)
			area.OnPaste(a.onComposerPaste)
			area.FocusRing(false)
			area.Disabled(a.quickMessagesDisabled)
			ui.Row().Style(composerToolbarStyle).Children(func() {
				iconButton(icons.paperclip, "Attach images", a.pickImages).Disabled(a.quickMessagesDisabled)
				iconButton(icons.zap, "Quick messages", a.openQuickManager)
				ui.Show(func() bool { return a.modelLabel() != "" }, func() {
					chip(a.modelLabel)
				})
				ui.Show(func() bool { return a.streaming.Get() && a.modelLabel() == "" }, func() {
					chip("No model connected")
				})
				ui.Spacer()
				ui.Show(func() bool {
					return a.composerFocused.Get() && strings.TrimSpace(a.draft.Get()) == "" && !a.streaming.Get()
				}, func() {
					ui.Text("Enter send · Shift+Enter newline · Esc stop").Style(composerHintStyle)
				})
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
			if err != nil {
				continue
			}
			if item := newChatAttachment(path, filepath.Base(path), data); item != nil {
				added = append(added, *item)
			}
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

const maxAttachmentBytes = 8 << 20

// newChatAttachment builds an image attachment from raw bytes, or nil when
// the bytes are empty, too large or not an image.
func newChatAttachment(key, name string, data []byte) *chatAttachment {
	if len(data) == 0 || len(data) > maxAttachmentBytes {
		return nil
	}
	mimeType := http.DetectContentType(data)
	if !strings.HasPrefix(mimeType, "image/") {
		return nil
	}
	var thumb *ui.Bitmap
	if bitmap, err := ui.DecodeBitmapScaled(data, 96); err == nil {
		thumb = bitmap
	}
	return &chatAttachment{
		path:     key,
		name:     name,
		mimeType: mimeType,
		data:     data,
		thumb:    thumb,
	}
}

// localChatImages builds the images a just-sent user message shows before
// the backend timeline comes back.
func localChatImages(attachments []chatAttachment) []chatImage {
	out := make([]chatImage, 0, len(attachments))
	for _, item := range attachments {
		bitmap := item.thumb
		if decoded, err := ui.DecodeBitmapScaled(item.data, messageImageMaxSide); err == nil {
			bitmap = decoded
		}
		if bitmap == nil {
			continue
		}
		out = append(out, chatImage{key: item.path, bitmap: bitmap})
	}
	return out
}

var clipboardImageExts = map[string]bool{
	".png": true, ".jpg": true, ".jpeg": true, ".gif": true,
	".webp": true, ".bmp": true, ".tif": true, ".tiff": true,
}

// onComposerPaste attaches images pasted from the clipboard: a picture
// copied as such (a screenshot) or image files copied in the file manager.
// Text on the clipboard pastes as usual.
func (a *desktopApp) onComposerPaste(text string) bool {
	if text != "" {
		return false
	}
	data := ui.Current().Clipboard().Data(transfer.PNG, transfer.FileList, transfer.URIList)
	var added []chatAttachment
	// An image copied from an app such as WeChat offers both its pixels (PNG)
	// and a file URL to a temporary copy. Take the pixels alone, or the one
	// paste becomes two attachments.
	if png, err := data.Read(transfer.PNG); err == nil {
		if item := newChatAttachment(fmt.Sprintf("paste:%d", time.Now().UnixNano()), "Pasted image.png", png); item != nil {
			added = append(added, *item)
		}
	}
	if len(added) == 0 {
		if paths, err := data.Files(); err == nil {
			for _, path := range paths {
				if !clipboardImageExts[strings.ToLower(filepath.Ext(path))] {
					continue
				}
				raw, err := os.ReadFile(path)
				if err != nil {
					continue
				}
				if item := newChatAttachment(path, filepath.Base(path), raw); item != nil {
					added = append(added, *item)
				}
			}
		}
	}
	if len(added) == 0 {
		return false
	}
	a.attachments.Update(func(items []chatAttachment) []chatAttachment {
		return append(items, added...)
	})
	return true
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
	fingerprint := submitFingerprint(text, attachments)
	requestID := a.pendingRequestID
	if requestID == "" || a.pendingRequestHash != fingerprint {
		requestID = version.NewID()
	}
	a.pendingRequestID = requestID
	a.pendingRequestHash = fingerprint
	images := make([]desktopclient.ImageInput, 0, len(attachments))
	for _, attachment := range attachments {
		data, mimeType := prepareUploadImage(attachment.data, attachment.mimeType)
		images = append(images, desktopclient.ImageInput{Data: data, MimeType: mimeType})
	}
	// Show the message at once, with a local echo whose ids use the request
	// id the backend turns into the task id: the reader sees what was sent
	// while a slow tailnet upload is still on its way.
	now := time.Now().UnixMilli()
	localImages := localChatImages(attachments)
	user := &chatMessage{
		id:        "local:" + requestID + ":user",
		createdAt: now,
		role:      "user",
		source:    "desktop",
		taskID:    requestID,
		text:      ui.NewSignal(text),
		done:      ui.NewSignal(true),
		bitmaps:   valueSignal(localImages),
	}
	assistant := &chatMessage{
		id:         "local:" + requestID + ":assistant",
		createdAt:  now + 1,
		role:       "assistant",
		source:     "desktop",
		taskID:     requestID,
		text:       ui.NewSignal(""),
		done:       ui.NewSignal(false),
		status:     ui.NewSignal("sending"),
		revealed:   ui.NewSignal(false),
		bitmaps:    valueSignal([]chatImage{}),
		durationMs: valueSignal(int64(0)),
	}
	a.sending.Set(true)
	a.chatError.Set("")
	a.messages.Update(func(items []*chatMessage) []*chatMessage {
		return append(items, user, assistant)
	})
	a.scrollToLatest()
	go func() {
		taskID, err := client.Submit(a.rootCtx, requestID, text, "", images)
		if _, apiErr := isAPIError(err); err != nil && !apiErr {
			// The backend may have accepted the upload before the response
			// was lost. Ask it for the task by request id before reporting a
			// failure; retrying with the same id is idempotent either way.
			taskID, err = a.reconcileSubmit(client, requestID)
		}
		if err != nil {
			_, apiErr := isAPIError(err)
			a.postMain(func() {
				a.sending.Set(false)
				a.removeLocalMessages(user, assistant)
				if apiErr {
					a.pendingRequestID = ""
					a.pendingRequestHash = ""
				}
				a.chatError.Set("Could not send: " + err.Error())
			})
			return
		}
		a.postMain(func() {
			a.sending.Set(false)
			a.pendingRequestID = ""
			a.pendingRequestHash = ""
			if taskID != requestID {
				// An older backend assigned its own task id; rebuild the
				// local echo under the id its timeline will use.
				a.removeLocalMessages(user, assistant)
				user.id = "local:" + taskID + ":user"
				user.taskID = taskID
				assistant.id = "local:" + taskID + ":assistant"
				assistant.taskID = taskID
				a.messages.Update(func(items []*chatMessage) []*chatMessage {
					return append(items, user, assistant)
				})
			}
			a.draft.Set("")
			a.attachments.Set([]chatAttachment{})
			a.chatError.Set("")
			a.cancelRequested.Set(false)
			assistant.status.Set("")
			a.pending[taskID] = assistant
			a.activeTaskID.Set(taskID)
			a.streaming.Set(true)
			a.scrollToLatest()
			if a.archiveEnabled.Peek() {
				// A new message is also a chance to pick up turns written by
				// other sources (e.g. scheduled tasks) since the last refresh.
				// The active task's local echo stays in place across the swap.
				a.refreshTimeline()
			}
			a.streamTask(client, taskID, assistant)
		})
	}()
}

// submitFingerprint identifies the payload of a send, so a retry after an
// unconfirmed failure reuses the request id only when nothing was edited.
func submitFingerprint(text string, attachments []chatAttachment) string {
	h := sha256.New()
	write := func(data []byte) {
		var size [8]byte
		binary.BigEndian.PutUint64(size[:], uint64(len(data)))
		_, _ = h.Write(size[:])
		_, _ = h.Write(data)
	}
	write([]byte(text))
	var count [4]byte
	binary.BigEndian.PutUint32(count[:], uint32(len(attachments)))
	_, _ = h.Write(count[:])
	for _, attachment := range attachments {
		write([]byte(attachment.mimeType))
		write(attachment.data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// errSubmitUnconfirmed is reported when a submission failed on the wire and
// the backend has no task with that request id: safe for the reader to retry.
var errSubmitUnconfirmed = errors.New("backend has no record of the message (safe to retry)")

// reconcileSubmit asks the backend whether an ambiguous submission reached
// it. A 404 is definitive (not received); network errors are retried briefly.
func (a *desktopApp) reconcileSubmit(client *desktopclient.Client, requestID string) (string, error) {
	delays := []time.Duration{0, time.Second, 2 * time.Second, 4 * time.Second}
	var lastErr error
	for _, delay := range delays {
		if delay > 0 {
			select {
			case <-time.After(delay):
			case <-a.rootCtx.Done():
				return "", a.rootCtx.Err()
			}
		}
		snapshot, err := client.Task(a.rootCtx, requestID)
		if err == nil {
			if snapshot.TaskID != "" {
				return snapshot.TaskID, nil
			}
			return requestID, nil
		}
		if apiErr, ok := isAPIError(err); ok && apiErr.Status == http.StatusNotFound {
			return "", errSubmitUnconfirmed
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errSubmitUnconfirmed
	}
	return "", lastErr
}

func isAPIError(err error) (*desktopclient.APIError, bool) {
	var apiErr *desktopclient.APIError
	if errors.As(err, &apiErr) {
		return apiErr, true
	}
	return nil, false
}

// removeLocalMessages takes the optimistic local echo of a failed send out of
// the timeline, leaving the real messages around it untouched.
func (a *desktopApp) removeLocalMessages(remove ...*chatMessage) {
	drop := make(map[*chatMessage]bool, len(remove))
	for _, message := range remove {
		drop[message] = true
	}
	a.messages.Update(func(items []*chatMessage) []*chatMessage {
		out := make([]*chatMessage, 0, len(items))
		for _, item := range items {
			if !drop[item] {
				out = append(out, item)
			}
		}
		return out
	})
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
	a.timelinePlace = timelinePlace{known: true, atEnd: true}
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
		a.timelinePlace = timelinePlace{known: true, atEnd: true}
		a.chatList.ScrollTo(count-1, s.End)
	}
}

func (a *desktopApp) streamTask(client *desktopclient.Client, taskID string, assistant *chatMessage) {
	go func() {
		err := client.Stream(a.rootCtx, taskID, func(event desktopclient.StreamEvent) {
			a.postMain(func() {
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
	delay := 500 * time.Millisecond
	for attempt := 0; attempt < 7; attempt++ {
		if a.rootCtx.Err() != nil {
			return
		}
		snapshot, err := client.Task(a.rootCtx, taskID)
		if err == nil && (snapshot.Status == "completed" || snapshot.Status == "failed") {
			a.postMain(func() { a.finishTask(snapshot, assistant) })
			return
		}
		if err == nil && snapshot.Status == "running" {
			a.streamTask(client, taskID, assistant)
			return
		}
		select {
		case <-time.After(delay):
		case <-a.rootCtx.Done():
			return
		}
		if delay < 8*time.Second {
			delay *= 2
		}
	}
	a.postMain(func() {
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
	if snapshot.FinishedAt > 0 && snapshot.CreatedAt > 0 && snapshot.FinishedAt >= snapshot.CreatedAt &&
		assistant.durationMs != nil {
		assistant.durationMs.Set(snapshot.FinishedAt - snapshot.CreatedAt)
	}
	if snapshot.Status == "completed" {
		assistant.text.Set(snapshot.Text)
		assistant.status.Set(snapshot.Result)
		if len(snapshot.Images) > 0 {
			assistant.images = append([]string(nil), snapshot.Images...)
			a.loadTimelineImages(assistant)
		}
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
		a.refreshTimeline()
	}
	a.notifyTaskFinished(snapshot, assistant)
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
		a.postMain(func() {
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
			a.postMain(func() {
				a.cancelRequested.Set(false)
				a.chatError.Set("Could not cancel task: " + err.Error())
			})
		}
	}()
}
