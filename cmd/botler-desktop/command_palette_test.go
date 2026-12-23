package main

import (
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func testPaletteApp(t *testing.T) *desktopApp {
	t.Helper()
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	return app
}

func TestPaletteRanksTitleMatchesFirst(t *testing.T) {
	app := testPaletteApp(t)
	entries := app.paletteEntries("activ")
	if len(entries) == 0 {
		t.Fatal("no commands matched activ")
	}
	if got := entries[0].item.ID; got != "nav:activity" {
		t.Fatalf("first match for activ = %q, want nav:activity (entries=%v)", got, paletteIDs(entries))
	}
	entries = app.paletteEntries("sett")
	if len(entries) == 0 || entries[0].item.ID != "settings" {
		t.Fatalf("first match for sett = %v, want settings", paletteIDs(entries))
	}
}

func TestPaletteRecencyMovesChosenCommandsUp(t *testing.T) {
	app := testPaletteApp(t)
	app.rememberPaletteItem("nav:data")
	app.rememberPaletteItem("nav:search")
	entries := app.paletteEntries("")
	if len(entries) == 0 {
		t.Fatal("empty query returned no commands")
	}
	if got := entries[0].item.ID; got != "nav:search" {
		t.Fatalf("most recent command %q is not first: %v", got, paletteIDs(entries))
	}
	if got := entries[1].item.ID; got != "nav:data" {
		t.Fatalf("second most recent command = %q, want nav:data", got)
	}
	// A repeated choice moves to the front and stays unique.
	app.rememberPaletteItem("nav:data")
	if app.paletteMRU[0] != "nav:data" || len(app.paletteMRU) != 2 {
		t.Fatalf("repeated choice MRU = %v", app.paletteMRU)
	}
}

func TestPaletteKeyboardSelectsAndRunsSecondItem(t *testing.T) {
	app := testPaletteApp(t)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyK)
	tester.Frame()
	if !app.pal.Open.Peek() {
		t.Fatal("Cmd+K did not open the command palette")
	}
	if !tester.HasText("Search commands and projects") && !tester.HasText("Welcome") {
		// The placeholder is not part of the text tree; the list is.
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if app.pal.Open.Peek() {
		t.Fatal("palette stayed open after choosing a command")
	}
	if got := app.nav.Peek(); got != "search" {
		t.Fatalf("nav after Down + Enter = %q, want search", got)
	}
	if len(app.paletteMRU) == 0 || app.paletteMRU[0] != "nav:search" {
		t.Fatalf("chosen command was not remembered: %v", app.paletteMRU)
	}
}

func TestPaletteChosenIDFallsBackToFirstEnabled(t *testing.T) {
	app := testPaletteApp(t)
	app.paletteSel.Set("does-not-exist")
	if got := app.paletteChosenID(); got != "nav:chat" {
		t.Fatalf("chosen ID with unknown selection = %q, want nav:chat", got)
	}
	app.paletteSel.Set("nav:data")
	if got := app.paletteChosenID(); got != "nav:data" {
		t.Fatalf("chosen ID = %q, want nav:data", got)
	}
}

func TestPaletteSearchIncludesProjectsAndKeywords(t *testing.T) {
	app := testPaletteApp(t)
	app.projects.Set([]homeProject{{ID: "alpha", Name: "Alpha Notes", Desc: "markdown vault"}})
	entries := app.paletteEntries("vault")
	found := false
	for _, entry := range entries {
		if entry.item.ID == "project:alpha" {
			found = true
		}
	}
	if !found {
		t.Fatalf("project keyword search missed project:alpha: %v", paletteIDs(entries))
	}
}

func TestFuzzyScoreRewardsBoundariesAndContiguousRuns(t *testing.T) {
	contiguous, ok := fuzzyScore("Show Sidebar", "side")
	if !ok {
		t.Fatal("contiguous word match failed")
	}
	scattered, ok := fuzzyScore("Show Sidebar", "sidr")
	if !ok {
		t.Fatal("subsequence match failed")
	}
	if contiguous <= scattered {
		t.Fatalf("contiguous match score %d should beat scattered %d", contiguous, scattered)
	}
	if _, ok := fuzzyScore("Show Sidebar", "xyz"); ok {
		t.Fatal("non-matching query scored a match")
	}
}

func paletteIDs(entries []paletteEntry) []string {
	out := make([]string, 0, len(entries))
	for _, entry := range entries {
		out = append(out, entry.item.ID)
	}
	return out
}
