package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// activityListDefaultWidth is the left pane's width on first show; the
// divider drags it for the rest of the session without persisting it.
const activityListDefaultWidth float32 = 380

var (
	// activityMarkdownOptions renders task replies as finished Markdown,
	// keeping the line breaks the reply was written with.
	activityMarkdownOptions = markdown.Options{PreserveLineBreaks: true}
	// activityCodeOptions highlights the pretty JSON blocks of tool
	// arguments, details and the raw log, wrapping long lines.
	activityCodeOptions = markdown.Options{PreserveLineBreaks: true, WrapCode: true}

	activityDetailMotion = ui.Animate(&ui.Transition{
		Animation:    ui.Animation{Spring: ui.SpringOptions{Duration: 185 * time.Millisecond}},
		ExitDuration: 95 * time.Millisecond,
		ExitEase:     motionEaseOut,
		Pose:         true,
		Opacity:      true,
	})
	activityDetailEnter = s.Enter(s.Opacity(0), s.Translate(0, 6))
	activityDetailExit  = s.Exit(s.Opacity(0))

	activityPanelMotion = ui.Animate(&ui.Transition{Animation: ui.Animation{Duration: 200 * time.Millisecond, Ease: motionEaseOut}})
	activityPanelEnter  = s.Enter(s.Collapse(true))
	activityPanelExit   = s.Exit(s.Collapse(true))
)

var (
	activitySummaryStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Gap(10), s.Padding(12, 18), s.Wrap(true), s.NoShrink(true))
	activityMetric       = s.Of(s.Grow(1), s.MinWidth(140), s.Padding(12, 14), s.Gap(3), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	activityMetricValue = s.Of(rem(22), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
	activityHealthLine  = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(14), s.Padding(0, 18, 10, 18), s.NoShrink(true))

	activityListPanel = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Padding(10), s.Gap(8))
	activityFilterRow = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true))
	// activityListRowStyle is the row look of the task list: chosen rows
	// take the quiet panel selection color and an accent rim.
	activityListRowStyle = s.Of(s.Width(s.Fill), s.Direction(s.Vertical), s.Align(s.Start), s.Gap(3),
		s.Padding(9, 11), s.Radius(10), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.BorderStrong)),
		s.Checked(s.Background(tokens.PanelSel), s.BorderColor(s.Palette.Accent)), motionColors)

	activityDetailStyle       = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.MinWidth(0), s.MinHeight(0))
	activityDetailEmptyStyle  = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Padding(24))
	activityDetailHeaderStyle = s.Of(s.Width(s.Fill), s.Gap(8), s.Padding(14, 16), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokens.Divider))
	activityTabsStyle = s.Of(s.Width(s.Fill), s.Padding(0, 12), s.NoShrink(true),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(tokens.Divider))
	activityScrollStyle        = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(14, 16))
	activityPaneStyle          = s.Of(s.Width(s.Fill), s.Gap(12))
	activityMetaRowStyle       = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true))
	activityHeaderTitleStyle   = s.Of(rem(13), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.MaxLines(2))
	activitySectionHeaderStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8))
	activitySubLabelStyle      = s.Of(rem(11), s.FontWeight(s.Semibold), s.TextColor(tokens.TextMuted))
	activityUserCardStyle      = s.Of(s.Width(s.Fill), s.Padding(10, 12), s.Gap(4), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	activityEntryStyle = s.Of(s.Width(s.Fill), s.Gap(5), s.Padding(9, 11), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	activityResultBoxStyle = s.Of(s.Width(s.Fill), s.Padding(10, 12), s.Radius(8),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	activityToolTriggerStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(8, 10), s.Radius(8), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border),
		s.Hover(s.Background(s.Palette.SurfaceHover), s.BorderColor(s.Palette.BorderStrong)), motionColors)
	activityToolPanelStyle = s.Of(s.Width(s.Fill), s.Gap(8), s.Padding(2, 10, 10, 10), s.NoShrink(true))
	activityToolDotStyle   = s.Of(s.Width(8), s.Height(8), s.Radius(999), s.NoShrink(true))
	activityCodeTextStyle  = s.Of(rem(12), s.LineHeight(1.45), s.TextColor(tokens.Text))
)

// activityTool is a tool call of the shown log with the key its chip
// keeps in the detail view.
type activityTool struct {
	key  string
	tool logs.ToolCallLog
}

// statusColor names the color of a task status: what went through is
// jade, what failed is rose, what was skipped is ochre, and the rest
// stays muted.
func statusColor(status logs.TaskStatus) s.Color {
	switch status {
	case logs.StatusSuccess, logs.StatusAutoFixed:
		return s.Palette.Success
	case logs.StatusError, logs.StatusValidationFailed:
		return s.Palette.Danger
	case logs.StatusUnknownProject, logs.StatusDuplicate:
		return s.Palette.Warning
	}
	return s.Palette.TextMuted
}

// statusLabel is the human-readable form of a task status.
func statusLabel(status logs.TaskStatus) string {
	switch status {
	case logs.StatusSuccess:
		return "Success"
	case logs.StatusAutoFixed:
		return "Auto-fixed"
	case logs.StatusValidationFailed:
		return "Validation failed"
	case logs.StatusError:
		return "Error"
	case logs.StatusDuplicate:
		return "Duplicate"
	case logs.StatusUnknownProject:
		return "Unknown project"
	case logs.StatusCancelled:
		return "Cancelled"
	case "":
		return "Unknown"
	}
	return strings.ReplaceAll(string(status), "-", " ")
}

// toolLane colors a tool chip by what the tool works on: reads are sky,
// writes and edits ochre, runs jade, schedules violet and memory rose.
// Tools outside that set keep a neutral chip.
func toolLane(name string) (lanePalette, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "read", "history":
		return lanePalettes[0], true
	case "write", "edit":
		return lanePalettes[3], true
	case "run":
		return lanePalettes[1], true
	case "schedule":
		return lanePalettes[4], true
	case "memory":
		return lanePalettes[2], true
	}
	return lanePalette{}, false
}

