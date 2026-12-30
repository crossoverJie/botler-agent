package main

import (
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

// settingsAutoSaveDelay is how long typing must pause before a text field is
// written, matching Mojian's settings debounce.
const settingsAutoSaveDelay = 400 * time.Millisecond

// openSettingsDialog opens the native picker for Paths and Helper binary;
// tests replace it.
var openSettingsDialog = mygo.Dialog.Open

// systemPromptMarkdownOptions renders the system prompt as finished Markdown,
// keeping its source line breaks.
var systemPromptMarkdownOptions = markdown.Options{PreserveLineBreaks: true}

var (
	settingsContentRowStyle = s.Of(contentRowStyle, s.Padding(layoutGap, 12, layoutGap, layoutGap), s.Gap(12))
	settingsRailCardStyle   = s.Of(cardSurfaceStyle, s.Width(settingsRailWidth), s.Height(s.Fill), s.NoShrink(true))
	settingsMainColumn      = s.Of(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0))
	settingsScroll          = s.Of(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
	settingsContent         = s.Of(s.Width(s.Fill), s.MaxWidth(settingsContentMaxWidth), s.AlignSelf(s.Center), s.Padding(22, 24, 40, 24), s.Gap(20))
	settingsField           = s.Of(s.Width(s.Fill))
	settingsActionRow       = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true))
	settingsListRow         = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Padding(6, 0))
	settingsWideField       = s.Of(s.Width(s.Fill))
	settingsHeaderTitle     = s.Of(rem(20), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
	settingsHeaderDetail    = s.Of(rem(12.5), s.TextColor(tokens.TextMuted), s.LineHeight(1.35))

	systemPromptScrollStyle = s.Of(s.Width(s.Fill), s.Height(280), s.Padding(10, 12), s.Radius(8),
		s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border))
	providerRowStyle = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10),
		s.Padding(6, 8), s.Radius(6), s.Hover(s.Background(tokens.SurfaceHover)), motionColors)
	providerModelStyle = s.Of(s.Width(s.Fill), s.Gap(4), s.Padding(8, 10), s.Radius(8),
		s.Background(tokens.Surface), s.BorderWidth(1), s.BorderColor(tokens.Border))
)

func (a *desktopApp) loadSettingsAsync() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		settings, err := client.Settings(a.rootCtx)
		if err != nil {
			return
		}
		a.win.Update(func() {
			a.sfBackend.Set(settings)
		})
	}()
}

func (a *desktopApp) loadSystemPromptAsync() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		promptInfo, err := client.SystemPrompt(a.rootCtx)
		if err != nil {
			a.win.Update(func() {
				a.sfSystemPromptError.Set("Could not load system prompt: " + err.Error())
			})
			return
		}
		a.win.Update(func() {
			a.sfSystemPrompt.Set(promptInfo.Content)
			a.sfSystemPromptDefault.Set(promptInfo.Default)
			a.sfSystemPromptError.Set("")
		})
	}()
}

func (a *desktopApp) loadBackupsAsync() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		items, err := client.Backups(a.rootCtx)
		if err != nil {
			return
		}
		a.win.Update(func() { a.sfBackups.Set(items) })
	}()
}

func (a *desktopApp) loadWechatAsync() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		status, err := client.WeChatStatus(a.rootCtx)
		if err != nil {
			return
		}
		a.win.Update(func() { a.sfWeChat.Set(status) })
	}()
}

// scheduleSettingsAutoSave debounces a text edit in Settings. A window arms
// the timer; without one (tests drive the view through ui.Tester) the edit
// stays pending until flushSettingsAutoSave runs.
func (a *desktopApp) scheduleSettingsAutoSave() {
	a.settingsSavePending = true
	if a.settingsSaveTimer != nil {
		a.settingsSaveTimer.Stop()
		a.settingsSaveTimer = nil
	}
	a.settingsSaveSeq++
	seq := a.settingsSaveSeq
	if a.win == nil && a.settingsWin == nil && a.uiPost == nil {
		return
	}
	a.settingsSaveTimer = time.AfterFunc(settingsAutoSaveDelay, func() {
		a.postMain(func() {
			if seq != a.settingsSaveSeq || a.rootCtx.Err() != nil {
				return
			}
			a.settingsSaveTimer = nil
			a.flushSettingsAutoSave()
		})
	})
}

