package main

import (
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo/ui"
)

func sidebarTestWeeks(t *testing.T, now time.Time) []heatWeek {
	t.Helper()
	series := logs.TokenSeries{
		Granularity: logs.GranularityDay,
		TZ:          "UTC",
		Groups: []logs.TokenGroup{{
			Key: "(all)",
			Buckets: []logs.TokenBucket{
				{Start: now.UnixMilli(), Tasks: 3, Total: 42000},
				{Start: now.AddDate(0, 0, -2).UnixMilli(), Tasks: 1, Total: 5000},
				{Start: now.AddDate(0, 0, -10).UnixMilli(), Tasks: 9, Total: 2000000},
			},
		}},
	}
	return buildHeatmapWeeks(series, now, time.UTC, yearlyHeatmapWeeks)
}

func TestLastHeatDaysRollsSevenDaysEndingAtNewestPastDay(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC) // Wednesday
	weeks := sidebarTestWeeks(t, now)
	days := lastHeatDays(weeks, sidebarWeekDays)
	if len(days) != sidebarWeekDays {
		t.Fatalf("lastHeatDays returned %d days, want %d", len(days), sidebarWeekDays)
	}
	if got := sidebarDayKey(days[0].Date); got != "2026-12-24" {
		t.Fatalf("first day = %s, want 2026-12-24 (rolling window, not Monday)", got)
	}
	if got := sidebarDayKey(days[len(days)-1].Date); got != "2026-12-30" {
		t.Fatalf("last day = %s, want today 2026-12-30", got)
	}
	if days[6].Tasks != 3 || days[6].Tokens != 42000 {
		t.Fatalf("today = %+v, want 3 tasks and 42000 tokens", days[6])
	}
	if days[4].Tasks != 1 || days[4].Tokens != 5000 {
		t.Fatalf("two days ago = %+v, want 1 task and 5000 tokens", days[4])
	}
	if days[0].Tasks != 0 || days[0].Future {
		t.Fatalf("missing day = %+v, want a zero past day", days[0])
	}
}

func TestSidebarSelectedDayDefaultsToNewestAndFallsBack(t *testing.T) {
	now := time.Date(2026, 12, 30, 10, 0, 0, 0, time.UTC)
	weeks := sidebarTestWeeks(t, now)

	cell, ok := sidebarSelectedDay(weeks, "")
	if !ok || sidebarDayKey(cell.Date) != "2026-12-30" {
		t.Fatalf("default selected = %+v ok=%v, want today 2026-12-30", cell, ok)
	}
	cell, ok = sidebarSelectedDay(weeks, "2026-12-28")
	if !ok || cell.Tasks != 1 {
		t.Fatalf("selected 2026-12-28 = %+v ok=%v, want 1 task", cell, ok)
	}
	cell, ok = sidebarSelectedDay(weeks, "2024-01-01")
	if !ok || sidebarDayKey(cell.Date) != "2026-12-30" {
		t.Fatalf("out-of-grid selection fell back to %+v ok=%v, want today", cell, ok)
	}
	if _, ok := sidebarSelectedDay(nil, "2026-12-30"); ok {
		t.Fatal("empty weeks should not resolve a selected day")
	}
}