// activityTools keys the tools of a log for the detail view.
func activityTools(tools []logs.ToolCallLog) []activityTool {
	out := make([]activityTool, 0, len(tools))
	for i, tool := range tools {
		key := tool.ID
		if key == "" {
			key = fmt.Sprintf("%s-%d", tool.Name, i)
		}
		out = append(out, activityTool{key: key, tool: tool})
	}
	return out
}

// activityLogByID finds the log with id in logs.
func activityLogByID(items []logs.TaskLog, id string) (logs.TaskLog, bool) {
	if id == "" {
		return logs.TaskLog{}, false
	}
	for _, item := range items {
		if item.ID == id {
			return item, true
		}
	}
	return logs.TaskLog{}, false
}

// activityProjects returns the data projects a log ran against, falling
// back to the legacy singular project field.
func activityProjects(item logs.TaskLog) []string {
	if len(item.Projects) > 0 {
		return item.Projects
	}
	if item.Project != nil && *item.Project != "" {
		return []string{*item.Project}
	}
	return nil
}

func (a *desktopApp) bumpActivityLogsRev() {
	if a.activityLogsRev != nil {
		a.activityLogsRev.Update(func(v int) int { return v + 1 })
	}
}

// cancelActivityLoad stops an in-flight activity refresh and drops its
// result: a newer refresh, a disconnect, or leaving the backend offline
// supersedes it.
func (a *desktopApp) cancelActivityLoad() {
	if a.activityCancel != nil {
		a.activityCancel()
		a.activityCancel = nil
	}
	a.activityLoadSeq++
	if a.activityLoading != nil {
		a.activityLoading.Set(false)
	}
}

func (a *desktopApp) bumpActivityDetailRev() {
	if a.activityDetailRev != nil {
		a.activityDetailRev.Update(func(v int) int { return v + 1 })
	}
}

// cancelActivityDetailLoad stops an in-flight full-log request and drops its
// result.
func (a *desktopApp) cancelActivityDetailLoad() {
	if a.activityDetailCancel != nil {
		a.activityDetailCancel()
		a.activityDetailCancel = nil
	}
	a.activityDetailSeq++
	if a.activityDetailLoading != nil {
		a.activityDetailLoading.Set(false)
	}
}

// clearActivityDetail drops the selected full log (disconnect or empty list).
func (a *desktopApp) clearActivityDetail() {
	a.cancelActivityDetailLoad()
	a.activityDetail.Set(logs.TaskLog{})
	a.activityDetailError.Set("")
	a.bumpActivityDetailRev()
}

// loadActivityDetailAsync fetches the full log of the selected task. The
// activity list only carries lightweight entries, so the heavy fields
// (reply, tools, conversation, prompts) are loaded when a row is chosen.
func (a *desktopApp) loadActivityDetailAsync(id string) {
	id = strings.TrimSpace(id)
	if id == "" {
		a.cancelActivityDetailLoad()
		a.activityDetail.Set(logs.TaskLog{})
		a.activityDetailError.Set("")
		a.bumpActivityDetailRev()
		return
	}
	if !a.activityLogsSummary {
		return
	}
	if a.activityDetailLoading.Peek() && a.activityDetail.Peek().ID == id {
		return
	}
	a.cancelActivityDetailLoad()
	summary, _ := activityLogByID(a.activityLogs.Peek(), id)
	a.activityDetail.Set(summary)
	a.activityDetailError.Set("")
	a.bumpActivityDetailRev()
	client := a.client
	if client == nil {
		return
	}
	a.activityDetailLoading.Set(true)
	seq := a.activityDetailSeq
	ctx, cancel := context.WithCancel(a.rootCtx)
	a.activityDetailCancel = cancel
	go func() {
		defer cancel()
		entry, err := client.Log(ctx, id)
		if err != nil && ctx.Err() != nil {
			return
		}
		a.postMain(func() {
			if seq != a.activityDetailSeq {
				return
			}
			a.activityDetailCancel = nil
			a.activityDetailLoading.Set(false)
			switch {
			case err != nil:
				a.activityDetailError.Set("Could not load the full task log: " + err.Error())
			case entry.ID == "":
				a.activityDetailError.Set("This task log is no longer available.")
			default:
				a.activityDetail.Set(entry)
				a.activityDetailError.Set("")
			}
			a.bumpActivityDetailRev()
		})
	}()
}

// activityLoadError turns a failed activity refresh into a readable
// message, naming timeouts plainly.
func activityLoadError(err error) string {
	if err == nil {
		return ""
	}
	var netErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		(errors.As(err, &netErr) && netErr.Timeout()) ||
		strings.Contains(strings.ToLower(err.Error()), "context deadline exceeded") {
		return "The backend did not respond in time. Check the connection, then try again."
	}
	return "Some activity data could not be loaded: " + err.Error()
}

