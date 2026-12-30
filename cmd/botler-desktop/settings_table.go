package main

import (
	"fmt"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// settingsCategory is one entry in the settings rail: its rail label and
// the page header's title and detail.
type settingsCategory struct {
	ID, Label, Group, Detail string
	Icon                     *ui.SVG
}

var settingsCategories = []settingsCategory{
	{ID: "appearance", Label: "Appearance", Group: "General",
		Detail: "Follow the operating system or fix the window to light or dark.", Icon: icons.monitor},
	{ID: "identity", Label: "Identity", Group: "General",
		Detail: "Your name and avatar on the messages you send from the desktop app.", Icon: icons.user},
	{ID: "backend", Label: "Backend", Group: "Engine",
		Detail: "Run the backend inside this app or connect to an existing one.", Icon: icons.server},
	{ID: "tailscale", Label: "Tailscale", Group: "Engine",
		Detail: "Cross-machine access only. The Backend role decides what this page shows.", Icon: icons.globe},
	{ID: "paths", Label: "Paths", Group: "Engine",
		Detail: "These paths configure the local helper and local native tools.", Icon: icons.folder},
	{ID: "agent", Label: "Agent", Group: "Engine",
		Detail: "The agent runs in a native PTY tab on this computer.", Icon: icons.terminal},
	{ID: "backend-config", Label: "Backend Config", Group: "Advanced",
		Detail: "Models, features, system prompt, backups and WeChat pairing.", Icon: icons.sliders},
}

func settingsCategoryLabel(id string) string {
	for _, category := range settingsCategories {
		if category.ID == id {
			return category.Label
		}
	}
	return "Settings"
}

func settingsCategoryDetail(id string) string {
	for _, category := range settingsCategories {
		if category.ID == id {
			return category.Detail
		}
	}
	return ""
}

// settingKind is how a row's control is drawn.
type settingKind uint8

const (
	settingText settingKind = iota
	settingToggle
	settingSelect
	settingAction
	settingInfo
	settingCustom
)

// settingButton is one button of an action row. LabelFn overrides Label with a
// reactive label (for example "Testing…" while a connection test runs); Busy
// disables the button while that work is in flight.
type settingButton struct {
	Label    string
	LabelFn  func() string
	Primary  bool
	Action   func()
	Disabled func() bool
	Busy     func() bool
}

// settingPicker marks a text row that pairs the field with a native
// Choose… button: a folder picker on the Paths page, a file picker for the
// helper binary.
type settingPicker uint8

const (
	settingPickNone settingPicker = iota
	settingPickDirectory
	settingPickFile
)

var (
	settingPathControlStyle = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.NoShrink(true))
	settingPathFieldStyle   = s.Of(s.Width(190), s.NoShrink(true))
)

// settingRow is one row of a settings page. The table below declares every
// row once; the renderer draws it, and the search index reads the same
// entries, so a row the page shows is always findable.
type settingRow struct {
	ID          string
	Title       string
	Help        string
	HelpFn      func() string
	Words       string
	Show        func() bool
	Kind        settingKind
	Signal      *ui.Signal[string]
	Bool        *ui.Signal[bool]
	Placeholder string
	Label       string
	Options     []string
	OptionName  func(string) string
	Buttons     []settingButton
	Info        func() string
	Custom      func()
	// Picker pairs a settingText row with a Choose… button.
	Picker settingPicker
	// Wide draws Custom across the content width without the label column.
	Wide bool
}

// settingSection is a titled group of rows on one settings page.
type settingSection struct {
	Category string
	Title    string
	Detail   string
	Rows     []settingRow
}

func (r settingRow) helpText() string {
	if r.HelpFn != nil {
		return r.HelpFn()
	}
	return r.Help
}

func (r settingRow) visible() bool {
	return r.Show == nil || r.Show()
}

func (r settingRow) label() string {
	if r.Label != "" {
		return r.Label
	}
	return r.Title
}

