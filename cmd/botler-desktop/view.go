package main

import (
	"strings"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

var (
	appRootStyle         = s.Of(s.Width(s.Fill), s.Height(s.Fill))
	appShellStyle        = s.Of(s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(0))
	mainColumn           = s.Of(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	contentCardStyle     = s.Of(cardSurfaceStyle, s.Grow(1), s.MinWidth(0), s.MinHeight(0), s.Height(s.Fill))
	mainSidebarCardStyle = s.Of(cardSurfaceStyle, s.Width(mainSidebarWidth), s.Height(s.Fill), s.NoShrink(true))

	sidebarFooterItemStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(6, 8), s.Radius(6), s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.Pressed(s.Background(s.Palette.SurfacePressed)))
	statusDotStyle = s.Of(s.Width(8), s.Height(8), s.Radius(999), s.NoShrink(true))

	// statusBarStyle is the optional 24 DIP strip along the bottom of the
	// main window, styled as a quiet Mojian-style status bar.
	statusBarStyle = s.Of(s.Width(s.Fill), s.Height(24), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8),
		s.Padding(0, 12), s.Background(s.Transparent), s.BorderWidth(1, 0, 0, 0), s.BorderColor(tokens.Divider), s.NoShrink(true))
	statusBarButtonStyle = s.Of(s.Height(20), s.Padding(0, 6), s.Radius(4), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(5),
		s.Hover(s.Background(tokens.Hover)), s.Pressed(s.Background(tokens.Pressed)), motionColors)
)

func (a *desktopApp) view() {
	c := ui.Current()
	applyTheme(c)
	ui.Shortcut(ui.Cmd, ui.KeyK, func() { a.pal.Open.Set(true) })
	ui.Watch(a.nav.Get, func(id, _ string) {
		if id != "" && a.terminalOpen.Peek() {
			a.closeTerminalOnly()
		}
		if id == "chat" && !a.terminalOpen.Peek() && a.appFrontmost() {
			a.markAllRead()
		}
		// Choosing Data itself shows the project library; shortcuts and
		// View all reach a project through the same page.
		if id == "data" {
			if a.sidebarProjectNav {
				a.sidebarProjectNav = false
			} else {
				a.activeProject.Set("")
			}
		}
	})
	ui.Box().Style(appRootStyle, backdropStyle()).Children(func() {
		backdropGlow()
		ui.Column().Style(appShellStyle).Children(func() {
			a.topBarView()
			ui.Row().Style(contentRowStyle).Children(func() {
				a.sidebarView()
				a.contentCardView()
			})
			a.statusBarView()
		})
	})
	a.paletteView()
	a.agentPickerView()
	a.dataRootPromptView()
	a.imagePreviewView()
	a.toastView(toastScopeMain)
}

// contentCardView draws the right-hand card: the connection banner and the
// page in view (or the local agent terminal tab).
func (a *desktopApp) contentCardView() {
	ui.Column().Style(contentCardStyle, s.Radius(a.mainShellRadius)).Children(func() {
		a.connectionBanner()
		ui.Show(a.terminalOpen, a.terminalView, func() {
			ui.Show(func() bool { return a.nav.Get() == "chat" }, a.chatView)
			ui.Show(func() bool { return a.nav.Get() == "search" }, a.searchView)
			ui.Show(func() bool { return a.nav.Get() == "data" }, a.dataView)
			ui.Show(func() bool { return a.nav.Get() == "activity" }, a.activityView)
		})
	})
}