func (a *desktopApp) loadActivityAsync() {
	client := a.client
	if client == nil {
		a.cancelActivityLoad()
		a.activityLogs.Set([]logs.TaskLog{})
		a.bumpActivityLogsRev()
		a.activitySelectedID.Set("")
		a.activitySummary.Set(logs.TaskSummary{})
		a.activityUsage.Set(logs.DiskUsageReport{})
		a.activityHealth.Set(map[string]any{})
		a.activityError.Set("")
		a.activityLogsSummary = false
		a.clearActivityDetail()
		return
	}
	query := strings.TrimSpace(a.activityQuery.Peek())
	a.cancelActivityDetailLoad()
	if a.activityCancel != nil {
		a.activityCancel()
		a.activityCancel = nil
	}
	a.activityLoadSeq++
	seq := a.activityLoadSeq
	ctx, cancel := context.WithCancel(a.rootCtx)
	a.activityCancel = cancel
	a.activityLoading.Set(true)
	a.activityError.Set("")
	go func() {
		defer cancel()
		var (
			page       logs.LogPage
			pageErr    error
			summary    logs.TaskSummary
			summaryErr error
			usage      logs.DiskUsageReport
			usageErr   error
			health     map[string]any
			healthErr  error
		)
		var wg sync.WaitGroup
		wg.Add(4)
		go func() {
			defer wg.Done()
			page, pageErr = client.Logs(ctx, logs.LogQuery{Limit: 100, Q: query, Summary: true})
		}()
		go func() { defer wg.Done(); summary, summaryErr = client.Summary(ctx) }()
		go func() { defer wg.Done(); usage, usageErr = client.DiskUsage(ctx) }()
		go func() { defer wg.Done(); health, healthErr = client.ActivityHealth(ctx) }()
		wg.Wait()
		firstErr := pageErr
		if firstErr == nil {
			firstErr = summaryErr
		}
		if firstErr == nil {
			firstErr = usageErr
		}
		if firstErr == nil {
			firstErr = healthErr
		}
		a.postMain(func() {
			if seq != a.activityLoadSeq {
				return
			}
			a.activityCancel = nil
			a.activityLoading.Set(false)
			if pageErr == nil {
				a.activityLogsSummary = true
				a.activityLogs.Set(page.Logs)
				a.bumpActivityLogsRev()
			}
			if summaryErr == nil {
				a.activitySummary.Set(summary)
			}
			if usageErr == nil {
				a.activityUsage.Set(usage)
			}
			if healthErr == nil {
				a.activityHealth.Set(health)
			}
			if firstErr != nil {
				a.activityError.Set(activityLoadError(firstErr))
			} else {
				a.activityError.Set("")
			}
			if pageErr == nil {
				selected := a.activitySelectedID.Peek()
				if _, ok := activityLogByID(page.Logs, selected); !ok {
					if len(page.Logs) > 0 {
						selected = page.Logs[0].ID
					} else {
						selected = ""
					}
					a.activitySelectedID.Set(selected)
				}
				a.loadActivityDetailAsync(selected)
			}
		})
	}()
}

func (a *desktopApp) activityView() {
	size := ui.Current().Size()
	ui.Watch(a.activitySelectedID.Get, func(id, prev string) {
		if id != prev {
			a.activityTab.Set(0)
			if id != "" {
				a.loadActivityDetailAsync(id)
			}
		}
	})
	ui.Column().Key("page:activity").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		pageHeader("Activity", "Task runs, tokens, and logs", func() {
			ui.Show(a.activityLoading, func() {
				ui.Row().Style(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.NoShrink(true)).Children(func() {
					ui.Spinner().Label("Loading activity").Style(s.Width(14), s.Height(14), s.TextColor(tokens.TextMuted))
					ui.Text(func() string {
						if len(a.activityLogs.Get()) == 0 {
							return "Loading activity…"
						}
						return "Refreshing…"
					}).Style(smallMutedStyle, s.SingleLine(true), s.MinWidth(0))
				})
			})
			iconButton(icons.refresh, "Refresh activity", a.refreshActivity).Disabled(func() bool {
				return !a.isOnline() || a.activityLoading.Get()
			})
			iconMenuButton(icons.more, "More activity actions", func(menu *ui.Menu) {
				menu.Item("Delete logs older than 30 days").OnClick(func() { a.cleanupLogs() })
			})
		})
		ui.Show(a.activityLoading, func() {
			ui.ProgressBar(float32(-1)).Label("Activity refresh progress").
				Style(s.Width(s.Fill), s.Height(2), s.Radius(0), s.NoShrink(true), s.TextColor(tokens.Accent))
		})
		ui.Show(func() bool { return a.activityError.Get() != "" }, func() {
			ui.Row().Style(bannerStyle).Children(func() {
				ui.Icon(icons.alert).Style(s.Width(15), s.Height(15), s.TextColor(tokens.Warning), s.NoShrink(true))
				ui.Text(a.activityError).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
				ui.Button("Retry").OnClick(a.refreshActivity).Disabled(func() bool {
					return !a.isOnline() || a.activityLoading.Get()
				})
				iconButtonSized(icons.close, "Dismiss activity error", func() { a.activityError.Set("") }, iconBtnSm, iconGlyphSm)
			})
		})
		ui.Row().Style(activitySummaryStyle).Children(func() {
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Task runs").Style(smallMutedStyle)
				ui.Text(func() string { return formatCompact(a.activitySummary.Get().TotalTasks) }).
					Style(activityMetricValue).
					Tooltip(func() string {
						return formatExactCount(int64(a.activitySummary.Get().TotalTasks)) + " task runs"
					})
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Total tokens").Style(smallMutedStyle)
				ui.Text(func() string { return formatCompact(a.activitySummary.Get().Token.Total) }).
					Style(activityMetricValue).
					Tooltip(func() string {
						return formatExactCount(int64(a.activitySummary.Get().Token.Total)) + " tokens"
					})
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Log storage").Style(smallMutedStyle)
				ui.Text(func() string { return formatBytes(a.activityUsage.Get().TotalBytes) }).
					Style(activityMetricValue).
					Tooltip(func() string {
						return formatExactCount(a.activityUsage.Get().TotalBytes) + " bytes"
					})
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Average duration").Style(smallMutedStyle)
				ui.Text(func() string {
					ms := int64(a.activitySummary.Get().AvgDurationMs)
					if ms <= 0 {
						return "—"
					}
					return durationLabel(ms)
				}).Style(activityMetricValue)
			})
		})
		a.activityHeatmapPanel()
		ui.Row().Style(activityHealthLine).Children(func() {
			ui.Text(func() string {
				backend := a.sfBackend.Get()
				if backend.Model.Model == "" {
					return "Model: unknown"
				}
				return "Model: " + backend.Model.Provider + "/" + backend.Model.Model
			}).Style(smallMutedStyle)
			ui.Text(func() string {
				raw := a.activityHealth.Get()
				stats, _ := raw["stats"].(map[string]any)
				llm, _ := stats["llm"].(map[string]any)
				return fmt.Sprintf("LLM retries %s · fallbacks %s · giveups %s",
					formatCompact(int(numberValue(llm["retries"]))),
					formatCompact(int(numberValue(llm["fallbacks"]))),
					formatCompact(int(numberValue(llm["giveups"]))))
			}).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
		})
		ui.Show(func() bool { return !a.isOnline() }, func() {
			ui.Box().Style(pageBody).Children(func() {
				emptyStateView(icons.activity, "Activity unavailable", "Connect to a backend to inspect task activity.", "", nil)
			})
		}, func() {
			ui.Show(func() bool { return a.activityLoading.Get() && len(a.activityLogs.Get()) == 0 }, func() {
				ui.Column().Style(pageBody).Children(activityLoadingState)
			}, func() {
				ui.Show(func() bool { return len(a.activityLogs.Get()) == 0 && a.activityError.Get() != "" }, func() {
					ui.Column().Style(pageBody).Children(func() {
						emptyStateView(icons.activity, "Task logs could not be loaded",
							"Check the connection and try again.", "Retry", a.refreshActivity)
					})
				}, func() {
					ui.Show(func() bool { return size.Get().Width >= 1000 }, func() {
						ui.Split(a.activitySplitWidth, func() {
							a.activityLogList()
						}, func() {
							a.activityDetailView()
						}).
							Limits(ui.SplitLimits{FirstMin: 300, FirstMax: 520, SecondMin: 420}).
							Reset(activityListDefaultWidth).
							Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
					}, func() {
						ui.Column().Style(pageBody).Children(func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(s.Percent(45)), s.MinHeight(0), s.NoShrink(true)).Children(func() {
								a.activityLogList()
							})
							ui.Box().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
								a.activityDetailView()
							})
						})
					})
				})
			})
		})
	})
}

