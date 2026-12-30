package main

import (
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/golden"
)

// Golden screenshots catch a layout or color change that no text assertion
// sees. They compare rendered pixels, which differ between platforms, so
// they are macOS only and opt-in: set BOTLER_GOLDEN=1 to compare, and
// MYGO_UPDATE_GOLDEN=1 to write new baselines.
func goldenTester(t *testing.T, view func(), width, height float32) *ui.Tester {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("golden screenshots are macOS only")
	}
	if os.Getenv("BOTLER_GOLDEN") != "1" && os.Getenv("MYGO_UPDATE_GOLDEN") != "1" {
		t.Skip("set BOTLER_GOLDEN=1 to compare visual goldens")
	}
	tester := ui.NewTester(view, width, height)
	tester.Frame()
	tester.Advance(400 * time.Millisecond)
	return tester
}

func goldenTolerance() golden.Tolerance {
	return golden.Tolerance{Channel: 4, PerMille: 4}
}

func TestGoldenSettingsAppearance(t *testing.T) {
	app := testSettingsApp(t)
	app.settingsCategory.Set("appearance")
	tester := goldenTester(t, app.settingsView, 820, 660)
	golden.Match(t, tester, "testdata/golden/settings_appearance.png", goldenTolerance())
}

func TestGoldenCommandPalette(t *testing.T) {
	app := testPaletteApp(t)
	app.projects.Set([]homeProject{{ID: "notes", Name: "Notes", Desc: "Personal notes"}})
	app.pal.Open.Set(true)
	tester := goldenTester(t, app.view, 1180, 780)
	golden.Match(t, tester, "testdata/golden/command_palette.png", goldenTolerance())
}

func TestGoldenMainStatusBar(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	profile.ShowStatusBar = true
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.conn.Set("App backend")
	app.connDetail.Set("2.0.2 · ypsx/deepseek-v4-pro")
	app.health.Set(desktopclient.Health{Version: "2.0.2", Provider: "ypsx", Model: "deepseek-v4-pro"})
	tester := goldenTester(t, app.view, 1180, 780)
	golden.Match(t, tester, "testdata/golden/main_status_bar.png", goldenTolerance())
}

func TestGoldenChatTimeline(t *testing.T) {
	app := seededTimelineApp(t, 0, twoTurns())
	tester := goldenTester(t, app.view, 1180, 780)
	tester.Frame()
	golden.Match(t, tester, "testdata/golden/chat_timeline.png", goldenTolerance())
}

func TestGoldenAgentPicker(t *testing.T) {
	app := testAgentApp(t)
	app.agentPaths.Set(map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/opt/homebrew/bin/codex",
		"opencode":    "/opt/homebrew/bin/opencode",
		"pi":          "/Users/me/.npm-global/bin/pi",
		"copilot":     "/opt/homebrew/bin/copilot",
		"codebuddy":   "/Users/me/.npm-global/bin/codebuddy",
	})
	app.agentPicker.Set(true)
	tester := goldenTester(t, app.view, 1180, 780)
	tester.Frame()
	golden.Match(t, tester, "testdata/golden/agent_picker.png", goldenTolerance())
}

func TestGoldenSettingsAgents(t *testing.T) {
	app := testAgentApp(t)
	app.agentPaths.Set(map[string]string{
		"claude-code": "/opt/homebrew/bin/claude",
		"codex":       "/opt/homebrew/bin/codex",
		"opencode":    "/opt/homebrew/bin/opencode",
		"pi":          "/Users/me/.npm-global/bin/pi",
	})
	app.settingsCategory.Set("agent")
	tester := goldenTester(t, app.settingsView, 820, 660)
	tester.Frame()
	golden.Match(t, tester, "testdata/golden/settings_agents.png", goldenTolerance())
}