func (a *desktopApp) sidebarView() {
	ui.Column().Style(mainSidebarCardStyle, s.Radius(a.mainShellRadius)).Children(func() {
		ui.ScrollView().Style(sidebarScrollStyle).Children(func() {
			ui.Column().Style(sidebarStackStyle).Children(func() {
				ui.Sidebar(a.nav, func() {
					ui.SidebarSection("Conversation", nil, func() {
						ui.SidebarItem("chat", icons.chat, pageTitle("chat"))
						ui.SidebarItem("search", icons.search, pageTitle("search"))
					})
					ui.SidebarSection("Workspace", nil, func() {
						ui.SidebarItem("data", icons.grid, pageTitle("data"))
						ui.SidebarItem("activity", icons.activity, pageTitle("activity"))
					})
				}).Label("Navigation").Style(sidebarNavStyle)
				a.sidebarProjectsView()
				ui.Box().Style(sidebarElasticStyle)
				a.sidebarHeatmapView()
				a.sidebarWeekView()
			})
		})
		ui.Column().Style(s.Padding(6, 8), s.NoShrink(true)).Children(func() {
			ui.Box().Focusable().Role(ui.RoleButton).Label("Settings").Style(sidebarFooterItemStyle).
				OnClick(a.openSettings).Children(func() {
				iconGlyph(icons.settings, 15)
				ui.Text("Settings").Style(s.Grow(1))
			})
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
			s.Height(max(b.Height, titleBarHeight)),
			s.Direction(s.Horizontal),
			s.Align(s.Center),
			s.Gap(10),
			s.Padding(0, b.Right+16, 0, b.Left+16),
			s.NoShrink(true),
		)
	})).Children(func() {
		brandMark(brandBitmap(20), 20, 6).Label("Botler logo").AccessHidden(true).Tooltip("Botler")
		a.backendChipView()
		ui.Spacer()
		actions := ui.Row().Style(actionTrackStyle, s.BorderWidth(1), s.BorderColor(tokens.TrackBorder), motionColors)
		trackSurface(actions, tokens.Track)
		actions.Children(func() {
			ui.Toolbar(func() {
				ui.Show(func() bool {
					return !a.terminalOpen.Get() && a.nav.Get() == "chat"
				}, func() {
					refresh := toolbarIconButton(icons.refresh, "Refresh timeline", a.refreshTimeline).
						Disabled(func() bool { return !a.isOnline() })
					refresh.Tooltip("Refresh timeline")
				})
				toolbarIconButton(icons.terminal, "Run Agent", a.pickLocalAgent).Disabled(a.terminalOpen)
				cmd := toolbarIconButton(icons.command, "Open command palette", func() { a.pal.Open.Set(true) })
				cmd.Tooltip("Command palette (⌘K)")
			}).Label("Page actions").Style(s.Padding(0), s.Gap(2))
		})
	})
}

// modelLabel is the active provider/model pair, or "" when the backend has
// not reported one yet. Callers read it in a tracked binding.
func (a *desktopApp) modelLabel() string {
	health := a.health.Get()
	if health.Model == "" {
		return ""
	}
	if health.Provider == "" {
		return health.Model
	}
	return health.Provider + "/" + health.Model
}

// backendChipView is the quiet connection chip in the title bar: the one
// place the window states the backend role and connection state. The
// active model, version and raw connection detail stay in its tooltip and
// accessible label instead of repeating what the composer and status bar
// already show.
func (a *desktopApp) backendChipView() {
	statusColor := func() s.Color {
		switch a.conn.Get() {
		case "App backend", "External backend":
			return tokens.Success
		case "Connecting":
			return tokens.Warning
		default:
			return tokens.Danger
		}
	}
	full := func() string {
		text := a.backendStatusLabel()
		if model := a.modelLabel(); model != "" {
			text += " · " + model
		}
		// The raw connection detail often repeats the version and model
		// (for example "2.0.2 · provider/model"); add only the parts the
		// label does not already carry.
		for _, part := range strings.Split(a.connDetail.Get(), " · ") {
			part = strings.TrimSpace(part)
			if part != "" && !strings.Contains(text, part) {
				text += " · " + part
			}
		}
		if version := a.health.Get().Version; version != "" && !strings.Contains(text, version) {
			text += " · " + version
		}
		return text
	}
	chip := ui.Row().Style(trackChipStyle, s.BorderWidth(1), s.BorderColor(tokens.TrackBorder), motionColors).
		Label(full).Tooltip(full)
	trackSurface(chip, tokens.Track)
	chip.Children(func() {
		ui.Box().Style(statusDotStyle, s.Dynamic(func() s.Attr { return s.Background(statusColor()) }))
		ui.Text(a.backendStatusLabel).Style(rem(12), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.SingleLine(true), s.NoShrink(true))
	})
}

// backendStatusColor is the dot color for the current connection state.
func (a *desktopApp) backendStatusColor() s.Color {
	switch a.conn.Get() {
	case "App backend", "External backend":
		return tokens.Success
	case "Connecting":
		return tokens.Warning
	default:
		return tokens.Danger
	}
}

