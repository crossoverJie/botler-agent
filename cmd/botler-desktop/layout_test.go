package main

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func seededChatApp(t *testing.T, count int) *desktopApp {
	t.Helper()
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	base := time.Now().Add(-time.Duration(count+1) * time.Minute).UnixMilli()
	messages := make([]*chatMessage, 0, count)
	for i := 0; i < count; i++ {
		role := "assistant"
		if i%2 == 0 {
			role = "user"
		}
		messages = append(messages, &chatMessage{
			id:        fmt.Sprintf("msg-%03d", i),
			createdAt: base + int64(i)*1000,
			role:      role,
			source:    "desktop",
			text:      ui.NewSignal(fmt.Sprintf("Message %d", i)),
			done:      ui.NewSignal(true),
		})
	}
	app.messages.Set(messages)
	app.timelineHasMore.Set(true)
	app.timelineCursor.Set("cursor-1")
	return app
}

func withinWindow(t *testing.T, name string, r ui.Rect, width, height float32) {
	t.Helper()
	if r.W <= 0 || r.H <= 0 {
		t.Fatalf("%s has empty bounds: %+v", name, r)
	}
	const eps = 0.75
	if r.X < -eps || r.Y < -eps || r.X+r.W > width+eps || r.Y+r.H > height+eps {
		t.Fatalf("%s bounds %+v overflow %.0fx%.0f window", name, r, width, height)
	}
}

func TestChatComposerStaysVisibleWithManyMessages(t *testing.T) {
	for _, tc := range []struct {
		name          string
		width, height float32
	}{
		{"default", 1180, 780},
		{"minimum", 920, 600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := seededChatApp(t, 40)
			tester := ui.NewTester(app.view, tc.width, tc.height)
			tester.Frame()
			if app.chatList == nil || !app.chatList.Valid() {
				t.Fatal("chat list was not mounted")
			}
			area, ok := tester.Find("Message Botler")
			if !ok {
				t.Fatalf("composer input not found: %v", tester.Texts())
			}
			withinWindow(t, "composer input", area, tc.width, tc.height)
			if area.Y+area.H > tc.height-1 {
				t.Fatalf("composer input is cut off at the bottom: %+v", area)
			}
			send, ok := tester.AccessByRole(ui.RoleButton, "Send")
			if !ok {
				t.Fatal("Send button not found")
			}
			withinWindow(t, "Send button", send.Bounds, tc.width, tc.height)

			list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
			if !ok {
				t.Fatal("conversation list not found")
			}
			withinWindow(t, "conversation list", list.Bounds, tc.width, tc.height)
			if list.Bounds.H >= tc.height {
				t.Fatalf("conversation list was not constrained to the viewport: %+v", list.Bounds)
			}
			if list.Bounds.Y+list.Bounds.H > area.Y+1 {
				t.Fatalf("conversation list overlaps the composer: list=%+v input=%+v", list.Bounds, area)
			}
		})
	}
}

func TestChatListScrollsAndKeepsAnchorWhenLoadingOlder(t *testing.T) {
	app := seededChatApp(t, 40)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if app.chatList == nil || !app.chatList.Valid() {
		t.Fatal("chat list was not mounted")
	}
	beforeFirst, beforeLast := app.chatList.Visible()
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	center := ui.Point{X: list.Bounds.X + list.Bounds.W/2, Y: list.Bounds.Y + list.Bounds.H/2}
	tester.Scroll(center, 0, 360)
	afterFirst, afterLast := app.chatList.Visible()
	if afterFirst == beforeFirst && afterLast == beforeLast {
		t.Fatalf("scrolling did not change visible rows: before=%d..%d after=%d..%d", beforeFirst, beforeLast, afterFirst, afterLast)
	}

	app.chatList.ScrollTo(10, s.Start)
	tester.Frame()
	first, _ := app.chatList.Visible()
	if first != 10 {
		t.Fatalf("visible first row = %d, want 10", first)
	}
	messages := app.messages.Peek()
	anchor := messages[first]
	anchorText := anchor.text.Peek()
	beforeRect, ok := tester.Find(anchorText)
	if !ok {
		t.Fatalf("anchor %q not found", anchorText)
	}

	older := make([]desktopclient.TimelineItem, 0, 20)
	for i := 0; i < 20; i++ {
		older = append(older, desktopclient.TimelineItem{
			ID:        fmt.Sprintf("older-%03d", i),
			CreatedAt: anchor.createdAt - int64(20-i)*1000,
			Role:      "assistant",
			Source:    "desktop",
			Text:      fmt.Sprintf("Older %d", i),
		})
	}
	app.applyOlderTimeline(desktopclient.TimelineResponse{Items: older, NextCursor: "cursor-2", HasMore: true})
	tester.Frame()

	newFirst, _ := app.chatList.Visible()
	if newFirst != first+len(older) {
		t.Fatalf("anchor index after prepend = %d, want %d", newFirst, first+len(older))
	}
	afterRect, ok := tester.Find(anchorText)
	if !ok {
		t.Fatalf("anchor %q disappeared after prepend", anchorText)
	}
	if diff := afterRect.Y - beforeRect.Y; diff < -1 || diff > 1 {
		t.Fatalf("anchor jumped by %.1f DIPs: before=%+v after=%+v", diff, beforeRect, afterRect)
	}
}