func TestSidebarWeekSummaryFormatting(t *testing.T) {
	dec28 := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	dec29 := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	days := []heatCell{
		{Date: dec28, Tasks: 1, Tokens: 5000},
		{Date: dec29, Tasks: 3, Tokens: 42000},
	}
	if value, unit := sidebarWeekTotal(days, heatmapMetricTasks); value != "4" || unit != "task runs" {
		t.Fatalf("tasks total = %q %q, want 4 task runs", value, unit)
	}
	if value, unit := sidebarWeekTotal(days[:1], heatmapMetricTasks); value != "1" || unit != "task run" {
		t.Fatalf("single task total = %q %q, want 1 task run", value, unit)
	}
	if value, unit := sidebarWeekTotal(days, heatmapMetricTokens); value != "45.9K" || unit != "tokens" {
		t.Fatalf("tokens total = %q %q, want 45.9K tokens", value, unit)
	}
	if got := sidebarDayDetailText(days[1]); got != "Dec 29 · 3 task runs · 41K tokens" {
		t.Fatalf("detail = %q, want Dec 29 · 3 task runs · 41K tokens", got)
	}
	if got := sidebarDayDetailText(days[0]); got != "Dec 28 · 1 task run · 4.9K tokens" {
		t.Fatalf("detail = %q, want Dec 28 · 1 task run · 4.9K tokens", got)
	}
	if got := sidebarDayDetailText(heatCell{Date: dec28}); got != "Dec 28 · No activity" {
		t.Fatalf("empty detail = %q, want Dec 28 · No activity", got)
	}
	if got := sidebarWeekRangeLabel(days); got != "Dec 28 – 29" {
		t.Fatalf("same-month range = %q, want Dec 28 – 29", got)
	}
	cross := []heatCell{
		{Date: time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)},
		{Date: time.Date(2027, 1, 3, 0, 0, 0, 0, time.UTC)},
	}
	if got := sidebarWeekRangeLabel(cross); got != "Dec 28 – Jan 3" {
		t.Fatalf("cross-month range = %q, want Dec 28 – Jan 3", got)
	}
}

func sidebarTestProjects() []homeProject {
	return []homeProject{
		{ID: "cook", Name: "Cook", Icon: "🍳"},
		{ID: "daily-log", Name: "Daily Log", Icon: "🧻"},
		{ID: "car", Name: "Car", Icon: "🚗"},
		{ID: "dream", Name: "Dream", Icon: "🌙"},
		{ID: "ledger", Name: "Ledger", Icon: "💰"},
		{ID: "memo", Name: "Memo", Icon: "📝"},
	}
}

func TestSidebarVisibleProjectCountAdaptsToWindowHeight(t *testing.T) {
	for _, tc := range []struct {
		name      string
		total     int
		height    float32
		statusBar bool
		want      int
	}{
		{"tall window shows all", 9, 1010, false, 9},
		{"default window caps to fit", 9, 780, false, 4},
		{"minimum window keeps min rows", 9, 600, false, sidebarProjectMin},
		{"status bar takes a row", 9, 780, true, 3},
		{"fewer projects than the cap", 2, 1010, false, 2},
		{"no projects", 0, 1010, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := sidebarVisibleProjectCount(tc.total, tc.height, tc.statusBar); got != tc.want {
				t.Fatalf("sidebarVisibleProjectCount(%d, %.0f, %v) = %d, want %d",
					tc.total, tc.height, tc.statusBar, got, tc.want)
			}
		})
	}
}

func TestSidebarProjectsListCapsAtFourAndViewAllOpensData(t *testing.T) {
	app := seededChatApp(t, 0)
	projects := sidebarTestProjects()
	app.projects.Set(projects)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	limit := sidebarVisibleProjectCount(len(projects), 780, false)
	if limit != 4 {
		t.Fatalf("default window limit = %d, want 4", limit)
	}
	if !tester.HasText("Data projects") {
		t.Fatalf("sidebar has no Data projects header: %v", tester.Texts())
	}
	for _, project := range projects[:limit] {
		if !tester.HasText(project.Name) {
			t.Errorf("sidebar shortcut missing %q", project.Name)
		}
	}
	for _, project := range projects[limit:] {
		if tester.HasText(project.Name) {
			t.Errorf("sidebar shows %q beyond the %d shortcut cap", project.Name, limit)
		}
	}
	if err := tester.Click("View all data projects"); err != nil {
		t.Fatalf("clicking View all: %v", err)
	}
	tester.Frame()
	if got := app.nav.Peek(); got != "data" {
		t.Fatalf("nav after View all = %q, want data", got)
	}
	if got := app.activeProject.Peek(); got != "" {
		t.Fatalf("active project after View all = %q, want the project library", got)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("sidebar projects left untracked reads: %v", untracked)
	}
}

