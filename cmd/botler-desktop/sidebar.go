package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// sidebarProjectMin is the fewest project shortcuts kept visible before
// the stack scrolls; sidebarProjectLimit and friends are replaced by the
// window-height-aware count in sidebarVisibleProjectCount.
const sidebarProjectMin = 3

// Sidebar layout heights used to decide how many project shortcuts fit:
// the fixed chrome around the scrolling stack and the measured heights of
// the navigation, Recent activity and Last 7 days blocks at the default
// text scale. The layout tests pin the resulting counts at the default,
// tall and minimum windows.
const (
	sidebarProjectRowHeight = 30.0
	sidebarProjectsOverhead = 42.0 // section header, padding and gap
	sidebarChromeTop        = 53.0 // title bar, row padding and card rim above the stack
	sidebarChromeBottom     = 9.0  // row padding and card rim below the card
	sidebarStatusBarHeight  = 24.0
	sidebarFooterHeight     = 40.0  // Settings row and its padding
	sidebarStackFixedHeight = 507.0 // navigation, Recent activity and Last 7 days
)

// sidebarWeekDays is the rolling window of the Last 7 days block, ending
// on today instead of the calendar week so a Monday still shows seven days.
const sidebarWeekDays = 7

// sidebarBarMaxHeight is the tallest day bar in the Last 7 days chart.
const sidebarBarMaxHeight float32 = 34

var (
	sidebarScrollStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	// sidebarStackStyle fills at least the scroll viewport so the elastic
	// gap pushes the activity blocks to the bottom on tall windows.
	sidebarStackStyle   = s.Of(s.Width(s.Fill), s.MinHeight(s.Fill), s.NoShrink(true))
	sidebarElasticStyle = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	// sidebarNavStyle lets the navigation keep its natural height inside
	// the scrolling stack instead of scrolling on its own.
	sidebarNavStyle = s.Of(s.Width(s.Fill), s.NoShrink(true), s.Background(s.Transparent), s.Padding(6, 8), s.Overflow(s.Visible))

	sidebarSectionStyle = s.Of(s.Width(s.Fill), s.Gap(4), s.Padding(8, 16, 6, 16),
		s.BorderWidth(1, 0, 0, 0), s.BorderColor(tokens.Divider), s.NoShrink(true))
	sidebarSectionHeadStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true))

	sidebarLinkStyle = s.Of(s.Padding(2, 6), s.Radius(5), s.Background(s.Transparent), s.BorderWidth(0),
		s.Hover(s.Background(tokens.SurfaceHover)), s.Pressed(s.Background(tokens.SurfacePressed)), motionColors)
	sidebarLinkTextStyle = s.Of(rem(11), s.FontWeight(s.Medium), s.TextColor(tokens.Accent), s.SingleLine(true))

	sidebarProjectItemStyle = s.Of(s.Width(s.Fill), s.Height(30), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(9),
		s.Padding(0, 6), s.Radius(6), s.Background(s.Transparent), s.BorderWidth(0),
		s.Hover(s.Background(tokens.SurfaceHover)), s.Pressed(s.Background(tokens.SurfacePressed)), motionColors)
	sidebarProjectBadgeStyle = s.Of(s.Width(22), s.Height(22), s.Radius(6), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true))

	sidebarWeekTotalStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5), s.NoShrink(true))
	sidebarWeekBarsStyle  = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Justify(s.SpaceBetween), s.Align(s.End), s.NoShrink(true))
	sidebarBarStyle       = s.Of(s.Width(26), s.Direction(s.Vertical), s.Align(s.Center), s.Gap(4), s.Padding(0),
		s.Background(s.Transparent), s.BorderWidth(0), s.NoShrink(true),
		s.Hover(s.Background(tokens.SurfaceHover)), motionColors)
	sidebarDayDetailStyle = s.Of(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Padding(5, 6), s.Radius(7),
		s.Background(tokens.AccentSoft), s.NoShrink(true))
)

