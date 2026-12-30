package main

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type terminalSession struct {
	term    *terminal.Terminal
	command string
	dir     string
}

func defaultShell() string {
	if shell := strings.TrimSpace(os.Getenv("SHELL")); shell != "" {
		return shell
	}
	if runtime.GOOS == "darwin" {
		return "/bin/zsh"
	}
	if runtime.GOOS == "windows" {
		return "powershell.exe"
	}
	return "/bin/sh"
}

// runLocalAgent opens the chosen built-in agent in the local terminal tab.
// The login shell inherits DATA_ROOT and BOTLER_CONFIG_DIR and starts in
// DATA_ROOT, so the agent works against the data projects.
// agentLaunchCommand runs command through an interactive login shell, the
// way a terminal window starts: the shell's rc files load PATH entries such
// as fnm/nvm/volta node versions and aliases that a non-interactive shell
// would miss (for example CodeBuddy needs the node from the shell rc).
func agentLaunchCommand(shell, command string) []string {
	if runtime.GOOS == "windows" {
		return []string{shell, "-NoLogo", "-NoExit", "-Command", command}
	}
	return []string{shell, "-lic", "exec " + command}
}

func (a *desktopApp) runLocalAgent(agent localAgent) {
	if agent.Bin == "" {
		return
	}
	a.terminalAgent = agent
	if a.terminal != nil {
		a.terminal.term.Close()
		a.terminal = nil
	}
	a.terminalSeq++
	seq := a.terminalSeq
	a.terminalOpen.Set(true)
	a.terminalExited.Set(false)
	a.terminalPrepare.Set(true)
	a.terminalError.Set("")
	a.terminalTitle.Set("Preparing " + agent.Name)
	go func() {
		_, err := terminal.LibraryPath()
		a.win.Update(func() {
			if seq != a.terminalSeq {
				return
			}
			a.terminalPrepare.Set(false)
			if err != nil {
				a.terminalError.Set("Could not prepare the local terminal: " + err.Error())
				a.terminalTitle.Set("Local Agent unavailable")
				return
			}
			a.startLocalAgent()
		})
	}()
}

// localAgentEnv returns the DATA_ROOT and BOTLER_CONFIG_DIR overrides passed
// to the local agent. Empty values are omitted rather than set to "", so an
// unset path does not shadow a value inherited from the login shell.
func localAgentEnv(profile desktopclient.Profile) []string {
	env := make([]string, 0, 2)
	if root := strings.TrimSpace(profile.DataRoot); root != "" {
		env = append(env, "DATA_ROOT="+root)
	}
	if cfg := strings.TrimSpace(profile.ConfigDir); cfg != "" {
		env = append(env, "BOTLER_CONFIG_DIR="+cfg)
	}
	return env
}

func (a *desktopApp) startLocalAgent() {
	agent := a.terminalAgent
	command := agent.Bin
	dir := strings.TrimSpace(a.profile.DataRoot)
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		if home, homeErr := os.UserHomeDir(); homeErr == nil {
			dir = home
		}
	}
	launch := agentLaunchCommand(defaultShell(), command)
	env := localAgentEnv(a.profile)
	term, err := terminal.New(terminal.Options{
		Command: launch,
		Dir:     dir,
		Env:     env,
		OnExit: func(code int) {
			a.win.Update(func() {
				a.terminalExited.Set(true)
				a.terminalTitle.Set(fmt.Sprintf("%s · exited (%d)", agent.Name, code))
			})
		},
	})
	if err != nil {
		a.terminalError.Set("Could not start the local agent: " + err.Error())
		a.terminalTitle.Set("Local Agent unavailable")
		return
	}
	a.terminal = &terminalSession{term: term, command: command, dir: dir}
	a.terminalExited.Set(false)
	a.terminalTitle.Set(agent.Name + " · " + dir)
}

