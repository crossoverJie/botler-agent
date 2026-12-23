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
	{ID: "backend", Label: "Backend", Group: "Engine",
		Detail: "Run the backend inside this app or connect to an existing one.", Icon: icons.server},
	{ID: "tailscale", Label: "Tailscale", Group: "Engine",
		Detail: "Expose the helper or reach a remote backend through Tailscale.", Icon: icons.globe},
	{ID: "paths", Label: "Paths", Group: "Engine",
		Detail: "These paths configure the local helper and local native tools.", Icon: icons.folder},
	{ID: "agent", Label: "Coding Agent", Group: "Agent",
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

// settingButton is one button of an action row.
type settingButton struct {
	Label    string
	Primary  bool
	Action   func()
	Disabled func() bool
}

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
	isApp := func() bool { return a.sfRole.Get() == desktopclient.BackendRoleApp }
	isConnect := func() bool { return a.sfRole.Get() != desktopclient.BackendRoleApp }
	exposed := func() bool { return isApp() && a.sfExpose.Get() }
	remote := func() bool { return isConnect() && a.sfConnectTS.Get() }

	return []settingSection{
		{
			Category: "appearance",
			Title:    "Appearance",
			Detail:   "Follow the operating system or fix the window to light or dark. Changing the theme applies immediately.",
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
					Help: "System follows the operating system's light or dark mode. The choice is saved straight away.",
				},
				{
					ID: "show-status-bar", Title: "Status bar", Label: "Show status bar",
					Kind: settingToggle, Bool: a.showStatusBar,
					Help: "A quiet 24 DIP strip along the bottom shows the backend state, active model, token usage and current project. Off by default.",
				},
			},
		},
		{
			Category: "backend",
			Title:    "Backend role",
			Detail:   "The backend owns channels, memory, schedules and model credentials. The desktop app is always a client.",
			Rows: []settingRow{
				{
					ID: "backend-role", Title: "Role", Label: "Backend role",
					Kind:    settingSelect,
					Signal:  a.sfRole,
					Options: []string{desktopclient.BackendRoleApp, desktopclient.BackendRoleConnect},
					OptionName: func(value string) string {
						if value == desktopclient.BackendRoleApp {
							return "Run backend in this app"
						}
						return "Connect to existing backend"
					},
				},
				{
					ID: "open-at-login", Title: "At login", Label: "Open Botler at login",
					Kind: settingToggle, Bool: a.sfOpenAtLogin,
					Help: "Open the app and its backend when you sign in to this computer.",
					Show: isApp,
				},
				{
					ID: "helper-binary", Title: "Helper binary", Label: "Optional external helper binary",
					Kind: settingText, Signal: a.sfHelperBinary, Placeholder: "Bundled helper when empty",
					Help: "Leave empty to use the backend helper built into this app. Set a path only to run another botler binary.",
					Show: isApp,
				},
				{
					ID: "backend-controls", Title: "Backend",
					Kind: settingAction,
					Help: "The App starts a detached helper using the configured paths and the single-instance lock.",
					Show: isApp,
					Buttons: []settingButton{
						{Label: "Start backend", Primary: true, Disabled: a.backendActive, Action: func() { a.applyProfile(false); a.startBackend() }},
						{Label: "Stop backend", Disabled: func() bool { return !a.isOnline() }, Action: a.stopBackend},
						{Label: "Restart backend", Disabled: func() bool { return !a.isOnline() }, Action: func() { a.applyProfile(false); a.restartBackend() }},
					},
				},
				{
					ID: "tailscale-connect", Title: "Tailscale", Label: "Connect to a remote backend via Tailscale",
					Kind: settingToggle, Bool: a.sfConnectTS,
					HelpFn: func() string {
						if a.sfConnectTS.Get() {
							return "Remote access uses an embedded tsnet node and Tailscale MagicDNS."
						}
						return "Local access uses 127.0.0.1 and the owner-only runtime file token."
					},
					Show: isConnect,
				},
				{
					ID: "test-connection", Title: "Connection",
					Kind: settingAction,
					Show: isConnect,
					Buttons: []settingButton{
						{Label: "Test connection", Primary: true, Action: func() { a.applyProfile(false); a.connect() }},
					},
				},
			},
		},
		{
			Category: "tailscale",
			Title:    "Tailscale transport",
			Detail:   "Tailscale is independent from the backend role. Loopback never requires Tailscale.",
			Rows: []settingRow{
				{
					ID: "tailscale-expose", Title: "Expose", Label: "Expose via Tailscale",
					Kind: settingToggle, Bool: a.sfExpose,
					HelpFn: func() string {
						if !a.sfExpose.Get() {
							return "The helper remains loopback-only."
						}
						return ""
					},
					Show: isApp,
				},
				{
					ID: "tailscale-node", Title: "Node name", Label: "Node name",
					Kind: settingText, Signal: a.sfTSNode, Placeholder: "botler-me",
					Show: exposed,
				},
				{
					ID: "tailscale-owner", Title: "Owner login", Label: "Allowed owner login",
					Kind: settingText, Signal: a.sfTSOwner, Placeholder: "you@example.com",
					Show: exposed,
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
					ID: "tailscale-client-connect", Title: "Connect", Label: "Connect via Tailscale",
					Kind: settingToggle, Bool: a.sfConnectTS,
					HelpFn: func() string {
						if !a.sfConnectTS.Get() {
							return "Local connections use the loopback runtime file only."
						}
						return ""
					},
					Show: isConnect,
				},
				{
					ID: "tailscale-client-node", Title: "Client node", Label: "Client node name",
					Kind: settingText, Signal: a.sfTSClient, Placeholder: "botler-desktop",
					Show: remote,
				},
				{
					ID: "tailscale-endpoint", Title: "Server endpoint", Label: "Server endpoint or connection link",
					Kind: settingText, Signal: a.sfEndpoint, Placeholder: "botler-me:8901",
					Help: "Host:port or a botler:// connection link.",
					Show: remote,
				},
				{
					ID: "tailscale-login-link", Title: "Login link",
					Kind: settingCustom,
					Show: func() bool { return a.tailscaleURL.Get() != "" },
					Custom: func() {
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
				{ID: "data-root", Title: "DATA_ROOT", Label: "DATA_ROOT", Kind: settingText, Signal: a.sfDataRoot, Placeholder: "/path/to/data"},
				{ID: "config-dir", Title: "BOTLER_CONFIG_DIR", Label: "BOTLER_CONFIG_DIR", Kind: settingText, Signal: a.sfConfigDir, Placeholder: "~/.botler-agent"},
				{ID: "home-dir", Title: "BOTLER_HOME_DIR", Label: "BOTLER_HOME_DIR", Kind: settingText, Signal: a.sfHomeDir, Placeholder: "~/botler-home"},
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
								a.setSettingsStatus("Local message cache cleared")
								a.loadCachedTimeline()
							}
						},
					}},
				},
			},
		},
		{
			Category: "agent",
			Title:    "Local coding agent",
			Detail:   "The agent runs in a native PTY tab on this computer. It is independent from Botler and Tailscale.",
			Rows: []settingRow{
				{
					ID: "coding-agent", Title: "Command", Label: "Command",
					Kind: settingText, Signal: a.sfCodingAgent, Placeholder: "codex",
					Help: "The command is launched through the current user's login shell with DATA_ROOT and BOTLER_CONFIG_DIR in its environment. Closing the terminal tab ends the process.",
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
					ID: "providers", Title: "Providers",
					Kind: settingCustom,
					Show: func() bool { return a.sfBackend.Get().Version != "" },
					Custom: func() {
						ui.For(func() []desktopclient.ProviderInfo {
							return a.sfBackend.Get().Providers
						}, func(provider desktopclient.ProviderInfo) string {
							return provider.ID
						}, func(provider desktopclient.ProviderInfo) {
							state := "No key"
							if provider.HasAPIKey {
								state = "Key configured"
							}
							ui.Row().Style(settingsListRow).Children(func() {
								ui.Text(provider.ID).Style(rem(13), s.FontWeight(s.Medium), s.NoShrink(true))
								ui.Text(fmt.Sprintf("%s · %s · %d model(s)", provider.API, state, len(provider.Models))).
									Style(formHelpStyle, s.Grow(1), s.MinWidth(0))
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
			Detail:   "Stored as system-prompt.md on the backend and re-read on every task.",
			Rows: []settingRow{
				{
					ID: "system-prompt", Title: "System prompt", Wide: true,
					Kind: settingCustom,
					Custom: func() {
						ui.TextArea(a.sfSystemPrompt).Lines(5, 14).Style(settingsWideField, s.MinHeight(120)).Label("System prompt")
						ui.Row().Style(settingsActionRow).Children(func() {
							ui.PrimaryButton("Save system prompt").OnClick(a.saveSystemPrompt).Disabled(func() bool { return !a.isOnline() })
							ui.Button("Reload").OnClick(a.loadSystemPromptAsync).Disabled(func() bool { return !a.isOnline() })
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
		ui.TextInput(row.Signal).Placeholder(row.Placeholder).Style(settingFieldStyle).Label(row.label())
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
				var el ui.Element
				if button.Primary {
					el = ui.PrimaryButton(button.Label).OnClick(button.Action)
				} else {
					el = ui.Button(button.Label).OnClick(button.Action)
				}
				if button.Disabled != nil {
					el = el.Disabled(button.Disabled)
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