// activityLoadingState is the empty state while the first activity load is
// in flight: an animated spinner above the label, centered in the body.
func activityLoadingState() {
	ui.Column().Style(emptyStateStyle).Children(func() {
		ui.Spinner().Label("Loading activity logs").Style(s.Width(28), s.Height(28), s.TextColor(tokens.Accent))
		ui.Text("Loading activity…").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	})
}

func (a *desktopApp) activityLogList() {
	ui.Column().Style(activityListPanel).Children(func() {
		ui.Row().Style(activityFilterRow).Children(func() {
			input := ui.TextInput(a.activityQuery).Placeholder("Filter task logs").OnSubmit(a.loadActivityAsync)
			input.Label("Filter task logs")
			input.Style(s.Grow(1), s.MinWidth(0))
			ui.Show(func() bool { return a.activityQuery.Get() != "" }, func() {
				iconButtonSized(icons.close, "Clear task log filter", func() {
					a.activityQuery.Set("")
					a.loadActivityAsync()
				}, iconBtnSm, iconGlyphSm)
			})
			iconButtonSized(icons.search, "Search task logs", a.loadActivityAsync, iconBtnSm, iconGlyphSm).
				Disabled(func() bool { return !a.isOnline() })
		})
		ui.Show(func() bool { return len(a.activityLogs.Get()) == 0 }, func() {
			ui.Text(func() string {
				if strings.TrimSpace(a.activityQuery.Get()) != "" {
					return "No task runs match the filter"
				}
				return "No task runs"
			}).Style(smallMutedStyle)
		})
		ui.List(a.activityLogs, func(item logs.TaskLog) string { return item.ID }, func(item logs.TaskLog, _ ui.ListRow) {
			a.activityRowView(item)
		}).
			Select(a.activitySelectedID).
			SelectionColor(tokens.PanelSel).
			SelectionTextColor(tokens.Text).
			RowStyle(activityListRowStyle).
			RowLabel(activityRowLabel).
			Style(s.Grow(1), s.MinHeight(0)).
			Label("Task runs").
			MoveAnimation(ui.Smooth)
	})
}

func (a *desktopApp) activityRowView(item logs.TaskLog) {
	ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Box().Style(activityToolDotStyle, s.Background(statusColor(item.Status)))
		ui.Text(statusLabel(item.Status)).Style(rem(12), s.FontWeight(s.Medium), s.TextColor(statusColor(item.Status)), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		ui.Show(func() bool { return item.DurationMs > 0 }, func() {
			ui.Text(durationLabel(item.DurationMs)).Style(smallFaintStyle, s.NoShrink(true)).Tooltip("Task duration")
		})
		ui.Text(a.formatTime(item.StartedAt)).Style(smallFaintStyle, s.NoShrink(true))
	})
	ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
		if item.Source != "" {
			ui.Text(item.Source).Style(smallFaintStyle)
		}
		for _, project := range activityProjects(item) {
			laneChip(projectLane(project), project)
		}
		ui.Text(formatCompact(item.Usage.Total) + " tokens").Style(smallFaintStyle).
			Tooltip(formatExactCount(int64(item.Usage.Total)) + " tokens")
	})
	ui.Text(truncateText(item.UserMessage, 100)).Style(s.MaxLines(2), s.TextColor(tokens.Text))
}

func activityRowLabel(item logs.TaskLog) string {
	parts := []string{statusLabel(item.Status)}
	if item.DurationMs > 0 {
		parts = append(parts, durationLabel(item.DurationMs))
	}
	if msg := truncateText(item.UserMessage, 60); msg != "" {
		parts = append(parts, msg)
	}
	return strings.Join(parts, ", ")
}

func (a *desktopApp) activityDetailView() {
	ui.Column().Style(activityDetailStyle).Children(func() {
		ui.DynamicOn(func() string {
			return fmt.Sprintf("%s\x00%d\x00%d", a.activitySelectedID.Get(), a.activityLogsRev.Get(), a.activityDetailRev.Get())
		}, func(key string) {
			parts := strings.SplitN(key, "\x00", 2)
			id := parts[0]
			item, ok := activityLogByID(a.activityLogs.Peek(), id)
			detail := a.activityDetail.Peek()
			activeDetail := id != "" && detail.ID == id
			if activeDetail {
				item = detail
				ok = true
			}
			if !ok {
				ui.Column().Style(activityDetailEmptyStyle).Children(func() {
					ui.Text("Select a task to inspect its log.").Style(mutedTextStyle)
				})
				return
			}
			loading := activeDetail && a.activityDetailLoading.Peek()
			detailErr := ""
			if activeDetail {
				detailErr = a.activityDetailError.Peek()
			}
			a.activityDetailContent(item, loading, detailErr)
		})
	})
}

