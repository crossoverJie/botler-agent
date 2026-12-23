package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	activitySummaryStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Gap(10), s.Padding(12, 18), s.Wrap(true), s.NoShrink(true))
	activityMetric       = s.Of(s.Grow(1), s.MinWidth(140), s.Padding(12, 14), s.Gap(3), s.Radius(10),
		s.Background(s.Palette.Surface), s.BorderWidth(1), s.BorderColor(s.Palette.Border))
	activityMetricValue = s.Of(rem(22), s.FontWeight(s.Bold), s.TextColor(s.Palette.Text))
	activityHealthLine  = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(14), s.Padding(0, 18, 10, 18), s.NoShrink(true))
	activityBody        = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Direction(s.Horizontal))
	activityListPanel   = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0), s.Padding(10), s.Gap(6),
		s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border))
	activityDetailStyle  = s.Of(s.Grow(1), s.Padding(14), s.MinWidth(0), s.MinHeight(0), s.Gap(8))
	activityRowStyle     = s.Of(listRowStyle, s.Gap(3), s.Padding(9, 11))
	activityToolRowStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6), s.Wrap(true))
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

func (a *desktopApp) loadActivityAsync() {
	client := a.client
	if client == nil {
		a.activityLogs.Set([]logs.TaskLog{})
		a.activityDetailTools.Set([]activityTool{})
		a.activitySummary.Set(logs.TaskSummary{})
		a.activityUsage.Set(logs.DiskUsageReport{})
		a.activityHealth.Set(map[string]any{})
		return
	}
	go func() {
		page, pageErr := client.Logs(a.rootCtx, logs.LogQuery{Limit: 100})
		summary, summaryErr := client.Summary(a.rootCtx)
		usage, usageErr := client.DiskUsage(a.rootCtx)
		health, healthErr := client.ActivityHealth(a.rootCtx)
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
		a.win.Update(func() {
			if pageErr == nil {
				a.activityLogs.Set(page.Logs)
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
				a.activityError.Set("Some activity data could not be loaded: " + firstErr.Error())
			} else {
				a.activityError.Set("")
			}
			if a.activityDetail.Peek() == "" && len(page.Logs) > 0 {
				a.showActivityLog(page.Logs[0])
			}
		})
	}()
}

func (a *desktopApp) activityView() {
	size := ui.Current().Size()
	ui.Column().Key("page:activity").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
		pageHeader("Activity", "Task runs, tokens, and logs", func() {
			iconButton(icons.refresh, "Refresh activity", a.loadActivityAsync).Disabled(func() bool { return !a.isOnline() })
			iconMenuButton(icons.more, "More activity actions", func(menu *ui.Menu) {
				menu.Item("Delete logs older than 30 days").OnClick(func() { a.cleanupLogs() })
			})
		})
		ui.Show(func() bool { return a.activityError.Get() != "" }, func() {
			banner(a.activityError, "Dismiss", func() { a.activityError.Set("") })
		})
		ui.Row().Style(activitySummaryStyle).Children(func() {
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Task runs").Style(smallMutedStyle)
				ui.Text(func() string { return fmt.Sprintf("%d", a.activitySummary.Get().TotalTasks) }).Style(activityMetricValue)
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Total tokens").Style(smallMutedStyle)
				ui.Text(func() string { return fmt.Sprintf("%d", a.activitySummary.Get().Token.Total) }).Style(activityMetricValue)
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Log storage").Style(smallMutedStyle)
				ui.Text(func() string { return formatBytes(a.activityUsage.Get().TotalBytes) }).Style(activityMetricValue)
			})
			ui.Column().Style(activityMetric).Children(func() {
				ui.Text("Average duration").Style(smallMutedStyle)
				ui.Text(func() string {
					return fmt.Sprintf("%.1fs", float64(a.activitySummary.Get().AvgDurationMs)/1000)
				}).Style(activityMetricValue)
			})
		})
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
				return fmt.Sprintf("LLM retries %.0f · fallbacks %.0f · giveups %.0f",
					numberValue(llm["retries"]), numberValue(llm["fallbacks"]), numberValue(llm["giveups"]))
			}).Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
		})
		ui.Show(func() bool { return !a.isOnline() }, func() {
			ui.Box().Style(pageBody).Children(func() {
				emptyStateView(icons.activity, "Activity unavailable", "Connect to a backend to inspect task activity.", "", nil)
			})
		}, func() {
			ui.Show(func() bool { return size.Get().Width >= 1000 }, func() {
				ui.Row().Style(activityBody).Children(func() {
					ui.Box().Style(s.Width(380), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
						a.activityLogList()
					})
					a.activityDetailView()
				})
			}, func() {
				ui.Column().Style(pageBody).Children(func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Percent(45)), s.MinHeight(0), s.NoShrink(true)).Children(func() {
						a.activityLogList()
					})
					a.activityDetailView()
				})
			})
		})
	})
}