func TestSidebarProjectShortcutOpensDataAndReportsMissingPage(t *testing.T) {
	app := seededChatApp(t, 0)
	app.sfDataHomeSource.Set(desktopclient.DataHomeLocal)
	projects := sidebarTestProjects()
	app.projects.Set(projects)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	if err := tester.Click(projects[0].Name); err != nil {
		t.Fatalf("clicking project shortcut: %v", err)
	}
	tester.Frame()
	if got := app.nav.Peek(); got != "data" {
		t.Fatalf("nav after shortcut = %q, want data", got)
	}
	if got := app.activeProject.Peek(); got != "" {
		t.Fatalf("active project after failed load = %q, want empty", got)
	}
	if err := app.projectError.Peek(); !strings.Contains(err, "Project page not found") {
		t.Fatalf("project error = %q, want a missing page error", err)
	}
}

func TestDataNavReturnsToProjectLibrary(t *testing.T) {
	app := seededChatApp(t, 0)
	projects := sidebarTestProjects()
	app.projects.Set(projects)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	app.nav.Set("data")
	tester.Frame()
	app.activeProject.Set(projects[0].ID)
	tester.Frame()

	if err := tester.Click("Chat"); err != nil {
		t.Fatalf("clicking Chat: %v", err)
	}
	tester.Frame()
	data, ok := tester.AccessByRole(ui.RoleTreeItem, "Data")
	if !ok {
		t.Fatal("Data nav item not found")
	}
	tester.ClickAt(data.Bounds.Center())
	tester.Frame()
	if got := app.nav.Peek(); got != "data" {
		t.Fatalf("nav after clicking Data = %q, want data", got)
	}
	if got := app.activeProject.Peek(); got != "" {
		t.Fatalf("active project after clicking Data = %q, want the project library", got)
	}
}

func sidebarManyProjects() []homeProject {
	projects := sidebarTestProjects()
	return append(projects,
		homeProject{ID: "fitness", Name: "Fitness", Icon: "🏋️"},
		homeProject{ID: "brainstorm", Name: "Brainstorm", Icon: "💡"},
		homeProject{ID: "game-log", Name: "Game Log", Icon: "🎮"},
	)
}

func TestSidebarTallWindowShowsAllProjectsAndAnchorsActivityToBottom(t *testing.T) {
	app := seededHeatmapApp(t)
	projects := sidebarManyProjects()
	app.projects.Set(projects)
	tester := ui.NewTester(app.view, 1180, 1010)
	tester.Frame()

	for _, project := range projects {
		if !tester.HasText(project.Name) {
			t.Errorf("tall window shortcut missing %q", project.Name)
		}
	}
	today := weeksLastCell(t, app)
	last, ok := tester.Find(sidebarDayDetailText(today))
	if !ok {
		t.Fatalf("Last 7 days detail %q missing: %v", sidebarDayDetailText(today), tester.Texts())
	}
	withinWindow(t, "Last 7 days detail", last, 1180, 1010)
	settings, ok := tester.AccessByRole(ui.RoleButton, "Settings")
	if !ok {
		t.Fatal("Settings footer not found")
	}
	if last.Y+last.H > settings.Bounds.Y+0.75 {
		t.Fatalf("Last 7 days detail %+v overlaps the pinned Settings footer %+v", last, settings.Bounds)
	}
	// The leftover room sits between Data projects and Recent activity:
	// the activity blocks are anchored above Settings, not under the list.
	projectsHead, ok := tester.Find("Data projects")
	if !ok {
		t.Fatal("Data projects header not found")
	}
	heat, ok := tester.Find("Recent activity")
	if !ok {
		t.Fatal("Recent activity header not found")
	}
	if !(projectsHead.Y < heat.Y && heat.Y < last.Y) {
		t.Fatalf("sidebar sections out of order: Data projects %+v, Recent activity %+v, detail %+v", projectsHead, heat, last)
	}
}

