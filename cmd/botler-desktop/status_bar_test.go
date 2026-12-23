package main

import (
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo/ui"
)

func TestMainWindowShowsActiveModel(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.health.Set(desktopclient.Health{Version: "2.0.2", Provider: "ypsx", Model: "deepseek-v4-pro"})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("ypsx/deepseek-v4-pro") {
		t.Fatalf("main window does not show the active model: %v", tester.Texts())
	}
	r, ok := tester.Find("ypsx/deepseek-v4-pro")
	if !ok || r.W <= 0 || r.H <= 0 {
		t.Fatalf("model text has no visible bounds: %+v ok=%v", r, ok)
	}
	// The model shows in the composer chip and in the top bar chip's
	// accessible label; the sidebar footer no longer repeats it.
	count := 0
	for _, text := range tester.Texts() {
		if strings.Contains(text, "ypsx/deepseek-v4-pro") {
			count++
		}
	}
	if count != 2 {
		t.Fatalf("model appears in %d places, want the top bar chip label and the composer chip: %v", count, tester.Texts())
	}
	if got := countTexts(tester.Texts(), "Connected"); got != 0 {
		t.Fatalf("standalone Connected label repeated %d times, want only the top bar chip: %v", got, tester.Texts())
	}
}

func TestSettingsShowsModelAndProviders(t *testing.T) {
	app := testSettingsApp(t)
	app.sfBackend.Set(desktopclient.Settings{
		Version: "2.0.2",
		Model:   desktopclient.ModelInfo{Provider: "ypsx", Model: "deepseek-v4-pro"},
		Providers: []desktopclient.ProviderInfo{{
			ID: "ypsx", API: "openai-completions", HasAPIKey: true,
		}},
	})
	tester := ui.NewTester(app.settingsView, 820, 660)
	app.settingsCategory.Set("backend-config")
	tester.Frame()
	if !tester.HasText("Primary model") || !tester.HasText("ypsx/deepseek-v4-pro") {
		t.Fatalf("backend config page missing model: %v", tester.Texts())
	}
	if !tester.HasText("ypsx") || !tester.HasText("Key configured") {
		t.Fatalf("backend config page missing providers: %v", tester.Texts())
	}
}

func TestStatusBarHiddenByDefault(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Open Activity"); ok {
		t.Fatal("status bar should be hidden by default")
	}
}

func TestStatusBarShowsStateModelTokensAndProject(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	profile.ShowStatusBar = true
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.health.Set(desktopclient.Health{Version: "2.0.2", Provider: "ypsx", Model: "deepseek-v4-pro"})
	app.activitySummary.Set(logs.TaskSummary{Token: logs.SummaryToken{Total: 1234}})
	app.projects.Set([]homeProject{{ID: "notes", Name: "Notes"}})
	app.activeProject.Set("notes")
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()
	for _, want := range []string{"Connected", "2.0.2", "1234 tokens", "Notes"} {
		if !tester.HasText(want) {
			t.Errorf("status bar missing %q: %v", want, tester.Texts())
		}
	}
	activity, ok := tester.AccessByRole(ui.RoleButton, "Open Activity")
	if !ok {
		t.Fatal("status bar Activity button not found")
	}
	withinWindow(t, "status bar Activity", activity.Bounds, width, height)
	if activity.Bounds.Y < height-30 {
		t.Fatalf("status bar sits above the bottom strip: %+v", activity.Bounds)
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Copy model name"); !ok {
		t.Fatal("status bar model button not found")
	}
	if err := tester.Click("Open Activity"); err != nil {
		t.Fatalf("clicking status bar Activity: %v", err)
	}
	tester.Frame()
	if got := app.nav.Peek(); got != "activity" {
		t.Fatalf("nav after status bar Activity = %q, want activity", got)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("status bar left untracked reads: %v", untracked)
	}
}

func TestStatusBarPreferenceAppliesImmediately(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	app.settingsCategory.Set("appearance")
	tester.Frame()
	app.showStatusBar.Set(true)
	tester.Frame()
	if !app.profile.ShowStatusBar {
		t.Fatal("profile did not record the status bar preference")
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.ShowStatusBar {
		t.Fatal("status bar preference was not saved")
	}
}