// settingsSections declares every settings page from the live state of the
// app. It is the one table the page renderer and the search index share.
func settingsSections(a *desktopApp) []settingSection {
	isServerApp := func() bool { return a.sfRole.Get() == desktopclient.RoleServerApp }
	isServerLocal := func() bool { return a.sfRole.Get() == desktopclient.RoleServerLocal }
	isClient := func() bool { return a.sfRole.Get() == desktopclient.RoleClient }
	exposed := func() bool { return isServerApp() && a.sfExpose.Get() }
	roleHelp := func() string {
		switch a.sfRole.Get() {
		case desktopclient.RoleServerApp:
			return "Runs the backend helper in this app. Tailscale exposure is configured under Tailscale."
		case desktopclient.RoleServerLocal:
			return "Connects to a Docker or CLI backend on this computer over loopback. Configure Tailscale inside Docker for remote access."
		default:
			return "Pure remote client. Tailscale is required; configure the client node and server endpoint under Tailscale."
		}
	}

	return []settingSection{
		{
			Category: "appearance",
			Title:    "Appearance",
			Detail:   "Follow the operating system or fix the window to light or dark.",
			Rows: []settingRow{
				{
					ID: "appearance-mode", Title: "Theme", Label: "Appearance",
					Kind:    settingSelect,
					Signal:  a.sfAppearance,
					Options: []string{"system", "light", "dark"},
					OptionName: func(value string) string {
						switch value {
						case "light":
							return "Light"
						case "dark":
							return "Dark"
						default:
							return "System"
						}
					},
					Help: "System follows the OS; changes are saved immediately.",
				},
				{
					ID: "show-status-bar", Title: "Status bar", Label: "Show status bar",
					Kind: settingToggle, Bool: a.showStatusBar,
					Help: "Quiet bottom strip with backend state, model, tokens and project. Off by default.",
				},
			},
		},
		{
			Category: "identity",
			Title:    "Chat identity",
			Detail:   "Shown on your messages in the desktop chat. Saved on this computer.",
			Rows: []settingRow{
				{
					ID: "display-name", Title: "Display name", Label: "Display name",
					Kind: settingText, Signal: a.sfDisplayName, Placeholder: "Desktop",
					Help: "Your name on messages you send. Empty keeps the channel name.",
				},
				{
					ID: "avatar", Title: "Avatar", Wide: true,
					Kind:   settingCustom,
					Custom: a.identityAvatarView,
				},
			},
		},
		{
			Category: "backend",
			Title:    "Backend role",
			Detail:   "Run the backend inside this app or connect to an existing one.",
			Rows: []settingRow{
				{
					ID: "backend-role", Title: "Role", Label: "Backend role",
					Kind:    settingSelect,
					Signal:  a.sfRole,
					Options: []string{desktopclient.RoleServerApp, desktopclient.RoleServerLocal, desktopclient.RoleClient},
					OptionName: func(value string) string {
						switch value {
						case desktopclient.RoleServerApp:
							return "Server · Run backend in this app"
						case desktopclient.RoleServerLocal:
							return "Server · Backend on this computer (Docker / CLI)"
						case desktopclient.RoleClient:
							return "Pure client"
						default:
							return value
						}
					},
				},
				{
					ID: "backend-role-note", Title: "",
					Kind: settingInfo, Wide: true,
					Info: roleHelp,
				},
				{
					ID: "open-at-login", Title: "At login", Label: "Open Botler at login",
					Kind: settingToggle, Bool: a.sfOpenAtLogin,
					Help: "Open the app and its backend when you sign in.",
					Show: isServerApp,
				},
				{
					ID: "helper-binary", Title: "Helper binary", Label: "Optional external helper binary",
					Kind: settingText, Signal: a.sfHelperBinary, Picker: settingPickFile,
					Placeholder: "Bundled helper when empty",
					Help:        "Optional. Empty uses the bundled helper.",
					Show:        isServerApp,
				},
				{
					ID: "backend-controls", Title: "Backend",
					Kind: settingAction,
					Help: "Starts a detached helper using the configured paths.",
					Show: isServerApp,
					Buttons: []settingButton{
						{Label: "Start backend", Primary: true, Disabled: a.backendActive, Action: func() { a.saveProfileOnly(); a.startBackend() }},
						{Label: "Stop backend", Disabled: func() bool { return !a.isOnline() }, Action: a.stopBackend},
						{Label: "Restart backend", Disabled: func() bool { return !a.isOnline() }, Action: func() { a.saveProfileOnly(); a.restartBackend() }},
					},
				},
				{
					ID: "server-app-check", Title: "Backend connection",
					Kind: settingAction,
					Help: "Checks the local helper backend over loopback. Tailscale is not used.",
					Show: isServerApp,
					Buttons: []settingButton{
						{
							Label: "Check backend",
							LabelFn: func() string {
								if a.connectionBusy() {
									return "Checking…"
								}
								return "Check backend"
							},
							Busy:   a.connectionBusy,
							Action: func() { a.saveProfileOnly(); a.testConnection() },
						},
					},
				},
				{
					ID: "local-backend-test", Title: "Local backend",
					Kind: settingAction,
					Help: "Tests the local Docker/CLI backend over loopback. Tailscale is not used.",
					Show: isServerLocal,
					Buttons: []settingButton{
						{
							Label: "Test local backend",
							LabelFn: func() string {
								if a.connectionBusy() {
									return "Testing…"
								}
								return "Test local backend"
							},
							Primary: true,
							Busy:    a.connectionBusy,
							Action:  func() { a.saveProfileOnly(); a.testConnection() },
						},
					},
				},
				{
					ID: "backend-connection-info", Title: "Connection",
					Kind: settingInfo,
					Show: func() bool { return !isClient() && a.connectionInfo.Get() != "" },
					Info: func() string { return a.connectionInfo.Get() },
				},
				{
					ID: "backend-test-result", Title: "",
					Kind: settingCustom, Wide: true,
					Show: func() bool {
						return !isClient() && a.connTest.Get().State != connStateIdle
					},
					Custom: a.connectionResultView,
				},
				{
					ID: "client-remote-access", Title: "Remote access",
					Kind: settingAction,
					Help: "Pure client uses Tailscale. Configure and test it under Tailscale.",
					Show: isClient,
					Buttons: []settingButton{
						{Label: "Open Tailscale settings", Primary: true, Action: func() { a.settingsCategory.Set("tailscale") }},
					},
				},
			},
		},
		{
			Category: "tailscale",
			Title:    "Tailscale transport",
			Detail:   "Cross-machine access only. The Backend role decides what this page shows.",
			Rows: []settingRow{
				{
					ID: "tailscale-expose", Title: "Expose", Label: "Expose via Tailscale",
					Kind: settingToggle, Bool: a.sfExpose,
					HelpFn: func() string {
						if !a.sfExpose.Get() {
							return "The helper remains loopback-only."
						}
						return "Expose the backend helper to your tailnet."
					},
					Show: isServerApp,
				},
				{
					ID: "tailscale-node", Title: "Node name", Label: "Node name",
					Kind: settingText, Signal: a.sfTSNode, Placeholder: "botler-me",
					Help: "MagicDNS node name on your tailnet.",
					Show: exposed,
				},
				{
					ID: "tailscale-owner", Title: "Owner login", Label: "Allowed owner login",
					Kind: settingText, Signal: a.sfTSOwner, Placeholder: "you@example.com",
					Help: "Allowed Tailscale login (no tagged devices).",
					Show: exposed,
				},
				{
					ID: "tailscale-status", Title: "Tailscale status",
					Kind: settingInfo,
					Show: func() bool {
						return (isServerApp() && exposed()) || (isServerLocal() && a.tailscaleInfo.Get() != "")
					},
					Info: func() string { return a.tailscaleInfo.Get() },
				},
				{
					ID: "tailscale-client-link", Title: "Client link",
					Kind: settingAction,
					Help: "Paste this link into the desktop app on the other machine.",
					Show: exposed,
					Buttons: []settingButton{{
						Label: "Copy client connection link",
						Action: func() {
							port := 8901
							if raw, ok := a.sfBackend.Peek().Desktop["tsnet_port"].(float64); ok && raw > 0 {
								port = int(raw)
							}
							link := fmt.Sprintf("botler://%s:%d", strings.TrimSpace(a.sfTSNode.Peek()), port)
							mygo.Clipboard.WriteText(link)
							a.setSettingsStatus("Copied " + link)
						},
					}},
				},
				{
					ID: "tailscale-server-local-note", Title: "",
					Kind: settingInfo, Wide: true,
					Show: isServerLocal,
					Info: func() string {
						return "Tailscale is disabled in this app because the backend runs outside it (Docker or CLI). This app connects to the local backend over loopback. To let remote clients connect, configure Tailscale inside the Docker container and restart it."
					},
				},
				{
					ID: "tailscale-docker-env", Title: "Docker Tailscale setup",
					Kind: settingAction,
					Help: "Docker env: DESKTOP_TSNET_ENABLED=1, DESKTOP_TSNET_HOSTNAME, DESKTOP_TSNET_OWNER. Keep /config mounted.",
					Show: isServerLocal,
					Buttons: []settingButton{{
						Label: "Copy Docker env",
						Action: func() {
							snippet := "DESKTOP_TSNET_ENABLED=1\nDESKTOP_TSNET_HOSTNAME=botler-me\nDESKTOP_TSNET_OWNER=you@example.com\n"
							mygo.Clipboard.WriteText(snippet)
							a.setSettingsStatus("Copied Docker Tailscale env template")
						},
					}},
				},
				{
					ID: "tailscale-client-note", Title: "",
					Kind: settingInfo, Wide: true,
					Show: isClient,
					Info: func() string {
						return "Pure client connects through an embedded tsnet node and Tailscale MagicDNS. The first connection opens a Login link; sign in with the same Tailscale account as the server Owner login."
					},
				},
				{
					ID: "tailscale-client-node", Title: "Client node", Label: "Client node name",
					Kind: settingText, Signal: a.sfTSClient, Placeholder: "botler-desktop",
					Help: "Client node name shown in your tailnet.",
					Show: isClient,
				},
				{
					ID: "tailscale-endpoint", Title: "Server endpoint", Label: "Server endpoint or connection link",
					Kind: settingText, Signal: a.sfEndpoint, Placeholder: "botler-cj:8901",
					Help: "MagicDNS host:port or botler:// link.",
					Show: isClient,
				},
				{
					ID: "tailscale-client-test", Title: "Remote connection",
					Kind: settingAction,
					Help: "Tests the server endpoint via tsnet and MagicDNS. Sign in with the server Owner account.",
					Show: isClient,
					Buttons: []settingButton{
						{
							Label: "Test connection",
							LabelFn: func() string {
								if a.connectionBusy() {
									return "Testing…"
								}
								return "Test connection"
							},
							Primary: true,
							Busy:    a.connectionBusy,
							Action:  func() { a.saveProfileOnly(); a.testConnection() },
						},
					},
				},
				{
					ID: "tailscale-connection-info", Title: "Connection",
					Kind: settingInfo,
					Show: func() bool { return isClient() && a.connectionInfo.Get() != "" },
					Info: func() string { return a.connectionInfo.Get() },
				},
				{
					ID: "tailscale-test-result", Title: "",
					Kind: settingCustom, Wide: true,
					Show: func() bool {
						return isClient() && a.connTest.Get().State != connStateIdle
					},
					Custom: a.connectionResultView,
				},
				{
					ID: "tailscale-login-link", Title: "Login link", Wide: true,
					Kind: settingCustom,
					Show: func() bool { return a.tailscaleURL.Get() != "" },
					Custom: func() {
						ui.Text("Login link").Style(settingRowTitleStyle)
						ui.Text(a.tailscaleURL).Selectable().Style(s.Width(s.Fill), s.Padding(8), s.Radius(6),
							s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border))
						ui.Row().Style(settingsActionRow).Children(func() {
							ui.Button("Open login link").OnClick(func() { _ = mygo.Shell.OpenExternal(a.tailscaleURL.Peek()) })
							ui.Button("Copy login link").OnClick(func() {
								mygo.Clipboard.WriteText(a.tailscaleURL.Peek())
								a.setSettingsStatus("Copied Tailscale login link")
							})
						})
						formHelp("Open the link to sign in to Tailscale.")
					},
				},
			},
		},
		{
			Category: "paths",
			Title:    "Local paths",
			Detail:   "These paths configure the local helper and local native tools.",
			Rows: []settingRow{
				{
					ID: "data-source", Title: "Data source", Label: "Data source",
					Kind:    settingSelect,
					Signal:  a.sfDataHomeSource,
					Options: []string{desktopclient.DataHomeBackend, desktopclient.DataHomeLocal},
					OptionName: func(value string) string {
						if value == desktopclient.DataHomeLocal {
							return "This computer"
						}
						return "Backend"
					},
					HelpFn: func() string {
						if a.sfDataHomeSource.Get() == desktopclient.DataHomeLocal {
							return "Reads projects.json from BOTLER_HOME_DIR below on this computer."
						}
						return "Reads the connected backend's BOTLER_HOME_DIR. BOTLER_HOME_DIR below applies to This computer."
					},
				},
				{ID: "data-root", Title: "DATA_ROOT", Label: "DATA_ROOT", Kind: settingText, Signal: a.sfDataRoot, Picker: settingPickDirectory, Placeholder: "/path/to/data"},
				{ID: "config-dir", Title: "BOTLER_CONFIG_DIR", Label: "BOTLER_CONFIG_DIR", Kind: settingText, Signal: a.sfConfigDir, Picker: settingPickDirectory, Placeholder: "~/.botler-agent"},
				{ID: "home-dir", Title: "BOTLER_HOME_DIR", Label: "BOTLER_HOME_DIR", Kind: settingText, Signal: a.sfHomeDir, Picker: settingPickDirectory, Placeholder: "~/botler-home"},
				{
					ID: "cache", Title: "Cache",
					Kind: settingAction,
					Help: "Windows and cache files stay under the local desktop config directory.",
					Buttons: []settingButton{{
						Label: "Clear cache",
						Action: func() {
							if err := a.cache.Clear(); err != nil {
								a.setSettingsStatus("Clear cache failed: " + err.Error())
							} else {
								a.clearHeatmapCache()
								if a.client != nil {
									a.loadHeatmapAsync()
								} else {
									a.activityHeatmap.Set(heatmapState{})
									a.bumpHeatmapRev()
								}
								a.setSettingsStatus("Local message cache cleared")
								a.loadCachedTimeline()
							}
						},
					}},
				},
				{
					ID: "paths-role-note", Title: "",
					Kind: settingInfo, Wide: true,
					Info: func() string {
						switch a.sfRole.Get() {
						case desktopclient.RoleServerLocal:
							return "The Docker/CLI backend does not read these settings. Set DATA_ROOT, BOTLER_CONFIG_DIR and BOTLER_HOME_DIR in the backend container or process and mount the directories it needs."
						case desktopclient.RoleClient:
							return "These paths apply only to local features on this computer (Run Agent and Data source This computer). The remote backend uses its own DATA_ROOT, BOTLER_CONFIG_DIR and BOTLER_HOME_DIR."
						default:
							return "The in-app backend helper receives these values when it starts."
						}
					},
				},
			},
		},
		{
			Category: "agent",
			Title:    "Local Agent",
			Detail:   "The agent runs in a native PTY tab on this computer.",
			Rows: []settingRow{
				{
					ID: "agents-list", Title: "Agents", Wide: true,
					Kind:   settingCustom,
					Custom: a.agentSettingsView,
				},
				{
					ID: "agents-rescan", Title: "Detected on this computer",
					Kind: settingAction,
					Help: "Agents are found on your login shell PATH; only installed agents can be shown in Run Agent. They launch with DATA_ROOT and BOTLER_CONFIG_DIR set.",
					Buttons: []settingButton{{
						Label:  "Rescan",
						Action: a.detectAgentsAsync,
					}},
				},
			},
		},
		{
			Category: "backend-config",
			Title:    "Models and features",
			Detail:   "Provider secrets stay on the backend and are never sent to this client.",
			Rows: []settingRow{
				{
					ID: "backend-config-disconnected", Title: "",
					Kind: settingInfo, Wide: true,
					Show: func() bool { return a.sfBackend.Get().Version == "" },
					Info: func() string { return "Connect to load backend settings." },
				},
				{
					ID: "primary-model", Title: "Primary model",
					Kind: settingInfo,
					Show: func() bool { return a.sfBackend.Get().Version != "" },
					Info: func() string {
						backend := a.sfBackend.Get()
						return backend.Model.Provider + "/" + backend.Model.Model
					},
				},
				{
					ID: "providers", Title: "Providers", Wide: true,
					Kind: settingCustom,
					Show: func() bool { return a.sfBackend.Get().Version != "" },
					Custom: func() {
						ui.Text("Providers").Style(settingRowTitleStyle)
						ui.Show(func() bool { return len(a.sfBackend.Get().Providers) == 0 }, func() {
							formHelp("No providers configured.")
						})
						ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
							ui.For(func() []desktopclient.ProviderInfo {
								return a.sfBackend.Get().Providers
							}, func(provider desktopclient.ProviderInfo) string {
								return provider.ID
							}, func(provider desktopclient.ProviderInfo) {
								a.providerView(provider)
							})
						})
					},
				},
				{
					ID: "features", Title: "Features",
					Kind: settingInfo,
					Show: func() bool { return a.sfBackend.Get().Version != "" },
					Info: func() string {
						backend := a.sfBackend.Get()
						return fmt.Sprintf("Archive: %v · History search: %v · Auto recall: %v",
							backend.Features["archive_enabled"], backend.Features["history_search_enabled"], backend.Features["history_auto_recall"])
					},
				},
			},
		},
		{
			Category: "backend-config",
			Title:    "System prompt",
			Detail:   "Read-only in this version. The backend re-reads the prompt on every task.",
			Rows: []settingRow{
				{
					ID: "system-prompt", Title: "System prompt", Wide: true,
					Kind: settingCustom,
					Custom: func() {
						ui.Show(func() bool { return a.sfBackend.Get().Version == "" }, func() {
							ui.Text("Connect to load backend settings.").Style(formHelpStyle)
						}, func() {
							a.systemPromptView()
						})
					},
				},
			},
		},
		{
			Category: "backend-config",
			Title:    "Backups",
			Detail:   "Restoring creates another backup of the current file first.",
			Rows: []settingRow{
				{
					ID: "backups", Title: "Backups", Wide: true,
					Kind: settingCustom,
					Custom: func() {
						ui.Show(func() bool { return len(a.sfBackups.Get()) == 0 }, func() {
							ui.Text("No configuration backups yet.").Style(formHelpStyle)
						}, func() {
							ui.Column().Style(s.Width(s.Fill), s.MaxWidth(620)).Children(func() {
								ui.For(func() []control.BackupEntry {
									backups := a.sfBackups.Get()
									return backups[:min(10, len(backups))]
								}, func(backup control.BackupEntry) string {
									return backup.Name + "|" + backup.File
								}, func(backup control.BackupEntry) {
									ui.Row().Style(settingsListRow).Children(func() {
										ui.Text(backup.File).Style(formHelpStyle, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
										ui.Button("Restore").OnClick(func() { a.restoreBackup(backup) })
									})
								})
							})
						})
					},
				},
			},
		},
		{
			Category: "backend-config",
			Title:    "WeChat pairing",
			Detail:   "Pairing uses the backend's existing iLink account flow.",
			Rows: []settingRow{
				{
					ID: "wechat-pairing", Title: "WeChat pairing", Wide: true,
					Kind: settingCustom,
					Custom: func() {
						ui.Column().Style(s.Width(s.Fill), s.MaxWidth(620), s.Gap(10)).Children(func() {
							ui.Text(func() string {
								status := a.sfWeChat.Get()
								if status.Configured {
									return "Configured owner: " + status.Owner
								}
								return "Not configured"
							})
							ui.Show(func() bool { return a.sfPairQR.Get() != nil }, func() {
								ui.Image(func() ui.ImageSource {
									bitmap := a.sfPairQR.Get()
									if bitmap == nil {
										return nil
									}
									return bitmap
								}).Style(s.Width(190), s.Height(190), s.Radius(8), s.Background(s.RGBA(255, 255, 255, 255)),
									s.BorderWidth(1), s.BorderColor(tokens.Border))
							})
							ui.Text(a.sfPairState).Style(formHelpStyle)
							ui.Row().Style(settingsActionRow).Children(func() {
								ui.PrimaryButton("Start pairing").OnClick(a.startWeChatPairing).Disabled(func() bool { return !a.isOnline() })
								ui.Button("Refresh").OnClick(a.loadWechatAsync).Disabled(func() bool { return !a.isOnline() })
							})
						})
					},
				},
			},
		},
	}
}