// cancelPendingSettingsSave drops an unlanded debounced edit.
func (a *desktopApp) cancelPendingSettingsSave() {
	a.settingsSaveSeq++
	if a.settingsSaveTimer != nil {
		a.settingsSaveTimer.Stop()
		a.settingsSaveTimer = nil
	}
	a.settingsSavePending = false
}

// autoSaveSettings persists every form field at once, for controls that do
// not type (switches, selects and the agent visibility switches).
func (a *desktopApp) autoSaveSettings() {
	a.cancelPendingSettingsSave()
	a.saveProfile(true, false)
}

// flushSettingsAutoSave lands a debounced edit immediately, as closing
// Settings or pressing Escape asks.
func (a *desktopApp) flushSettingsAutoSave() {
	pending := a.settingsSavePending
	a.cancelPendingSettingsSave()
	if pending {
		a.saveProfile(true, false)
	}
}

// closeSettingsWindow flushes edits and closes the settings window.
func (a *desktopApp) closeSettingsWindow() {
	a.flushSettingsAutoSave()
	if a.closeSettingsWindowFn != nil {
		a.closeSettingsWindowFn()
		return
	}
	if a.settingsWin != nil && !a.settingsWin.IsDestroyed() {
		a.settingsWin.Close()
	}
}

// pickSettingsPath opens a native picker and writes the chosen path into sig,
// then saves at once. directory picks a folder (Paths page); otherwise a file
// (the helper binary).
func (a *desktopApp) pickSettingsPath(sig *ui.Signal[string], label string, directory bool) {
	opts := mygo.OpenDialogOptions{
		Parent:      a.settingsWin,
		Title:       "Choose " + label,
		DefaultPath: desktopclient.ExpandPath(sig.Peek()),
	}
	if directory {
		opts.Directory = true
		opts.CreateDirectories = true
	}
	go func() {
		paths, err := openSettingsDialog(opts)
		if err != nil || len(paths) == 0 {
			return
		}
		chosen := paths[0]
		a.postMain(func() {
			sig.Set(chosen)
			a.autoSaveSettings()
		})
	}()
}

// applyAppearancePreference persists and applies an appearance change at
// once, as desktop preferences take effect immediately.
func (a *desktopApp) applyAppearancePreference(mode string) {
	mode = normalizeAppearance(mode)
	// The native theme source is only reachable once a window exists; in
	// tests (ui.Tester, no window) the preference is still persisted.
	if a.win != nil {
		applyAppearance(mode)
	}
	profile := a.profile
	profile.Appearance = mode
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Appearance save failed: " + err.Error())
		return
	}
	a.profile = profile
	a.setSettingsStatus("Appearance set to " + mode)
}

// applyDisplayNamePreference persists the chat display name as it is
// typed, without the reconnect a profile save asks for.
func (a *desktopApp) applyDisplayNamePreference(name string) {
	profile := a.profile
	profile.DisplayName = desktopclient.NormalizeDisplayName(name)
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Display name save failed: " + err.Error())
		return
	}
	a.profile = profile
}

// applyStatusBarPreference persists the status bar toggle at once, like
// other desktop preferences.
func (a *desktopApp) applyStatusBarPreference(on bool) {
	profile := a.profile
	profile.ShowStatusBar = on
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Status bar preference save failed: " + err.Error())
		return
	}
	a.profile = profile
	if on {
		a.setSettingsStatus("Status bar shown")
	} else {
		a.setSettingsStatus("Status bar hidden")
	}
}