func (a *desktopApp) terminalView() {
	ui.Show(func() bool { return a.terminalViewState() == "running" }, func() {
		ui.Column().Key("terminal:running").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
			ui.Row().Style(pageHeaderStyle, s.NoShrink(true)).Children(func() {
				iconTextButton(icons.chevronLeft, "Back to Chat", a.closeAgentTab)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(a.terminalTitle).Style(pageTitleStyle).Style(s.SingleLine(true))
					ui.Text(a.terminal.dir).Style(smallMutedStyle).Style(s.SingleLine(true))
				})
				ui.Show(a.terminalExited, func() {
					iconTextButton(icons.refresh, "Run again", func() { a.launchAgent(a.terminalAgent) })
				})
				iconTextButton(icons.stop, "Stop", a.stopAgent).Disabled(a.terminalExited)
				ui.Button("Close tab").OnClick(a.closeAgentTab)
			})
			ui.Box().Style(pageBody, s.Padding(0, 12, 12, 12)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinHeight(0), s.Radius(10), s.Overflow(s.Clip),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Background(s.Palette.Surface)).Children(func() {
					terminal.View(a.terminal.term).
						Style(s.Width(s.Fill), s.Height(s.Fill)).
						Focus()
				})
			})
		})
	})
	ui.Show(func() bool { return a.terminalViewState() == "preparing" }, func() {
		ui.Column().Key("terminal:preparing").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
			pageHeader("Local Agent", "Runs in a native terminal on this computer", nil)
			emptyStateView(icons.terminal, "Preparing the local terminal...", "Loading the Ghostty terminal runtime.", "Close tab", a.closeAgentTab)
		})
	})
	ui.Show(func() bool { return a.terminalViewState() == "error" }, func() {
		ui.Column().Key("terminal:error").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
			pageHeader("Local Agent", "Runs in a native terminal on this computer", nil)
			ui.Column().Style(emptyStateStyle).Children(func() {
				ui.Box().Style(emptyIconWrap).Children(func() {
					ui.Icon(icons.alert).Style(s.Width(22), s.Height(22), s.TextColor(s.Palette.Danger))
				})
				ui.Text("Could not start the local agent").Style(rem(16), s.FontWeight(s.Semibold), s.TextColor(s.Palette.Text))
				ui.Text(a.terminalError).Style(mutedTextStyle, s.TextAlign(s.Center), s.MaxWidth(440))
				ui.Row().Style(s.Gap(8), s.Align(s.Center)).Children(func() {
					ui.PrimaryButton("Retry").OnClick(func() { a.launchAgent(a.terminalAgent) })
					ui.Button("Close tab").OnClick(a.closeAgentTab)
				})
			})
		})
	})
	ui.Show(func() bool { return a.terminalViewState() == "empty" }, func() {
		ui.Column().Key("terminal:empty").Style(pageColumn, motionPage, pageEnter, pageExit).Children(func() {
			pageHeader("Local Agent", "Runs in a native terminal on this computer", nil)
			emptyStateView(icons.terminal, "No local agent is running.", "", "Run Agent", a.pickLocalAgent)
		})
	})
}

func (a *desktopApp) terminalViewState() string {
	preparing := a.terminalPrepare.Get()
	message := a.terminalError.Get()
	if a.terminal != nil && a.terminal.term != nil {
		return "running"
	}
	if preparing {
		return "preparing"
	}
	if message != "" {
		return "error"
	}
	return "empty"
}

func (a *desktopApp) stopAgent() {
	if a.terminal == nil || a.terminal.term == nil || a.terminalExited.Peek() {
		return
	}
	a.terminal.term.Send([]byte{3})
	name := a.terminalAgent.Name
	if name == "" {
		name = a.terminal.command
	}
	a.terminalTitle.Set(name + " · stopping")
}

func (a *desktopApp) closeTerminalOnly() {
	a.terminalSeq++
	if a.terminal != nil && a.terminal.term != nil {
		_ = a.terminal.term.Close()
	}
	a.terminal = nil
	a.terminalOpen.Set(false)
	a.terminalExited.Set(false)
	a.terminalPrepare.Set(false)
	a.terminalError.Set("")
}

func (a *desktopApp) closeAgentTab() {
	a.closeTerminalOnly()
	a.nav.Set("chat")
}