// drawSettingRow renders one declared row with the control its Kind names.
func (a *desktopApp) drawSettingRow(row settingRow) {
	switch row.Kind {
	case settingInfo:
		if row.Title == "" {
			a.settingCustomBody(func() { ui.Text(row.Info).Style(formHelpStyle) })
			return
		}
		a.settingInfoRow(row.Title, row.Info)
		return
	case settingCustom:
		if row.Wide {
			a.settingCustomBody(row.Custom)
			return
		}
		a.settingRowFrame(row, row.Custom)
		return
	}
	if row.Kind == settingAction {
		a.settingActionRow(row)
		return
	}
	a.settingRowFrame(row, func() { a.settingControl(row) })
}

// settingControl draws the control of a text, toggle or select row.
func (a *desktopApp) settingControl(row settingRow) {
	switch row.Kind {
	case settingText:
		input := ui.TextInput(row.Signal).Placeholder(row.Placeholder).Label(row.label())
		if row.Picker == settingPickNone {
			input.Style(settingFieldStyle)
			return
		}
		ui.Row().Style(settingPathControlStyle).Children(func() {
			input.Style(settingPathFieldStyle)
			directory := row.Picker == settingPickDirectory
			ui.Button("Choose…").Label("Choose " + row.Title).OnClick(func() {
				a.pickSettingsPath(row.Signal, row.Title, directory)
			})
		})
	case settingToggle:
		ui.Switch(row.Bool, "").Label(row.label())
	case settingSelect:
		ui.SelectNamed(row.Signal, row.Options, row.OptionName).Style(settingFieldStyle).Label(row.label())
	}
}

