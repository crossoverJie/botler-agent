package main

import (
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	schedulesPage = s.Of(s.Width(s.Fill), s.Grow(1), s.Direction(s.Horizontal), s.MinHeight(0))
	scheduleList  = s.Of(s.Width(300), s.Height(s.Fill), s.MinWidth(0), s.Padding(10), s.Gap(8),
		s.Background(s.Palette.Surface), s.BorderWidth(0, 1, 0, 0), s.BorderColor(s.Palette.Border))
	scheduleEditor  = s.Of(s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Padding(18), s.Gap(12))
	scheduleCard    = s.Of(listRowStyle, s.Gap(3))
	scheduleInput   = s.Of(s.Width(s.Fill))
	scheduleRunItem = s.Of(s.Width(s.Fill), s.Padding(8, 10), s.Gap(2), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(8))
	scheduleFormCard = s.Of(cardBoxStyle, s.Gap(12))
)

func (a *desktopApp) loadSchedulesAsync() {
	client := a.client
	if client == nil {
		a.schedules.Set([]scheduler.Schedule{})
		return
	}
	go func() {
		items, err := client.Schedules(a.rootCtx)
		a.win.Update(func() {
			if err != nil {
				a.scheduleError.Set("Could not load schedules: " + err.Error())
				return
			}
			if items == nil {
				items = []scheduler.Schedule{}
			}
			a.schedules.Set(items)
			a.scheduleError.Set("")
			if selected := a.scheduleSelected.Peek(); selected != "" {
				for _, item := range items {
					if item.ID == selected {
						a.editSchedule(item)
						return
					}
				}
				a.scheduleSelected.Set("")
			}
			if len(items) > 0 {
				a.editSchedule(items[0])
			}
		})
	}()
}

func (a *desktopApp) newSchedule() {
	a.scheduleSelected.Set("")
	a.scheduleMessage.Set("")
	a.scheduleKind.Set("cron")
	a.scheduleExpr.Set("")
	a.scheduleTZ.Set(scheduler.DefaultTZ)
	a.scheduleEnabled.Set(true)
	a.schedulePreview.Set("")
	a.scheduleError.Set("")
	a.scheduleRuns.Set([]logs.TaskLog{})
}

func (a *desktopApp) editSchedule(item scheduler.Schedule) {
	a.scheduleSelected.Set(item.ID)
	a.scheduleMessage.Set(item.Message)
	a.scheduleTZ.Set(item.Timezone)
	if a.scheduleTZ.Peek() == "" {
		a.scheduleTZ.Set(scheduler.DefaultTZ)
	}
	a.scheduleEnabled.Set(item.Enabled)
	switch {
	case item.Cron != "":
		a.scheduleKind.Set("cron")
		a.scheduleExpr.Set(item.Cron)
	case item.Interval != "":
		a.scheduleKind.Set("interval")
		a.scheduleExpr.Set(item.Interval)
	case item.At != "":
		a.scheduleKind.Set("at")
		a.scheduleExpr.Set(item.At)
	case item.Once != "":
		a.scheduleKind.Set("once")
		a.scheduleExpr.Set(item.Once)
	default:
		a.scheduleKind.Set("cron")
		a.scheduleExpr.Set("")
	}
	a.scheduleError.Set("")
	a.previewSchedule()
	a.loadScheduleRuns(item.ID)
}

