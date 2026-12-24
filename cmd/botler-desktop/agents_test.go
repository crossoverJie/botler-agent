package main

import (
	"runtime"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

func testAgentApp(t *testing.T) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	return app
}

func TestAgentLookupScriptCoversBuiltinAgents(t *testing.T) {
	script := agentLookupScript()
	for _, agent := range localAgents {
		if !strings.Contains(script, " "+agent.Bin+" ") && !strings.Contains(script, " "+agent.Bin+";") {
			t.Errorf("lookup script does not check %q: %s", agent.Bin, script)
		}
	}
}

func TestParseAgentLookupMapsBinariesToIDs(t *testing.T) {
	output := strings.Join([]string{
		"claude\t/opt/homebrew/bin/claude",
		"codex\t/usr/local/bin/codex",
		"unrelated\t/usr/bin/unrelated",
		"opencode",
		"",
		"pi\t/Users/me/.npm-global/bin/pi",
	}, "\n")
	got := parseAgentLookup(output)
	want := map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/usr/local/bin/codex",
		"pi":          "/Users/me/.npm-global/bin/pi",
	}
	if len(got) != len(want) {
		t.Fatalf("parseAgentLookup = %v, want %v", got, want)
	}
	for id, path := range want {
		if got[id] != path {
			t.Errorf("parseAgentLookup[%q] = %q, want %q", id, got[id], path)
		}
	}
}

func TestVisibleAgentsNeedsInstallAndVisibility(t *testing.T) {
	app := testAgentApp(t)
	app.agentPaths.Set(map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/opt/homebrew/bin/codex",
		"opencode":    "/opt/homebrew/bin/opencode",
	})
	ids := func(agents []localAgent) []string {
		out := make([]string, 0, len(agents))
		for _, agent := range agents {
			out = append(out, agent.ID)
		}
		return out
	}
	if got := ids(app.visibleAgents()); strings.Join(got, ",") != "claude-code,codex,opencode" {
		t.Fatalf("visibleAgents = %v, want all three installed agents", got)
	}
	app.agentShown["codex"].Set(false)
	if got := ids(app.visibleAgents()); strings.Join(got, ",") != "claude-code,opencode" {
		t.Fatalf("visibleAgents after hiding Codex = %v", got)
	}
	if got := app.hiddenAgentIDs(); strings.Join(got, ",") != "codex" {
		t.Fatalf("hiddenAgentIDs = %v, want [codex]", got)
	}
}

func TestPickLocalAgentLaunchesSingleVisibleAgent(t *testing.T) {
	app := testAgentApp(t)
	var launched []localAgent
	app.agentLauncher = func(agent localAgent) { launched = append(launched, agent) }
	app.agentPaths.Set(map[string]string{"codex": "/opt/homebrew/bin/codex"})
	app.pickLocalAgent()
	if len(launched) != 1 || launched[0].ID != "codex" {
		t.Fatalf("launched = %+v, want codex", launched)
	}
	if app.agentPicker.Peek() {
		t.Fatal("single visible agent must launch without opening the chooser")
	}
}

func TestPickLocalAgentWithoutAgentsPointsAtSettings(t *testing.T) {
	app := testAgentApp(t)
	app.pickLocalAgent()
	if !strings.Contains(app.toast.Peek().text, "Settings") {
		t.Fatalf("toast = %q, want a pointer to settings", app.toast.Peek().text)
	}
	if app.settingsCategory.Peek() != "agent" {
		t.Fatalf("settings category = %q, want agent", app.settingsCategory.Peek())
	}
}