func (a *desktopApp) settingsView() {
	c := ui.Current()
	applyTheme(c)
	bar := c.TitleBar()
	ui.Shortcut(0, ui.KeyEscape, a.closeSettingsWindow)
	ui.Watch(a.sfAppearance.Get, func(value, prev string) {
		if prev != "" && value != prev {
			a.applyAppearancePreference(value)
		}
	})
	ui.Watch(a.showStatusBar.Get, func(value, prev bool) {
		if prev != value {
			a.applyStatusBarPreference(value)
		}
	})
	ui.Watch(a.sfDisplayName.Get, func(value, _ string) {
		normalized := desktopclient.NormalizeDisplayName(value)
		if normalized == a.profile.DisplayName {
			return
		}
		a.applyDisplayNamePreference(normalized)
	})

	// Every other field saves itself: selects and switches at once, text
	// fields after a typing pause. The first watch run only records the
	// mounted value and never writes.
	watchSelection := func(compute func() string, changed func(string) bool) {
		first := true
		ui.Watch(compute, func(value, _ string) {
			if first {
				first = false
				return
			}
			if changed(value) {
				a.autoSaveSettings()
			}
		})
	}
	watchToggle := func(compute func() bool, changed func(bool) bool) {
		first := true
		ui.Watch(compute, func(value, _ bool) {
			if first {
				first = false
				return
			}
			if changed(value) {
				a.autoSaveSettings()
			}
		})
	}
	watchText := func(compute func() string, changed func(string) bool) {
		first := true
		ui.Watch(compute, func(value, _ string) {
			if first {
				first = false
				return
			}
			if changed(value) {
				a.scheduleSettingsAutoSave()
			}
		})
	}

	watchSelection(a.sfRole.Get, func(v string) bool { return v != a.profile.Role })
	watchToggle(a.sfExpose.Get, func(v bool) bool { return v != a.profile.ExposeViaTailscale })
	watchToggle(a.sfOpenAtLogin.Get, func(v bool) bool { return v != a.profile.OpenAtLogin })
	watchText(a.sfEndpoint.Get, func(v string) bool { return strings.TrimSpace(v) != a.profile.RemoteEndpoint })
	watchText(a.sfTSNode.Get, func(v string) bool { return strings.TrimSpace(v) != a.profile.TailscaleNode })
	watchText(a.sfTSClient.Get, func(v string) bool { return strings.TrimSpace(v) != a.profile.TailscaleClient })
	watchText(a.sfTSOwner.Get, func(v string) bool { return strings.TrimSpace(v) != a.profile.TailscaleOwner })
	watchText(a.sfHelperBinary.Get, func(v string) bool {
		return desktopclient.ExpandPath(v) != a.profile.HelperBinary
	})
	watchText(a.sfDataRoot.Get, func(v string) bool {
		return desktopclient.ExpandPath(v) != a.profile.DataRoot
	})
	watchText(a.sfConfigDir.Get, func(v string) bool {
		return desktopclient.ExpandPath(v) != a.profile.ConfigDir
	})
	watchText(a.sfHomeDir.Get, func(v string) bool {
		return desktopclient.ExpandPath(v) != a.profile.BotlerHomeDir
	})
	watchSelection(a.sfDataHomeSource.Get, func(v string) bool {
		return desktopclient.NormalizeDataHomeSource(v) != a.profile.DataHomeSource
	})

	ui.Box().Style(appRootStyle, backdropStyle()).Children(func() {
		backdropGlow()
		ui.Column().Style(appShellStyle).Children(func() {
			// The title bar spans the whole window, like the main window's:
			// brand mark and title on the left. Settings save as they change
			// (Escape or the window's close button closes this window).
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
				ui.Text("Settings").Style(pageTitleStyle).Role(ui.RoleHeading).Level(1)
				ui.Spacer()
			})
			ui.Row().Style(settingsContentRowStyle).Children(func() {
				a.settingsRailView()
				a.settingsContentColumnView()
			})
		})
	})
	a.toastView(toastScopeSettings)
}

