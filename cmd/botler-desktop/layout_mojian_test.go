package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

// TestMainWindowSeparatesTopBarAndCards pins Mojian's shell on the main
// window: one full-width title bar, then a padded row with the sidebar
// card and the content card separated by the layout gap.
func TestMainWindowSeparatesTopBarAndCards(t *testing.T) {
	app := seededChatApp(t, 4)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()

	logo, ok := tester.Find("Botler logo")
	if !ok {
		t.Fatal("top bar has no brand mark")
	}
	if logo.Y < 0 || logo.Y+logo.H > titleBarHeight {
		t.Fatalf("brand mark %+v is not inside the %d DIP title bar", logo, titleBarHeight)
	}
	sidebar, ok := tester.AccessByRole(ui.RoleTree, "Navigation")
	if !ok {
		t.Fatal("navigation sidebar not found")
	}
	if sidebar.Bounds.Y < titleBarHeight+layoutGap-0.75 {
		t.Fatalf("sidebar card starts at y=%.1f, want below the title bar and its %d DIP gap", sidebar.Bounds.Y, layoutGap)
	}
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	// The sidebar card's outer right edge includes its rim and padding:
	// the content card starts one gap after it.
	sidebarCardRight := sidebar.Bounds.X + sidebar.Bounds.W + 1 // rim
	if list.Bounds.X < sidebarCardRight+layoutGap-1 {
		t.Fatalf("content card starts at x=%.1f, want at least %d DIPs after the sidebar card (%.1f)", list.Bounds.X, layoutGap, sidebarCardRight)
	}
	withinWindow(t, "sidebar card", sidebar.Bounds, width, height)
	withinWindow(t, "content list", list.Bounds, width, height)
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("main shell left untracked reads: %v", untracked)
	}
}

// TestSidebarTopItemsAlignAcrossWindows pins that the main window's
// sidebar and the settings rail start their first caption at the same
// point, the alignment the separate-card shell introduced.
func TestSidebarTopItemsAlignAcrossWindows(t *testing.T) {
	app := testSettingsApp(t)
	mainTester := ui.NewTester(app.view, 1180, 780)
	mainTester.Frame()
	settingsTester := ui.NewTester(app.settingsView, 820, 660)
	settingsTester.Frame()

	mainHead, ok := mainTester.AccessByRole(ui.RoleTreeItem, "Conversation")
	if !ok {
		t.Fatalf("main sidebar has no Conversation caption: %v", mainTester.Texts())
	}
	settingsHead, ok := settingsTester.AccessByRole(ui.RoleTreeItem, "General")
	if !ok {
		t.Fatalf("settings rail has no General caption: %v", settingsTester.Texts())
	}
	if diff := mainHead.Bounds.X - settingsHead.Bounds.X; diff < -0.75 || diff > 0.75 {
		t.Errorf("main sidebar starts at x=%.1f, settings rail at x=%.1f", mainHead.Bounds.X, settingsHead.Bounds.X)
	}
	if diff := mainHead.Bounds.Y - settingsHead.Bounds.Y; diff < -0.75 || diff > 0.75 {
		t.Errorf("main sidebar caption is at y=%.1f, settings rail caption at y=%.1f", mainHead.Bounds.Y, settingsHead.Bounds.Y)
	}
}

// TestSettingsPathRowsAlignAndNeverWrap checks the settings row layout on
// the Paths page at the default and the minimum window: titles keep one
// line, titles share a left edge, and their fields line up on the right.
func TestSettingsPathRowsAlignAndNeverWrap(t *testing.T) {
	labels := []string{"DATA_ROOT", "BOTLER_CONFIG_DIR", "BOTLER_HOME_DIR"}
	for _, tc := range []struct {
		name          string
		width, height float32
	}{
		{"default", 820, 660},
		// Minimum width forces the narrow row layout; the height leaves room
		// for all three path rows (the real page scrolls, and font metrics on
		// other platforms can push the last row slightly lower).
		{"minimum width", 680, 660},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := testSettingsApp(t)
			app.settingsCategory.Set("paths")
			tester := ui.NewTester(app.settingsView, tc.width, tc.height)
			tester.Frame()

			var titleX float32 = -1
			var fieldRight float32 = -1
			for _, label := range labels {
				title, ok := tester.Find(label)
				if !ok {
					t.Fatalf("title %q not found: %v", label, tester.Texts())
				}
				withinWindow(t, label+" title", title, tc.width, tc.height)
				if title.H > 22 {
					t.Errorf("%s title wraps: %+v", label, title)
				}
				if titleX < 0 {
					titleX = title.X
				} else if diff := title.X - titleX; diff < -0.75 || diff > 0.75 {
					t.Errorf("%s title x=%.1f, want the same left edge as the first row (%.1f)", label, title.X, titleX)
				}

				field, ok := tester.AccessByRole(ui.RoleTextField, label)
				if !ok {
					t.Fatalf("%s field not found", label)
				}
				withinWindow(t, label+" field", field.Bounds, tc.width, tc.height)
				if title.X+title.W > field.Bounds.X+0.75 && title.Y+title.H > field.Bounds.Y+0.75 {
					t.Errorf("%s title %+v overlaps its field %+v", label, title, field.Bounds)
				}
				if fieldRight < 0 {
					fieldRight = field.Bounds.X + field.Bounds.W
				} else if diff := field.Bounds.X + field.Bounds.W - fieldRight; diff < -0.75 || diff > 0.75 {
					t.Errorf("%s field right edge = %.1f, want %.1f", label, field.Bounds.X+field.Bounds.W, fieldRight)
				}
			}
		})
	}
}

