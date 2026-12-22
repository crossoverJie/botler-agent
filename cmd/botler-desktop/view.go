package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

var (
	appRootStyle = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	mainColumn   = s.Of(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))

	sidebarFooterItemStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(6, 8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)))
	backendStatusStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(6, 8), s.Radius(6))
	shortcutButtonStyle = s.Of(s.Height(28), s.Padding(0, 8), s.Gap(5), s.Radius(6), s.MinWidth(0))
)

func (a *desktopApp) view() {
	c := ui.Current()
	applyTheme(c)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { a.pal.Open.Set(true) })
	ui.Watch(a.nav.Get, func(id, _ string) {
		if id != "" && a.terminalOpen.Peek() {
			a.closeTerminalOnly()
		}
	})
	ui.Box().Style(appRootStyle, backdropStyle()).Children(func() {
		backdropGlow()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.sidebarView()
			ui.Column().Style(mainColumn).Children(func() {
				a.topBarView()
				a.connectionBanner()
				ui.Show(a.terminalOpen, a.terminalView, func() {
					ui.Show(func() bool { return a.nav.Get() == "chat" }, a.chatView)
					ui.Show(func() bool { return a.nav.Get() == "schedules" }, a.scheduleView)
					ui.Show(func() bool { return a.nav.Get() == "search" }, a.searchView)
					ui.Show(func() bool { return a.nav.Get() == "data" }, a.dataView)
					ui.Show(func() bool { return a.nav.Get() == "activity" }, a.activityView)
				})
			})
		})
	})
	a.paletteView()
}

func (a *desktopApp) sidebarView() {
	c := ui.Current()
	bar := c.TitleBar()
	ui.Column().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		width := float32(200)
		if need := b.Left + b.ControlsLeft; need > width {
			width = need
		}
		return s.Of(
			s.Width(width),
			s.Height(s.Fill),
			s.Background(sidebarBG),
			s.BorderWidth(0, 1, 0, 0),
			s.BorderColor(s.Palette.Border),
			s.NoShrink(true),
		)
	})).Children(func() {
		ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
			return s.Of(s.Width(s.Fill), s.Height(max(bar.Get().Bottom, 16)))
		}))
		ui.Sidebar(a.nav, func() {
			ui.SidebarSection("Workspace", nil, func() {
				ui.SidebarItem("chat", icons.chat, pageTitle("chat"))
				ui.SidebarItem("schedules", icons.calendar, pageTitle("schedules"))
				ui.SidebarItem("search", icons.search, pageTitle("search"))
				ui.SidebarItem("data", icons.grid, pageTitle("data"))
				ui.SidebarItem("activity", icons.activity, pageTitle("activity"))
			})
		}).Label("Navigation").Style(s.Width(s.Fill), s.Grow(1), s.Background(sidebarBG), s.Padding(6, 8))
		ui.Column().Style(s.Padding(6, 8), s.Gap(4), s.NoShrink(true)).Children(func() {
			ui.Box().Focusable().Role(ui.RoleButton).Label("Settings").Style(sidebarFooterItemStyle).
				OnClick(a.openSettings).Children(func() {
				iconGlyph(icons.settings, 15)
				ui.Text("Settings").Style(s.Grow(1))
			})
			ui.Box().Style(s.Padding(2, 0)).Children(func() { ui.Divider() })
			a.backendStatusView()
		})
	})
}

func (a *desktopApp) topBarView() {
	c := ui.Current()
	bar := c.TitleBar()
	ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
		b := bar.Get()
		return s.Of(
			s.Width(s.Fill),
			s.Height(max(b.Height, 52)),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(10),
			s.Padding(0, b.Right+16, 0, b.Left+16),
			s.NoShrink(true),
		)
	})).Children(func() {
		ui.Text(func() string {
			if a.terminalOpen.Get() {
				return "Local Agent"
			}
			return pageTitle(a.nav.Get())
		}).Style(pageTitleStyle)
		ui.Show(a.terminalOpen, func() {
			ui.Text(a.terminalTitle).Style(smallMutedStyle, s.SingleLine(true))
		})
		ui.Spacer()
		ui.Show(func() bool {
			return !a.terminalOpen.Get() && a.nav.Get() == "chat"
		}, func() {
			iconTextButton(icons.refresh, "Refresh", a.refreshTimeline).Disabled(func() bool { return !a.isOnline() })
		})
		iconTextButton(icons.terminal, "Run Agent", a.runLocalAgent).Disabled(a.terminalOpen)
		cmd := ui.Button("").Label("Open command palette").Tooltip("Command palette").
			OnClick(func() { a.pal.Open.Set(true) }).Style(shortcutButtonStyle)
		cmd.Children(func() {
			iconGlyph(icons.command, 14)
			ui.Text("K").Style(s.FontSize(12), s.FontWeight(s.Medium))
		})
	})
}