func TestComposerGrowsWithInputAndCapsHeight(t *testing.T) {
	app := seededChatApp(t, 4)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	r0, ok := tester.Find("Message Botler")
	if !ok {
		t.Fatal("composer not found")
	}
	app.draft.Set("hello")
	tester.Frame()
	r1, _ := tester.Find("Message Botler")
	app.draft.Set(strings.Repeat("line\n", 12))
	tester.Frame()
	r2, _ := tester.Find("Message Botler")
	if r2.H <= r0.H {
		t.Fatalf("composer did not grow: empty=%+v single=%+v", r0, r1)
	}
	app.draft.Set(strings.Repeat("line\n", 40))
	tester.Frame()
	r3, _ := tester.Find("Message Botler")
	if r3.H > 190 {
		t.Fatalf("composer grew past its cap: %+v", r3)
	}
	if r3.H != r2.H {
		t.Fatalf("composer height kept changing past the cap: 12 lines=%+v 40 lines=%+v", r2, r3)
	}
	send, ok := tester.AccessByRole(ui.RoleButton, "Send")
	if !ok {
		t.Fatal("Send button not found")
	}
	withinWindow(t, "Send button", send.Bounds, 1180, 780)
}

func TestSidebarNavigationAndCommandPalette(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()

	if err := tester.Click("Search"); err != nil {
		t.Fatalf("clicking sidebar Search: %v", err)
	}
	tester.Frame()
	if got := app.nav.Peek(); got != "search" {
		t.Fatalf("nav after sidebar click = %q, want search", got)
	}
	if !tester.HasText("Keyword and date range only") {
		t.Fatalf("search page did not render: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyDown)
	tester.Frame()
	if got := app.nav.Peek(); got != "data" {
		t.Fatalf("nav after Down in sidebar = %q, want data", got)
	}
	if !tester.HasText("No botler-home projects found") {
		t.Fatalf("data page did not render after keyboard navigation: %v", tester.Texts())
	}

	tester.Key(ui.Cmd, ui.KeyK)
	tester.Frame()
	if !app.pal.Open.Peek() {
		t.Fatal("Cmd+K did not open the command palette")
	}
	tester.Type("activ")
	tester.Frame()
	if !tester.HasText("Activity") {
		t.Fatalf("command palette did not filter to Activity: %v", tester.Texts())
	}
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if app.pal.Open.Peek() {
		t.Fatal("command palette stayed open after choosing an item")
	}
	if got := app.nav.Peek(); got != "activity" {
		t.Fatalf("nav after palette choice = %q, want activity", got)
	}

	tester.Key(ui.Cmd, ui.KeyK)
	tester.Frame()
	if !app.pal.Open.Peek() {
		t.Fatal("Cmd+K did not reopen the command palette")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if app.pal.Open.Peek() {
		t.Fatal("Escape did not close the command palette")
	}
}

func TestSidebarUsesBotlerWidthAndBackground(t *testing.T) {
	app := seededChatApp(t, 4)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	sidebar, ok := tester.AccessByRole(ui.RoleTree, "Navigation")
	if !ok {
		t.Fatal("navigation sidebar not found")
	}
	// The sidebar is a 238 DIP card (Mojian's width) with a 1 DIP rim.
	if sidebar.Bounds.W < 235 || sidebar.Bounds.W > 238 {
		t.Fatalf("sidebar width = %.1f, want 236 (238 card minus its rim)", sidebar.Bounds.W)
	}
	near := func(name string, pixel [3]int, want [3]int) {
		t.Helper()
		for i := range want {
			if diff := pixel[i] - want[i]; diff < -2 || diff > 2 {
				t.Errorf("%s pixel at (190, 450) = %v, want %v", name, pixel, want)
				return
			}
		}
	}
	c := tester.Image().RGBAAt(190, 450)
	near("light sidebar card", [3]int{int(c.R), int(c.G), int(c.B)}, [3]int{0xFC, 0xFC, 0xFA})

	tester.SetDark(true)
	tester.Frame()
	c = tester.Image().RGBAAt(190, 450)
	near("dark sidebar card", [3]int{int(c.R), int(c.G), int(c.B)}, [3]int{0x19, 0x1C, 0x1D})
}

func TestPagesFitMinimumWindow(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 920, 600
	tester := ui.NewTester(app.view, width, height)
	tester.Frame()
	checks := []struct {
		nav  string
		text string
	}{
		{"chat", "Message Botler"},
		{"search", "Keyword and date range only"},
		{"data", "No botler-home projects found"},
		{"activity", "Connect to a backend to inspect task activity."},
	}
	for _, check := range checks {
		app.nav.Set(check.nav)
		tester.Frame()
		r, ok := tester.Find(check.text)
		if !ok {
			t.Fatalf("%s page missing %q: %v", check.nav, check.text, tester.Texts())
		}
		withinWindow(t, check.nav+" element", r, width, height)
	}
}

func TestSettingsFitsMinimumWindowWithSidebar(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 680, 500
	tester := ui.NewTester(app.settingsView, width, height)
	tester.Frame()
	tester.SetTitleBar(ui.TitleBar{Height: 38, Left: 78, Right: 0, Bottom: 38, ControlsLeft: 12})
	tester.Frame()
	save, ok := tester.AccessByRole(ui.RoleButton, "Save")
	if !ok {
		t.Fatal("Save button not found in settings")
	}
	withinWindow(t, "settings Save", save.Bounds, width, height)
	if err := tester.Click("Paths"); err != nil {
		t.Fatalf("clicking settings category: %v", err)
	}
	tester.Frame()
	if !tester.HasText("DATA_ROOT") {
		t.Fatalf("paths category did not render: %v", tester.Texts())
	}
}

func TestPrimaryControlsHaveAccessibleNamesAndNoUntrackedReads(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	for _, page := range []string{"chat", "search", "data", "activity"} {
		app.nav.Set(page)
		tester.Frame()
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "" {
				t.Errorf("%s page: button at %v has no accessible name", page, info.Bounds)
			}
		}
		if untracked := tester.Untracked(); len(untracked) > 0 {
			t.Errorf("%s page has untracked reads: %v", page, untracked)
		}
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleTextField && info.Name == "" {
				t.Errorf("%s page: text field at %v has no accessible name", page, info.Bounds)
			}
		}
	}
	settingsTester := ui.NewTester(app.settingsView, 820, 660)
	settingsTester.Frame()
	for _, category := range []string{"identity", "backend", "tailscale", "paths", "agent", "backend-config"} {
		app.settingsCategory.Set(category)
		settingsTester.Frame()
		for _, info := range settingsTester.AccessAll() {
			if info.Role == ui.RoleButton && info.Name == "" {
				t.Errorf("settings %s: button at %v has no accessible name", category, info.Bounds)
			}
		}
		if untracked := settingsTester.Untracked(); len(untracked) > 0 {
			t.Errorf("settings %s has untracked reads: %v", category, untracked)
		}
	}
}

func TestTitleBarSafeAreaAndDarkAppearance(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Right: 40, Bottom: 38, ControlsLeft: 12})
	tester.Frame()
	palette, ok := tester.AccessByRole(ui.RoleButton, "Open command palette")
	if !ok {
		t.Fatal("command palette button not found")
	}
	if palette.Bounds.X+palette.Bounds.W > width-39 {
		t.Fatalf("command palette button overlaps right title bar controls: %+v", palette.Bounds)
	}
	tester.SetDark(true)
	tester.Frame()
	tester.SetDark(false)
	tester.Frame()
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("appearance switch left untracked reads: %v", untracked)
	}
}