func TestSidebarWeekSelectsDayFromBarsAndHeatmap(t *testing.T) {
	app := seededHeatmapApp(t)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	weeks := app.activityHeatmap.Peek().Weeks
	today := weeksLastCell(t, app)
	if !tester.HasText("Last 7 days") {
		t.Fatalf("sidebar has no Last 7 days block: %v", tester.Texts())
	}
	if !tester.HasText(sidebarDayDetailText(today)) {
		t.Fatalf("default detail %q missing: %v", sidebarDayDetailText(today), tester.Texts())
	}
	if got := app.sidebarDay.Peek(); got != "" {
		t.Fatalf("default sidebar day = %q, want empty (follows today)", got)
	}

	// Click the two-day-old bar: the shared selection and detail follow it.
	twoDaysAgo := today.Date.AddDate(0, 0, -2)
	cell, ok := sidebarHeatCells(weeks)[sidebarDayKey(twoDaysAgo)]
	if !ok {
		t.Fatalf("two-day-old cell for %s missing", sidebarDayKey(twoDaysAgo))
	}
	if err := tester.Click(heatmapCellTooltip(cell)); err != nil {
		t.Fatalf("clicking %q: %v", heatmapCellTooltip(cell), err)
	}
	tester.Frame()
	if got := app.sidebarDay.Peek(); got != sidebarDayKey(twoDaysAgo) {
		t.Fatalf("sidebar day = %q, want %q", got, sidebarDayKey(twoDaysAgo))
	}
	if !tester.HasText(sidebarDayDetailText(cell)) {
		t.Fatalf("detail %q missing after selection: %v", sidebarDayDetailText(cell), tester.Texts())
	}

	// Click a heatmap cell older than the seven-day window: detail shows
	// that day while none of the bars stays selected.
	oldDate := today.Date.AddDate(0, 0, -10)
	old, ok := sidebarHeatCells(weeks)[sidebarDayKey(oldDate)]
	if !ok {
		t.Fatalf("ten-day-old cell for %s missing", sidebarDayKey(oldDate))
	}
	if err := tester.Click(heatmapCellTooltip(old)); err != nil {
		t.Fatalf("clicking %q: %v", heatmapCellTooltip(old), err)
	}
	tester.Frame()
	if got := app.sidebarDay.Peek(); got != sidebarDayKey(oldDate) {
		t.Fatalf("sidebar day = %q, want %q", got, sidebarDayKey(oldDate))
	}
	if !tester.HasText(sidebarDayDetailText(old)) {
		t.Fatalf("detail %q missing after old-day selection: %v", sidebarDayDetailText(old), tester.Texts())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("sidebar week view left untracked reads: %v", untracked)
	}
}

func TestSidebarWeekFollowsMetricToggle(t *testing.T) {
	app := seededHeatmapApp(t)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	today := weeksLastCell(t, app)
	if err := tester.Click("Tokens"); err != nil {
		t.Fatalf("clicking Tokens: %v", err)
	}
	tester.Frame()
	days := lastHeatDays(app.activityHeatmap.Peek().Weeks, sidebarWeekDays)
	value, unit := sidebarWeekTotal(days, heatmapMetricTokens)
	if !tester.HasText(value) || !tester.HasText(unit) {
		t.Fatalf("token total %q %q missing: %v", value, unit, tester.Texts())
	}
	if !tester.HasText("Last 7 days") {
		t.Fatalf("Last 7 days block missing after metric switch: %v", tester.Texts())
	}
	_ = today
}

func TestSidebarWeekHiddenWhenHeatmapUnavailable(t *testing.T) {
	app := seededChatApp(t, 0)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if tester.HasText("Last 7 days") {
		t.Fatalf("offline sidebar should not render Last 7 days: %v", tester.Texts())
	}
	if !tester.HasText("Activity unavailable") {
		t.Fatalf("offline heatmap placeholder missing: %v", tester.Texts())
	}
}