func (a *desktopApp) backendStatusView() {
	statusColor := func() s.Color {
		switch a.conn.Get() {
		case "App backend", "External backend":
			return s.Palette.Success
		case "Connecting":
			return s.Palette.Warning
		default:
			return s.Palette.Danger
		}
	}
	ui.Box().
		Label(func() string {
			return a.backendStatusLabel() + " · " + a.connDetail.Get()
		}).
		Tooltip(func() string {
			return a.backendStatusLabel() + " · " + a.connDetail.Get()
		}).
		Style(backendStatusStyle).
		Children(func() {
			ui.Box().Style(s.Dynamic(func() s.Attr {
				return s.Of(s.Width(8), s.Height(8), s.Radius(999), s.Background(statusColor()), s.NoShrink(true))
			}))
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(a.backendStatusLabel).Style(s.FontSize(12), s.FontWeight(s.Medium), s.SingleLine(true))
				ui.Text(a.connDetail).Style(smallMutedStyle, s.SingleLine(true))
			})
		})
}

func (a *desktopApp) connectionBanner() {
	ui.Show(func() bool {
		return !a.terminalOpen.Get() && a.conn.Get() == "Offline"
	}, func() {
		banner(func() string { return "Backend unavailable: " + a.connDetail.Get() }, "Retry connection", a.retryConnection)
	})
}

func (a *desktopApp) retryConnection() {
	if a.profile.BackendRole == "app" {
		a.startBackend()
		return
	}
	a.connect()
}

func (a *desktopApp) paletteView() {
	command.Palette(a.pal, func() []command.Item { return a.commandItems() }, a.runCommand)
}

func (a *desktopApp) commandItems() []command.Item {
	items := []command.Item{
		{ID: "nav:chat", Title: "Chat", Detail: "Go to Chat", Keywords: "conversation timeline messages home"},
		{ID: "nav:schedules", Title: "Schedules", Detail: "Go to Schedules", Keywords: "cron tasks reminders"},
		{ID: "nav:search", Title: "Search", Detail: "Go to Search", Keywords: "history find messages"},
		{ID: "nav:data", Title: "Data", Detail: "Go to Data", Keywords: "projects files pages"},
		{ID: "nav:activity", Title: "Activity", Detail: "Go to Activity", Keywords: "logs tokens health"},
		{ID: "settings", Title: "Settings", Detail: "Open Botler settings", Keywords: "preferences configuration backend"},
	}
	seen := map[string]bool{}
	for _, project := range a.projects.Get() {
		if project.ID == "" || project.URL != "" {
			continue
		}
		id := "project:" + project.ID
		if seen[id] {
			continue
		}
		seen[id] = true
		title := project.Name
		if title == "" {
			title = project.ID
		}
		items = append(items, command.Item{
			ID:       id,
			Title:    title,
			Detail:   "Open Data project",
			Keywords: "project data " + project.ID + " " + project.Desc,
		})
	}
	items = append(items, command.Item{
		ID: "back-chat", Title: "Back to Chat", Detail: "Close the agent tab and return to Chat", Keywords: "chat back home",
	})
	return items
}

func (a *desktopApp) runCommand(id string) {
	switch {
	case id == "settings":
		a.openSettings()
	case id == "back-chat":
		a.nav.Set("chat")
		if a.terminalOpen.Peek() {
			a.closeAgentTab()
		}
	case strings.HasPrefix(id, "nav:"):
		if a.terminalOpen.Peek() {
			a.closeTerminalOnly()
		}
		a.nav.Set(strings.TrimPrefix(id, "nav:"))
	case strings.HasPrefix(id, "project:"):
		project, ok := a.projectByID(strings.TrimPrefix(id, "project:"))
		if !ok {
			return
		}
		if a.terminalOpen.Peek() {
			a.closeTerminalOnly()
		}
		a.nav.Set("data")
		a.openProject(project)
	}
}
