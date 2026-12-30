package main

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// localAgent is one built-in coding agent the desktop can launch in its
// local terminal tab. Bin is looked up on the login shell's PATH and run
// there; DATA_ROOT and BOTLER_CONFIG_DIR reach it as inherited environment
// variables, with DATA_ROOT as the working directory.
type localAgent struct {
	ID   string
	Name string
	Bin  string
	// Logo names the vendored icon file, resolved at render time because
	// the vendored icon map fills in init, after package variables.
	Logo string
}

func (a localAgent) logo() *ui.SVG { return vendoredIcon(a.Logo) }

// localAgents is the built-in agent list in display order.
var localAgents = []localAgent{
	{ID: "claude-code", Name: "Claude Code", Bin: "claude", Logo: "si-claude"},
	{ID: "codex", Name: "Codex", Bin: "codex", Logo: "si-openai"},
	{ID: "opencode", Name: "OpenCode", Bin: "opencode", Logo: "si-opencode"},
	{ID: "pi", Name: "Pi", Bin: "pi", Logo: "pi"},
	{ID: "copilot", Name: "GitHub Copilot", Bin: "copilot", Logo: "si-githubcopilot"},
	{ID: "codebuddy", Name: "CodeBuddy", Bin: "codebuddy", Logo: "si-codebuddy"},
}

func agentByID(id string) (localAgent, bool) {
	for _, agent := range localAgents {
		if agent.ID == id {
			return agent, true
		}
	}
	return localAgent{}, false
}

// agentLookupScript prints "bin<TAB>path" for each built-in binary the
// login shell resolves. It runs in the same shell and mode as the terminal
// launch, so an app started from Finder finds CLIs on the user's PATH
// rather than the stripped one the app process inherited.
//
// The caller runs it with -lic, not -lc: interactive rc files put node
// managers such as fnm on PATH, and an agent launched without them can
// fail on the wrong node version. Interactive rc files may also define a
// binary as a shell function or alias, which command -v names without a
// path; type -P (bash) and whence -p (zsh) then resolve the real binary.
func agentLookupScript() string {
	bins := make([]string, 0, len(localAgents))
	for _, agent := range localAgents {
		bins = append(bins, agent.Bin)
	}
	return `for b in ` + strings.Join(bins, " ") + `; do p=$(command -v "$b" 2>/dev/null); case "$p" in /*) ;; *) p=$(type -P "$b" 2>/dev/null);; esac; case "$p" in /*) ;; *) p=$(whence -p "$b" 2>/dev/null);; esac; case "$p" in /*) printf '%s\t%s\n' "$b" "$p";; esac; done`
}

// parseAgentLookup maps the lookup's output to resolved command paths,
// keyed by agent ID.
func parseAgentLookup(output string) map[string]string {
	byBin := map[string]localAgent{}
	for _, agent := range localAgents {
		byBin[agent.Bin] = agent
	}
	paths := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		bin, path, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if !ok || path == "" {
			continue
		}
		if agent, ok := byBin[bin]; ok {
			paths[agent.ID] = path
		}
	}
	return paths
}

// detectLocalAgents runs the lookup in an interactive login shell, the
// same mode agentLaunchCommand uses, so PATH entries from the shell rc
// (nvm, fnm, volta and similar) decide what is found and what can launch.
// It returns nil when the shell could not be started, so a failed scan
// keeps the last result instead of hiding every agent.
func detectLocalAgents(ctx context.Context) map[string]string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, defaultShell(), "-lic", agentLookupScript()).Output()
	if err != nil {
		return nil
	}
	return parseAgentLookup(string(out))
}

// detectAgentsAsync scans the login shell for the built-in agents and
// stores what it finds; it runs at startup and from the settings page.
func (a *desktopApp) detectAgentsAsync() {
	if a.agentScanning {
		return
	}
	a.agentScanning = true
	go func() {
		paths := detectLocalAgents(a.rootCtx)
		a.postMain(func() {
			a.agentScanning = false
			if paths != nil {
				a.agentPaths.Set(paths)
			}
		})
	}()
}