// sidebarProjectsView lists data projects directly under the navigation:
// a click opens the project in the Data page and View all goes to the
// project library, so the sidebar doubles as a shortcut to frequent data.
func (a *desktopApp) sidebarProjectsView() {
	size := ui.Current().Size()
	ui.Show(func() bool { return len(a.projects.Get()) > 0 }, func() {
		ui.DynamicOn(func() string {
			projects := a.projects.Get()
			limit := sidebarVisibleProjectCount(len(projects), size.Get().Height, a.showStatusBar.Get())
			return fmt.Sprintf("%d\x00%s\x00%s\x00%s", limit, sidebarProjectsKey(projects), a.nav.Get(), a.activeProject.Get())
		}, func(key string) {
			projects := a.projects.Peek()
			limit := len(projects)
			if parts := strings.SplitN(key, "\x00", 2); len(parts) > 0 {
				if n, err := strconv.Atoi(parts[0]); err == nil {
					limit = n
				}
			}
			shown := projects
			if limit >= 0 && len(shown) > limit {
				shown = shown[:limit]
			}
			ui.Column().Style(sidebarSectionStyle).Children(func() {
				ui.Row().Style(sidebarSectionHeadStyle).Children(func() {
					ui.Text("Data projects").Style(heatmapCaptionStyle)
					ui.ButtonBase().Label("View all data projects").Tooltip("View all data projects").
						Style(sidebarLinkStyle).OnClick(func() {
						a.activeProject.Set("")
						if a.nav.Peek() != "data" {
							a.nav.Set("data")
						}
					}).Children(func() {
						ui.Text("View all ›").Style(sidebarLinkTextStyle, s.SingleLine(true))
					})
				})
				for _, project := range shown {
					project := project
					lane := projectLane(project.ID)
					active := a.nav.Peek() == "data" && a.activeProject.Peek() == project.ID
					row := ui.ButtonBase().Label(project.Name).Tooltip(project.Name).Style(sidebarProjectItemStyle).
						OnClick(func() { a.openSidebarProject(project) })
					if active {
						row.Style(s.Background(tokens.AccentSoft))
					}
					nameStyle := s.Of(rem(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0), s.TextColor(tokens.Text))
					if active {
						nameStyle = s.Of(rem(13), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							s.TextColor(tokens.Accent), s.FontWeight(s.Medium))
					}
					row.Children(func() {
						ui.Box().Style(sidebarProjectBadgeStyle, s.Background(lane.face)).Children(func() {
							if project.Icon != "" {
								ui.Text(project.Icon).Style(rem(13))
							} else {
								ui.Icon(icons.grid).Style(s.Width(13), s.Height(13), s.TextColor(lane.text))
							}
						})
						ui.Text(project.Name).Style(nameStyle)
						ui.Icon(icons.chevronRight).Style(s.Width(12), s.Height(12), s.TextColor(tokens.TextFaint), s.NoShrink(true))
					})
				}
			})
		})
	})
}

// sidebarProjectsKey changes whenever the shortcut rows' content changes,
// so the sidebar list remakes itself after a projects.json reload.
func sidebarProjectsKey(projects []homeProject) string {
	key := ""
	for _, project := range projects {
		key += project.ID + "\x00" + project.Name + "\x00" + project.Icon + "\x00"
	}
	return key
}

// sidebarVisibleProjectCount picks how many project shortcuts fit in the
// sidebar at the given window height: tall windows show the whole list,
// while shorter ones cap it so Recent activity and Last 7 days stay above
// the fold and the rest remain under View all.
func sidebarVisibleProjectCount(total int, windowHeight float32, statusBar bool) int {
	if total <= 0 {
		return 0
	}
	available := windowHeight - sidebarChromeTop - sidebarChromeBottom - sidebarFooterHeight
	if statusBar {
		available -= sidebarStatusBarHeight
	}
	rows := int((available - sidebarStackFixedHeight - sidebarProjectsOverhead) / sidebarProjectRowHeight)
	if rows < sidebarProjectMin {
		rows = sidebarProjectMin
	}
	if rows > total {
		rows = total
	}
	return rows
}

// openSidebarProject opens a project shortcut. External links open in the
// browser; local projects switch to the Data page and load the project,
// leaving the Data home showing a load error if the project has no page.
func (a *desktopApp) openSidebarProject(project homeProject) {
	if project.URL != "" {
		_ = mygo.Shell.OpenExternal(project.URL)
		return
	}
	a.activeProject.Set("")
	if a.nav.Peek() != "data" {
		a.sidebarProjectNav = true
		a.nav.Set("data")
	}
	a.openProject(project)
}

