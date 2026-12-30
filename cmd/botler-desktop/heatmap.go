package main

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/logs"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Heatmap metrics and dimensions. The sidebar shows the most recent 16
// weeks (about four months), which fits its 238 DIP card comfortably; the
// Activity page shows the whole 53-week grid.
const (
	heatmapMetricTasks  = 0
	heatmapMetricTokens = 1

	sidebarHeatmapWeeks = 16
	yearlyHeatmapWeeks  = 53

	heatmapCellSize       float32 = 8
	heatmapCellGap        float32 = 2
	sidebarHeatmapCell    float32 = 10
	sidebarHeatmapCellGap float32 = 2
	yearlyHeatmapMaxCell  float32 = 18

	heatmapWeekdayLabelWidth float32 = 24
	heatmapGridLabelGap      float32 = 6
	activityHeatmapPadX      float32 = 18
	activityHeatmapCardPadX  float32 = 14
	heatmapCardRim           float32 = 1
)

// heatmapState is what the sidebar and Activity heatmaps render. Weeks is
// empty until the first successful load; Loaded distinguishes "no task
// runs yet" from "never loaded", and Failed marks a load that returned
// nothing so the UI can say unavailable instead of drawing a false zero.
type heatmapState struct {
	Weeks  []heatWeek
	Loaded bool
	Failed bool
}

// heatCell is one day of a heatmap. Future days in the current week stay
// blank and carry no tooltip.
type heatCell struct {
	Date   time.Time
	Future bool
	Tasks  int
	Tokens int
}

// heatWeek is a Monday-to-Sunday column of cells. Month is the label shown
// above this column, or "" when it belongs to the previous column's month.
type heatWeek struct {
	Start time.Time
	Cells [7]heatCell
	Month string
}

var (
	sidebarHeatmapStyle = s.Of(s.Width(s.Fill), s.Gap(6), s.Padding(8, 16, 6, 16), s.BorderWidth(1, 0, 0, 0),
		s.BorderColor(tokens.Divider), s.NoShrink(true))
	sidebarHeatmapHead  = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true))
	heatmapCaptionStyle = s.Of(rem(12), s.FontWeight(s.Semibold), s.TextColor(tokens.TextMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))

	heatmapPlaceholderStyle = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center))

	activityHeatmapRowStyle  = s.Of(s.Width(s.Fill), s.Padding(0, activityHeatmapPadX, 2, activityHeatmapPadX), s.NoShrink(true))
	activityHeatmapCardStyle = s.Of(s.Width(s.Fill), s.Gap(8), s.Padding(12, activityHeatmapCardPadX), s.Radius(10),
		s.Background(tokens.Surface), s.BorderWidth(heatmapCardRim), s.BorderColor(tokens.Border))
	activityHeatmapHeadStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.NoShrink(true))

	heatmapLegendStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(4), s.NoShrink(true))
)

// heatmapMetricLegend is the quiet caption pair of the yearly heatmap
// legend and its colors.
func heatmapColor(level int) s.Color {
	switch level {
	case 1:
		return tokens.Heat1
	case 2:
		return tokens.Heat2
	case 3:
		return tokens.Heat3
	case 4:
		return tokens.Heat4
	default:
		return tokens.Heat0
	}
}

// heatmapScale holds the three quartile thresholds of each metric across
// the loaded year, so the five shades spread over what the user actually
// does instead of flattening to one color on busy days.
type heatmapScale struct {
	tasks  [3]int
	tokens [3]int
}

// buildHeatmapScale computes per-metric quartiles from the non-zero days
// of the whole grid. The sidebar shares the yearly scale so the same day
// keeps the same shade in both views.
func buildHeatmapScale(weeks []heatWeek) heatmapScale {
	var tasks, tokens []int
	for _, week := range weeks {
		for _, cell := range week.Cells {
			if cell.Future {
				continue
			}
			if cell.Tasks > 0 {
				tasks = append(tasks, cell.Tasks)
			}
			if cell.Tokens > 0 {
				tokens = append(tokens, cell.Tokens)
			}
		}
	}
	return heatmapScale{tasks: quartileThresholds(tasks), tokens: quartileThresholds(tokens)}
}