func (a *desktopApp) agentPath(agent localAgent) string {
	return a.agentPaths.Get()[agent.ID]
}

func (a *desktopApp) agentInstalled(agent localAgent) bool {
	return a.agentPath(agent) != ""
}

// agentHidden reports whether the user turned off the agent's visibility
// switch in settings.
func (a *desktopApp) agentHidden(agent localAgent) bool {
	if sig, ok := a.agentShown[agent.ID]; ok {
		return !sig.Get()
	}
	return false
}

// visibleAgents returns the installed built-in agents the user kept
// visible, in display order.
func (a *desktopApp) visibleAgents() []localAgent {
	agents := make([]localAgent, 0, len(localAgents))
	for _, agent := range localAgents {
		if a.agentInstalled(agent) && !a.agentHidden(agent) {
			agents = append(agents, agent)
		}
	}
	return agents
}

// hiddenAgentIDs lists the agents hidden from the Run Agent chooser, in
// display order, for the profile.
func (a *desktopApp) hiddenAgentIDs() []string {
	var ids []string
	for _, agent := range localAgents {
		if a.agentHidden(agent) {
			ids = append(ids, agent.ID)
		}
	}
	return ids
}

// launchAgent opens agent in the terminal tab, through the test seam when
// one is set. A pure client without a usable DATA_ROOT is warned first.
func (a *desktopApp) launchAgent(agent localAgent) {
	if a.profile.Role == desktopclient.RoleClient && !a.dataRootConfirmed && a.dataRootUnavailable() {
		a.pendingAgent = agent
		a.agentDataRootPrompt.Set(true)
		return
	}
	a.launchAgentNow(agent)
}

func (a *desktopApp) launchAgentNow(agent localAgent) {
	if a.agentLauncher != nil {
		a.agentLauncher(agent)
		return
	}
	a.runLocalAgent(agent)
}

// dataRootUnavailable reports whether DATA_ROOT is empty or not a directory.
func (a *desktopApp) dataRootUnavailable() bool {
	dir := strings.TrimSpace(desktopclient.ExpandPath(a.profile.DataRoot))
	if dir == "" {
		return true
	}
	info, err := os.Stat(dir)
	return err != nil || !info.IsDir()
}

// pickLocalAgent is the Run Agent action: one visible agent opens at once,
// several open the chooser, none points at the Agent settings page.
func (a *desktopApp) pickLocalAgent() {
	agents := a.visibleAgents()
	switch len(agents) {
	case 0:
		a.showToast("No local agents available. Enable one in Settings → Agent.", "info")
		if a.win != nil {
			a.openSettings()
		}
		a.settingsCategory.Set("agent")
	case 1:
		a.launchAgent(agents[0])
	default:
		a.agentPicker.Set(true)
	}
}

var agentPickerRowStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
	s.Padding(8, 10), s.Radius(6), s.Background(s.Transparent),
	s.Hover(s.Background(tokens.Hover)), s.Pressed(s.Background(tokens.Pressed)), motionColors)

// agentPickerView is the Run Agent chooser: a Liquid Glass panel under the
// title bar's action pill listing the visible installed agents with their
// logos. Choosing one closes the panel and opens that agent's terminal tab.
func (a *desktopApp) agentPickerView() {
	ui.DialogBase(a.agentPicker, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Justify(s.Start), s.Align(s.End), s.Padding(56, 24, 24, 24),
			s.Background(tokens.Backdrop))
		panel.Style(s.Width(300), s.Padding(6), s.Gap(2), s.Radius(12), s.BorderWidth(1),
			s.BorderColor(tokens.PanelBorder), s.Shadow(shadowDialog), motionSheet, sheetEnter, sheetExit)
		surface(panel, tokens.Sheet)
		for _, agent := range a.visibleAgents() {
			agent := agent
			row := ui.ButtonBase().Label("Run " + agent.Name).Style(agentPickerRowStyle)
			row.OnClick(func() {
				a.agentPicker.Set(false)
				a.launchAgent(agent)
			})
			row.Children(func() {
				ui.Icon(agent.logo()).Style(s.Width(16), s.Height(16), s.TextColor(tokens.Text), s.NoShrink(true))
				ui.Text(agent.Name).Style(rem(13), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.Grow(1), s.SingleLine(true))
			})
		}
	})
}