// sidebarWeekView is the Last 7 days block under Recent activity: the
// rolling week's total in the chosen metric, seven bars that pick a day,
// and the selected day's exact readout. It stays hidden while the heatmap
// is unavailable so the placeholder above is not repeated.
func (a *desktopApp) sidebarWeekView() {
	ui.Show(func() bool {
		return a.isOnline() && a.activityHeatmap.Get().Loaded
	}, func() {
		ui.DynamicOn(func() string {
			return fmt.Sprintf("%d\x00%d\x00%s", a.activityHeatmapRev.Get(), a.heatmapMetric.Get(), a.sidebarDay.Get())
		}, func(_ string) {
			state := a.activityHeatmap.Peek()
			days := lastHeatDays(state.Weeks, sidebarWeekDays)
			if len(days) == 0 {
				return
			}
			metric := a.heatmapMetric.Peek()
			selected, ok := sidebarSelectedDay(state.Weeks, a.sidebarDay.Peek())
			selectedKey := ""
			if ok {
				selectedKey = sidebarDayKey(selected.Date)
			}
			value, unit := sidebarWeekTotal(days, metric)
			maxValue := 0
			for _, day := range days {
				if v := heatmapMetricValue(day, metric); v > maxValue {
					maxValue = v
				}
			}
			ui.Column().Style(sidebarSectionStyle).Children(func() {
				ui.Row().Style(sidebarSectionHeadStyle).Children(func() {
					ui.Text("Last 7 days").Style(heatmapCaptionStyle)
					ui.Text(sidebarWeekRangeLabel(days)).Style(rem(10), s.TextColor(tokens.TextFaint), s.SingleLine(true), s.NoShrink(true))
				})
				ui.Row().Style(sidebarWeekTotalStyle).Children(func() {
					ui.Text(value).Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text), s.SingleLine(true))
					ui.Text(unit).Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
				})
				ui.Row().Style(sidebarWeekBarsStyle).Children(func() {
					for _, day := range days {
						day := day
						chosen := sidebarDayKey(day.Date) == selectedKey
						label := heatmapCellTooltip(day)
						if chosen {
							label += " · selected"
						}
						labelStyle := s.Of(rem(10), s.TextColor(tokens.TextMuted))
						if chosen {
							labelStyle = s.Of(rem(10), s.FontWeight(s.Semibold), s.TextColor(tokens.Accent))
						}
						bar := ui.Box().Focusable().Role(ui.RoleButton).Label(label).Tooltip(label).
							Style(sidebarBarStyle).OnClick(func() { a.selectSidebarDay(day) })
						bar.Children(func() {
							ui.Text(sidebarBarValue(day, metric)).Style(labelStyle)
							ui.Box().Style(s.Width(15), s.NoShrink(true), s.Radius(4),
								s.Height(sidebarBarHeight(day, metric, maxValue)),
								s.Background(sidebarBarFill(day, metric, chosen)))
							ui.Text(sidebarWeekdayLetter(day.Date)).Style(labelStyle)
						})
					}
				})
				detail := "No day selected"
				if ok {
					detail = sidebarDayDetailText(selected)
				}
				ui.Box().Style(sidebarDayDetailStyle).Children(func() {
					ui.Text(detail).Style(rem(11), s.TextColor(tokens.Text), s.SingleLine(true))
				})
			})
		})
	})
}

// selectSidebarDay chooses a day cell from either the recent activity grid
// or a Last 7 days bar.
func (a *desktopApp) selectSidebarDay(cell heatCell) {
	if cell.Future || cell.Date.IsZero() {
		return
	}
	a.sidebarDay.Set(sidebarDayKey(cell.Date))
}

func sidebarDayKey(t time.Time) string {
	return t.Format("2006-01-02")
}

// sidebarHeatCells indexes the loaded grid's past days by date key.
func sidebarHeatCells(weeks []heatWeek) map[string]heatCell {
	cells := make(map[string]heatCell)
	for _, week := range weeks {
		for _, cell := range week.Cells {
			if cell.Future || cell.Date.IsZero() {
				continue
			}
			cells[sidebarDayKey(cell.Date)] = cell
		}
	}
	return cells
}