func TestSidebarStackFitsDefaultAndScrollsAtMinimum(t *testing.T) {
	app := seededHeatmapApp(t)
	app.projects.Set(sidebarTestProjects())
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	sidebar, ok := tester.AccessByRole(ui.RoleTree, "Navigation")
	if !ok {
		t.Fatal("navigation sidebar not found")
	}
	settings, ok := tester.AccessByRole(ui.RoleButton, "Settings")
	if !ok {
		t.Fatal("Settings footer not found")
	}
	withinWindow(t, "Settings footer", settings.Bounds, 1180, 780)
	for _, text := range []string{"Data projects", "Recent activity", "Last 7 days"} {
		r, ok := tester.Find(text)
		if !ok {
			t.Fatalf("%q not found: %v", text, tester.Texts())
		}
		withinWindow(t, text, r, 1180, 780)
		if r.X < sidebar.Bounds.X-0.75 || r.X+r.W > sidebar.Bounds.X+sidebar.Bounds.W+0.75 {
			t.Fatalf("%q %+v is outside the sidebar %+v", text, r, sidebar.Bounds)
		}
		if r.Y+r.H > settings.Bounds.Y+0.75 {
			t.Fatalf("%q %+v overlaps the Settings footer %+v", text, r, settings.Bounds)
		}
	}

	// At the minimum window the stack scrolls while Settings stays pinned.
	tester = ui.NewTester(app.view, 920, 600)
	tester.Frame()
	settings, ok = tester.AccessByRole(ui.RoleButton, "Settings")
	if !ok {
		t.Fatal("Settings footer not found at minimum window")
	}
	withinWindow(t, "Settings footer", settings.Bounds, 920, 600)
	tester.Scroll(ui.Point{X: 100, Y: 300}, 0, 300)
	tester.Frame()
	last, ok := tester.Find("Last 7 days")
	if !ok {
		t.Fatalf("Last 7 days not reachable after scroll: %v", tester.Texts())
	}
	withinWindow(t, "Last 7 days after scroll", last, 920, 600)
	if last.Y+last.H > settings.Bounds.Y+0.75 {
		t.Fatalf("Last 7 days %+v overlaps the pinned Settings footer %+v", last, settings.Bounds)
	}
}

func TestDataProjectViewsAnimateWhenSwitching(t *testing.T) {
	app := seededChatApp(t, 0)
	projects := sidebarTestProjects()
	for i := range projects {
		projects[i].Path = "projects/" + projects[i].ID
	}
	app.projects.Set(projects)
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Advance(300 * time.Millisecond)
	if tester.Remakes() == nil {
		t.Skip("remakes are only counted in inspector builds")
	}

	switchTo := func(change func(), wantText string) {
		t.Helper()
		before := len(tester.Remakes())
		change()
		tester.Frame()
		exiting := 0
		for _, r := range tester.Remakes()[before:] {
			exiting += r.Exiting
		}
		if exiting == 0 {
			t.Fatalf("switching to %q lacked exit motion: %+v", wantText, tester.Remakes()[before:])
		}
		entering, ok := tester.Find(wantText)
		if !ok {
			t.Fatalf("%q missing while entering: %v", wantText, tester.Texts())
		}
		tester.Advance(300 * time.Millisecond)
		settled, ok := tester.Find(wantText)
		if !ok {
			t.Fatalf("%q missing after transition: %v", wantText, tester.Texts())
		}
		if entering.Y-settled.Y <= 0.5 {
			t.Fatalf("%q did not rise into place: entering %+v, settled %+v", wantText, entering, settled)
		}
	}

	switchTo(func() { app.activeProject.Set(projects[0].ID) }, projects[0].Path)
	if tester.HasText("Reload projects") {
		t.Error("project library content remained after opening a project")
	}
	switchTo(func() { app.activeProject.Set(projects[1].ID) }, projects[1].Path)
	if tester.HasText(projects[0].Path) {
		t.Error("previous project header remained after switching projects")
	}
	switchTo(func() { app.activeProject.Set("") }, "Reload projects")
	if tester.HasText("Back to Data") {
		t.Error("project header remained after returning to the project library")
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("data page switching left untracked reads: %v", untracked)
	}
}
