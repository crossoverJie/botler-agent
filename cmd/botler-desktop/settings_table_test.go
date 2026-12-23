package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func testSettingsApp(t *testing.T) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	return app
}

func TestSettingsRowsHaveUniqueIDs(t *testing.T) {
	app := testSettingsApp(t)
	seen := map[string]bool{}
	for _, section := range settingsSections(app) {
		for _, row := range section.Rows {
			if row.ID == "" {
				t.Errorf("section %q has a row without an ID", section.Title)
				continue
			}
			if seen[row.ID] {
				t.Errorf("duplicate setting row ID %q", row.ID)
			}
			seen[row.ID] = true
		}
	}
	for _, want := range []string{"appearance-mode", "backend-role", "data-root", "coding-agent", "primary-model"} {
		if !seen[want] {
			t.Errorf("settings table is missing row %q", want)
		}
	}
}

func TestSettingsShowsUnsavedIndicator(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if tester.HasText("Unsaved changes") {
		t.Fatal("fresh settings form should not show unsaved changes")
	}
	app.sfDataRoot.Set("/tmp/another-data-root")
	tester.Frame()
	if !tester.HasText("Unsaved changes") {
		t.Fatalf("edited settings form did not show unsaved changes: %v", tester.Texts())
	}
}

func TestSettingsAppearanceAppliesImmediately(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("appearance")
	tester.Frame()
	if !tester.HasText("Appearance") || !tester.HasText("Theme") {
		t.Fatalf("appearance page did not render: %v", tester.Texts())
	}
	app.sfAppearance.Set("dark")
	tester.Frame()
	if app.profile.Appearance != "dark" {
		t.Fatalf("profile appearance = %q, want dark", app.profile.Appearance)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Appearance != "dark" {
		t.Fatalf("saved appearance = %q, want dark", saved.Appearance)
	}
	if app.toast.Peek().text == "" {
		t.Fatal("appearance change did not show a confirmation toast")
	}
}

func TestSettingsStatusShowsAsSettingsToastOnly(t *testing.T) {
	app := testSettingsApp(t)
	mainTester := ui.NewTester(app.view, 1180, 780)
	settingsTester := ui.NewTester(app.settingsView, 820, 660)
	mainTester.Frame()
	settingsTester.Frame()
	app.setSettingsStatus("Saved")
	mainTester.Frame()
	settingsTester.Frame()
	if mainTester.HasText("Saved") {
		t.Fatal("settings toast leaked into the main window")
	}
	if !settingsTester.HasText("Saved") {
		t.Fatalf("settings window missing toast: %v", settingsTester.Texts())
	}
	app.stopToast()
	settingsTester.Frame()
	if settingsTester.HasText("Saved") {
		t.Fatal("toast stayed after stopToast")
	}
}
