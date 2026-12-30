package main

import (
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func testSettingsApp(t *testing.T) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	return app
}

func TestSettingsRowsHaveUniqueIDs(t *testing.T) {
	app := testSettingsApp(t)
	seen := map[string]bool{}
	for _, section := range settingsSections(app) {
		for _, row := range section.Rows {
			if row.ID == "" {
				t.Errorf("section %q has a row without an ID", section.Title)
				continue
			}
			if seen[row.ID] {
				t.Errorf("duplicate setting row ID %q", row.ID)
			}
			seen[row.ID] = true
		}
	}
	for _, want := range []string{"appearance-mode", "display-name", "avatar", "backend-role", "backend-role-note", "data-root", "agents-list", "agents-rescan", "primary-model"} {
		if !seen[want] {
			t.Errorf("settings table is missing row %q", want)
		}
	}
}

func TestSettingsHasNoSaveButton(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleButton, "Save"); ok {
		t.Fatalf("settings top bar still offers Save: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Save & reconnect"); ok {
		t.Fatal("settings top bar still offers Save & reconnect")
	}
	if tester.HasText("Unsaved changes") {
		t.Fatal("auto-saving settings should not show an unsaved indicator")
	}
}

func TestSettingsTextChangesAutoSaveAfterPause(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("paths")
	tester.Frame()

	app.sfDataRoot.Set("/tmp/another-data-root")
	tester.Frame()
	if !app.settingsSavePending {
		t.Fatal("editing a text setting did not schedule an auto-save")
	}
	if saved := app.profile.DataRoot; saved == "/tmp/another-data-root" {
		t.Fatal("text edit saved before the typing pause elapsed")
	}
	// Without a window the debounce timer stays pending until the flush
	// that closing Settings or Escape runs. Connection updates go through
	// a discarded UI post so the reconnect never touches signals off-loop.
	app.uiPost = func(func()) {}
	app.flushSettingsAutoSave()
	if app.settingsSavePending {
		t.Fatal("flush left the save pending")
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DataRoot != "/tmp/another-data-root" {
		t.Fatalf("saved DATA_ROOT = %q, want /tmp/another-data-root", saved.DataRoot)
	}
}

func TestSettingsSwitchAutoSavesImmediately(t *testing.T) {
	app := testSettingsApp(t)
	app.uiPost = func(func()) {}
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.sfExpose.Set(true)
	tester.Frame()
	if app.settingsSavePending {
		t.Fatal("a switch change should not wait for the text debounce")
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if !saved.ExposeViaTailscale {
		t.Fatal("switch change was not saved immediately")
	}
}

func TestSettingsEscapeClosesAndFlushesPendingEdit(t *testing.T) {
	app := testSettingsApp(t)
	closed := false
	app.closeSettingsWindowFn = func() { closed = true }
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.sfTSNode.Set("botler-new")
	tester.Frame()
	if !app.settingsSavePending {
		t.Fatal("editing the Tailscale node name did not schedule an auto-save")
	}
	app.uiPost = func(func()) {}
	tester.Key(0, ui.KeyEscape)
	if !closed {
		t.Fatal("Escape did not close the settings window")
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.TailscaleNode != "botler-new" {
		t.Fatalf("saved Tailscale node = %q, want botler-new", saved.TailscaleNode)
	}
}

func TestSettingsPathRowsOfferChooseButtons(t *testing.T) {
	app := testSettingsApp(t)
	dialogs := make(chan mygo.OpenDialogOptions, 4)
	previous := openSettingsDialog
	openSettingsDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		dialogs <- opts
		return []string{"/tmp/picked-data"}, nil
	}
	t.Cleanup(func() { openSettingsDialog = previous })
	posted := make(chan func(), 4)
	app.uiPost = func(fn func()) { posted <- fn }

	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("paths")
	tester.Frame()
	for _, label := range []string{"DATA_ROOT", "BOTLER_CONFIG_DIR", "BOTLER_HOME_DIR"} {
		if _, ok := tester.AccessByRole(ui.RoleButton, "Choose "+label); !ok {
			t.Fatalf("%s row missing its Choose button: %v", label, tester.Texts())
		}
	}
	if err := tester.Click("Choose DATA_ROOT"); err != nil {
		t.Fatalf("clicking Choose DATA_ROOT: %v", err)
	}
	var opts mygo.OpenDialogOptions
	select {
	case opts = <-dialogs:
	case <-time.After(2 * time.Second):
		t.Fatal("Choose did not open the directory dialog")
	}
	if !opts.Directory || !opts.CreateDirectories {
		t.Fatalf("dialog options = %+v, want a directory picker", opts)
	}
	select {
	case fn := <-posted:
		app.uiPost = func(func()) {}
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("chosen directory was not posted back")
	}
	if got := app.sfDataRoot.Peek(); got != "/tmp/picked-data" {
		t.Fatalf("DATA_ROOT signal = %q, want /tmp/picked-data", got)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DataRoot != "/tmp/picked-data" {
		t.Fatalf("saved DATA_ROOT = %q, want /tmp/picked-data", saved.DataRoot)
	}
}

func TestSettingsHelperBinaryUsesFilePicker(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.Role = desktopclient.RoleServerApp
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	dialogs := make(chan mygo.OpenDialogOptions, 4)
	previous := openSettingsDialog
	openSettingsDialog = func(opts mygo.OpenDialogOptions) ([]string, error) {
		dialogs <- opts
		return []string{"/tmp/picked-helper"}, nil
	}
	t.Cleanup(func() { openSettingsDialog = previous })
	posted := make(chan func(), 4)
	app.uiPost = func(fn func()) { posted <- fn }

	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("backend")
	tester.Frame()
	if err := tester.Click("Choose Helper binary"); err != nil {
		t.Fatalf("clicking Choose Helper binary: %v", err)
	}
	var opts mygo.OpenDialogOptions
	select {
	case opts = <-dialogs:
	case <-time.After(2 * time.Second):
		t.Fatal("Choose did not open the file dialog")
	}
	if opts.Directory {
		t.Fatalf("helper binary picker options = %+v, want a file picker", opts)
	}
	select {
	case fn := <-posted:
		app.uiPost = func(func()) {}
		fn()
	case <-time.After(2 * time.Second):
		t.Fatal("chosen helper binary was not posted back")
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.HelperBinary != "/tmp/picked-helper" {
		t.Fatalf("saved HelperBinary = %q, want /tmp/picked-helper", saved.HelperBinary)
	}
}

func TestSettingsAppearanceAppliesImmediately(t *testing.T) {
	app := testSettingsApp(t)
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("appearance")
	tester.Frame()
	if !tester.HasText("Appearance") || !tester.HasText("Theme") {
		t.Fatalf("appearance page did not render: %v", tester.Texts())
	}
	app.sfAppearance.Set("dark")
	tester.Frame()
	if app.profile.Appearance != "dark" {
		t.Fatalf("profile appearance = %q, want dark", app.profile.Appearance)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.Appearance != "dark" {
		t.Fatalf("saved appearance = %q, want dark", saved.Appearance)
	}
	if app.toast.Peek().text == "" {
		t.Fatal("appearance change did not show a confirmation toast")
	}
}

func TestSettingsStatusShowsAsSettingsToastOnly(t *testing.T) {
	app := testSettingsApp(t)
	mainTester := ui.NewTester(app.view, 1180, 780)
	settingsTester := ui.NewTester(app.settingsView, 820, 660)
	mainTester.Frame()
	settingsTester.Frame()
	app.setSettingsStatus("Saved")
	mainTester.Frame()
	settingsTester.Frame()
	if mainTester.HasText("Saved") {
		t.Fatal("settings toast leaked into the main window")
	}
	if !settingsTester.HasText("Saved") {
		t.Fatalf("settings window missing toast: %v", settingsTester.Texts())
	}
	app.stopToast()
	settingsTester.Frame()
	if settingsTester.HasText("Saved") {
		t.Fatal("toast stayed after stopToast")
	}
}

func TestSettingsRoleSpecificTailscalePages(t *testing.T) {
	// Server · Run backend in this app: backend controls here, exposure on Tailscale.
	t.Run("server app", func(t *testing.T) {
		app := testSettingsApp(t)
		// Set before mounting: the settings watchers ignore their mount
		// value, so arranging the page does not save or reconnect.
		app.sfRole.Set(desktopclient.RoleServerApp)
		tester := ui.NewTester(app.settingsView, 820, 660)
		app.settingsCategory.Set("backend")
		tester.Frame()
		if _, ok := tester.AccessByRole(ui.RoleButton, "Start backend"); !ok {
			t.Fatalf("server-app backend page missing Start backend: %v", tester.Texts())
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Check backend"); !ok {
			t.Fatalf("server-app backend page missing Check backend: %v", tester.Texts())
		}
		app.settingsCategory.Set("tailscale")
		tester.Frame()
		if _, ok := tester.AccessByRole(ui.RoleSwitch, "Expose via Tailscale"); !ok {
			t.Fatalf("server-app Tailscale page missing Expose toggle: %v", tester.Texts())
		}
		if tester.HasText("Docker Tailscale setup") {
			t.Fatalf("server-app Tailscale page showed Docker setup: %v", tester.Texts())
		}
	})

	// Server · Backend on this computer (Docker / CLI): local test here, Tailscale disabled with guidance.
	t.Run("server local", func(t *testing.T) {
		app := testSettingsApp(t)
		app.sfRole.Set(desktopclient.RoleServerLocal)
		app.connectionInfo.Set("Connected to local backend at http://127.0.0.1:8901")
		tester := ui.NewTester(app.settingsView, 820, 660)
		app.settingsCategory.Set("backend")
		tester.Frame()
		if _, ok := tester.AccessByRole(ui.RoleButton, "Test local backend"); !ok {
			t.Fatalf("server-local backend page missing Test local backend: %v", tester.Texts())
		}
		if !tester.HasText("Connected to local backend at http://127.0.0.1:8901") {
			t.Fatalf("server-local connection target not shown: %v", tester.Texts())
		}
		app.settingsCategory.Set("tailscale")
		tester.Frame()
		if !tester.HasText("Docker Tailscale setup") {
			t.Fatalf("server-local Tailscale page missing Docker setup guidance: %v", tester.Texts())
		}
		if _, ok := tester.AccessByRole(ui.RoleSwitch, "Expose via Tailscale"); ok {
			t.Fatal("server-local Tailscale page must disable the Expose setting")
		}
	})

	// Pure client: role hint here, connection settings and test on Tailscale.
	t.Run("client", func(t *testing.T) {
		app := testSettingsApp(t)
		app.sfRole.Set(desktopclient.RoleClient)
		app.connectionInfo.Set("Connected to botler-cj:8901 via Tailscale")
		tester := ui.NewTester(app.settingsView, 820, 660)
		app.settingsCategory.Set("backend")
		tester.Frame()
		if !tester.HasText("Pure remote client. Tailscale is required; configure the client node and server endpoint under Tailscale.") {
			t.Fatalf("pure client backend page missing role hint: %v", tester.Texts())
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Open Tailscale settings"); !ok {
			t.Fatalf("pure client backend page missing Tailscale shortcut: %v", tester.Texts())
		}
		app.settingsCategory.Set("tailscale")
		tester.Frame()
		if !tester.HasText("Server endpoint") || !tester.HasText("Remote connection") {
			t.Fatalf("pure client Tailscale page missing client fields: %v", tester.Texts())
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Test connection"); !ok {
			t.Fatalf("pure client Tailscale page missing Test connection: %v", tester.Texts())
		}
		if !tester.HasText("Connected to botler-cj:8901 via Tailscale") {
			t.Fatalf("pure client connection target not shown: %v", tester.Texts())
		}
	})
}

func TestSystemPromptShowsDefaultAsMarkdown(t *testing.T) {
	app := testSettingsApp(t)
	app.sfBackend.Set(desktopclient.Settings{Version: "2.0.2"})
	app.sfSystemPrompt.Set("<!-- template note -->\n# Built-in prompt\n\n- Uses __PROJECT_CONTEXT__ at runtime\n")
	app.sfSystemPromptDefault.Set(true)
	app.settingsCategory.Set("backend-config")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if !tester.HasText("No system-prompt.md on the backend") {
		t.Fatalf("default prompt note missing: %v", tester.Texts())
	}
	if tester.HasText("template note") {
		t.Fatalf("leading template comment should be hidden: %v", tester.Texts())
	}
	if !tester.HasText("Built-in prompt") || !tester.HasText("__PROJECT_CONTEXT__") {
		t.Fatalf("markdown prompt content missing: %v", tester.Texts())
	}
	app.sfSystemPrompt.Set("# Reloaded prompt\n")
	tester.Frame()
	if !tester.HasText("Reloaded prompt") || tester.HasText("Built-in prompt") {
		t.Fatalf("markdown prompt did not follow reload: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Save system prompt"); ok {
		t.Fatal("system prompt is read-only in this version; Save button must not render")
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Reload"); !ok {
		t.Fatal("system prompt Reload button missing")
	}
}

func TestSystemPromptMarkdownEscapesPlaceholders(t *testing.T) {
	raw := "<!-- hint -->\nUse __DATA_ROOT__, __PROJECTS__, __PROJECT_CONTEXT__ and __TODAY__.\n"
	got := systemPromptMarkdown(raw)
	if strings.Contains(got, "<!-- hint -->") {
		t.Fatalf("leading comment not stripped: %q", got)
	}
	for _, placeholder := range []string{"__DATA_ROOT__", "__PROJECTS__", "__PROJECT_CONTEXT__", "__TODAY__"} {
		if !strings.Contains(got, "`"+placeholder+"`") {
			t.Errorf("placeholder %s not wrapped in inline code: %q", placeholder, got)
		}
	}
	if !strings.HasPrefix(got, "Use ") {
		t.Fatalf("content before the comment not kept: %q", got)
	}
}

func TestSettingsProvidersExpandToShowModelDetails(t *testing.T) {
	app := testSettingsApp(t)
	app.sfBackend.Set(desktopclient.Settings{
		Version: "2.0.2",
		Model:   desktopclient.ModelInfo{Provider: "ypsx", Model: "deepseek-v4-pro"},
		Providers: []desktopclient.ProviderInfo{
			{ID: "ypsx", API: "openai-completions", BaseURL: "https://api.example.com/v1", HasAPIKey: true,
				Models: []desktopclient.ProviderModel{
					{ID: "deepseek-v4-pro", Name: "DeepSeek V4 Pro", Reasoning: true, ContextWindow: 1048576, MaxTokens: 393216},
				}},
			{ID: "empty", API: "anthropic-messages", HasAPIKey: false},
		},
	})
	app.settingsCategory.Set("backend-config")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	// The primary model's provider opens on first sight.
	if !tester.HasText("https://api.example.com/v1") || !tester.HasText("DeepSeek V4 Pro") {
		t.Fatalf("primary provider details missing: %v", tester.Texts())
	}
	if !tester.HasText("Reasoning") || !tester.HasText("ctx 1M · max 384K") || !tester.HasText("Primary") {
		t.Fatalf("model details missing: %v", tester.Texts())
	}
	// The other provider starts collapsed and opens on demand.
	if tester.HasText("No models configured.") {
		t.Fatalf("collapsed provider showed its details: %v", tester.Texts())
	}
	summary := "empty · anthropic-messages · No key · 0 model(s)"
	if err := tester.Click(summary); err != nil {
		t.Fatalf("clicking provider summary %q: %v", summary, err)
	}
	tester.Frame()
	if !tester.HasText("No models configured.") {
		t.Fatalf("expanded empty provider missing model hint: %v", tester.Texts())
	}
}

func TestFormatTokenCount(t *testing.T) {
	cases := map[int]string{
		0:       "—",
		512:     "512",
		32768:   "32K",
		393216:  "384K",
		1048576: "1M",
		1500000: "1.4M",
	}
	for in, want := range cases {
		if got := formatTokenCount(in); got != want {
			t.Errorf("formatTokenCount(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestSystemPromptShowsCustomAndLoadError(t *testing.T) {
	app := testSettingsApp(t)
	app.sfBackend.Set(desktopclient.Settings{Version: "2.0.2"})
	app.sfSystemPrompt.Set("custom prompt text")
	app.sfSystemPromptDefault.Set(false)
	app.settingsCategory.Set("backend-config")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if !tester.HasText("Loaded from system-prompt.md on the backend.") {
		t.Fatalf("custom prompt note missing: %v", tester.Texts())
	}
	app.sfSystemPromptError.Set("Could not load system prompt: boom")
	tester.Frame()
	if !tester.HasText("Could not load system prompt: boom") {
		t.Fatalf("system prompt load error missing: %v", tester.Texts())
	}
}

func TestSystemPromptRequiresConnection(t *testing.T) {
	app := testSettingsApp(t)
	app.settingsCategory.Set("backend-config")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	if _, ok := tester.AccessByRole(ui.RoleTextField, "System prompt"); ok {
		t.Fatal("system prompt field must not render before backend settings load")
	}
	if !tester.HasText("Connect to load backend settings.") {
		t.Fatalf("disconnected system prompt page missing hint: %v", tester.Texts())
	}
}

func TestSavingUnrelatedSettingsDoesNotTouchLoginItem(t *testing.T) {
	app := testSettingsApp(t)
	app.sfDisplayName.Set("Alice")
	app.applyProfile()
	if got := app.toast.Peek().text; got != "Saved" {
		t.Fatalf("toast = %q, want Saved without a login-item warning", got)
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DisplayName != "Alice" {
		t.Fatalf("saved display name = %q, want Alice", saved.DisplayName)
	}
}