// backendShortStatus is the one-word connection state used in compact
// status lines.
func (a *desktopApp) backendShortStatus() string {
	switch a.conn.Get() {
	case "App backend", "External backend":
		return "Connected"
	case "Connecting":
		return "Connecting"
	default:
		return "Offline"
	}
}

// statusBarView is the optional quiet bottom strip: backend state and
// version on the left, the active model, token total, current project and
// a way into Activity on the right.
func (a *desktopApp) statusBarView() {
	ui.Show(a.showStatusBar, func() {
		ui.Row().Style(statusBarStyle).Label("Status bar").Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(999), s.NoShrink(true),
				s.Dynamic(func() s.Attr { return s.Background(a.backendStatusColor()) }))
			ui.Text(a.backendShortStatus).Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
			ui.Show(func() bool { return a.health.Get().Version != "" }, func() {
				ui.Text(func() string { return a.health.Get().Version }).Style(smallFaintStyle, s.SingleLine(true))
			})
			ui.Spacer()
			ui.Show(func() bool { return a.modelLabel() != "" }, func() {
				model := ui.ButtonBase().Label("Copy model name").Tooltip("Copy model name").OnClick(func() {
					label := a.modelLabel()
					mygo.Clipboard.WriteText(label)
					a.showToastSuccess("Copied " + label)
				}).Style(statusBarButtonStyle)
				model.Children(func() {
					iconGlyph(icons.sliders, 12)
					ui.Text(a.modelLabel).Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
				})
			})
			ui.Show(func() bool { return a.activitySummary.Get().Token.Total > 0 }, func() {
				ui.Text(func() string {
					return formatCompact(a.activitySummary.Get().Token.Total) + " tokens"
				}).Style(smallFaintStyle, s.SingleLine(true)).Tooltip(func() string {
					return formatExactCount(int64(a.activitySummary.Get().Token.Total)) + " tokens"
				})
			})
			ui.Show(func() bool { return a.activeProjectName() != "" }, func() {
				ui.Text(a.activeProjectName).Style(smallFaintStyle, s.SingleLine(true))
			})
			activity := ui.ButtonBase().Label("Open Activity").Tooltip("Open Activity").OnClick(func() {
				if a.terminalOpen.Peek() {
					a.closeTerminalOnly()
				}
				a.nav.Set("activity")
			}).Style(statusBarButtonStyle)
			activity.Children(func() {
				iconGlyph(icons.activity, 12)
				ui.Text("Activity").Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
			})
		})
	})
}

// activeProjectName is the display name of the open Data project, or "".
func (a *desktopApp) activeProjectName() string {
	id := a.activeProject.Get()
	if id == "" {
		return ""
	}
	for _, project := range a.projects.Get() {
		if project.ID == id {
			if project.Name != "" {
				return project.Name
			}
			return project.ID
		}
	}
	return id
}

func (a *desktopApp) connectionBanner() {
	ui.Show(func() bool {
		return !a.terminalOpen.Get() && a.conn.Get() == "Offline"
	}, func() {
		ui.Show(a.connectionBusy, func() {
			ui.Row().Style(bannerStyle).Children(func() {
				ui.Spinner().Label("Connecting to backend").Style(s.TextColor(tokens.TextMuted))
				ui.Text("Connecting to the backend…").Style(smallMutedStyle, s.Grow(1), s.MinWidth(0))
			})
		}, func() {
			banner(func() string { return "Backend unavailable: " + a.connDetail.Get() }, "Retry connection", a.retryConnection)
		})
	})
	ui.Show(func() bool {
		return !a.terminalOpen.Get() && a.isOnline() && a.showConnectionResultBanner()
	}, a.connectionResultBannerView)
}

func (a *desktopApp) retryConnection() {
	if a.profile.Role == desktopclient.RoleServerApp {
		a.startBackend()
		return
	}
	a.connectWith(connTriggerRetry)
}

func (a *desktopApp) commandItems() []command.Item {
	items := []command.Item{
		{ID: "nav:chat", Title: "Chat", Detail: "Go to Chat", Keywords: "conversation timeline messages home"},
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