func TestCommandItemsHaveUniqueNonemptyIDs(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.projects.Set([]homeProject{
		{ID: "alpha", Name: "Alpha"},
		{ID: "alpha", Name: "Duplicate"},
		{ID: "", Name: "Missing ID"},
		{ID: "external", Name: "External", URL: "https://example.com"},
	})
	items := app.commandItems()
	seen := map[string]bool{}
	for _, item := range items {
		if item.ID == "" {
			t.Fatalf("command item %q has an empty ID", item.Title)
		}
		if seen[item.ID] {
			t.Fatalf("duplicate command ID %q", item.ID)
		}
		seen[item.ID] = true
	}
	if !seen["project:alpha"] {
		t.Fatalf("project command missing: %+v", items)
	}
	if seen["project:external"] {
		t.Fatalf("URL project should not be a navigation command: %+v", items)
	}
}

func TestFinishTaskKeepsCancelStatusSeparateFromPartialText(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	assistant := &chatMessage{
		id:     "local:task-1:assistant",
		role:   "assistant",
		taskID: "task-1",
		text:   ui.NewSignal(""),
		done:   ui.NewSignal(false),
		status: ui.NewSignal(""),
	}
	app.pending["task-1"] = assistant
	app.finishTask(desktopclient.TaskSnapshot{Status: "failed", Reason: "cancelled", Partial: "partial answer"}, assistant)
	if got := assistant.text.Peek(); got != "partial answer" {
		t.Fatalf("cancelled text = %q, want partial answer without appended status", got)
	}
	if got := messageStatus(assistant); got != "cancelled" {
		t.Fatalf("cancelled status = %q, want cancelled", got)
	}
	if got := assistantStatus(assistant); got != "Cancelled" {
		t.Fatalf("cancelled status label = %q, want Cancelled", got)
	}
	if !assistant.done.Peek() {
		t.Fatal("assistant message was not marked done")
	}
}