// settingRowDivider draws the hairline between two rows of a card, only
// when an earlier row of the same section is visible too.
func settingRowDivider(rows []settingRow, index int) {
	if index == 0 {
		return
	}
	ui.Box().Style(s.Dynamic(func() s.Attr {
		for _, prior := range rows[:index] {
			if prior.visible() {
				return settingRowDividerStyle
			}
		}
		return s.Of(s.Width(s.Fill), s.Height(0))
	})).Children(func() {
		ui.Show(func() bool {
			for _, prior := range rows[:index] {
				if prior.visible() {
					return true
				}
			}
			return false
		}, func() {
			ui.Box().Style(settingRowDividerLineStyle)
		})
	})
}

// settingRowFrame draws a row with the title and help on the left and the
// control on the right. In a narrow window text and select rows stack the
// control under the title, so long names never wrap beside the field.
func (a *desktopApp) settingRowFrame(row settingRow, control func()) {
	text := func() {
		ui.Column().Style(settingRowTextStyle).Children(func() {
			ui.Text(row.Title).Style(settingRowTitleStyle)
			drawRowHelp(row)
		})
	}
	stackable := row.Kind == settingText || row.Kind == settingSelect
	ui.Show(func() bool { return stackable && settingsStackedOff() }, func() {
		ui.Column().Style(settingRowStackedStyle).Children(func() {
			text()
			ui.Row().Style(s.Width(s.Fill)).Children(control)
		})
	}, func() {
		ui.Row().Style(settingRowStyle).Children(func() {
			text()
			ui.Row().Style(settingRowControlStyle).Children(control)
		})
	})
}

