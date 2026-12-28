package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// remoteConnection is the embedded Tailscale node as the connection manager
// uses it. *desktopclient.RemoteConnector implements it; tests substitute a
// fake so connection state transitions run without a tailnet.
type remoteConnection interface {
	Client() *desktopclient.Client
	ClientForEndpoint(endpoint string) (*desktopclient.Client, error)
	Close()
}

// Connection attempt states.
const (
	connStateIdle    = "idle"
	connStateRunning = "running"
	connStateSuccess = "success"
	connStateFailed  = "failed"
)

// Connection attempt triggers.
const (
	connTriggerAuto  = "auto"
	connTriggerTest  = "test"
	connTriggerRetry = "retry"
)

// connectionAttempt is the latest connection or test result. It survives the
// toast that announces it so the pages can keep showing what happened.
type connectionAttempt struct {
	State      string
	Trigger    string
	Stage      string
	Target     string
	Detail     string
	Error      string
	StartedAt  int64
	FinishedAt int64
	DurationMs int64
}

var connectionResultBoxStyle = s.Of(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8), s.Gap(4),
	s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border))

// connectionBusy reports whether a connection attempt is in flight. It reads
// the signal with Get so button labels and banners bind to it reactively.
func (a *desktopApp) connectionBusy() bool {
	if a.connTest == nil {
		return false
	}
	return a.connTest.Get().State == connStateRunning
}

// connectionStateColor is the semantic color of one attempt state. View
// branches pass the state they mounted with, so a color never lags behind a
// signal change the way a Dynamic style over live state can.
func connectionStateColor(state string) s.Color {
	switch state {
	case connStateSuccess:
		return tokens.Success
	case connStateFailed:
		return tokens.Danger
	case connStateRunning:
		return tokens.TextMuted
	default:
		return tokens.Text
	}
}

func connectionResultTitle(st connectionAttempt) string {
	switch st.State {
	case connStateRunning:
		if st.Trigger == connTriggerTest || st.Trigger == connTriggerRetry {
			return "Testing connection…"
		}
		return "Connecting…"
	case connStateSuccess:
		if st.Target != "" {
			return "Connected to " + st.Target
		}
		return "Connected"
	case connStateFailed:
		return "Connection failed"
	default:
		return ""
	}
}

func connectionResultDetail(st connectionAttempt) string {
	switch st.State {
	case connStateRunning:
		return st.Stage
	case connStateSuccess:
		return st.Detail
	case connStateFailed:
		return st.Error
	default:
		return ""
	}
}

func connectionResultMeta(st connectionAttempt) string {
	parts := []string{}
	switch st.State {
	case connStateRunning:
		if st.Target != "" {
			parts = append(parts, st.Target)
		}
	case connStateSuccess:
		if st.DurationMs > 0 {
			parts = append(parts, formatConnectionDuration(st.DurationMs))
		}
		if st.FinishedAt > 0 {
			parts = append(parts, formatConnectionTime(st.FinishedAt))
		}
	case connStateFailed:
		if st.Target != "" {
			parts = append(parts, st.Target)
		}
		if st.DurationMs > 0 {
			parts = append(parts, formatConnectionDuration(st.DurationMs))
		}
		if st.FinishedAt > 0 {
			parts = append(parts, formatConnectionTime(st.FinishedAt))
		}
	}
	return strings.Join(parts, " · ")
}

func connectionBannerText(st connectionAttempt) string {
	switch st.State {
	case connStateRunning:
		title := connectionResultTitle(st)
		if st.Stage != "" {
			return title + " · " + st.Stage
		}
		return title
	case connStateSuccess:
		title := connectionResultTitle(st)
		if st.FinishedAt > 0 {
			title += " · " + formatConnectionTime(st.FinishedAt)
		}
		return title
	case connStateFailed:
		if st.Error != "" {
			return "Connection test failed — still connected: " + st.Error
		}
		return "Connection test failed — still connected"
	default:
		return ""
	}
}

func formatConnectionDuration(ms int64) string {
	if ms <= 0 {
		return ""
	}
	if ms < 1000 {
		return fmt.Sprintf("%d ms", ms)
	}
	return fmt.Sprintf("%.1f s", float64(ms)/1000)
}