func (a *desktopApp) scheduleView() {
	ui.Column().Style(pageColumn).Children(func() {
		pageHeader("Schedules", func() string {
			if a.isOnline() {
				return fmt.Sprintf("%d entries", len(a.schedules.Get()))
			}
			return "Offline"
		}, func() {
			primaryIconButton(icons.plus, "New schedule", a.newSchedule).Disabled(func() bool { return !a.isOnline() })
			iconButton(icons.refresh, "Refresh schedules", a.loadSchedulesAsync).Disabled(func() bool { return !a.isOnline() })
			iconMenuButton(icons.more, "More schedule actions", func(menu *ui.Menu) {
				menu.Item("Delete selected schedule").OnClick(a.deleteSelectedSchedule)
			})
		})
		ui.Show(func() bool { return a.scheduleError.Get() != "" }, func() {
			banner(a.scheduleError, "Dismiss", func() { a.scheduleError.Set("") })
		})
		ui.Show(func() bool { return !a.isOnline() }, func() {
			ui.Column().Style(pageBody).Children(func() {
				emptyStateView(icons.calendar, "Schedules unavailable", "Connect to a backend to manage schedules.", "", nil)
			})
		}, func() {
			ui.Row().Style(schedulesPage).Children(func() {
				ui.Column().Style(scheduleList).Children(func() {
					ui.Show(func() bool { return len(a.schedules.Get()) == 0 }, func() {
						ui.Text("No schedules yet").Style(smallMutedStyle)
					})
					ui.List(a.schedules, func(item scheduler.Schedule) string { return item.ID }, a.scheduleRow).
						Select(a.scheduleSelected).
						OnActivate(a.editSchedule).
						RowStyle(s.Padding(0, 0, 4, 0)).
						Style(s.Grow(1), s.MinHeight(0)).
						Label("Schedule list")
				})
				ui.ScrollView().Style(scheduleEditor).Children(func() {
					a.scheduleEditorView()
				})
			})
		})
	})
}

func (a *desktopApp) scheduleRow(item scheduler.Schedule, row ui.ListRow) {
	title := item.Message
	if title == "" {
		title = item.Script
	}
	if title == "" {
		title = "Untitled schedule"
	}
	state := "Paused"
	if item.Enabled {
		state = "Enabled"
	}
	el := ui.Column().Style(scheduleCard, s.Dynamic(func() s.Attr {
		if row.Selected() {
			return s.Of(s.BorderColor(s.Palette.Accent), s.Background(s.Palette.SurfaceHover))
		}
		return s.Attr{}
	}))
	el.Children(func() {
		ui.Text(truncateText(title, 44)).Style(s.FontWeight(s.Medium), s.MaxLines(2))
		ui.Text(item.Trigger() + " · " + state).Style(smallMutedStyle)
	})
}

func (a *desktopApp) scheduleEditorView() {
	ui.Text(func() string {
		if a.scheduleSelected.Get() == "" {
			return "New schedule"
		}
		return "Edit schedule"
	}).Style(s.FontSize(15), s.FontWeight(s.Semibold))

	ui.Column().Style(scheduleFormCard).Children(func() {
		formField("Message", func() {
			area := ui.TextArea(a.scheduleMessage).
				Lines(3, 8).
				Placeholder("Instruction sent when the schedule fires")
			area.Label("Message")
			area.Style(scheduleInput)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.End)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				formField("Trigger", func() {
					ui.Select(a.scheduleKind, []string{"cron", "interval", "at", "once"}).
						Style(scheduleInput).Label("Trigger")
				})
			})
			ui.Column().Style(s.Grow(2), s.MinWidth(0), s.Gap(4)).Children(func() {
				formField("Expression", func() {
					ui.TextInput(a.scheduleExpr).
						Placeholder("0 8 * * * · 30m · 08:00 · 2026-08-20T22:00:00+08:00").
						Style(scheduleInput).Label("Expression")
				})
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(10), s.Align(s.End)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(4)).Children(func() {
				formField("Timezone", func() {
					ui.TextInput(a.scheduleTZ).
						Placeholder(scheduler.DefaultTZ).
						Style(scheduleInput).Label("Timezone")
				})
			})
			ui.Checkbox(a.scheduleEnabled, "Enabled")
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
			ui.Button("Preview next fire").OnClick(a.previewSchedule)
			ui.PrimaryButton("Save schedule").OnClick(a.saveSchedule).Disabled(func() bool {
				return !a.isOnline() || strings.TrimSpace(a.scheduleMessage.Get()) == "" || strings.TrimSpace(a.scheduleExpr.Get()) == ""
			})
			ui.Text(a.schedulePreview).Style(smallMutedStyle)
		})
	})

	ui.Column().Style(scheduleFormCard).Children(func() {
		ui.Text("Run history").Style(sectionTitleStyle)
		ui.Show(func() bool { return len(a.scheduleRuns.Get()) == 0 }, func() {
			ui.Text("No runs recorded for this schedule.").Style(smallMutedStyle)
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
				ui.For(a.scheduleRuns, func(item logs.TaskLog) string { return item.ID }, func(item logs.TaskLog) {
					ui.Column().Style(scheduleRunItem).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Text(a.formatTime(item.StartedAt)).Style(smallMutedStyle)
							ui.Text(string(item.Status)).Style(s.Grow(1))
						})
						ui.Text(truncateText(item.ReplyText, 180)).Style(smallMutedStyle)
					})
				})
			})
		})
	})
}