// settingsRailView draws the left card: the settings categories in the
// same sidebar card and header metrics as the main window's navigation, so
// both windows line up at the top left.
func (a *desktopApp) settingsRailView() {
	ui.Column().Style(settingsRailCardStyle, s.Radius(a.settingsShellRadius)).Children(func() {
		ui.Sidebar(a.settingsCategory, func() {
			for _, group := range settingsGroups() {
				ui.SidebarSection(group, nil, func() {
					for _, category := range settingsCategories {
						if category.Group != group {
							continue
						}
						ui.SidebarItem(category.ID, category.Icon, category.Label)
					}
				})
			}
		}).Label("Settings categories").Style(sidebarListStyle)
	})
}

// settingsContentColumnView draws the right card's column of pages.
func (a *desktopApp) settingsContentColumnView() {
	ui.Column().Style(settingsMainColumn).Children(func() {
		for _, category := range settingsCategories {
			category := category
			ui.Show(func() bool { return a.settingsCategory.Get() == category.ID }, func() {
				a.settingsPageView(category.ID)
			})
		}
	})
}

// settingsGroups returns the rail groups in declaration order.
func settingsGroups() []string {
	var groups []string
	for _, category := range settingsCategories {
		found := false
		for _, group := range groups {
			if group == category.Group {
				found = true
				break
			}
		}
		if !found {
			groups = append(groups, category.Group)
		}
	}
	return groups
}

// settingsPageView draws the sections and rows of one category: a centered
// column (max 660) with the page header, then each section as an uppercase
// caption and a card of rows.
func (a *desktopApp) settingsPageView(category string) {
	ui.ScrollView().Style(settingsScroll).Children(func() {
		ui.Column().Style(settingsContent).Children(func() {
			ui.Column().Style(s.Gap(3)).Children(func() {
				ui.Text(settingsCategoryLabel(category)).Style(settingsHeaderTitle).Role(ui.RoleHeading).Level(1)
				ui.Text(settingsCategoryDetail(category)).Style(settingsHeaderDetail)
			})
			for _, section := range settingsSections(a) {
				if section.Category != category {
					continue
				}
				rows := section.Rows
				title := section.Title
				if strings.EqualFold(title, settingsCategoryLabel(category)) {
					title = ""
				}
				detail := section.Detail
				if detail == settingsCategoryDetail(category) {
					detail = ""
				}
				settingsGroup(title, detail, func() {
					for i, row := range rows {
						i, row := i, row
						ui.Show(row.visible, func() {
							settingRowDivider(rows, i)
							a.drawSettingRow(row)
						})
					}
				})
			}
		})
	})
}

// systemPromptView shows the prompt the backend runs with, read-only. When
// the backend has no system-prompt.md it shows the built-in default and says
// so, so an absent file never looks like an unset prompt.
func (a *desktopApp) systemPromptView() {
	ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
		ui.Show(func() bool {
			return a.sfSystemPrompt.Get() == "" && a.sfSystemPromptError.Get() == ""
		}, func() {
			formHelp("Loading system prompt…")
		}, func() {
			ui.Show(func() bool { return a.sfSystemPromptError.Get() != "" }, func() {
				ui.Text(a.sfSystemPromptError).Style(formHelpStyle)
			}, func() {
				formHelp(func() string {
					if a.sfSystemPromptDefault.Get() {
						return "No system-prompt.md on the backend — showing the built-in default prompt. Placeholders such as __PROJECT_CONTEXT__ are filled at runtime."
					}
					return "Loaded from system-prompt.md on the backend."
				})
			})
			ui.Show(func() bool { return a.sfSystemPrompt.Get() != "" }, func() {
				ui.ScrollView().Style(systemPromptScrollStyle).Children(func() {
					markdown.View(func() string {
						return systemPromptMarkdown(a.sfSystemPrompt.Get())
					}, &systemPromptMarkdownOptions).Style(s.Width(s.Fill))
				})
			})
		})
		ui.Row().Style(settingsActionRow).Children(func() {
			ui.Button("Reload").OnClick(a.loadSystemPromptAsync).Disabled(func() bool { return !a.isOnline() })
		})
	})
}

