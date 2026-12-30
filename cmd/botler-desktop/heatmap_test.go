package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo/ui"
)

func heatmapTestSeries(t *testing.T) logs.TokenSeries {
	t.Helper()
	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	return logs.TokenSeries{
		Granularity: logs.GranularityDay,
		TZ:          "Local",
		Groups: []logs.TokenGroup{{
			Key: "(all)",
			Buckets: []logs.TokenBucket{
				{Start: today.UnixMilli(), Tasks: 3, Total: 42000},
				{Start: today.AddDate(0, 0, -2).UnixMilli(), Tasks: 1, Total: 5000},
				{Start: today.AddDate(0, 0, -10).UnixMilli(), Tasks: 9, Total: 2000000},
			},
		}},
	}
}

func seededHeatmapApp(t *testing.T) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.conn.Set("External backend")
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	weeks := buildHeatmapWeeks(heatmapTestSeries(t), time.Now(), time.Local, yearlyHeatmapWeeks)
	app.activityHeatmap.Set(heatmapState{Weeks: weeks, Loaded: true})
	app.bumpHeatmapRev()
	return app
}

func TestBuildHeatmapWeeksAlignsMondayColumnsAndFutureDays(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, loc) // Wednesday
	today := time.Date(2026, 12, 16, 0, 0, 0, 0, loc)
	yesterday := today.AddDate(0, 0, -1)
	series := logs.TokenSeries{
		Granularity: logs.GranularityDay,
		TZ:          "UTC",
		Groups: []logs.TokenGroup{{
			Key: "(all)",
			Buckets: []logs.TokenBucket{
				{Start: today.UnixMilli(), Tasks: 3, Total: 42000},
				{Start: yesterday.UnixMilli(), Tasks: 1, Total: 5000},
			},
		}},
	}
	weeks := buildHeatmapWeeks(series, now, loc, yearlyHeatmapWeeks)
	if len(weeks) != yearlyHeatmapWeeks {
		t.Fatalf("weeks = %d, want %d", len(weeks), yearlyHeatmapWeeks)
	}
	last := weeks[len(weeks)-1]
	wantLastStart := time.Date(2026, 12, 14, 0, 0, 0, 0, loc)
	if !last.Start.Equal(wantLastStart) {
		t.Fatalf("last week starts %v, want %v", last.Start, wantLastStart)
	}
	if last.Cells[0].Tasks != 0 || last.Cells[0].Future {
		t.Fatalf("Monday cell = %+v, want an empty past day", last.Cells[0])
	}
	if last.Cells[1].Tasks != 1 || last.Cells[1].Tokens != 5000 {
		t.Fatalf("Tuesday cell = %+v, want 1 task and 5000 tokens", last.Cells[1])
	}
	if last.Cells[2].Tasks != 3 || last.Cells[2].Tokens != 42000 {
		t.Fatalf("Wednesday cell = %+v, want 3 tasks and 42000 tokens", last.Cells[2])
	}
	for i := 3; i < 7; i++ {
		if !last.Cells[i].Future {
			t.Fatalf("day %d of the current week is not future: %+v", i, last.Cells[i])
		}
	}
	wantFirstStart := wantLastStart.AddDate(0, 0, -7*(yearlyHeatmapWeeks-1))
	if !weeks[0].Start.Equal(wantFirstStart) {
		t.Fatalf("first week starts %v, want %v", weeks[0].Start, wantFirstStart)
	}

	recent := lastHeatWeeks(weeks, sidebarHeatmapWeeks)
	if len(recent) != sidebarHeatmapWeeks {
		t.Fatalf("recent weeks = %d, want %d", len(recent), sidebarHeatmapWeeks)
	}
	wantRecentStart := wantLastStart.AddDate(0, 0, -7*(sidebarHeatmapWeeks-1))
	if !recent[0].Start.Equal(wantRecentStart) {
		t.Fatalf("recent weeks start %v, want %v", recent[0].Start, wantRecentStart)
	}

	labels, lastLabel := 0, -100
	for i, week := range weeks {
		if week.Month == "" {
			continue
		}
		labels++
		if i > 0 && i-lastLabel < 3 {
			t.Fatalf("month label %q at column %d crowds the label at %d", week.Month, i, lastLabel)
		}
		lastLabel = i
	}
	if weeks[0].Month == "" {
		t.Fatal("first week has no month label")
	}
	if labels < 11 || labels > 14 {
		t.Fatalf("month labels = %d, want about one per month across the year", labels)
	}
}