func (a *desktopApp) activityDetailContent(item logs.TaskLog, loading bool, detailErr string) {
	ui.Column().Style(activityDetailStyle, activityDetailMotion, activityDetailEnter, activityDetailExit).Children(func() {
		a.activityHeaderView(item)
		if loading {
			ui.Column().Style(activityDetailEmptyStyle).Children(func() {
				ui.Spinner().Label("Loading task log").Style(s.Width(24), s.Height(24), s.TextColor(tokens.Accent))
				ui.Text("Loading task log…").Style(smallMutedStyle)
			})
			return
		}
		if detailErr != "" {
			ui.Column().Style(activityDetailEmptyStyle).Children(func() {
				ui.Icon(icons.alert).Style(s.Width(22), s.Height(22), s.TextColor(tokens.Warning))
				ui.Text("Could not load the full task log").Style(mutedTextStyle)
				ui.Text(detailErr).Style(smallMutedStyle, s.MaxLines(3))
				ui.Button("Retry").OnClick(func() { a.loadActivityDetailAsync(item.ID) })
			})
			return
		}
		labels := []string{
			"Reply",
			fmt.Sprintf("Tools (%d)", len(item.Tools)),
			fmt.Sprintf("Trace (%d)", len(item.Conversation)),
			"Raw",
		}
		ui.Tabs(a.activityTab, labels...).Style(activityTabsStyle)
		panels := ui.TabPanels(a.activityTab,
			func() { a.activityReplyTab(item) },
			func() { a.activityToolsTab(item) },
			func() { a.activityTraceTab(item) },
			func() { a.activityRawTab(item) },
		)
		panels.Style(s.Width(s.Fill))
	})
}

func (a *desktopApp) activityHeaderView(item logs.TaskLog) {
	ui.Column().Style(activityDetailHeaderStyle).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Box().Style(activityToolDotStyle, s.Background(statusColor(item.Status)))
			ui.Text(statusLabel(item.Status)).Style(rem(13), s.FontWeight(s.Semibold), s.TextColor(statusColor(item.Status)), s.SingleLine(true), s.NoShrink(true))
			ui.Text(func() string {
				parts := []string{}
				if item.StartedAt > 0 {
					parts = append(parts, time.UnixMilli(item.StartedAt).Local().Format("Jan 2, 15:04:05"))
				}
				if item.DurationMs > 0 {
					parts = append(parts, "Duration "+durationLabel(item.DurationMs))
				}
				return strings.Join(parts, " · ")
			}).Style(smallMutedStyle, s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			a.activityCopyButton("Copy reply", "Reply copied", item.ReplyText).Disabled(item.ReplyText == "")
			iconMenuButton(icons.more, "Task log actions", func(menu *ui.Menu) {
				menu.Item("Copy task ID").OnClick(func() {
					mygo.Clipboard.WriteText(item.TaskID)
					a.showToastSuccess("Task ID copied")
				})
				menu.Item("Copy reply").OnClick(func() {
					mygo.Clipboard.WriteText(item.ReplyText)
					a.showToastSuccess("Reply copied")
				})
				menu.Item("Copy raw JSON").OnClick(func() {
					mygo.Clipboard.WriteText(prettyJSONValue(item))
					a.showToastSuccess("Raw JSON copied")
				})
			})
		})
		if msg := strings.TrimSpace(item.UserMessage); msg != "" {
			ui.Text(msg).Style(activityHeaderTitleStyle)
		}
		ui.Row().Style(activityMetaRowStyle).Children(func() {
			if item.Phase != "" && item.Phase != logs.PhaseExecute {
				chip(item.Phase)
			}
			if item.Source != "" {
				ui.Text(item.Source).Style(smallFaintStyle)
			}
			for _, project := range activityProjects(item) {
				laneChip(projectLane(project), project)
			}
			if item.Model != "" {
				model := item.Model
				if item.Provider != "" {
					model = item.Provider + "/" + model
				}
				chip(model)
			}
			ui.Text(formatCompact(item.Usage.Total) + " tokens").Style(smallFaintStyle).
				Tooltip(activityTokenTooltip(item.Usage))
			if n := activityImageCount(item); n > 0 {
				chip(activityImageLabel(n))
			}
			if item.Mutated {
				chip("Data changed")
			}
			ui.Show(func() bool { return item.TaskID != "" }, func() {
				ui.Text("Task "+item.TaskID).Style(smallFaintStyle, s.SingleLine(true)).Tooltip(item.TaskID)
			})
		})
	})
}

func (a *desktopApp) activityCopyButton(label, toastText, content string) ui.Element {
	return iconButtonSized(icons.copy, label, func() {
		mygo.Clipboard.WriteText(content)
		a.showToastSuccess(toastText)
	}, iconBtnSm, iconGlyphSm)
}

func activityTokenTooltip(usage logs.TokenUsageLog) string {
	return fmt.Sprintf("input %s · output %s · cache-read %s · total %s",
		formatExactCount(int64(usage.Input)),
		formatExactCount(int64(usage.Output)),
		formatExactCount(int64(usage.CacheRead)),
		formatExactCount(int64(usage.Total)))
}

func activityImageCount(item logs.TaskLog) int {
	n := len(item.Images)
	if item.InboundImageCount != nil && *item.InboundImageCount > n {
		n = *item.InboundImageCount
	}
	return n
}

func activityImageLabel(n int) string {
	if n == 1 {
		return "1 image"
	}
	return fmt.Sprintf("%d images", n)
}

func (a *desktopApp) activityReplyTab(item logs.TaskLog) {
	ui.ScrollView().Style(activityScrollStyle).Children(func() {
		ui.Column().Style(activityPaneStyle).Children(func() {
			if msg := strings.TrimSpace(item.UserMessage); msg != "" {
				ui.Text("User").Style(activitySubLabelStyle)
				ui.Column().Style(activityUserCardStyle).Children(func() {
					ui.Text(item.UserMessage).Selectable()
					if n := activityImageCount(item); n > 0 {
						ui.Text(activityImageLabel(n)).Style(smallFaintStyle)
					}
				})
			}
			ui.Row().Style(activitySectionHeaderStyle).Children(func() {
				ui.Text("Assistant").Style(activitySubLabelStyle)
				ui.Spacer()
				a.activityCopyButton("Copy reply", "Reply copied", item.ReplyText).Disabled(item.ReplyText == "")
			})
			if strings.TrimSpace(item.ReplyText) != "" {
				markdown.View(item.ReplyText, &activityMarkdownOptions).Style(s.Width(s.Fill))
			} else {
				ui.Text("No reply text.").Style(smallMutedStyle)
			}
		})
	})
}