func (a *desktopApp) scheduleCandidate() scheduler.Schedule {
	item := scheduler.Schedule{}
	selected := a.scheduleSelected.Peek()
	for _, existing := range a.schedules.Peek() {
		if existing.ID == selected {
			item = existing
			break
		}
	}
	if item.ID == "" {
		item.ID = fmt.Sprintf("sched-%d", time.Now().UnixNano())
	}
	item.Message = strings.TrimSpace(a.scheduleMessage.Peek())
	item.Timezone = strings.TrimSpace(a.scheduleTZ.Peek())
	if item.Timezone == "" {
		item.Timezone = scheduler.DefaultTZ
	}
	item.Enabled = a.scheduleEnabled.Peek()
	item.Cron, item.Interval, item.At, item.Once = "", "", "", ""
	expr := strings.TrimSpace(a.scheduleExpr.Peek())
	switch a.scheduleKind.Peek() {
	case "interval":
		item.Interval = expr
	case "at":
		item.At = expr
	case "once":
		item.Once = expr
	default:
		item.Cron = expr
	}
	return item
}

func (a *desktopApp) previewSchedule() {
	client := a.client
	if client == nil {
		a.schedulePreview.Set("Connect to preview the next fire.")
		return
	}
	item := a.scheduleCandidate()
	go func() {
		preview, err := client.PreviewSchedule(a.rootCtx, item)
		a.win.Update(func() {
			if err != nil {
				a.schedulePreview.Set("Invalid schedule: " + err.Error())
				return
			}
			if preview.Next == nil {
				a.schedulePreview.Set("No upcoming fire")
				return
			}
			a.schedulePreview.Set("Next: " + time.UnixMilli(*preview.Next).Local().Format("Mon, Jan 2 15:04"))
		})
	}()
}

func (a *desktopApp) saveSchedule() {
	client := a.client
	if client == nil {
		a.scheduleError.Set("Backend is offline.")
		return
	}
	candidate := a.scheduleCandidate()
	if candidate.Message == "" || candidate.Trigger() == "" {
		a.scheduleError.Set("Message and trigger are required.")
		return
	}
	items := append([]scheduler.Schedule(nil), a.schedules.Peek()...)
	replaced := false
	for i := range items {
		if items[i].ID == candidate.ID {
			items[i] = candidate
			replaced = true
			break
		}
	}
	if !replaced {
		items = append(items, candidate)
	}
	go func() {
		saved, err := client.SaveSchedules(a.rootCtx, items)
		a.win.Update(func() {
			if err != nil {
				a.scheduleError.Set("Save failed: " + err.Error())
				return
			}
			a.schedules.Set(saved)
			a.scheduleSelected.Set(candidate.ID)
			a.scheduleError.Set("")
			a.schedulePreview.Set("Saved")
			a.loadScheduleRuns(candidate.ID)
		})
	}()
}

func (a *desktopApp) deleteSelectedSchedule() {
	client := a.client
	selected := a.scheduleSelected.Peek()
	if client == nil || selected == "" {
		return
	}
	items := make([]scheduler.Schedule, 0, len(a.schedules.Peek()))
	for _, item := range a.schedules.Peek() {
		if item.ID != selected {
			items = append(items, item)
		}
	}
	go func() {
		saved, err := client.SaveSchedules(a.rootCtx, items)
		a.win.Update(func() {
			if err != nil {
				a.scheduleError.Set("Delete failed: " + err.Error())
				return
			}
			a.schedules.Set(saved)
			a.scheduleError.Set("")
			a.newSchedule()
			if len(saved) > 0 {
				a.editSchedule(saved[0])
			}
		})
	}()
}

func (a *desktopApp) loadScheduleRuns(id string) {
	client := a.client
	if client == nil || id == "" {
		a.scheduleRuns.Set([]logs.TaskLog{})
		return
	}
	go func() {
		page, err := client.ScheduleRuns(a.rootCtx, id, 20, 0)
		if err != nil {
			return
		}
		a.win.Update(func() {
			if a.scheduleSelected.Peek() == id {
				a.scheduleRuns.Set(page.Logs)
			}
		})
	}()
}