// settingActionRow draws a row whose control is a group of action buttons:
// the title and help above, the buttons below in a wrapped row, so three
// buttons never squeeze the title in the narrowest window.
func (a *desktopApp) settingActionRow(row settingRow) {
	ui.Column().Style(settingRowStackedStyle).Children(func() {
		ui.Column().Style(settingRowTextStyle).Children(func() {
			ui.Text(row.Title).Style(settingRowTitleStyle)
			drawRowHelp(row)
		})
		ui.Row().Style(settingsActionRow).Children(func() {
			for _, button := range row.Buttons {
				button := button
				label := func() string {
					if button.LabelFn != nil {
						return button.LabelFn()
					}
					return button.Label
				}
				var el ui.Element
				if button.Primary {
					el = ui.PrimaryButton(label).OnClick(button.Action)
				} else {
					el = ui.Button(label).OnClick(button.Action)
				}
				disabled := button.Disabled
				if button.Busy != nil || disabled != nil {
					el = el.Disabled(func() bool {
						if button.Busy != nil && button.Busy() {
							return true
						}
						return disabled != nil && disabled()
					})
				}
			}
		})
	})
}

// settingInfoRow draws an informational row: the title on the left, the
// value on the right, cut from the start with the whole value in a
// tooltip.
func (a *desktopApp) settingInfoRow(title string, value func() string) {
	ui.Row().Style(settingRowStyle).Children(func() {
		ui.Text(title).Style(settingRowTitleStyle)
		ui.Spacer()
		text := ui.Text(value).Style(settingInfoValueStyle).TruncateStart()
		text.Tooltip(value)
	})
}

// settingCustomBody pads a wide custom control inside the section's card.
func (a *desktopApp) settingCustomBody(body func()) {
	ui.Column().Style(settingCustomBodyStyle).Children(body)
}

// drawRowHelp binds the row's help text reactively: HelpFn may read
// signals (the role, the exposure toggle), so it must render inside a
// tracked binding rather than be called during construction.
func drawRowHelp(row settingRow) {
	if row.Help == "" && row.HelpFn == nil {
		return
	}
	formHelp(func() string { return row.helpText() })
}