func formatConnectionTime(ms int64) string {
	if ms <= 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("15:04:05")
}

func connectionHealthDetail(health desktopclient.Health) string {
	parts := []string{}
	if health.Version != "" {
		parts = append(parts, health.Version)
	}
	switch {
	case health.Provider != "" && health.Model != "":
		parts = append(parts, health.Provider+"/"+health.Model)
	case health.Model != "":
		parts = append(parts, health.Model)
	}
	return strings.Join(parts, " · ")
}

// connectionResultView draws the last connection attempt in a settings page:
// spinner while running, green check on success, red alert on failure. Each
// state is its own mounted branch so its color always matches the state shown.
func (a *desktopApp) connectionResultView() {
	ui.Show(func() bool { return a.connTest.Get().State != connStateIdle }, func() {
		ui.Show(func() bool { return a.connTest.Get().State == connStateRunning }, func() {
			a.connectionResultBox(connStateRunning)
		}, func() {
			ui.Show(func() bool { return a.connTest.Get().State == connStateSuccess }, func() {
				a.connectionResultBox(connStateSuccess)
			}, func() {
				a.connectionResultBox(connStateFailed)
			})
		})
	})
}

func (a *desktopApp) connectionResultBox(state string) {
	ui.Column().Style(connectionResultBoxStyle).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(8)).Children(func() {
			a.connectionResultIconView(state)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(func() string { return connectionResultTitle(a.connTest.Get()) }).
					Style(rem(12.5), s.FontWeight(s.Medium), s.TextColor(connectionStateColor(state)))
				ui.Show(func() bool { return connectionResultDetail(a.connTest.Get()) != "" }, func() {
					detailColor := tokens.TextMuted
					if state == connStateFailed {
						detailColor = tokens.Danger
					}
					ui.Text(func() string { return connectionResultDetail(a.connTest.Get()) }).
						Style(rem(11.5), s.LineHeight(1.35), s.TextColor(detailColor))
				})
				ui.Show(func() bool { return connectionResultMeta(a.connTest.Get()) != "" }, func() {
					ui.Text(func() string { return connectionResultMeta(a.connTest.Get()) }).
						Style(rem(11), s.TextColor(textFaint))
				})
			})
		})
	})
}

func (a *desktopApp) connectionResultIconView(state string) {
	switch state {
	case connStateRunning:
		ui.Spinner().Label("Connection attempt in progress").Style(s.TextColor(tokens.TextMuted))
	case connStateSuccess:
		ui.Icon(icons.check).Style(s.Width(14), s.Height(14), s.TextColor(tokens.Success))
	default:
		ui.Icon(icons.alert).Style(s.Width(14), s.Height(14), s.TextColor(tokens.Danger))
	}
}

// showConnectionResultBanner reports whether the main window shows the result
// strip for the latest manual test or retry.
func (a *desktopApp) showConnectionResultBanner() bool {
	st := a.connTest.Get()
	manual := st.Trigger == connTriggerTest || st.Trigger == connTriggerRetry
	if !manual || a.connTestDismissed.Get() {
		return false
	}
	return st.State == connStateRunning || st.State == connStateSuccess || st.State == connStateFailed
}

// connectionResultBannerView shows the latest manual attempt above the page,
// including a failed test that kept an existing connection alive.
func (a *desktopApp) connectionResultBannerView() {
	ui.Show(func() bool { return a.connTest.Get().State == connStateRunning }, func() {
		a.connectionResultBannerRow(connStateRunning)
	}, func() {
		ui.Show(func() bool { return a.connTest.Get().State == connStateSuccess }, func() {
			a.connectionResultBannerRow(connStateSuccess)
		}, func() {
			a.connectionResultBannerRow(connStateFailed)
		})
	})
}

func (a *desktopApp) connectionResultBannerRow(state string) {
	ui.Row().Style(bannerStyle).Children(func() {
		a.connectionResultIconView(state)
		ui.Text(func() string { return connectionBannerText(a.connTest.Get()) }).
			Style(rem(12), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.Ellipsis("…"),
				s.TextColor(connectionStateColor(state)))
		if state == connStateRunning {
			return
		}
		ui.Button("Dismiss").OnClick(func() { a.connTestDismissed.Set(true) })
	})
}
