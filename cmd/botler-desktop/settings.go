package main

import (
	"encoding/base64"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	settingsScroll      = s.Of(s.Grow(1), s.MinHeight(0), s.Padding(22, 28))
	settingsContent     = s.Of(s.Width(s.Fill), s.MaxWidth(720), s.AlignSelf(s.Center), s.Gap(26))
	settingsField       = s.Of(s.Width(s.Fill))
	settingsActionRow   = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true))
	settingsListRow     = s.Of(s.Width(s.Fill), s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(10), s.Padding(6, 0))
	settingsWideField   = s.Of(s.Width(s.Fill), s.MaxWidth(620))
	settingsHeaderTitle = s.Of(rem(20), s.FontWeight(s.Semibold), s.TextColor(tokens.Text))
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
		content, err := client.SystemPrompt(a.rootCtx)
		if err != nil {
			return
		}
		a.win.Update(func() { a.sfSystemPrompt.Set(content) })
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

// settingsDirty reports whether the form differs from the saved profile.
func (a *desktopApp) settingsDirty() bool {
	return a.profileFromSignals() != a.profile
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

	title := func() string { return settingsCategoryLabel(a.settingsCategory.Get()) }
	ui.Box().Style(appRootStyle, backdropStyle()).Children(func() {
		backdropGlow()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Dynamic(func() s.Attr {
				b := bar.Get()
				width := float32(220)
				if need := b.Left + b.ControlsLeft; need > width {
					width = need
				}
				return s.Of(
					s.Width(width),
					s.Height(s.Fill),
					s.Background(sidebarBG),
					s.BorderWidth(0, 1, 0, 0),
					s.BorderColor(tokens.Border),
					s.NoShrink(true),
				)
			})).Children(func() {
				ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Width(s.Fill), s.Height(max(bar.Get().Bottom, 16)))
				}))
				ui.Text("Settings").Style(rem(15), s.FontWeight(s.Semibold), s.Padding(4, 12, 8, 12))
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
				}).Label("Settings categories").Style(s.Width(s.Fill), s.Grow(1), s.Background(sidebarBG), s.Padding(6, 8))
				a.backendStatusView()
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
					b := bar.Get()
					return s.Of(
						s.Width(s.Fill),
						s.Height(max(b.Height, titleBarHeight)),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(10),
						s.Padding(0, b.Right+18, 0, 18),
						s.NoShrink(true),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(tokens.Divider),
					)
				})).Children(func() {
					ui.Text(title).Style(settingsHeaderTitle).Role(ui.RoleHeading).Level(1)
					ui.Show(func() bool { return a.settingsDirty() }, func() {
						ui.Text("Unsaved changes").Style(smallMutedStyle)
					})
					ui.Spacer()
					ui.Button("Save").OnClick(func() { a.applyProfile(false) })
					ui.PrimaryButton("Save & reconnect").OnClick(func() { a.applyProfile(true) })
				})
				for _, category := range settingsCategories {
					category := category
					ui.Show(func() bool { return a.settingsCategory.Get() == category.ID }, func() {
						a.settingsPageView(category.ID)
					})
				}
			})
		})
	})
	a.toastView(toastScopeSettings)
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

// settingsPageView draws the sections and rows of one category.
func (a *desktopApp) settingsPageView(category string) {
	ui.ScrollView().Style(settingsScroll).Children(func() {
		ui.Column().Style(settingsContent).Children(func() {
			first := true
			for _, section := range settingsSections(a) {
				if section.Category != category {
					continue
				}
				if !first {
					settingsSeparator()
				}
				first = false
				settingsGroup(section.Title, section.Detail, func() {
					for _, row := range section.Rows {
						row := row
						ui.Show(row.visible, func() {
							a.drawSettingRow(row)
						})
					}
				})
			}
		})
	})
}

func (a *desktopApp) saveSystemPrompt() {
	client := a.client
	if client == nil {
		return
	}
	content := a.sfSystemPrompt.Peek()
	go func() {
		err := client.SaveSystemPrompt(a.rootCtx, content)
		a.win.Update(func() {
			if err != nil {
				a.setSettingsStatus("System prompt save failed: " + err.Error())
			} else {
				a.setSettingsStatus("System prompt saved")
				a.loadBackupsAsync()
			}
		})
	}()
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