func TestBuildHeatmapWeeksUsesSeriesTimezone(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Skipf("timezone data unavailable: %v", err)
	}
	day := time.Date(2026, 12, 16, 0, 0, 0, 0, loc)
	series := logs.TokenSeries{
		TZ: "Asia/Shanghai",
		Groups: []logs.TokenGroup{{
			Key:     "(all)",
			Buckets: []logs.TokenBucket{{Start: day.UnixMilli(), Tasks: 2, Total: 900}},
		}},
	}
	weeks := buildHeatmapWeeks(series, day.Add(10*time.Hour), loc, 2)
	cell := weeks[len(weeks)-1].Cells[2] // Wednesday
	if cell.Date.Day() != 16 || cell.Tasks != 2 || cell.Tokens != 900 {
		t.Fatalf("Wednesday cell = %+v, want the server-local day's 2 tasks", cell)
	}
}

func TestHeatmapLocation(t *testing.T) {
	if loc := heatmapLocation("Asia/Shanghai"); loc == nil || loc.String() != "Asia/Shanghai" {
		t.Fatalf("heatmapLocation(Asia/Shanghai) = %v", loc)
	}
	if loc := heatmapLocation(""); loc != time.Local {
		t.Fatalf("heatmapLocation empty = %v, want Local", loc)
	}
	if loc := heatmapLocation("Not/AZone"); loc != time.Local {
		t.Fatalf("heatmapLocation invalid = %v, want Local", loc)
	}
}

func TestHeatmapScaleAndLevels(t *testing.T) {
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	days := map[string]heatmapDayTotals{}
	today := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	for i, value := range []int{10, 20, 30, 40} {
		day := today.AddDate(0, 0, -i)
		days[day.Format("2006-01-02")] = heatmapDayTotals{Tasks: value, Tokens: value * 1000}
	}
	weeks := buildHeatmapWeeksFromDays(days, now, time.UTC, 2)
	scale := buildHeatmapScale(weeks)
	if scale.tasks != [3]int{10, 20, 30} {
		t.Fatalf("task thresholds = %v, want [10 20 30]", scale.tasks)
	}
	if scale.tokens != [3]int{10000, 20000, 30000} {
		t.Fatalf("token thresholds = %v, want [10000 20000 30000]", scale.tokens)
	}
	for _, tc := range []struct {
		metric, tasks, tokens int
		want                  int
	}{
		{heatmapMetricTasks, 0, 0, 0},
		{heatmapMetricTasks, 5, 99999, 1},
		{heatmapMetricTasks, 10, 0, 2},
		{heatmapMetricTasks, 20, 0, 3},
		{heatmapMetricTasks, 30, 0, 4},
		{heatmapMetricTasks, 40, 0, 4},
		{heatmapMetricTokens, 5, 0, 0},
		{heatmapMetricTokens, 5, 5000, 1},
		{heatmapMetricTokens, 5, 10000, 2},
		{heatmapMetricTokens, 5, 20000, 3},
		{heatmapMetricTokens, 5, 30000, 4},
	} {
		if got := heatmapLevel(tc.metric, tc.tasks, tc.tokens, scale); got != tc.want {
			t.Errorf("heatmapLevel(%d, %d, %d) = %d, want %d", tc.metric, tc.tasks, tc.tokens, got, tc.want)
		}
	}

	// A single active day (or every day equal) still reaches the top shade
	// instead of vanishing into the lightest one.
	one := map[string]heatmapDayTotals{today.Format("2006-01-02"): {Tasks: 25, Tokens: 42000}}
	oneScale := buildHeatmapScale(buildHeatmapWeeksFromDays(one, now, time.UTC, 2))
	if got := heatmapLevel(heatmapMetricTasks, 25, 42000, oneScale); got != 4 {
		t.Fatalf("single active day level = %d, want 4", got)
	}
	if got := heatmapLevel(heatmapMetricTasks, 0, 42000, heatmapScale{}); got != 0 {
		t.Fatalf("empty day level = %d, want 0", got)
	}

	// Four quartiles spread real-looking busy days across four shades.
	busy := []int{12, 15, 18, 20, 23, 25, 28, 32, 40}
	if got := quartileThresholds(busy); got != [3]int{18, 23, 28} {
		t.Fatalf("quartileThresholds = %v, want [18 23 28]", got)
	}
}