func quartileThresholds(values []int) [3]int {
	if len(values) == 0 {
		return [3]int{}
	}
	sort.Ints(values)
	at := func(percent int) int {
		idx := (percent*len(values)+99)/100 - 1
		if idx < 0 {
			idx = 0
		}
		if idx >= len(values) {
			idx = len(values) - 1
		}
		return values[idx]
	}
	return [3]int{at(25), at(50), at(75)}
}

// heatmapLevel maps a day's count to one of the five cell shades. Zero
// stays empty (level 0); the upper quartile is the strongest shade and
// the lower quartile the first tint.
func heatmapLevel(metric, tasks, tokens int, scale heatmapScale) int {
	value := tasks
	thresholds := scale.tasks
	if metric == heatmapMetricTokens {
		value = tokens
		thresholds = scale.tokens
	}
	if value <= 0 {
		return 0
	}
	switch {
	case value >= thresholds[2]:
		return 4
	case value >= thresholds[1]:
		return 3
	case value >= thresholds[0]:
		return 2
	default:
		return 1
	}
}

// heatmapLocation resolves the backend's reported timezone so day cells
// line up with the server-side day files even over a remote connection.
func heatmapLocation(name string) *time.Location {
	if name != "" {
		if loc, err := time.LoadLocation(name); err == nil {
			return loc
		}
	}
	return time.Local
}

// heatmapDaysFromSeries collapses the day buckets of a token series into
// per-date totals keyed by the backend's local date.
func heatmapDaysFromSeries(series logs.TokenSeries, loc *time.Location) map[string]heatmapDayTotals {
	if loc == nil {
		loc = time.Local
	}
	byDay := map[string]heatmapDayTotals{}
	var group *logs.TokenGroup
	for i := range series.Groups {
		if series.Groups[i].Key == "(all)" {
			group = &series.Groups[i]
			break
		}
	}
	if group == nil && len(series.Groups) > 0 {
		group = &series.Groups[0]
	}
	if group != nil {
		for _, bucket := range group.Buckets {
			key := time.UnixMilli(bucket.Start).In(loc).Format("2006-01-02")
			cur := byDay[key]
			cur.Tasks += bucket.Tasks
			cur.Tokens += bucket.Total
			byDay[key] = cur
		}
	}
	return byDay
}

// heatmapFirstDay is the Monday that starts the first of totalWeeks
// columns ending in the current week.
func heatmapFirstDay(now time.Time, loc *time.Location, totalWeeks int) time.Time {
	if loc == nil {
		loc = time.Local
	}
	if totalWeeks <= 0 {
		totalWeeks = yearlyHeatmapWeeks
	}
	nowLocal := now.In(loc)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	dow := (int(today.Weekday()) + 6) % 7 // Monday = 0
	currentWeekStart := today.AddDate(0, 0, -dow)
	return currentWeekStart.AddDate(0, 0, -7*(totalWeeks-1))
}

// buildHeatmapWeeks turns the day buckets of a token series into a
// Monday-first calendar grid ending in the current week.
func buildHeatmapWeeks(series logs.TokenSeries, now time.Time, loc *time.Location, totalWeeks int) []heatWeek {
	if loc == nil {
		loc = time.Local
	}
	return buildHeatmapWeeksFromDays(heatmapDaysFromSeries(series, loc), now, loc, totalWeeks)
}

// buildHeatmapWeeksFromDays lays daily totals onto a Monday-first calendar
// grid ending in the current week. Days after today are marked Future;
// days without an entry stay at zero.
func buildHeatmapWeeksFromDays(byDay map[string]heatmapDayTotals, now time.Time, loc *time.Location, totalWeeks int) []heatWeek {
	if loc == nil {
		loc = time.Local
	}
	if totalWeeks <= 0 {
		totalWeeks = yearlyHeatmapWeeks
	}
	nowLocal := now.In(loc)
	today := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	firstWeekStart := heatmapFirstDay(now, loc, totalWeeks)
	weeks := make([]heatWeek, totalWeeks)
	for w := 0; w < totalWeeks; w++ {
		start := firstWeekStart.AddDate(0, 0, 7*w)
		week := heatWeek{Start: start}
		for d := 0; d < 7; d++ {
			day := start.AddDate(0, 0, d)
			cell := heatCell{Date: day}
			if day.After(today) {
				cell.Future = true
			} else if got, ok := byDay[day.Format("2006-01-02")]; ok {
				cell.Tasks = got.Tasks
				cell.Tokens = got.Tokens
			}
			week.Cells[d] = cell
		}
		weeks[w] = week
	}
	heatmapMonthLabels(weeks)
	return weeks
}