func TestPickLocalAgentOpensChooserWithLogos(t *testing.T) {
	app := testAgentApp(t)
	var launched []localAgent
	app.agentLauncher = func(agent localAgent) { launched = append(launched, agent) }
	app.agentPaths.Set(map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/opt/homebrew/bin/codex",
	})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if err := tester.Click("Run Agent"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !app.agentPicker.Peek() {
		t.Fatal("Run Agent did not open the chooser for two agents")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Run Claude Code"); !ok {
		t.Fatalf("chooser missing Claude Code: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Run Codex"); !ok {
		t.Fatal("chooser missing Codex")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Run Pi"); ok {
		t.Fatal("chooser listed an uninstalled agent")
	}
	if err := tester.Click("Run Codex"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.agentPicker.Peek() {
		t.Fatal("choosing an agent left the chooser open")
	}
	if len(launched) != 1 || launched[0].ID != "codex" {
		t.Fatalf("launched = %+v, want codex", launched)
	}
}

func TestAgentSettingsListsAgentsAndOnlyInstalledAreShown(t *testing.T) {
	app := testAgentApp(t)
	app.agentPaths.Set(map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/usr/local/bin/codex",
	})
	app.settingsCategory.Set("agent")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	for _, want := range []string{"Claude Code", "Codex", "OpenCode", "Pi", "GitHub Copilot", "CodeBuddy", "/opt/homebrew/bin/claude", "Not installed"} {
		if !tester.HasText(want) {
			t.Errorf("agent settings missing %q: %v", want, tester.Texts())
		}
	}
	claude, ok := tester.AccessByRole(ui.RoleSwitch, "Show Claude Code")
	if !ok {
		t.Fatal("installed Claude Code has no visibility switch")
	}
	if claude.Disabled {
		t.Fatal("installed Claude Code switch is disabled")
	}
	pi, ok := tester.AccessByRole(ui.RoleSwitch, "Show Pi")
	if ok && !pi.Disabled {
		t.Fatal("uninstalled Pi switch must be disabled")
	}
	if err := tester.Click("Show Pi"); err == nil {
		tester.Frame()
	}
	if app.agentOff.Peek() {
		t.Fatal("clicking the disabled uninstalled switch changed its state")
	}
	if err := tester.Click("Show Claude Code"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if app.agentShown["claude-code"].Peek() {
		t.Fatal("clicking Show Claude Code did not hide it")
	}
	if !app.settingsDirty() {
		t.Fatal("hiding an agent did not mark the settings form dirty")
	}
	app.applyProfile(false)
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.HiddenAgents) != 1 || saved.HiddenAgents[0] != "claude-code" {
		t.Fatalf("saved HiddenAgents = %v, want [claude-code]", saved.HiddenAgents)
	}
}

func TestHiddenAgentsLoadIntoVisibilitySwitches(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	profile.HiddenAgents = []string{"codex", "pi"}
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	if app.agentShown["codex"].Peek() || app.agentShown["pi"].Peek() {
		t.Fatal("hidden agents loaded as visible")
	}
	if !app.agentShown["claude-code"].Peek() {
		t.Fatal("agents not in HiddenAgents must default to visible")
	}
}

func TestBuiltinAgentsHaveLogosAndDistinctBins(t *testing.T) {
	seen := map[string]bool{}
	for _, agent := range localAgents {
		if agent.logo() == nil {
			t.Errorf("agent %q has no vendored logo %q", agent.ID, agent.Logo)
		}
		if agent.Bin == "" {
			t.Errorf("agent %q has no binary", agent.ID)
		}
		got, ok := agentByID(agent.ID)
		if !ok || got.Bin != agent.Bin {
			t.Errorf("agentByID(%q) = %+v, %v", agent.ID, got, ok)
		}
		if seen[agent.ID] {
			t.Errorf("duplicate agent ID %q", agent.ID)
		}
		seen[agent.ID] = true
	}
}

func TestAgentSettingsReactsToDetectionResult(t *testing.T) {
	app := testAgentApp(t)
	app.settingsCategory.Set("agent")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if tester.HasText("/opt/homebrew/bin/claude") {
		t.Fatal("undetected Claude Code already shows a path")
	}
	if sw, ok := tester.AccessByRole(ui.RoleSwitch, "Show Claude Code"); ok && !sw.Disabled {
		t.Fatal("undetected Claude Code switch must be disabled")
	}
	app.agentPaths.Set(map[string]string{"claude-code": "/opt/homebrew/bin/claude"})
	tester.Frame()
	if !tester.HasText("/opt/homebrew/bin/claude") {
		t.Fatalf("detected Claude Code path not shown: %v", tester.Texts())
	}
	if sw, ok := tester.AccessByRole(ui.RoleSwitch, "Show Claude Code"); !ok || sw.Disabled {
		t.Fatal("detected Claude Code switch must be enabled")
	}
}

func TestAgentLaunchCommandUsesInteractiveLoginShell(t *testing.T) {
	args := agentLaunchCommand("/bin/zsh", "codebuddy")
	if runtime.GOOS == "windows" {
		if len(args) == 0 || args[0] != "/bin/zsh" || args[len(args)-1] != "codebuddy" {
			t.Fatalf("windows launch args = %v", args)
		}
		return
	}
	want := []string{"/bin/zsh", "-lic", "exec codebuddy"}
	if strings.Join(args, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("launch args = %v, want %v (interactive login shell so rc PATH node versions apply)", args, want)
	}
}