func TestHeatmapCellTooltipAndSummary(t *testing.T) {
	day := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	if got := heatmapCellTooltip(heatCell{Date: day}); got != "Thu, Dec 17, 2026 · No activity" {
		t.Fatalf("empty tooltip = %q", got)
	}
	if got := heatmapCellTooltip(heatCell{Date: day, Tasks: 1, Tokens: 500}); got != "Thu, Dec 17, 2026 · 1 task run · 500 tokens" {
		t.Fatalf("single task tooltip = %q", got)
	}
	if got := heatmapCellTooltip(heatCell{Date: day, Tasks: 4, Tokens: 12345}); got != "Thu, Dec 17, 2026 · 4 task runs · 12,345 tokens" {
		t.Fatalf("multi task tooltip = %q", got)
	}

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	today := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	series := logs.TokenSeries{
		TZ: "UTC",
		Groups: []logs.TokenGroup{{
			Key: "(all)",
			Buckets: []logs.TokenBucket{
				{Start: today.UnixMilli(), Tasks: 3, Total: 42000},
				{Start: today.AddDate(0, 0, -2).UnixMilli(), Tasks: 1, Total: 5000},
				{Start: today.AddDate(0, 0, -10).UnixMilli(), Tasks: 9, Total: 2000000},
			},
		}},
	}
	weeks := buildHeatmapWeeks(series, now, time.UTC, yearlyHeatmapWeeks)
	if got := heatmapSummary(weeks); !strings.Contains(got, "3 active days") || !strings.Contains(got, "13 task runs") {
		t.Fatalf("summary = %q, want 3 active days and 13 task runs", got)
	}
	if got := heatmapSummary(buildHeatmapWeeks(logs.TokenSeries{TZ: "UTC"}, now, time.UTC, yearlyHeatmapWeeks)); got != "No activity in the last 12 months" {
		t.Fatalf("empty summary = %q", got)
	}
	if got := heatmapCellHoverCompact(heatCell{Date: day, Tasks: 1, Tokens: 500}); got != "Thu, Dec 17 · 1 task run · 500 tokens" {
		t.Fatalf("compact hover = %q", got)
	}
	recent := lastHeatWeeks(weeks, sidebarHeatmapWeeks)
	if got := heatmapCompactSummary(recent); !strings.Contains(got, "13 task runs") {
		t.Fatalf("compact summary = %q", got)
	}
}

func TestSidebarHeatmapFitsBetweenNavigationAndSettings(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
	}{
		{"default", 1180, 780},
		{"minimum", 920, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := seededHeatmapApp(t)
			tester := ui.NewTester(app.view, tc.width, tc.height)
			tester.Frame()

			sidebar, ok := tester.AccessByRole(ui.RoleTree, "Navigation")
			if !ok {
				t.Fatal("navigation sidebar not found")
			}
			grid, ok := tester.AccessByRole(ui.RoleGroup, "Recent activity heatmap, last 16 weeks")
			if !ok {
				t.Fatalf("sidebar heatmap not found: %v", tester.Texts())
			}
			withinWindow(t, "sidebar heatmap", grid.Bounds, tc.width, tc.height)
			if grid.Bounds.X < sidebar.Bounds.X-0.75 || grid.Bounds.X+grid.Bounds.W > sidebar.Bounds.X+sidebar.Bounds.W+0.75 {
				t.Fatalf("sidebar heatmap %+v is outside the sidebar %+v", grid.Bounds, sidebar.Bounds)
			}
			activity, ok := tester.AccessByRole(ui.RoleTreeItem, "Activity")
			if !ok {
				t.Fatal("Activity nav item not found")
			}
			settings, ok := tester.AccessByRole(ui.RoleButton, "Settings")
			if !ok {
				t.Fatal("Settings footer not found")
			}
			if grid.Bounds.Y < activity.Bounds.Y+activity.Bounds.H-0.75 {
				t.Fatalf("heatmap %+v overlaps the Activity item %+v", grid.Bounds, activity.Bounds)
			}
			if grid.Bounds.Y+grid.Bounds.H > settings.Bounds.Y+0.75 {
				t.Fatalf("heatmap %+v overlaps the Settings footer %+v", grid.Bounds, settings.Bounds)
			}
			// The heatmap renders every day cell of the last 16 weeks with
			// its own tooltip text; spot-check today's 3 tasks.
			today := weeksLastCell(t, app)
			tip := heatmapCellTooltip(today)
			found := false
			for _, info := range tester.AccessAll() {
				if info.Name == tip || info.Description == tip {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("today's tooltip %q is not exposed to assistive technology", tip)
			}
			if untracked := tester.Untracked(); len(untracked) > 0 {
				t.Errorf("sidebar heatmap left untracked reads: %v", untracked)
			}
		})
	}
}