// heatmapMonthLabels puts a month caption on the column containing the
// first day of a month, dropping captions that would crowd the previous
// one. The first column always gets a caption so the grid starts oriented.
func heatmapMonthLabels(weeks []heatWeek) {
	last := -100
	for i := range weeks {
		label := ""
		for _, cell := range weeks[i].Cells {
			if !cell.Future && cell.Date.Day() == 1 {
				label = cell.Date.Format("Jan")
				break
			}
		}
		if i == 0 && label == "" {
			label = weeks[i].Start.Format("Jan")
		}
		if label == "" || (i > 0 && i-last < 3) {
			continue
		}
		weeks[i].Month = label
		last = i
	}
}

// lastHeatWeeks returns the newest count week columns.
func lastHeatWeeks(weeks []heatWeek, count int) []heatWeek {
	if count <= 0 || len(weeks) <= count {
		return weeks
	}
	return weeks[len(weeks)-count:]
}

// heatmapCellTooltip is the hover text of one day cell.
func heatmapCellTooltip(cell heatCell) string {
	date := cell.Date.Format("Mon, Jan 2, 2006")
	if cell.Tasks == 0 && cell.Tokens == 0 {
		return date + " · No activity"
	}
	runs := "task runs"
	if cell.Tasks == 1 {
		runs = "task run"
	}
	return fmt.Sprintf("%s · %s %s · %s tokens", date,
		formatExactCount(int64(cell.Tasks)), runs, formatExactCount(int64(cell.Tokens)))
}

// heatmapSummary is the one-line total under the yearly heatmap's title.
func heatmapSummary(weeks []heatWeek) string {
	activeDays, tasks, tokens := 0, 0, 0
	for _, week := range weeks {
		for _, cell := range week.Cells {
			if cell.Future {
				continue
			}
			if cell.Tasks > 0 || cell.Tokens > 0 {
				activeDays++
			}
			tasks += cell.Tasks
			tokens += cell.Tokens
		}
	}
	if tasks == 0 && tokens == 0 {
		return "No activity in the last 12 months"
	}
	dayWord := "active days"
	if activeDays == 1 {
		dayWord = "active day"
	}
	runWord := "task runs"
	if tasks == 1 {
		runWord = "task run"
	}
	return fmt.Sprintf("%d %s · %s %s · %s tokens", activeDays, dayWord,
		formatCompact(tasks), runWord, formatCompact(tokens))
}

// heatmapCompactSummary is the sidebar's one-line total when no cell is
// hovered; it has to fit the 16-week column beside the metric switch.
func heatmapCompactSummary(weeks []heatWeek) string {
	tasks, tokens := 0, 0
	for _, week := range weeks {
		for _, cell := range week.Cells {
			if cell.Future {
				continue
			}
			tasks += cell.Tasks
			tokens += cell.Tokens
		}
	}
	if tasks == 0 && tokens == 0 {
		return "No activity in the last 16 weeks"
	}
	runWord := "task runs"
	if tasks == 1 {
		runWord = "task run"
	}
	return fmt.Sprintf("%s %s · %s tokens", formatCompact(tasks), runWord, formatCompact(tokens))
}

// heatmapCellHoverCompact is the short hover readout under the sidebar
// grid: date without the year, compact counts.
func heatmapCellHoverCompact(cell heatCell) string {
	date := cell.Date.Format("Mon, Jan 2")
	if cell.Tasks == 0 && cell.Tokens == 0 {
		return date + " · No activity"
	}
	runs := "task runs"
	if cell.Tasks == 1 {
		runs = "task run"
	}
	return fmt.Sprintf("%s · %s %s · %s tokens", date,
		formatCompact(cell.Tasks), runs, formatCompact(cell.Tokens))
}