// systemPromptMarkdown prepares the prompt for display as Markdown: the
// leading template comment is dropped and the template placeholders are put
// in inline code, so Markdown's emphasis syntax does not eat their double
// underscores. The stored prompt is never changed.
func systemPromptMarkdown(content string) string {
	trimmed := strings.TrimSpace(content)
	if strings.HasPrefix(trimmed, "<!--") {
		if end := strings.Index(trimmed, "-->"); end >= 0 {
			content = strings.TrimLeft(trimmed[end+3:], "\r\n")
		}
	}
	for _, placeholder := range []string{"__DATA_ROOT__", "__PROJECTS__", "__PROJECT_CONTEXT__", "__TODAY__"} {
		content = strings.ReplaceAll(content, placeholder, "`"+placeholder+"`")
	}
	return content
}

// providerOpenSignal returns the accordion state of one provider, creating
// it with the primary provider opened on first sight.
func (a *desktopApp) providerOpenSignal(id string) *ui.Signal[bool] {
	if a.providerOpen == nil {
		a.providerOpen = map[string]*ui.Signal[bool]{}
	}
	if open, ok := a.providerOpen[id]; ok {
		return open
	}
	open := signal(id == a.sfBackend.Peek().Model.Provider)
	a.providerOpen[id] = open
	return open
}

func providerKeyState(provider desktopclient.ProviderInfo) string {
	if provider.HasAPIKey {
		return "Key configured"
	}
	return "No key"
}

func providerSummary(provider desktopclient.ProviderInfo) string {
	return fmt.Sprintf("%s · %s · %s · %d model(s)", provider.ID, provider.API, providerKeyState(provider), len(provider.Models))
}

func textOrDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

// formatTokenCount shows a token count as 1M or 384K; tooltips carry the
// exact number.
func formatTokenCount(n int) string {
	if n <= 0 {
		return "—"
	}
	unit := func(v float64, suffix string) string {
		return strings.TrimSuffix(fmt.Sprintf("%.1f", v), ".0") + suffix
	}
	switch {
	case n >= 1<<20:
		return unit(float64(n)/(1<<20), "M")
	case n >= 1<<10:
		return unit(float64(n)/(1<<10), "K")
	default:
		return fmt.Sprintf("%d", n)
	}
}

// providerView draws one provider of the Backend Config accordion: a
// collapsible summary that shows its base URL and models when opened.
func (a *desktopApp) providerView(provider desktopclient.ProviderInfo) {
	open := a.providerOpenSignal(provider.ID)
	parts := ui.CollapsibleBase(open)
	parts.Trigger.Label(providerSummary(provider)).Style(providerRowStyle).Children(func() {
		ui.Text(provider.ID).Style(rem(13), s.FontWeight(s.Medium), s.NoShrink(true))
		ui.Text(fmt.Sprintf("%s · %s · %d model(s)", provider.API, providerKeyState(provider), len(provider.Models))).
			Style(formHelpStyle, s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		ui.Show(func() bool { return open.Get() }, func() {
			iconGlyph(icons.chevronDown, 14)
		}, func() {
			iconGlyph(icons.chevronRight, 14)
		})
	})
	parts.Panel(func(panel ui.Element) {
		panel.Style(s.Width(s.Fill), s.Padding(2, 10, 10, 12), s.Gap(8)).Children(func() {
			a.providerDetailsView(provider)
		})
	})
}

func (a *desktopApp) providerDetailsView(provider desktopclient.ProviderInfo) {
	providerMetaRow("Base URL", textOrDash(provider.BaseURL))
	providerMetaRow("API", textOrDash(provider.API))
	providerMetaRow("API key", providerKeyState(provider))
	if len(provider.Models) == 0 {
		formHelp("No models configured.")
		return
	}
	ui.Text("Models").Style(rem(11), s.FontWeight(s.Semibold), s.TextColor(tokens.TextMuted))
	ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
		for _, model := range provider.Models {
			a.providerModelView(provider.ID, model)
		}
	})
}