func (a *desktopApp) activityLogList() {
	ui.Column().Style(activityListPanel).Children(func() {
		ui.Show(func() bool { return len(a.activityLogs.Get()) == 0 }, func() {
			ui.Text("No task runs").Style(smallMutedStyle)
		})
		ui.List(a.activityLogs, func(item logs.TaskLog) string { return item.ID }, func(item logs.TaskLog, _ ui.ListRow) {
			ui.Column().Style(activityRowStyle).OnClick(func() { a.showActivityLog(item) }).Children(func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(string(item.Status)).Style(s.FontWeight(s.Medium), s.Grow(1), s.TextColor(statusColor(item.Status)))
					ui.Text(a.formatTime(item.StartedAt)).Style(smallFaintStyle)
				})
				ui.Row().Style(activityToolRowStyle).Children(func() {
					if item.Source != "" {
						ui.Text(item.Source).Style(smallFaintStyle)
					}
					if item.Project != nil && *item.Project != "" {
						laneChip(projectLane(*item.Project), *item.Project)
					}
					ui.Text(fmt.Sprintf("%d tokens", item.Usage.Total)).Style(smallFaintStyle)
				})
				ui.Text(truncateText(item.UserMessage, 100)).Style(s.MaxLines(2))
			})
		}).RowStyle(s.Padding(0, 0, 4, 0)).Style(s.Grow(1), s.MinHeight(0)).Label("Task runs")
	})
}

func (a *desktopApp) activityDetailView() {
	ui.Column().Style(activityDetailStyle).Children(func() {
		ui.Show(func() bool { return a.activityDetail.Get() == "" }, func() {
			ui.Text("Select a task to inspect its log.").Style(mutedTextStyle)
		}, func() {
			ui.Text("Task log").Style(sectionTitleStyle)
			ui.Show(func() bool { return len(a.activityDetailTools.Get()) > 0 }, func() {
				ui.Row().Style(activityToolRowStyle).Children(func() {
					ui.Text("Tools").Style(smallMutedStyle)
					ui.For(a.activityDetailTools, func(item activityTool) string { return item.key }, func(item activityTool) {
						lane, known := toolLane(item.tool.Name)
						if !known {
							chip(item.tool.Name)
							return
						}
						textColor := lane.text
						if item.tool.IsError {
							textColor = s.Palette.Danger
						}
						el := ui.Box().Style(chipStyle, s.Background(lane.face), s.BorderColor(lane.border))
						el.Children(func() {
							ui.Text(item.tool.Name).Style(rem(11), s.TextColor(textColor), s.SingleLine(true))
						})
					})
				})
			})
			area := ui.TextArea(a.activityDetail)
			area.ReadOnly(true)
			area.Label("Task log")
			area.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
		})
	})
}

func numberValue(value any) float64 {
	number, _ := value.(float64)
	return number
}

func (a *desktopApp) showActivityLog(item logs.TaskLog) {
	project := "(none)"
	if item.Project != nil && *item.Project != "" {
		project = *item.Project
	}
	var out strings.Builder
	fmt.Fprintf(&out, "Task: %s\nStatus: %s\nSource: %s\nProject: %s\nModel: %s/%s\nStarted: %s\nDuration: %dms\nTokens: input=%d output=%d cache-read=%d total=%d\n\n",
		item.TaskID, item.Status, item.Source, project, item.Provider, item.Model,
		time.UnixMilli(item.StartedAt).Local().Format(time.RFC3339), item.DurationMs,
		item.Usage.Input, item.Usage.Output, item.Usage.CacheRead, item.Usage.Total)
	if item.UserMessage != "" {
		out.WriteString("User\n----\n")
		out.WriteString(item.UserMessage)
		out.WriteString("\n\n")
	}
	if item.ReplyText != "" {
		out.WriteString("Assistant\n---------\n")
		out.WriteString(item.ReplyText)
		out.WriteString("\n\n")
	}
	if len(item.Tools) > 0 {
		fmt.Fprintf(&out, "Tools (%d)\n", len(item.Tools))
		for _, tool := range item.Tools {
			status := "ok"
			if tool.IsError {
				status = "error"
			}
			fmt.Fprintf(&out, "- %s [%s] %dms\n", tool.Name, status, tool.DurationMs)
		}
	}
	a.activityDetail.Set(out.String())
	a.activityDetailTools.Set(activityTools(item.Tools))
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
		a.win.Update(func() {
			if err != nil {
				a.activityError.Set("Cleanup failed: " + err.Error())
				return
			}
			a.activityError.Set("")
			a.showToastSuccess(fmt.Sprintf("Deleted %d log file(s), freed %s.", len(cleaned.Deleted), formatBytes(cleaned.FreedBytes)))
			a.loadActivityAsync()
		})
	}()
}