// heatmapHover is the day cell the pointer is over. Grid separates the
// sidebar and yearly grids so hovering one does not rewrite the other's
// readout; Key clears only the cell that started the hover.
type heatmapHover struct {
	Grid string
	Key  string
	Cell heatCell
}

const (
	heatmapGridSidebar = "sidebar"
	heatmapGridYear    = "year"
)

func (a *desktopApp) heatmapHoverHandler(grid string) func(heatCell, bool) {
	return func(cell heatCell, in bool) {
		key := grid + "|" + cell.Date.Format("2006-01-02")
		if in {
			a.heatmapHover.Set(heatmapHover{Grid: grid, Key: key, Cell: cell})
			return
		}
		if cur := a.heatmapHover.Peek(); cur.Key == key {
			a.heatmapHover.Set(heatmapHover{})
		}
	}
}

func (a *desktopApp) bumpHeatmapRev() {
	if a.activityHeatmapRev != nil {
		a.activityHeatmapRev.Update(func(v int) int { return v + 1 })
	}
}

// cancelHeatmapLoad stops an in-flight heatmap request and drops its
// result: a newer load or a disconnect supersedes it.
func (a *desktopApp) cancelHeatmapLoad() {
	if a.heatmapCancel != nil {
		a.heatmapCancel()
		a.heatmapCancel = nil
	}
	a.heatmapLoadSeq++
}