// TestConnectionStatusLivesOnlyInTopBarChip pins that the backend
// connection state appears once, in the main window's title bar chip, and
// is not repeated in the sidebar footer or the settings window.
func TestConnectionStatusLivesOnlyInTopBarChip(t *testing.T) {
	app := testSettingsApp(t)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.health.Set(desktopclient.Health{Version: "2.0.2", Provider: "ypsx", Model: "deepseek-v4-pro"})

	main := ui.NewTester(app.view, 1180, 780)
	main.Frame()
	chip, ok := main.Find("App backend · Connected")
	if !ok {
		t.Fatalf("top bar connection chip not found: %v", main.Texts())
	}
	if chip.Y < 0 || chip.Y+chip.H > titleBarHeight {
		t.Fatalf("connection chip %+v is not inside the %d DIP title bar", chip, titleBarHeight)
	}
	if got := countTexts(main.Texts(), "Connected"); got != 0 {
		t.Fatalf("standalone Connected label repeated %d times, want only the top bar chip: %v", got, main.Texts())
	}

	app.settingsCategory.Set("appearance")
	settings := ui.NewTester(app.settingsView, 820, 660)
	settings.Frame()
	if settings.HasText("Connected") || settings.HasText("Offline") {
		t.Fatalf("settings window repeats connection status: %v", settings.Texts())
	}
}

// TestTopBarActionsShareTheConnectionChipCenter pins that the page actions
// sit in one pill matching the backend chip: buttons share one height and
// center vertically with the chip on the opposite side of the title bar.
func TestTopBarActionsShareTheConnectionChipCenter(t *testing.T) {
	app := testSettingsApp(t)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.health.Set(desktopclient.Health{Version: "2.0.2", Provider: "ypsx", Model: "deepseek-v4-pro"})

	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	chip, ok := tester.Find("App backend · Connected")
	if !ok {
		t.Fatalf("top bar connection chip not found: %v", tester.Texts())
	}
	chipCenter := chip.Y + chip.H/2
	buttons := map[string]ui.Rect{}
	for _, label := range []string{"Refresh timeline", "Run Agent", "Open command palette"} {
		btn, ok := tester.AccessByRole(ui.RoleButton, label)
		if !ok {
			t.Fatalf("%s button not found", label)
		}
		buttons[label] = btn.Bounds
		if diff := btn.Bounds.Y + btn.Bounds.H/2 - chipCenter; diff < -0.75 || diff > 0.75 {
			t.Errorf("%s center y=%.1f, want the connection chip center %.1f", label, btn.Bounds.Y+btn.Bounds.H/2, chipCenter)
		}
	}
	if run, refresh := buttons["Run Agent"], buttons["Refresh timeline"]; run.H != refresh.H {
		t.Errorf("action buttons differ in height: run=%+v refresh=%+v", run, refresh)
	}
	if run, refresh, cmd := buttons["Run Agent"], buttons["Refresh timeline"], buttons["Open command palette"]; run.W != refresh.W || run.W != cmd.W {
		t.Errorf("icon-only action buttons differ in width: run=%+v refresh=%+v cmd=%+v", run, refresh, cmd)
	}
}

// TestBackendSettingsDoesNotRepeatConnectionSummary pins that the Backend
// page no longer repeats the connection summary: state lives in the main
// window's title bar chip, and the model, providers and features live on
// the Backend Config page.
func TestBackendSettingsDoesNotRepeatConnectionSummary(t *testing.T) {
	app := testSettingsApp(t)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.sfBackend.Set(desktopclient.Settings{
		Version: "2.0.2",
		Model:   desktopclient.ModelInfo{Provider: "ypsx", Model: "deepseek-v4-pro"},
		Providers: []desktopclient.ProviderInfo{{
			ID: "ypsx", API: "openai-completions", HasAPIKey: true,
		}},
	})
	app.settingsCategory.Set("backend")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	for _, unwanted := range []string{"Current backend", "Botler 2.0.2", "provider(s)"} {
		if tester.HasText(unwanted) {
			t.Fatalf("backend settings page repeats %q: %v", unwanted, tester.Texts())
		}
	}
	if !tester.HasText("Backend role") {
		t.Fatalf("backend settings page is missing its role section: %v", tester.Texts())
	}
}