func weeksLastCell(t *testing.T, app *desktopApp) heatCell {
	t.Helper()
	weeks := app.activityHeatmap.Peek().Weeks
	if len(weeks) == 0 {
		t.Fatal("heatmap state has no weeks")
	}
	now := time.Now().In(time.Local)
	for i := 6; i >= 0; i-- {
		cell := weeks[len(weeks)-1].Cells[i]
		if !cell.Future && cell.Date.Day() == now.Day() && cell.Date.Month() == now.Month() {
			return cell
		}
	}
	t.Fatalf("today's cell not found in the last week: %+v", weeks[len(weeks)-1].Cells)
	return heatCell{}
}

func TestSidebarHeatmapToggleSwitchesMetric(t *testing.T) {
	app := seededHeatmapApp(t)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleRadioGroup, "Recent activity metric"); !ok {
		t.Fatalf("sidebar metric toggle not found: %v", tester.AccessAll())
	}
	if got := app.heatmapMetric.Peek(); got != heatmapMetricTasks {
		t.Fatalf("default metric = %d, want tasks", got)
	}
	if err := tester.Click("Tokens"); err != nil {
		t.Fatalf("clicking Tokens: %v", err)
	}
	tester.Frame()
	if got := app.heatmapMetric.Peek(); got != heatmapMetricTokens {
		t.Fatalf("metric after clicking Tokens = %d, want tokens", got)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("metric switch left untracked reads: %v", untracked)
	}
}

func TestSidebarHeatmapOfflineShowsUnavailable(t *testing.T) {
	app := seededChatApp(t, 2)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleGroup, "Recent activity heatmap, last 16 weeks"); ok {
		t.Fatal("offline sidebar should not render an empty heatmap grid")
	}
	r, ok := tester.Find("Activity unavailable")
	if !ok {
		t.Fatalf("offline sidebar placeholder missing: %v", tester.Texts())
	}
	sidebar, ok := tester.AccessByRole(ui.RoleTree, "Navigation")
	if !ok {
		t.Fatal("navigation sidebar not found")
	}
	if r.X < sidebar.Bounds.X-0.75 || r.X+r.W > sidebar.Bounds.X+sidebar.Bounds.W+0.75 {
		t.Fatalf("placeholder %+v is outside the sidebar %+v", r, sidebar.Bounds)
	}
}