// loadHeatmapAsync refreshes the yearly day buckets behind both heatmaps.
// Completed days are immutable, so they live in a local cache: the cache
// renders immediately and the backend is only asked for the days since the
// cache's last covered day (a full year on the first run, a few days on a
// normal refresh). Errors keep any previously loaded grid; a first failure
// marks the state Failed so the sidebar shows an unavailable label instead
// of zeros.
func (a *desktopApp) loadHeatmapAsync() {
	a.cancelHeatmapLoad()
	client := a.client
	seq := a.heatmapLoadSeq
	if client == nil {
		a.activityHeatmap.Set(heatmapState{})
		a.bumpHeatmapRev()
		return
	}
	now := time.Now()
	cachePath := heatmapCachePath()
	cached := readHeatmapCache(cachePath)
	hasCache := len(cached.Days) > 0 && cached.TZ != ""
	loc := time.Local
	if hasCache {
		loc = heatmapLocation(cached.TZ)
		weeks := buildHeatmapWeeksFromDays(cached.Days, now, loc, yearlyHeatmapWeeks)
		a.activityHeatmap.Set(heatmapState{Weeks: weeks, Loaded: true})
		a.bumpHeatmapRev()
	}

	requiredFrom := heatmapFirstDay(now, loc, yearlyHeatmapWeeks)
	requiredKey := requiredFrom.Format("2006-01-02")
	fromDay := requiredFrom
	if hasCache && cached.CoveredFrom != "" && cached.CoveredTo != "" && cached.CoveredFrom <= requiredKey {
		if coveredTo, err := time.ParseInLocation("2006-01-02", cached.CoveredTo, loc); err == nil && coveredTo.After(requiredFrom) {
			fromDay = coveredTo
		}
	}
	from := fromDay.AddDate(0, 0, -2).UnixMilli() // overlap two days to absorb timezone edges
	to := now.UnixMilli()

	ctx, cancel := context.WithCancel(a.rootCtx)
	a.heatmapCancel = cancel
	go func() {
		defer cancel()
		series, err := client.TokenStats(ctx, from, to, logs.GranularityDay)
		if err == nil && hasCache && series.TZ != "" && series.TZ != cached.TZ {
			// The backend's timezone changed: cached date keys no longer
			// line up, so fetch the whole year again in the new zone.
			fullFrom := heatmapFirstDay(now, heatmapLocation(series.TZ), yearlyHeatmapWeeks).AddDate(0, 0, -2).UnixMilli()
			if full, fullErr := client.TokenStats(ctx, fullFrom, to, logs.GranularityDay); fullErr == nil {
				series = full
				cached = heatmapCache{}
				hasCache = false
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			a.postMain(func() {
				if seq != a.heatmapLoadSeq {
					return
				}
				a.heatmapCancel = nil
				if a.activityHeatmap.Peek().Loaded {
					return
				}
				a.activityHeatmap.Set(heatmapState{Failed: true})
				a.bumpHeatmapRev()
			})
			return
		}
		seriesLoc := heatmapLocation(series.TZ)
		days := heatmapDaysFromSeries(series, seriesLoc)
		cacheTZ := series.TZ
		if cacheTZ == "" {
			cacheTZ = time.Local.String()
		}
		merged := cached
		if !hasCache || merged.TZ != cacheTZ || merged.Days == nil {
			merged = heatmapCache{TZ: cacheTZ, Days: map[string]heatmapDayTotals{}}
		}
		firstKey, lastKey := "", ""
		for key, totals := range days {
			merged.Days[key] = totals
			if firstKey == "" || key < firstKey {
				firstKey = key
			}
			if lastKey == "" || key > lastKey {
				lastKey = key
			}
		}
		if firstKey != "" && (merged.CoveredFrom == "" || firstKey < merged.CoveredFrom) {
			merged.CoveredFrom = firstKey
		}
		if lastKey != "" && (merged.CoveredTo == "" || lastKey > merged.CoveredTo) {
			merged.CoveredTo = lastKey
		}
		weeks := buildHeatmapWeeksFromDays(merged.Days, time.Now(), seriesLoc, yearlyHeatmapWeeks)
		_ = writeHeatmapCache(cachePath, merged)
		a.postMain(func() {
			if seq != a.heatmapLoadSeq {
				return
			}
			a.heatmapCancel = nil
			a.activityHeatmap.Set(heatmapState{Weeks: weeks, Loaded: true})
			a.bumpHeatmapRev()
		})
	}()
}

// refreshActivity reloads the Activity page data and the heatmaps, which
// share the day-bucketed endpoint.
func (a *desktopApp) refreshActivity() {
	a.loadHeatmapAsync()
	a.loadActivityAsync()
}

// heatmapOnlinePeek reads the connection state without tracking it, for
// DynamicOn bodies (the key function tracks it and remakes the grid).
func (a *desktopApp) heatmapOnlinePeek() bool {
	state := a.conn.Peek()
	return a.client != nil && (state == "App backend" || state == "External backend")
}

// heatmapMetricToggle is the Tasks / Tokens switch, compact in the
// sidebar and roomy on the Activity page. Both controls bind the same
// signal so the choice is shared.
func heatmapMetricToggle(metric *ui.Signal[int], label string, compact bool) *ui.ChoiceElement {
	seg := ui.Segmented(metric, "Tasks", "Tokens")
	seg.Label(label)
	if compact {
		seg.Style(s.Padding(1), s.Gap(1), rem(11))
		seg.Choice(0).Style(s.Padding(2, 5))
		seg.Choice(1).Style(s.Padding(2, 5))
	} else {
		seg.Style(rem(12))
		seg.Choice(0).Style(s.Padding(3, 9))
		seg.Choice(1).Style(s.Padding(3, 9))
	}
	return seg
}

func heatmapGridHeight(cell, gap float32) float32 {
	return 7*cell + 6*gap
}

// yearlyHeatmapCellSizes picks the cell size of the Activity page's yearly
// grid so its 53 columns fill the card at the current window width. The
// chrome around the grid (sidebar, content card, row/card paddings and the
// weekday label column) is subtracted from the window width; cells stay
// between 8 DIP (the minimum-window size) and 18 DIP (so a very wide window
// does not turn them into huge blocks).
func yearlyHeatmapCellSizes(windowWidth float32) (cell, gap float32) {
	const sideChrome = 2*layoutGap + mainSidebarWidth + layoutGap +
		heatmapCardRim*4 + 2*activityHeatmapPadX + 2*activityHeatmapCardPadX +
		heatmapWeekdayLabelWidth + heatmapGridLabelGap
	gridArea := windowWidth - sideChrome
	gap = heatmapCellGap
	cell = float32(math.Floor(float64((gridArea - gap*float32(yearlyHeatmapWeeks-1)) / float32(yearlyHeatmapWeeks))))
	if cell < heatmapCellSize {
		cell = heatmapCellSize
	}
	if cell > yearlyHeatmapMaxCell {
		cell = yearlyHeatmapMaxCell
	}
	return cell, gap
}

// heatmapCellView draws one cell with its hover tooltip and readout
// callback; future days stay transparent so the current week's column
// reads as unfinished. A selected cell wears an accent ring, and a cell
// with onClick is a button the sidebar uses to pick a day.
func heatmapCellView(cell heatCell, metric int, size float32, scale heatmapScale, hover func(heatCell, bool), selected bool, onClick func(heatCell)) {
	el := ui.Box().Style(s.Width(size), s.Height(size), s.Radius(2), s.NoShrink(true))
	if cell.Future {
		el.Style(s.Background(s.Transparent)).AccessHidden(true)
		return
	}
	el.Style(s.Background(heatmapColor(heatmapLevel(metric, cell.Tasks, cell.Tokens, scale))))
	if selected {
		el.Style(s.BorderWidth(1.5), s.BorderColor(tokens.Accent))
	}
	tip := heatmapCellTooltip(cell)
	el.Label(tip).Tooltip(tip)
	if hover != nil {
		cell := cell
		el.OnHover(func(in bool) { hover(cell, in) })
	}
	if onClick != nil {
		cell := cell
		el.Role(ui.RoleButton).Label(tip).Tooltip(tip).OnClick(func() { onClick(cell) })
	}
}

type heatmapGridOptions struct {
	cell         float32
	gap          float32
	scale        heatmapScale
	hover        func(heatCell, bool)
	showMonths   bool
	showWeekdays bool
	// onSelect, when set, makes each past cell a button choosing its day;
	// selected is the day key ("2006-01-02") that wears the accent ring.
	onSelect func(heatCell)
	selected string
}

func (o heatmapGridOptions) sizes() (cell, gap float32) {
	cell, gap = o.cell, o.gap
	if cell <= 0 {
		cell = heatmapCellSize
	}
	if gap <= 0 {
		gap = heatmapCellGap
	}
	return cell, gap
}

// heatmapGridView renders the week columns. Months and weekday labels are
// shown only on the Activity page; the sidebar keeps just the cells.
type heatmapCellSizes struct{ cell, gap float32 }

func sidebarHeatmapSizes() heatmapCellSizes {
	return heatmapCellSizes{cell: sidebarHeatmapCell, gap: sidebarHeatmapCellGap}
}

// weekdaysOffset is the height of the month caption row plus its gap, so
// the weekday labels sit beside the cell rows rather than beside the
// captions.
const heatmapMonthHeaderHeight float32 = 14
const heatmapMonthHeaderGap float32 = 4

func heatmapGridView(weeks []heatWeek, metric int, opts heatmapGridOptions, label string) {
	if len(weeks) == 0 {
		return
	}
	cellSize, cellGap := opts.sizes()
	pitch := cellSize + cellGap
	gridH := heatmapGridHeight(cellSize, cellGap)
	ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(heatmapGridLabelGap), s.NoShrink(true)).
		Role(ui.RoleGroup).Label(label).Children(func() {
		if opts.showWeekdays {
			offset := float32(0)
			if opts.showMonths {
				offset = heatmapMonthHeaderHeight + heatmapMonthHeaderGap
			}
			weekdayLabels := []struct {
				row  int
				text string
			}{{0, "Mon"}, {2, "Wed"}, {4, "Fri"}}
			ui.Box().Style(s.Width(heatmapWeekdayLabelWidth), s.Height(gridH+offset), s.NoShrink(true)).AccessHidden(true).Children(func() {
				for _, l := range weekdayLabels {
					top := offset + float32(l.row)*pitch - 2
					ui.Text(l.text).Style(s.Position(s.Absolute), s.Left(0), s.Top(top),
						rem(10), s.TextColor(tokens.TextFaint), s.SingleLine(true))
				}
			})
		}
		ui.Column().Style(s.Gap(heatmapMonthHeaderGap), s.NoShrink(true)).Children(func() {
			if opts.showMonths {
				heatmapMonthLabelsView(weeks, cellSize, cellGap)
			}
			ui.Row().Style(s.Direction(s.Horizontal), s.Gap(cellGap), s.NoShrink(true)).Children(func() {
				for _, week := range weeks {
					ui.Column().Style(s.Gap(cellGap), s.NoShrink(true)).Children(func() {
						for _, cell := range week.Cells {
							heatmapCellView(cell, metric, cellSize, opts.scale, opts.hover,
								opts.selected != "" && !cell.Future && sidebarDayKey(cell.Date) == opts.selected, opts.onSelect)
						}
					})
				}
			})
		})
	})
}