// agentSettingsView lists the built-in agents with their detection state
// and a visibility switch. An agent this computer does not have stays
// disabled, so only installed agents can be shown in Run Agent.
func (a *desktopApp) agentSettingsView() {
	agentStatusText := func(agent localAgent) string {
		if path := a.agentPath(agent); path != "" {
			return path
		}
		return "Not installed"
	}
	ui.Column().Style(s.Gap(0)).Children(func() {
		for i, agent := range localAgents {
			agent := agent
			if i > 0 {
				ui.Box().Style(settingRowDividerLineStyle)
			}
			ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12), s.Padding(8, 0)).Children(func() {
				ui.Box().Style(s.Width(28), s.Height(28), s.Radius(7), s.Direction(s.Horizontal),
					s.Align(s.Center), s.Justify(s.Center), s.Background(tokens.SurfaceHover), s.NoShrink(true)).Children(func() {
					ui.Icon(agent.logo()).Style(s.Width(17), s.Height(17), s.Dynamic(func() s.Attr {
						if a.agentInstalled(agent) {
							return s.TextColor(tokens.Text)
						}
						return s.TextColor(tokens.TextFaint)
					}), s.NoShrink(true))
				})
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
					ui.Text(agent.Name).Style(settingRowTitleStyle)
					status := ui.Text(func() string { return agentStatusText(agent) }).Style(s.Dynamic(func() s.Attr {
						st := s.Of(rem(11.5), s.SingleLine(true))
						if a.agentInstalled(agent) {
							return s.Of(st, s.TextColor(tokens.TextMuted))
						}
						return s.Of(st, s.TextColor(tokens.TextFaint))
					})).TruncateStart()
					status.Tooltip(func() string { return agentStatusText(agent) })
				})
				ui.Show(func() bool { return a.agentInstalled(agent) }, func() {
					ui.Switch(a.agentShown[agent.ID], "").Label("Show " + agent.Name).OnChange(a.autoSaveSettings)
				}, func() {
					ui.Switch(a.agentOff, "").Label("Show " + agent.Name).Disabled(func() bool { return true })
				})
			})
		}
	})
}

// dataRootPromptView warns a pure client that the local agent would start in
// the home directory because DATA_ROOT is empty or missing.
func (a *desktopApp) dataRootPromptView() {
	ui.DialogBase(a.agentDataRootPrompt, func(backdrop, panel ui.Element) {
		backdrop.Style(s.Background(tokens.Backdrop), s.Padding(24))
		panel.Style(s.Width(400), s.Padding(18), s.Gap(10), s.Radius(12), s.BorderWidth(1),
			s.BorderColor(tokens.PanelBorder), s.Shadow(shadowDialog), motionDialog, dialogEnter, dialogExit)
		surface(panel, tokens.Sheet)
		ui.Text("DATA_ROOT is not set").Style(rem(15), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
		ui.Text(func() string {
			if strings.TrimSpace(a.profile.DataRoot) == "" {
				return "The local agent will start in your home directory without data projects. Set DATA_ROOT in Settings → Paths to work against your data."
			}
			return "DATA_ROOT points to a folder that does not exist (" + a.profile.DataRoot + "). The local agent will start in your home directory without data projects."
		}).Style(settingRowDetailStyle)
		ui.Row().Style(s.Direction(s.Horizontal), s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
			ui.Button("Continue anyway").OnClick(func() {
				agent := a.pendingAgent
				a.dataRootConfirmed = true
				a.agentDataRootPrompt.Set(false)
				a.launchAgentNow(agent)
			})
			ui.PrimaryButton("Open Settings").OnClick(func() {
				a.agentDataRootPrompt.Set(false)
				if a.win != nil {
					a.openSettings()
				}
				a.settingsCategory.Set("paths")
			})
		})
	})
}