func TestActivityYearHeatmapFitsWindowAndTogglesMetric(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
	}{
		{"default", 1180, 780},
		{"minimum", 920, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := seededHeatmapApp(t)
			tester := ui.NewTester(app.activityView, tc.width, tc.height)
			tester.Frame()

			grid, ok := tester.AccessByRole(ui.RoleGroup, "Yearly activity heatmap, last 12 months")
			if !ok {
				t.Fatalf("yearly heatmap not found: %v", tester.Texts())
			}
			withinWindow(t, "yearly heatmap", grid.Bounds, tc.width, tc.height)
			if !tester.HasText("Last 12 months") {
				t.Fatalf("yearly heatmap title missing: %v", tester.Texts())
			}
			if _, ok := tester.AccessByRole(ui.RoleRadioGroup, "Yearly activity metric"); !ok {
				t.Fatalf("yearly metric toggle missing: %v", tester.AccessAll())
			}
			today := weeksLastCell(t, app)
			tip := heatmapCellTooltip(today)
			found := false
			for _, info := range tester.AccessAll() {
				if info.Name == tip || info.Description == tip {
					found = true
					break
				}
			}
			if !found {
				t.Fatalf("today's tooltip %q is not exposed on Activity", tip)
			}

			if err := tester.Click("Tokens"); err != nil {
				t.Fatalf("clicking Tokens on Activity: %v", err)
			}
			tester.Frame()
			if got := app.heatmapMetric.Peek(); got != heatmapMetricTokens {
				t.Fatalf("metric after clicking Tokens = %d, want tokens", got)
			}
			if untracked := tester.Untracked(); len(untracked) > 0 {
				t.Errorf("Activity heatmap left untracked reads: %v", untracked)
			}
		})
	}
}

func TestActivityYearHeatmapOfflinePlaceholder(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleGroup, "Yearly activity heatmap, last 12 months"); ok {
		t.Fatal("offline Activity page should not render a heatmap grid")
	}
	if !tester.HasText("Connect to a backend to see a year of activity.") {
		t.Fatalf("offline heatmap placeholder missing: %v", tester.Texts())
	}
}

func findHeatCell(t *testing.T, app *desktopApp, day time.Time) heatCell {
	t.Helper()
	key := day.Format("2006-01-02")
	for _, week := range app.activityHeatmap.Peek().Weeks {
		for _, cell := range week.Cells {
			if !cell.Future && cell.Date.Format("2006-01-02") == key {
				return cell
			}
		}
	}
	t.Fatalf("heatmap cell for %s not found", key)
	return heatCell{}
}

func querySpanDays(t *testing.T, rawQuery string) float64 {
	t.Helper()
	q, err := url.ParseQuery(rawQuery)
	if err != nil {
		t.Fatalf("parse query %q: %v", rawQuery, err)
	}
	from, err1 := strconv.ParseInt(q.Get("from"), 10, 64)
	to, err2 := strconv.ParseInt(q.Get("to"), 10, 64)
	if err1 != nil || err2 != nil {
		t.Fatalf("query %q missing numeric from/to", rawQuery)
	}
	return float64(to-from) / (24 * 60 * 60 * 1000)
}