// heatmapMonthLabelsView lays month captions over the grid: each run of
// columns belonging to one month occupies a slot whose width matches the
// cell pitch, so the captions stay aligned with their first week.
func heatmapMonthLabelsView(weeks []heatWeek, cellSize, cellGap float32) {
	pitch := cellSize + cellGap
	const headerH = heatmapMonthHeaderHeight
	ui.Row().Style(s.Direction(s.Horizontal), s.Height(headerH), s.NoShrink(true)).Children(func() {
		for i := 0; i < len(weeks); {
			j := i + 1
			for j < len(weeks) && weeks[j].Month == "" {
				j++
			}
			width := float32(j-i) * pitch
			if j == len(weeks) {
				width -= cellGap
			}
			slot := ui.Box().Style(s.Width(width), s.Height(headerH), s.NoShrink(true))
			label := weeks[i].Month
			if label != "" && width >= 24 {
				slot.Children(func() {
					ui.Text(label).Style(rem(10), s.TextColor(tokens.TextFaint), s.SingleLine(true))
				})
			}
			i = j
		}
	})
}

// heatmapLegendView is the Less-to-More shade key of the yearly heatmap.
func heatmapLegendView() {
	ui.Row().Style(heatmapLegendStyle).AccessHidden(true).Children(func() {
		ui.Text("Less").Style(rem(10), s.TextColor(tokens.TextFaint))
		for level := 0; level <= 4; level++ {
			ui.Box().Style(s.Width(heatmapCellSize), s.Height(heatmapCellSize), s.Radius(2),
				s.Background(heatmapColor(level)), s.NoShrink(true))
		}
		ui.Text("More").Style(rem(10), s.TextColor(tokens.TextFaint))
	})
}

