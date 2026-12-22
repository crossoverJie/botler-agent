package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestMainWindowRendersAllNativePages(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Chat") {
		t.Fatalf("chat shell did not render: %v", tester.Texts())
	}
	checks := map[string]string{
		"schedules": "Schedules",
		"search":    "Keyword and date range only",
		"data":      "No botler-home projects found",
		"activity":  "Connect to a backend to inspect task activity.",
	}
	for page, want := range checks {
		app.nav.Set(page)
		tester.Frame()
		if !tester.HasText(want) {
			t.Errorf("%s page missing %q; texts=%v", page, want, tester.Texts())
		}
	}
}

func TestSettingsWindowRenders(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if !tester.HasText("Backend role") {
		t.Fatalf("settings backend page did not render: %v", tester.Texts())
	}
	expected := map[string]string{
		"tailscale":      "Tailscale transport",
		"paths":          "Local paths",
		"agent":          "Local coding agent",
		"backend-config": "Models and features",
	}
	for category, want := range expected {
		app.settingsCategory.Set(category)
		tester.Frame()
		if !tester.HasText(want) {
			t.Fatalf("settings %s page missing %q: %v", category, want, tester.Texts())
		}
	}
}

func TestEmptyTerminalView(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.terminalView, 800, 500)
	tester.Frame()
	if !tester.HasText("No local coding agent is running.") {
		t.Fatalf("empty terminal view missing state: %v", tester.Texts())
	}
}

func TestTerminalViewShowsPreparationAndErrors(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.terminalView, 800, 500)
	app.terminalPrepare.Set(true)
	tester.Frame()
	if !tester.HasText("Preparing the local terminal...") {
		t.Fatalf("terminal preparation state missing: %v", tester.Texts())
	}
	app.terminalPrepare.Set(false)
	app.terminalError.Set("download failed")
	tester.Frame()
	if !tester.HasText("Could not start the local agent") || !tester.HasText("download failed") {
		t.Fatalf("terminal error state missing: %v", tester.Texts())
	}
}

func TestDefaultHelperIsTheDesktopExecutable(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.HelperBinary = ""
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	got, err := app.helperBinary()
	if err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != filepath.Clean(executable) {
		t.Fatalf("default helper = %q, want current desktop executable %q", got, executable)
	}
}

func TestStartBackendReportsImmediateFailure(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.HelperBinary = filepath.Join(t.TempDir(), "missing-helper")
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.startBackend()
	if status := app.settingsStatus.Peek(); !strings.HasPrefix(status, "Start failed:") {
		t.Fatalf("settings status = %q, want visible start failure", status)
	}
	if detail := app.connDetail.Peek(); !strings.HasPrefix(detail, "Start failed:") {
		t.Fatalf("connection detail = %q, want start failure", detail)
	}
}

func TestMainWindowShowsBackendConnectionStatus(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.conn.Set("App backend")
	app.connDetail.Set("1.2.3 · openai/test")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("App backend · Connected") {
		t.Fatalf("main window missing backend connection state: %v", tester.Texts())
	}
	if !tester.HasText("1.2.3 · openai/test") {
		t.Fatalf("main window missing backend connection detail: %v", tester.Texts())
	}
	app.conn.Set("Connecting")
	app.connDetail.Set("Starting App backend")
	tester.Frame()
	if !tester.HasText("Backend · Connecting") || !tester.HasText("Starting App backend") {
		t.Fatalf("main window did not update backend status: %v", tester.Texts())
	}
}

func TestSettingsStartBackendDisabledWhileConnected(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.sfRole.Set(desktopclient.BackendRoleApp)
	app.conn.Set("App backend")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	start, ok := tester.AccessByRole(ui.RoleButton, "Start backend")
	if !ok {
		t.Fatal("Start backend button not found")
	}
	if !start.Disabled {
		t.Fatal("Start backend remained enabled while connected")
	}
	app.conn.Set("Offline")
	tester.Frame()
	start, ok = tester.AccessByRole(ui.RoleButton, "Start backend")
	if !ok || start.Disabled {
		t.Fatalf("Start backend should be enabled while offline: found=%v info=%+v", ok, start)
	}
}

func TestChatReactsWhenBackendConnects(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Sending is disabled while the backend is unreachable.") {
		t.Fatal("offline composer hint is missing before connecting")
	}
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.conn.Set("External backend")
	tester.Frame()
	if tester.HasText("Sending is disabled while the backend is unreachable.") {
		t.Fatal("composer stayed offline after connection state changed")
	}
}
