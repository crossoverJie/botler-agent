package main

import (
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func TestDateRangeBoundsEmpty(t *testing.T) {
	from, to := dateRangeBounds(ui.DateRange{})
	if from != nil || to != nil {
		t.Fatalf("bounds = (%v, %v), want (nil, nil)", from, to)
	}
}

func TestDateRangeBoundsInclusiveDays(t *testing.T) {
	start := time.Date(2026, 3, 5, 15, 30, 0, 0, time.Local)
	end := time.Date(2026, 3, 7, 8, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: start, End: end})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	wantFrom := time.Date(2026, 3, 5, 0, 0, 0, 0, time.Local).UnixMilli()
	wantTo := time.Date(2026, 3, 8, 0, 0, 0, 0, time.Local).UnixMilli() - 1
	if *from != wantFrom || *to != wantTo {
		t.Fatalf("bounds = (%d, %d), want (%d, %d)", *from, *to, wantFrom, wantTo)
	}
}

func TestDateRangeBoundsSingleDay(t *testing.T) {
	day := time.Date(2026, 3, 5, 12, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: day})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	wantFrom := time.Date(2026, 3, 5, 0, 0, 0, 0, time.Local).UnixMilli()
	wantTo := time.Date(2026, 3, 6, 0, 0, 0, 0, time.Local).UnixMilli() - 1
	if *from != wantFrom || *to != wantTo {
		t.Fatalf("bounds = (%d, %d), want (%d, %d)", *from, *to, wantFrom, wantTo)
	}
}

func TestSearchResultsRenderMarkdown(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.searchQuery.Set("notes")
	app.searchPerformed.Set(true)
	app.searchResults.Set([]desktopclient.SearchItem{{
		ID:         "hit-1",
		Time:       1700000000000,
		Project:    "notes",
		SourceType: "telegram",
		Text:       "**bold hit** and `code`",
	}})
	tester := ui.NewTester(app.searchView, 900, 600)
	tester.Frame()
	if !tester.HasText("bold hit") || tester.HasText("**bold hit**") {
		t.Fatalf("search result was not rendered as Markdown: %v", tester.Texts())
	}
}

func TestSearchLoadingShowsSpinner(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.searchQuery.Set("notes")
	app.searchPerformed.Set(true)
	app.searchLoading.Set(true)
	tester := ui.NewTester(app.searchView, 900, 600)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Searching history"); !ok {
		t.Fatalf("loading spinner missing: %v", tester.Texts())
	}
	if !tester.HasText("Searching…") {
		t.Fatalf("loading label missing: %v", tester.Texts())
	}
}

func TestSearchLoadingWithResultsShowsToolbarSpinner(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.searchQuery.Set("notes")
	app.searchPerformed.Set(true)
	app.searchLoading.Set(true)
	app.searchResults.Set([]desktopclient.SearchItem{{ID: "hit-1", Text: "old hit"}})
	tester := ui.NewTester(app.searchView, 900, 600)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Searching history"); !ok {
		t.Fatalf("toolbar spinner missing while results stay on screen: %v", tester.Texts())
	}
	if !tester.HasText("old hit") {
		t.Fatalf("previous results should stay visible while searching: %v", tester.Texts())
	}
}

func TestSearchEmptyCopyPromptsBeforeSearching(t *testing.T) {
	title, description := searchEmptyCopy("", false, "")
	if title != "Search history" || description != "Enter a keyword to start searching." {
		t.Fatalf("copy = (%q, %q), want keyword prompt", title, description)
	}
}

func TestSearchEmptyCopyPromptsForBlankQuery(t *testing.T) {
	title, description := searchEmptyCopy("   ", true, "")
	if title != "Search history" || description != "Enter a keyword to start searching." {
		t.Fatalf("copy = (%q, %q), want keyword prompt", title, description)
	}
}

func TestSearchEmptyCopyNoMatches(t *testing.T) {
	title, description := searchEmptyCopy("notes", true, "")
	if title != "No matching messages" || description != "Try a different keyword or adjust the date range." {
		t.Fatalf("copy = (%q, %q), want no-matches hint", title, description)
	}
}

func TestSearchEmptyCopyNoticeSuppressesHint(t *testing.T) {
	title, description := searchEmptyCopy("notes", true, "History search is disabled")
	if title != "No matching messages" || description != "" {
		t.Fatalf("copy = (%q, %q), want no description when a notice explains the empty state", title, description)
	}
}

func TestDateRangeBoundsOrdersReversedRange(t *testing.T) {
	start := time.Date(2026, 3, 9, 0, 0, 0, 0, time.Local)
	end := time.Date(2026, 3, 2, 0, 0, 0, 0, time.Local)
	from, to := dateRangeBounds(ui.DateRange{Start: start, End: end})
	if from == nil || to == nil {
		t.Fatalf("bounds = (%v, %v), want both set", from, to)
	}
	if *from >= *to {
		t.Fatalf("bounds = (%d, %d), want from before to", *from, *to)
	}
}