// sidebarHeatmapView is the sidebar's fixed recent-activity section: the
// last 16 weeks of task runs or tokens, pinned above Settings.
func (a *desktopApp) sidebarHeatmapView() {
	ui.Column().Style(sidebarHeatmapStyle).Children(func() {
		ui.Row().Style(sidebarHeatmapHead).Children(func() {
			ui.Text("Recent activity").Style(heatmapCaptionStyle).
				Tooltip("Task runs and tokens over the last 16 weeks")
			heatmapMetricToggle(a.heatmapMetric, "Recent activity metric", true)
		})
		ui.DynamicOn(func() string {
			return fmt.Sprintf("%d\x00%d\x00%t\x00%s", a.activityHeatmapRev.Get(), a.heatmapMetric.Get(), a.isOnline(), a.sidebarDay.Get())
		}, func(_ string) {
			state := a.activityHeatmap.Peek()
			metric := a.heatmapMetric.Peek()
			placeholderH := heatmapGridHeight(sidebarHeatmapCell, sidebarHeatmapCellGap) + 4 + 14
			if !a.heatmapOnlinePeek() {
				ui.Box().Style(heatmapPlaceholderStyle, s.Height(placeholderH)).Children(func() {
					ui.Text("Activity unavailable").Style(smallFaintStyle, s.SingleLine(true))
				})
				return
			}
			if !state.Loaded {
				text := "Loading activity…"
				if state.Failed {
					text = "Activity unavailable"
				}
				ui.Box().Style(heatmapPlaceholderStyle, s.Height(placeholderH)).Children(func() {
					ui.Text(text).Style(smallFaintStyle, s.SingleLine(true))
				})
				return
			}
			recent := lastHeatWeeks(state.Weeks, sidebarHeatmapWeeks)
			sizes := sidebarHeatmapSizes()
			selected, _ := sidebarSelectedDay(state.Weeks, a.sidebarDay.Peek())
			ui.Column().Style(s.Gap(4), s.NoShrink(true)).Children(func() {
				heatmapGridView(recent, metric, heatmapGridOptions{
					cell: sizes.cell, gap: sizes.gap,
					scale:    buildHeatmapScale(state.Weeks),
					hover:    a.heatmapHoverHandler(heatmapGridSidebar),
					onSelect: a.selectSidebarDay,
					selected: sidebarDayKey(selected.Date),
				}, "Recent activity heatmap, last 16 weeks")
				ui.Text(func() string {
					if hover := a.heatmapHover.Get(); hover.Grid == heatmapGridSidebar && hover.Key != "" {
						return heatmapCellHoverCompact(hover.Cell)
					}
					return heatmapCompactSummary(recent)
				}).Style(rem(10), s.TextColor(tokens.TextFaint), s.SingleLine(true))
			})
		})
	})
}