// writeHeatmapTestSeries answers a token-stats request with continuous day
// buckets from the requested from day through today, like the real backend.
func writeHeatmapTestSeries(t *testing.T, w http.ResponseWriter, r *http.Request, days map[string]heatmapDayTotals) {
	t.Helper()
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		t.Errorf("parse query: %v", err)
		return
	}
	from, err := strconv.ParseInt(q.Get("from"), 10, 64)
	if err != nil {
		t.Errorf("parse from: %v", err)
		return
	}
	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	start := time.UnixMilli(from).In(time.Local)
	start = time.Date(start.Year(), start.Month(), start.Day(), 0, 0, 0, 0, time.Local)
	var buckets []logs.TokenBucket
	for day := start; !day.After(today); day = day.AddDate(0, 0, 1) {
		totals := days[day.Format("2006-01-02")]
		buckets = append(buckets, logs.TokenBucket{
			Start: day.UnixMilli(), End: day.AddDate(0, 0, 1).UnixMilli(),
			Tasks: totals.Tasks, Total: totals.Tokens,
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(logs.TokenSeries{
		Granularity: logs.GranularityDay,
		TZ:          "Local",
		From:        start.UnixMilli(),
		To:          today.UnixMilli(),
		Groups:      []logs.TokenGroup{{Key: "(all)", Buckets: buckets}},
	})
}

func TestLoadHeatmapAsyncCachesHistoryAndFetchesOnlyRecentDays(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	var queries []string
	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	fail := false
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/activity/token-stats" {
			http.NotFound(w, r)
			return
		}
		queries = append(queries, r.URL.RawQuery)
		if fail {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		writeHeatmapTestSeries(t, w, r, map[string]heatmapDayTotals{
			today.Format("2006-01-02"): {Tasks: 2, Tokens: 1200},
		})
	}))
	defer server.Close()

	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	done := make(chan func(), 4)
	app.uiPost = func(fn func()) { done <- fn }
	runPosted := func() {
		t.Helper()
		select {
		case fn := <-done:
			fn()
		case <-time.After(5 * time.Second):
			t.Fatal("heatmap load did not finish")
		}
	}
	app.loadHeatmapAsync()
	runPosted()

	state := app.activityHeatmap.Peek()
	if !state.Loaded || state.Failed || len(state.Weeks) != yearlyHeatmapWeeks {
		t.Fatalf("heatmap state = loaded %v failed %v weeks %d", state.Loaded, state.Failed, len(state.Weeks))
	}
	if len(queries) != 1 {
		t.Fatalf("token-stats queries = %d, want 1", len(queries))
	}
	if !strings.Contains(queries[0], "granularity=day") || querySpanDays(t, queries[0]) < 350 {
		t.Fatalf("first token-stats query = %q, want a full year", queries[0])
	}
	if got := weeksLastCell(t, app); got.Tasks != 2 || got.Tokens != 1200 {
		t.Fatalf("today's loaded cell = %+v, want 2 tasks and 1200 tokens", got)
	}

	cache := readHeatmapCache(heatmapCachePath())
	if len(cache.Days) == 0 || cache.CoveredTo != today.Format("2006-01-02") {
		t.Fatalf("heatmap cache = %+v, want history saved through today", cache)
	}
	if got := cache.Days[today.Format("2006-01-02")]; got.Tasks != 2 || got.Tokens != 1200 {
		t.Fatalf("cached today = %+v, want 2 tasks and 1200 tokens", got)
	}

	// A normal refresh reads the cache and asks only for the days since
	// the cache's last covered day.
	app.loadHeatmapAsync()
	runPosted()
	if len(queries) != 2 {
		t.Fatalf("token-stats queries = %d, want 2", len(queries))
	}
	if span := querySpanDays(t, queries[1]); span > 7 {
		t.Fatalf("cached refresh query = %q spans %.1f days, want only recent days", queries[1], span)
	}

	// A failed refresh keeps the grid that is already on screen.
	fail = true
	app.loadHeatmapAsync()
	runPosted()
	state = app.activityHeatmap.Peek()
	if !state.Loaded || len(state.Weeks) != yearlyHeatmapWeeks {
		t.Fatalf("failed refresh dropped loaded heatmap: loaded=%v weeks=%d", state.Loaded, len(state.Weeks))
	}

	// A fresh app with the same cache renders it before the request and
	// keeps it when the backend is unavailable.
	cachedApp := newDesktopApp(profile)
	t.Cleanup(cachedApp.cancel)
	cachedApp.client = desktopclient.NewClient(server.URL, "", server.Client())
	cachedDone := make(chan func(), 1)
	cachedApp.uiPost = func(fn func()) { cachedDone <- fn }
	cachedApp.loadHeatmapAsync()
	if got := cachedApp.activityHeatmap.Peek(); !got.Loaded {
		t.Fatal("cached history was not rendered immediately")
	}
	select {
	case fn := <-cachedDone:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("cached heatmap load did not finish")
	}
	if got := cachedApp.activityHeatmap.Peek(); !got.Loaded || len(got.Weeks) != yearlyHeatmapWeeks {
		t.Fatalf("cache load state = loaded %v failed %v, want cached grid kept", got.Loaded, got.Failed)
	}
}

func TestLoadHeatmapAsyncFirstFailureWithoutCache(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	done := make(chan func(), 1)
	app.uiPost = func(fn func()) { done <- fn }
	app.loadHeatmapAsync()
	select {
	case fn := <-done:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("failed heatmap load did not finish")
	}
	if got := app.activityHeatmap.Peek(); !got.Failed || got.Loaded {
		t.Fatalf("failed first load state = %+v, want Failed without Loaded", got)
	}
}