// lastHeatDays returns the n calendar days ending at the newest past day
// in weeks, oldest first. Days missing from the grid carry no activity.
func lastHeatDays(weeks []heatWeek, n int) []heatCell {
	if n <= 0 {
		return nil
	}
	cells := sidebarHeatCells(weeks)
	var end time.Time
	for _, cell := range cells {
		if end.IsZero() || cell.Date.After(end) {
			end = cell.Date
		}
	}
	if end.IsZero() {
		return nil
	}
	days := make([]heatCell, n)
	for i := 0; i < n; i++ {
		date := end.AddDate(0, 0, -(n - 1 - i))
		if cell, ok := cells[sidebarDayKey(date)]; ok {
			days[i] = cell
		} else {
			days[i] = heatCell{Date: date}
		}
	}
	return days
}

// sidebarSelectedDay resolves the chosen day in the loaded grid, falling
// back to its newest past day when nothing or a day outside the grid is
// chosen.
func sidebarSelectedDay(weeks []heatWeek, selected string) (heatCell, bool) {
	cells := sidebarHeatCells(weeks)
	if len(cells) == 0 {
		return heatCell{}, false
	}
	if selected != "" {
		if cell, ok := cells[selected]; ok {
			return cell, true
		}
	}
	var latest heatCell
	for _, cell := range cells {
		if latest.Date.IsZero() || cell.Date.After(latest.Date) {
			latest = cell
		}
	}
	return latest, !latest.Date.IsZero()
}

func heatmapMetricValue(cell heatCell, metric int) int {
	if metric == heatmapMetricTokens {
		return cell.Tokens
	}
	return cell.Tasks
}

// sidebarWeekTotal is the Header-line total of the rolling week in the
// chosen metric, split into the compact number and its unit.
func sidebarWeekTotal(days []heatCell, metric int) (string, string) {
	tasks, tokens := 0, 0
	for _, day := range days {
		tasks += day.Tasks
		tokens += day.Tokens
	}
	if metric == heatmapMetricTokens {
		return formatCompact(tokens), "tokens"
	}
	unit := "task runs"
	if tasks == 1 {
		unit = "task run"
	}
	return formatCompact(tasks), unit
}

func sidebarWeekRangeLabel(days []heatCell) string {
	if len(days) == 0 {
		return ""
	}
	start, end := days[0].Date, days[len(days)-1].Date
	if start.Year() == end.Year() && start.Month() == end.Month() {
		return fmt.Sprintf("%s %d – %d", start.Format("Jan"), start.Day(), end.Day())
	}
	return fmt.Sprintf("%s – %s", start.Format("Jan 2"), end.Format("Jan 2"))
}

func sidebarBarValue(day heatCell, metric int) string {
	return formatCompact(heatmapMetricValue(day, metric))
}

func sidebarWeekdayLetter(t time.Time) string {
	name := t.Weekday().String()
	if name == "" {
		return ""
	}
	return name[:1]
}

func sidebarBarHeight(day heatCell, metric int, maxValue int) float32 {
	value := heatmapMetricValue(day, metric)
	if value <= 0 || maxValue <= 0 {
		return 2
	}
	height := float32(value) * sidebarBarMaxHeight / float32(maxValue)
	if height < 2 {
		return 2
	}
	return height
}

func sidebarBarFill(day heatCell, metric int, chosen bool) s.Color {
	if chosen {
		return tokens.Accent
	}
	if heatmapMetricValue(day, metric) <= 0 {
		return tokens.Heat0
	}
	return tokens.Heat2
}

// sidebarDayDetailText is the selected day's readout under the bars.
func sidebarDayDetailText(cell heatCell) string {
	date := cell.Date.Format("Jan 2")
	if cell.Tasks == 0 && cell.Tokens == 0 {
		return date + " · No activity"
	}
	runs := "task runs"
	if cell.Tasks == 1 {
		runs = "task run"
	}
	return fmt.Sprintf("%s · %s %s · %s tokens", date, formatCompact(cell.Tasks), runs, formatCompact(cell.Tokens))
}