// activityHeatmapPanel is the yearly heatmap card at the top of Activity,
// sharing its cells and metric switch with the sidebar.
func (a *desktopApp) activityHeatmapPanel() {
	size := ui.Current().Size()
	ui.Row().Style(activityHeatmapRowStyle).Children(func() {
		ui.Column().Style(activityHeatmapCardStyle).Children(func() {
			ui.DynamicOn(func() string {
				return fmt.Sprintf("%d\x00%d\x00%t\x00%d", a.activityHeatmapRev.Get(), a.heatmapMetric.Get(),
					a.isOnline(), int(size.Get().Width))
			}, func(key string) {
				state := a.activityHeatmap.Peek()
				metric := a.heatmapMetric.Peek()
				online := a.heatmapOnlinePeek()
				windowWidth := float32(0)
				if parts := strings.Split(key, "\x00"); len(parts) == 4 {
					if width, err := strconv.Atoi(parts[3]); err == nil {
						windowWidth = float32(width)
					}
				}
				cellSize, cellGap := yearlyHeatmapCellSizes(windowWidth)
				subtitle := "Activity unavailable"
				placeholder := "Connect to a backend to see a year of activity."
				if online && !state.Loaded {
					if state.Failed {
						placeholder = "Activity could not be loaded."
					} else {
						subtitle = "Loading activity…"
						placeholder = "Loading activity…"
					}
				} else if online && state.Loaded {
					subtitle = heatmapSummary(state.Weeks)
				}
				ui.Row().Style(activityHeatmapHeadStyle).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						ui.Text("Last 12 months").Style(rem(13), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
						ui.Text(func() string {
							if hover := a.heatmapHover.Get(); online && state.Loaded && hover.Grid == heatmapGridYear && hover.Key != "" {
								return heatmapCellTooltip(hover.Cell)
							}
							return subtitle
						}).Style(smallMutedStyle, s.SingleLine(true))
					})
					if online && state.Loaded {
						heatmapLegendView()
					}
					heatmapMetricToggle(a.heatmapMetric, "Yearly activity metric", false)
				})
				if !online || !state.Loaded {
					ui.Box().Style(heatmapPlaceholderStyle, s.Height(heatmapGridHeight(cellSize, cellGap)+18)).Children(func() {
						ui.Text(placeholder).Style(smallMutedStyle)
					})
					return
				}
				heatmapGridView(state.Weeks, metric, heatmapGridOptions{
					cell: cellSize, gap: cellGap,
					scale:      buildHeatmapScale(state.Weeks),
					hover:      a.heatmapHoverHandler(heatmapGridYear),
					showMonths: true, showWeekdays: true,
				}, "Yearly activity heatmap, last 12 months")
			})
		})
	})
}