func (a *desktopApp) activityToolsTab(item logs.TaskLog) {
	ui.ScrollView().Style(activityScrollStyle).Children(func() {
		ui.Column().Style(activityPaneStyle).Children(func() {
			if len(item.Tools) == 0 {
				ui.Text("No tool calls in this task.").Style(smallMutedStyle)
				return
			}
			for _, entry := range activityTools(item.Tools) {
				a.activityToolView(item.ID, entry)
			}
		})
	})
}

func (a *desktopApp) activityToolOpenSignal(logID, key string, isError bool) *ui.Signal[bool] {
	if a.activityToolOpen == nil {
		a.activityToolOpen = map[string]*ui.Signal[bool]{}
	}
	mapKey := logID + "\x00" + key
	if open, ok := a.activityToolOpen[mapKey]; ok {
		return open
	}
	open := signal(isError)
	a.activityToolOpen[mapKey] = open
	return open
}

func (a *desktopApp) activityToolView(logID string, entry activityTool) {
	tool := entry.tool
	open := a.activityToolOpenSignal(logID, entry.key, tool.IsError)
	parts := ui.CollapsibleBase(open)
	parts.Trigger.Label(activityToolLabel(tool)).Style(activityToolTriggerStyle).Children(func() {
		lane, known := toolLane(tool.Name)
		dotColor := s.Palette.TextMuted
		if known {
			dotColor = lane.dot
		}
		if tool.IsError {
			dotColor = s.Palette.Danger
		}
		ui.Box().Style(activityToolDotStyle, s.Background(dotColor))
		ui.Text(tool.Name).Style(rem(12.5), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.SingleLine(true), s.NoShrink(true))
		if summary := toolSummary(tool); summary != "" {
			ui.Text(summary).Style(smallFaintStyle, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		} else {
			ui.Spacer()
		}
		if tool.IsError {
			laneChip(lanePalettes[2], "error")
		}
		ui.Text(durationOrDash(tool.DurationMs)).Style(smallFaintStyle, s.NoShrink(true)).Tooltip("Tool duration")
		ui.Show(func() bool { return open.Get() }, func() {
			iconGlyph(icons.chevronDown, 14)
		}, func() {
			iconGlyph(icons.chevronRight, 14)
		})
	})
	parts.Panel(func(panel ui.Element) {
		panel.Style(activityToolPanelStyle, activityPanelMotion, activityPanelEnter, activityPanelExit).Children(func() {
			if len(bytes.TrimSpace(tool.Arguments)) > 0 && string(bytes.TrimSpace(tool.Arguments)) != "null" {
				ui.Text("Arguments").Style(activitySubLabelStyle)
				activityJSONView(tool.Arguments)
			}
			if tool.ResultText != "" {
				ui.Row().Style(activitySectionHeaderStyle).Children(func() {
					ui.Text("Result").Style(activitySubLabelStyle)
					if tool.ResultTruncated {
						chars := len([]rune(tool.ResultText))
						if tool.ResultChars != nil {
							chars = *tool.ResultChars
						}
						chip("truncated · " + formatCompact(chars) + " chars")
					}
				})
				ui.Column().Style(activityResultBoxStyle).Children(func() {
					ui.Text(tool.ResultText).Selectable().Style(activityCodeTextStyle)
				})
			}
			if len(bytes.TrimSpace(tool.Details)) > 0 && string(bytes.TrimSpace(tool.Details)) != "null" {
				ui.Text("Details").Style(activitySubLabelStyle)
				activityJSONView(tool.Details)
			}
		})
	})
}

func activityToolLabel(tool logs.ToolCallLog) string {
	status := "ok"
	if tool.IsError {
		status = "error"
	}
	return fmt.Sprintf("%s, %s, %s", tool.Name, status, durationOrDash(tool.DurationMs))
}

// toolSummary is the one-line hint shown on a tool's trigger: a path,
// script or first string of its arguments, falling back to its details.
func toolSummary(tool logs.ToolCallLog) string {
	for _, raw := range []json.RawMessage{tool.Arguments, tool.Details} {
		if line := jsonSummaryLine(raw); line != "" {
			return line
		}
	}
	return ""
}

func jsonSummaryLine(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" || string(raw) == "{}" || string(raw) == "[]" {
		return ""
	}
	var object map[string]any
	if err := json.Unmarshal(raw, &object); err == nil {
		for _, key := range []string{"path", "file", "script", "command", "cwd", "pattern", "query", "project", "name", "id", "message"} {
			if value, ok := object[key]; ok {
				if text, ok := value.(string); ok && strings.TrimSpace(text) != "" {
					return truncateText(text, 70)
				}
			}
		}
		keys := make([]string, 0, len(object))
		for key := range object {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if text, ok := object[key].(string); ok && strings.TrimSpace(text) != "" {
				return truncateText(text, 70)
			}
		}
	}
	return truncateText(strings.Join(strings.Fields(string(raw)), " "), 70)
}

func activityJSONView(raw json.RawMessage) ui.Element {
	body := prettyJSONBytes(raw)
	if body == "" {
		body = "null"
	}
	return markdown.View(fencedCodeBlock("json", body), &activityCodeOptions).Style(s.Width(s.Fill))
}