func TestChatInitialScrollIsOneShotAndDoesNotSnapBack(t *testing.T) {
	app := seededChatApp(t, 40)
	app.scrollLatestOnce = true
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	if app.chatList == nil || !app.chatList.Valid() {
		t.Fatal("chat list was not mounted")
	}
	messages := len(app.messages.Peek())
	if _, last := app.chatList.Visible(); last < messages {
		t.Fatalf("initial scroll did not reach the latest message: visible last=%d count=%d", last, messages)
	}
	list, ok := tester.AccessByRole(ui.RoleList, "Conversation")
	if !ok {
		t.Fatal("conversation list not found")
	}
	center := ui.Point{X: list.Bounds.X + list.Bounds.W/2, Y: list.Bounds.Y + list.Bounds.H/2}
	tester.Scroll(center, 0, -300)
	first, last := app.chatList.Visible()
	if first == 0 && last >= messages {
		t.Fatalf("scrolling up did not move the list: visible=%d..%d", first, last)
	}
	for i := 0; i < 5; i++ {
		tester.Advance(50 * time.Millisecond)
	}
	finalFirst, finalLast := app.chatList.Visible()
	if finalFirst != first || finalLast != last {
		t.Fatalf("chat scroll snapped back after frames: before=%d..%d after=%d..%d", first, last, finalFirst, finalLast)
	}
}

func TestBackendStatusIsInformationalOnly(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.conn.Set("App backend")
	app.connDetail.Set("1.2.3 · openai/test")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && strings.HasPrefix(info.Name, "App backend · Connected") {
			t.Fatalf("backend status should not be a settings button: %+v", info)
		}
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Settings"); !ok {
		t.Fatal("Settings entry should remain the single settings button in the sidebar")
	}
}

func TestTopBarUsesCompactToolbarButtons(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	const width, height = 1180, 780
	tester := ui.NewTester(app.view, width, height)
	tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 78, Right: 40, Bottom: 38, ControlsLeft: 12})
	tester.Frame()
	refresh, ok := tester.AccessByRole(ui.RoleButton, "Refresh timeline")
	if !ok {
		t.Fatal("refresh toolbar button not found")
	}
	run, ok := tester.AccessByRole(ui.RoleButton, "Run Agent")
	if !ok {
		t.Fatal("run agent toolbar button not found")
	}
	palette, ok := tester.AccessByRole(ui.RoleButton, "Open command palette")
	if !ok {
		t.Fatal("command palette toolbar button not found")
	}
	for name, r := range map[string]ui.Rect{"refresh": refresh.Bounds, "run agent": run.Bounds, "command palette": palette.Bounds} {
		withinWindow(t, name, r, width, height)
	}
	if !(refresh.Bounds.X < run.Bounds.X && run.Bounds.X < palette.Bounds.X) {
		t.Fatalf("toolbar buttons out of order: refresh=%+v run=%+v palette=%+v", refresh.Bounds, run.Bounds, palette.Bounds)
	}
}

func TestSettingsUsesSwitchesForBooleans(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.sfRole.Set(desktopclient.RoleServerApp)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleSwitch, "Open Botler at login"); !ok {
		t.Fatalf("settings boolean is not a switch: %v", tester.Texts())
	}
}
