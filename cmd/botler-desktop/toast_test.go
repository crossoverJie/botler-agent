package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestToastShowsAndClearsInMainWindow(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	app.showToastSuccess("Projects reloaded")
	tester.Frame()
	if !tester.HasText("Projects reloaded") {
		t.Fatalf("toast did not render: %v", tester.Texts())
	}
	app.stopToast()
	tester.Frame()
	if tester.HasText("Projects reloaded") {
		t.Fatal("toast stayed after stopToast")
	}
}

func TestToastReplacesOlderMessage(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.showToast("first", "info")
	app.showToastSuccess("second")
	state := app.toast.Peek()
	if state.text != "second" || state.kind != "success" {
		t.Fatalf("toast state = %+v, want second success", state)
	}
	if state.seq < 2 {
		t.Fatalf("toast sequence = %d, want at least 2", state.seq)
	}
}