func TestHeatmapCacheReusesHistoricalDays(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	now := time.Now().In(time.Local)
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
	yesterday := today.AddDate(0, 0, -1)
	oldDay := today.AddDate(0, 0, -10)
	requiredFrom := heatmapFirstDay(now, time.Local, yearlyHeatmapWeeks)
	if err := writeHeatmapCache(heatmapCachePath(), heatmapCache{
		TZ:          "Local",
		CoveredFrom: requiredFrom.Format("2006-01-02"),
		CoveredTo:   yesterday.Format("2006-01-02"),
		Days: map[string]heatmapDayTotals{
			oldDay.Format("2006-01-02"): {Tasks: 5, Tokens: 500},
		},
	}); err != nil {
		t.Fatal(err)
	}
	var lastQuery string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastQuery = r.URL.RawQuery
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(logs.TokenSeries{
			TZ: "Local",
			Groups: []logs.TokenGroup{{
				Key: "(all)",
				Buckets: []logs.TokenBucket{
					{Start: yesterday.UnixMilli(), Tasks: 0, Total: 0},
					{Start: today.UnixMilli(), Tasks: 2, Total: 1200},
				},
			}},
		})
	}))
	defer server.Close()
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	done := make(chan func(), 1)
	app.uiPost = func(fn func()) { done <- fn }
	app.loadHeatmapAsync()
	select {
	case fn := <-done:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("heatmap load did not finish")
	}
	if span := querySpanDays(t, lastQuery); span > 7 {
		t.Fatalf("query %q spans %.1f days, want only days since the cached last day", lastQuery, span)
	}
	if got := findHeatCell(t, app, oldDay); got.Tasks != 5 || got.Tokens != 500 {
		t.Fatalf("historical day = %+v, want the cached 5 tasks and 500 tokens", got)
	}
	if got := findHeatCell(t, app, today); got.Tasks != 2 || got.Tokens != 1200 {
		t.Fatalf("today = %+v, want 2 tasks and 1200 tokens", got)
	}
	if got := findHeatCell(t, app, yesterday); got.Tasks != 0 || got.Tokens != 0 {
		t.Fatalf("yesterday = %+v, want refreshed to zero", got)
	}
	cache := readHeatmapCache(heatmapCachePath())
	if cache.Days[oldDay.Format("2006-01-02")].Tasks != 5 || cache.Days[today.Format("2006-01-02")].Tasks != 2 {
		t.Fatalf("merged cache lost history: %+v", cache.Days)
	}
	if cache.CoveredTo != today.Format("2006-01-02") {
		t.Fatalf("cache covered_to = %q, want today", cache.CoveredTo)
	}
}

func heatmapTestAccessByName(t *testing.T, tester *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	for _, info := range tester.AccessAll() {
		if info.Name == name && info.Bounds.W > 0 && info.Bounds.H > 0 {
			return info
		}
	}
	t.Fatalf("no visible element named %q", name)
	return ui.AccessInfo{}
}

func TestHeatmapHoverShowsReadoutImmediately(t *testing.T) {
	app := seededHeatmapApp(t)
	todayCell := weeksLastCell(t, app)
	fullTip := heatmapCellTooltip(todayCell)
	compact := heatmapCellHoverCompact(todayCell)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if tester.HasText(compact) {
		t.Fatalf("sidebar shows hover text before the pointer is over a cell: %v", tester.Texts())
	}
	info := heatmapTestAccessByName(t, tester, fullTip)
	tester.MoveTo(info.Bounds.Center())
	tester.Frame()
	if !tester.HasText(compact) {
		t.Fatalf("sidebar hover readout missing %q: %v", compact, tester.Texts())
	}
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleTooltip, fullTip); !ok {
		t.Fatalf("native tooltip %q did not appear over the cell", fullTip)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("heatmap hover left untracked reads: %v", untracked)
	}

	app2 := seededHeatmapApp(t)
	tester2 := ui.NewTester(app2.activityView, 1180, 780)
	tester2.Frame()
	info2 := heatmapTestAccessByName(t, tester2, fullTip)
	tester2.MoveTo(info2.Bounds.Center())
	tester2.Frame()
	if !tester2.HasText(fullTip) {
		t.Fatalf("Activity hover readout missing %q: %v", fullTip, tester2.Texts())
	}
	if untracked := tester2.Untracked(); len(untracked) > 0 {
		t.Errorf("Activity heatmap hover left untracked reads: %v", untracked)
	}
}