func (a *desktopApp) activityTraceTab(item logs.TaskLog) {
	ui.ScrollView().Style(activityScrollStyle).Children(func() {
		ui.Column().Style(activityPaneStyle).Children(func() {
			if len(item.Conversation) > 0 {
				ui.Text("Conversation").Style(activitySubLabelStyle)
				for _, entry := range item.Conversation {
					a.activityConversationEntryView(entry)
				}
			}
			if len(item.Calls) > 0 {
				ui.Text("Calls").Style(activitySubLabelStyle)
				for _, call := range item.Calls {
					ui.Column().Style(activityEntryStyle).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
							if call.Timestamp > 0 {
								ui.Text(time.UnixMilli(call.Timestamp).Local().Format("15:04:05")).Style(smallFaintStyle)
							}
							if call.StopReason != "" {
								chip(call.StopReason)
							}
							ui.Spacer()
							ui.Text("total " + formatCompact(call.Total) + " tokens").Style(smallFaintStyle)
						})
						ui.Text(fmt.Sprintf("input %s · output %s · cache-read %s",
							formatCompact(call.Input), formatCompact(call.Output), formatCompact(call.CacheRead))).
							Style(smallFaintStyle).
							Tooltip(activityTokenTooltip(logs.TokenUsageLog{
								Input: call.Input, Output: call.Output, CacheRead: call.CacheRead, Total: call.Total,
							}))
					})
				}
			}
			if item.Routing != nil {
				a.activityRoutingView(*item.Routing)
			}
			if strings.TrimSpace(item.SystemPrompt) != "" {
				open := signal(false)
				parts := ui.CollapsibleBase(open)
				parts.Trigger.Label("System prompt").Style(activityToolTriggerStyle).Children(func() {
					ui.Text("System prompt").Style(rem(12.5), s.FontWeight(s.Medium), s.TextColor(tokens.Text))
					ui.Spacer()
					ui.Show(func() bool { return open.Get() }, func() {
						iconGlyph(icons.chevronDown, 14)
					}, func() {
						iconGlyph(icons.chevronRight, 14)
					})
				})
				parts.Panel(func(panel ui.Element) {
					panel.Style(activityToolPanelStyle, activityPanelMotion, activityPanelEnter, activityPanelExit).Children(func() {
						markdown.View(systemPromptMarkdown(item.SystemPrompt), &systemPromptMarkdownOptions).Style(s.Width(s.Fill))
					})
				})
			}
			ui.Text("Details").Style(activitySubLabelStyle)
			ui.Column().Style(activityEntryStyle).Children(func() {
				activityDetailRow("Task ID", textOrDash(item.TaskID))
				activityDetailRow("Phase", textOrDash(item.Phase))
				activityDetailRow("Status", statusLabel(item.Status))
				activityDetailRow("Source", textOrDash(item.Source))
				activityDetailRow("Project", textOrDash(strings.Join(activityProjects(item), ", ")))
				activityDetailRow("Model", textOrDash(activityModelLabel(item)))
				if item.StartedAt > 0 {
					activityDetailRow("Started", time.UnixMilli(item.StartedAt).Local().Format(time.RFC3339))
				}
				activityDetailRow("Duration", durationOrDash(item.DurationMs))
				activityDetailRow("Tokens", fmt.Sprintf("%s (input %s · output %s · cache-read %s)",
					formatCompact(item.Usage.Total), formatCompact(item.Usage.Input),
					formatCompact(item.Usage.Output), formatCompact(item.Usage.CacheRead)))
				activityDetailRow("Data changed", yesNo(item.Mutated))
				activityDetailRow("Stop reason", textOrDash(item.StopReason))
				if item.ExecutionOK == nil {
					activityDetailRow("Execution OK", "—")
				} else {
					activityDetailRow("Execution OK", yesNo(*item.ExecutionOK))
				}
				activityDetailRow("Model cache", fmt.Sprintf("%s queries · %s hits · %s",
					formatCompact(item.ModelCache.Queries), formatCompact(item.ModelCache.Hits),
					formatPercent(item.ModelCache.HitRate)))
			})
		})
	})
}

func (a *desktopApp) activityConversationEntryView(entry logs.ConversationEntry) {
	ui.Column().Style(activityEntryStyle).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true)).Children(func() {
			chip(activityRoleLabel(entry.Role))
			if entry.ToolName != "" {
				ui.Text(entry.ToolName).Style(smallMutedStyle)
			}
			if entry.IsError != nil && *entry.IsError {
				ui.Text("error").Style(rem(11), s.FontWeight(s.Medium), s.TextColor(s.Palette.Danger))
			}
			ui.Spacer()
			if entry.Timestamp > 0 {
				ui.Text(time.UnixMilli(entry.Timestamp).Local().Format("15:04:05")).Style(smallFaintStyle)
			}
		})
		text := ""
		if entry.Text != nil {
			text = *entry.Text
		}
		if strings.TrimSpace(text) != "" {
			if entry.Role == "assistant" {
				markdown.View(text, &activityMarkdownOptions).Style(s.Width(s.Fill))
			} else {
				ui.Text(text).Selectable().Style(rem(12.5), s.TextColor(tokens.Text), s.LineHeight(1.45))
			}
		}
		if strings.TrimSpace(entry.Thinking) != "" {
			open := signal(false)
			parts := ui.CollapsibleBase(open)
			parts.Trigger.Label("Thinking").Style(activityToolTriggerStyle).Children(func() {
				ui.Text("Thinking").Style(rem(12), s.TextColor(tokens.TextMuted))
				ui.Spacer()
				ui.Show(func() bool { return open.Get() }, func() {
					iconGlyph(icons.chevronDown, 14)
				}, func() {
					iconGlyph(icons.chevronRight, 14)
				})
			})
			parts.Panel(func(panel ui.Element) {
				panel.Style(activityToolPanelStyle, activityPanelMotion, activityPanelEnter, activityPanelExit).Children(func() {
					ui.Text(entry.Thinking).Selectable().Style(rem(12), s.TextColor(tokens.TextMuted), s.LineHeight(1.45))
				})
			})
		}
	})
}