func providerMetaRow(label, value string) {
	ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
		ui.Text(label).Style(formHelpStyle, s.Width(72), s.NoShrink(true))
		text := ui.Text(value).Style(rem(12), s.TextColor(tokens.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
		text.Tooltip(value)
	})
}

func capabilityChip(label string) {
	ui.Box().Style(chipStyle).Children(func() {
		ui.Text(label).Style(rem(10.5), s.TextColor(tokens.TextMuted))
	})
}

func (a *desktopApp) providerModelView(providerID string, model desktopclient.ProviderModel) {
	settings := a.sfBackend.Peek()
	primary := settings.Model.Provider == providerID && settings.Model.Model == model.ID
	name := strings.TrimSpace(model.Name)
	if name == "" {
		name = strings.TrimSpace(model.ID)
	}
	if name == "" {
		name = "Unnamed model"
	}
	ui.Column().Style(providerModelStyle).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8)).Children(func() {
			ui.Text(name).Style(rem(12.5), s.FontWeight(s.Medium), s.TextColor(tokens.Text), s.Grow(1), s.MinWidth(0), s.SingleLine(true))
			if primary {
				ui.Box().Style(chipStyle, s.Background(tokens.AccentSoft), s.BorderColor(tokens.AccentSoft)).Children(func() {
					ui.Text("Primary").Style(rem(10.5), s.FontWeight(s.Medium), s.TextColor(tokens.Accent))
				})
			}
		})
		if model.ID != "" && model.ID != name {
			ui.Text(model.ID).Style(rem(11), s.TextColor(tokens.TextMuted), s.SingleLine(true))
		}
		ui.Row().Style(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(6)).Children(func() {
			if model.Reasoning {
				capabilityChip("Reasoning")
			}
			if model.Vision {
				capabilityChip("Vision")
			}
			ui.Spacer()
			limits := ui.Text(fmt.Sprintf("ctx %s · max %s", formatTokenCount(model.ContextWindow), formatTokenCount(model.MaxTokens))).
				Style(rem(11), s.TextColor(tokens.TextMuted), s.NoShrink(true))
			limits.Tooltip(fmt.Sprintf("context window %d tokens · max output %d tokens", model.ContextWindow, model.MaxTokens))
		})
	})
}

func (a *desktopApp) restoreBackup(backup control.BackupEntry) {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		err := client.RestoreBackup(a.rootCtx, backup.Name, backup.File)
		a.win.Update(func() {
			if err != nil {
				a.setSettingsStatus("Restore failed: " + err.Error())
				return
			}
			a.setSettingsStatus("Restored " + backup.File)
			a.loadBackupsAsync()
			a.loadSystemPromptAsync()
		})
	}()
}

func (a *desktopApp) startWeChatPairing() {
	client := a.client
	if client == nil {
		return
	}
	a.sfPairState.Set("Starting pairing…")
	go func() {
		result, err := client.StartWeChatPairing(a.rootCtx)
		a.win.Update(func() {
			if err != nil {
				a.sfPairState.Set("Pairing failed: " + err.Error())
				return
			}
			if !result.OK {
				a.sfPairState.Set(result.Error)
				return
			}
			a.sfPairState.Set("Pairing " + result.State)
			parts := strings.SplitN(result.QRImage, ",", 2)
			if len(parts) != 2 {
				return
			}
			raw, err := base64.StdEncoding.DecodeString(parts[1])
			if err != nil {
				a.sfPairState.Set("Invalid QR image")
				return
			}
			bitmap, err := ui.DecodeBitmap(raw)
			if err != nil {
				a.sfPairState.Set("Cannot decode QR: " + err.Error())
				return
			}
			a.sfPairQR.Set(bitmap)
		})
	}()
}