func TestYearlyHeatmapCellSizesFillAvailableWidth(t *testing.T) {
	for _, tc := range []struct {
		window   float32
		wantCell float32
		wantGap  float32
		wantFits bool
	}{
		{920, 8, 2, true},
		{1000, 10, 2, true},
		{1180, 13, 2, true},
		{1440, 18, 2, true},
		{1724, 18, 2, true},
	} {
		cell, gap := yearlyHeatmapCellSizes(tc.window)
		if cell != tc.wantCell || gap != tc.wantGap {
			t.Errorf("yearlyHeatmapCellSizes(%.0f) = %.0f/%.0f, want %.0f/%.0f", tc.window, cell, gap, tc.wantCell, tc.wantGap)
		}
		const sideChrome = 360
		gridWidth := float32(yearlyHeatmapWeeks)*cell + float32(yearlyHeatmapWeeks-1)*gap
		if tc.wantFits && gridWidth > tc.window-sideChrome {
			t.Errorf("yearly grid at window %.0f is %.0f wide, overflows the %.0f available", tc.window, gridWidth, tc.window-sideChrome)
		}
	}
}

func TestYearlyHeatmapFillsCardAndResizes(t *testing.T) {
	app := seededHeatmapApp(t)
	app.nav.Set("activity")
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()
	grid, ok := tester.AccessByRole(ui.RoleGroup, "Yearly activity heatmap, last 12 months")
	if !ok {
		t.Fatalf("yearly heatmap not found: %v", tester.Texts())
	}
	// The grid fills the heatmap card rather than stopping at its old
	// fixed 528 DIP width; at 1180 DIP the cells grow to 13 DIP.
	const wantCardInner float32 = width - (2*layoutGap + mainSidebarWidth + layoutGap + 4*heatmapCardRim + 2*activityHeatmapPadX + 2*activityHeatmapCardPadX)
	if diff := grid.Bounds.W - wantCardInner; diff < -0.75 || diff > 0.75 {
		t.Fatalf("yearly heatmap width = %.1f, want the full card inner width %.1f at %d DIP window", grid.Bounds.W, wantCardInner, width)
	}
	withinWindow(t, "yearly heatmap", grid.Bounds, width, height)
	// The cells themselves must be 13 DIP, not just a stretched container.
	today := weeksLastCell(t, app)
	tip := heatmapCellTooltip(today)
	cellWidths := map[float32]bool{}
	for _, info := range tester.AccessAll() {
		if info.Name == tip && info.Bounds.W > 0 {
			cellWidths[info.Bounds.W] = true
		}
	}
	if !cellWidths[13] {
		t.Fatalf("yearly cells at 1180 DIP are not 13 DIP wide: widths=%v", cellWidths)
	}

	tester.Resize(1440, 900)
	tester.Frame()
	grid2, ok := tester.AccessByRole(ui.RoleGroup, "Yearly activity heatmap, last 12 months")
	if !ok {
		t.Fatalf("yearly heatmap missing after resize: %v", tester.Texts())
	}
	const wantCardInner2 float32 = 1440 - (2*layoutGap + mainSidebarWidth + layoutGap + 4*heatmapCardRim + 2*activityHeatmapPadX + 2*activityHeatmapCardPadX)
	if diff := grid2.Bounds.W - wantCardInner2; diff < -0.75 || diff > 0.75 {
		t.Fatalf("resized heatmap width = %.1f, want the full card inner width %.1f at 1440 DIP window", grid2.Bounds.W, wantCardInner2)
	}
	withinWindow(t, "resized yearly heatmap", grid2.Bounds, 1440, 900)
	cellWidths = map[float32]bool{}
	for _, info := range tester.AccessAll() {
		if info.Name == tip && info.Bounds.W > 0 {
			cellWidths[info.Bounds.W] = true
		}
	}
	if !cellWidths[18] {
		t.Fatalf("yearly cells after resize are not 18 DIP wide: widths=%v", cellWidths)
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("heatmap resize left untracked reads: %v", untracked)
	}
}