func (a *desktopApp) activityRoutingView(info logs.RoutingInfo) {
	ui.Text("Routing").Style(activitySubLabelStyle)
	ui.Column().Style(activityEntryStyle).Children(func() {
		if len(info.Candidates) > 0 {
			activityDetailRow("Candidates", strings.Join(info.Candidates, ", "))
		}
		decision := "—"
		if info.Decision != nil && *info.Decision != "" {
			decision = *info.Decision
		}
		activityDetailRow("Decision", decision)
		activityDetailRow("Tokens", fmt.Sprintf("%s (input %s · output %s · cache-read %s)",
			formatCompact(info.Usage.Total), formatCompact(info.Usage.Input),
			formatCompact(info.Usage.Output), formatCompact(info.Usage.CacheRead)))
		if strings.TrimSpace(info.Prompt) != "" {
			open := signal(false)
			parts := ui.CollapsibleBase(open)
			parts.Trigger.Label("Routing prompt").Style(activityToolTriggerStyle).Children(func() {
				ui.Text("Routing prompt").Style(rem(12), s.TextColor(tokens.TextMuted))
				ui.Spacer()
				ui.Show(func() bool { return open.Get() }, func() {
					iconGlyph(icons.chevronDown, 14)
				}, func() {
					iconGlyph(icons.chevronRight, 14)
				})
			})
			parts.Panel(func(panel ui.Element) {
				panel.Style(activityToolPanelStyle, activityPanelMotion, activityPanelEnter, activityPanelExit).Children(func() {
					ui.Column().Style(activityResultBoxStyle).Children(func() {
						ui.Text(info.Prompt).Selectable().Style(activityCodeTextStyle)
					})
				})
			})
		}
	})
}

func (a *desktopApp) activityRawTab(item logs.TaskLog) {
	raw := prettyJSONValue(item)
	ui.ScrollView().Style(activityScrollStyle).Children(func() {
		ui.Column().Style(activityPaneStyle).Children(func() {
			ui.Row().Style(activitySectionHeaderStyle).Children(func() {
				ui.Text("Raw JSON").Style(activitySubLabelStyle)
				ui.Spacer()
				a.activityCopyButton("Copy raw JSON", "Raw JSON copied", raw)
			})
			markdown.View(fencedCodeBlock("json", raw), &activityCodeOptions).Style(s.Width(s.Fill))
		})
	})
}

func activityDetailRow(label, value string) {
	ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Start), s.Gap(8)).Children(func() {
		ui.Text(label).Style(smallMutedStyle, s.Width(110), s.NoShrink(true))
		ui.Text(value).Selectable().Style(rem(12), s.TextColor(tokens.Text), s.Grow(1), s.MinWidth(0))
	})
}

func activityModelLabel(item logs.TaskLog) string {
	if item.Provider == "" {
		return item.Model
	}
	if item.Model == "" {
		return item.Provider
	}
	return item.Provider + "/" + item.Model
}

func activityRoleLabel(role string) string {
	switch role {
	case "user":
		return "User"
	case "assistant":
		return "Assistant"
	case "tool":
		return "Tool"
	case "":
		return "Entry"
	}
	if len(role) > 0 {
		return strings.ToUpper(role[:1]) + role[1:]
	}
	return role
}

func yesNo(value bool) string {
	if value {
		return "Yes"
	}
	return "No"
}

func durationOrDash(ms int64) string {
	if ms <= 0 {
		return "—"
	}
	return durationLabel(ms)
}

// formatCompact shortens a count for display: 0, 999, 1.2K, 12.4M.
func formatCompact(n int) string {
	if n <= 0 {
		return "0"
	}
	return formatTokenCount(n)
}

// formatExactCount groups an integer with thousands separators for tooltips.
func formatExactCount(n int64) string {
	sign := ""
	if n < 0 {
		sign = "-"
		n = -n
	}
	raw := fmt.Sprintf("%d", n)
	if len(raw) <= 3 {
		return sign + raw
	}
	var out strings.Builder
	out.WriteString(sign)
	for i, digit := range raw {
		if i > 0 && (len(raw)-i)%3 == 0 {
			out.WriteByte(',')
		}
		out.WriteRune(digit)
	}
	return out.String()
}

func formatPercent(rate float64) string {
	if rate > 1 {
		rate /= 100
	}
	if rate < 0 {
		rate = 0
	}
	return fmt.Sprintf("%.0f%%", rate*100)
}

// prettyJSONBytes indents raw JSON, keeping its key order. Invalid JSON
// falls back to the compacted source.
func prettyJSONBytes(raw []byte) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var out bytes.Buffer
	if err := json.Indent(&out, raw, "", "  "); err == nil {
		return out.String()
	}
	var value any
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&value); err == nil {
		if encoded, err := json.MarshalIndent(value, "", "  "); err == nil {
			return string(encoded)
		}
	}
	return string(raw)
}

// prettyJSONValue renders a value as indented JSON without HTML escaping.
func prettyJSONValue(value any) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return fmt.Sprintf("%v", value)
	}
	return strings.TrimRight(out.String(), "\n")
}

// fencedCodeBlock wraps body in a Markdown code fence long enough not to
// collide with backticks inside body.
func fencedCodeBlock(language, body string) string {
	fence := "```"
	for strings.Contains(body, fence) {
		fence += "`"
	}
	return fence + language + "\n" + body + "\n" + fence
}

func numberValue(value any) float64 {
	number, _ := value.(float64)
	return number
}

func (a *desktopApp) cleanupLogs() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		result, err := mygo.Dialog.Message(mygo.MessageOptions{
			Parent:        a.win,
			Type:          mygo.MessageWarning,
			Title:         "Delete old task logs",
			Message:       "Delete task logs older than 30 days?",
			Detail:        "This does not remove conversation archives or memory.",
			Buttons:       []string{"Delete", "Cancel"},
			DefaultButton: 1,
		})
		if err != nil || result.Button != 0 {
			return
		}
		before := time.Now().AddDate(0, 0, -30).Format("2006-01-02")
		cleaned, err := client.CleanupLogs(a.rootCtx, logs.CleanupOptions{Before: &before})
		a.postMain(func() {
			if err != nil {
				a.activityError.Set("Cleanup failed: " + err.Error())
				return
			}
			a.activityError.Set("")
			a.showToastSuccess(fmt.Sprintf("Deleted %d log file(s), freed %s.", len(cleaned.Deleted), formatBytes(cleaned.FreedBytes)))
			a.clearHeatmapCache()
			a.refreshActivity()
		})
	}()
}
