package main

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

const (
	toastScopeMain     = "main"
	toastScopeSettings = "settings"
	toastDuration      = 2200 * time.Millisecond
)

// Toast kinds drive the semantic dot color of a toast.
const (
	toastKindInfo    = "info"
	toastKindSuccess = "success"
	toastKindError   = "error"
	toastKindWarning = "warning"
)

func toastDotColor(kind string) s.Color {
	switch kind {
	case toastKindSuccess:
		return tokens.Success
	case toastKindError:
		return tokens.Danger
	case toastKindWarning:
		return tokens.Warning
	default:
		return tokens.Accent
	}
}

// toastState is the brief, non-blocking confirmation shown at the bottom of
// a window. seq lets a timer from an older toast see that a newer one took
// its place.
type toastState struct {
	text  string
	kind  string
	scope string
	seq   int
}

// showToast reports a completed main-window action (copied, cleared,
// deleted) without blocking.
func (a *desktopApp) showToast(text, kind string) {
	a.showToastIn(toastScopeMain, text, kind)
}

// showToastSuccess is showToast for a completed action.
func (a *desktopApp) showToastSuccess(text string) {
	a.showToastIn(toastScopeMain, text, toastKindSuccess)
}

// setSettingsStatus records a settings window message and shows it as an
// informational toast; the signal keeps the message available to the settings
// page for tests and the current-backend summary.
func (a *desktopApp) setSettingsStatus(text string) {
	a.setSettingsStatusKind(text, toastKindInfo)
}

// setSettingsStatusKind is setSettingsStatus with an explicit semantic kind,
// so connection results show green on success and red on failure.
func (a *desktopApp) setSettingsStatusKind(text, kind string) {
	if a.settingsStatus == nil {
		return
	}
	a.settingsStatus.Set(text)
	a.showToastIn(toastScopeSettings, text, kind)
}

func (a *desktopApp) showToastIn(scope, text, kind string) {
	if text == "" || a.toast == nil {
		return
	}
	a.toastSeq++
	seq := a.toastSeq
	a.toast.Set(toastState{text: text, kind: kind, scope: scope, seq: seq})
	if a.toastTimer != nil {
		a.toastTimer.Stop()
		a.toastTimer = nil
	}
	// Without a window (tests drive the view through ui.Tester) there is no
	// timer to arm; the toast stays until the test clears it.
	if a.win == nil && a.uiPost == nil {
		return
	}
	post := a.postMain
	a.toastTimer = time.AfterFunc(toastDuration, func() {
		post(func() {
			if a.toast.Peek().seq == seq {
				a.toast.Set(toastState{})
				a.toastTimer = nil
			}
		})
	})
}

// stopToast clears the current toast, dropping its timer.
func (a *desktopApp) stopToast() {
	a.toastSeq++
	if a.toastTimer != nil {
		a.toastTimer.Stop()
		a.toastTimer = nil
	}
	if a.toast != nil {
		a.toast.Set(toastState{})
	}
}

// toastView draws the current toast of a window's scope above its content.
func (a *desktopApp) toastView(scope string) {
	ui.Show(func() bool {
		t := a.toast.Get()
		return t.text != "" && t.scope == scope
	}, func() {
		ui.Overlay(func() {
			ui.Row().IgnoreInput(true).Style(s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(18),
				s.Justify(s.Center)).Children(func() {
				panel := ui.Row().Style(s.Gap(8), s.Padding(7, 13), s.Radius(10), s.Align(s.Center),
					s.BorderWidth(1), s.BorderColor(tokens.PanelBorder), s.Shadow(shadowFocused),
					motionBanner, bannerEnter, bannerExit)
				surface(panel, tokens.Panel)
				panel.Children(func() {
					dot := toastDotColor(a.toast.Get().kind)
					ui.Box().Style(s.Width(7), s.Height(7), s.Radius(3.5), s.Background(dot))
					ui.Text(func() string { return a.toast.Get().text }).
						Style(rem(12), s.TextColor(tokens.Text), s.MaxWidth(480), s.SingleLine(true), s.Ellipsis("…"))
				})
			})
		})
	})
}
