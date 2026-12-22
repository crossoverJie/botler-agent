package main

import (
	"encoding/base64"
	"fmt"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	settingsScroll    = s.Of(s.Grow(1), s.MinHeight(0), s.Padding(18), s.Gap(14))
	settingsCard      = s.Of(cardBoxStyle, s.Gap(8))
	settingsField     = s.Of(s.Width(s.Fill))
	settingsActionRow = s.Of(s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(8), s.Wrap(true))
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

func (a *desktopApp) settingsView() {
	c := ui.Current()
	applyTheme(c)
	bar := c.TitleBar()
	items := []struct {
		id, label string
		icon      *ui.SVG
	}{
		{"backend", "Backend", icons.server},
		{"tailscale", "Tailscale", icons.globe},
		{"paths", "Paths", icons.folder},
		{"agent", "Coding Agent", icons.terminal},
		{"backend-config", "Backend Config", icons.sliders},
	}
	categoryLabel := func() string {
		for _, item := range items {
			if item.id == a.settingsCategory.Get() {
				return item.label
			}
		}
		return "Settings"
	}
	ui.Box().Style(appRootStyle, backdropStyle()).Children(func() {
		backdropGlow()
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Dynamic(func() s.Attr {
				b := bar.Get()
				width := float32(200)
				if need := b.Left + b.ControlsLeft; need > width {
					width = need
				}
				return s.Of(
					s.Width(width),
					s.Height(s.Fill),
					s.Background(sidebarBG),
					s.BorderWidth(0, 1, 0, 0),
					s.BorderColor(s.Palette.Border),
					s.NoShrink(true),
				)
			})).Children(func() {
				ui.Box().DragWindow().Style(s.Dynamic(func() s.Attr {
					return s.Of(s.Width(s.Fill), s.Height(max(bar.Get().Bottom, 16)))
				}))
				ui.Text("Settings").Style(s.FontSize(15), s.FontWeight(s.Bold), s.Padding(4, 12, 8, 12))
				ui.Sidebar(a.settingsCategory, func() {
					ui.SidebarSection("Categories", nil, func() {
						for _, item := range items {
							ui.SidebarItem(item.id, item.icon, item.label)
						}
					})
				}).Label("Settings categories").Style(s.Width(s.Fill), s.Grow(1), s.Background(sidebarBG), s.Padding(6, 8))
				ui.Show(func() bool { return a.settingsStatus.Get() != "" }, func() {
					ui.Text(a.settingsStatus).Style(smallMutedStyle, s.Padding(8, 12))
				})
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0), s.MinHeight(0)).Children(func() {
				ui.Row().DragWindow().Style(s.Dynamic(func() s.Attr {
					b := bar.Get()
					return s.Of(
						s.Width(s.Fill),
						s.Height(max(b.Height, 52)),
						s.Direction(s.Horizontal),
						s.Align(s.Center),
						s.Gap(10),
						s.Padding(0, b.Right+18, 0, 18),
						s.NoShrink(true),
						s.BorderWidth(0, 0, 1, 0),
						s.BorderColor(s.Palette.Border),
					)
				})).Children(func() {
					ui.Text(categoryLabel).Style(pageTitleStyle).Role(ui.RoleHeading).Level(1)
					ui.Spacer()
					ui.Button("Save").OnClick(func() { a.applyProfile(false) })
					ui.PrimaryButton("Save & reconnect").OnClick(func() { a.applyProfile(true) })
				})
				ui.ScrollView().Style(settingsScroll).Children(func() {
					ui.Show(func() bool { return a.settingsCategory.Get() == "backend" }, a.settingsBackend)
					ui.Show(func() bool { return a.settingsCategory.Get() == "tailscale" }, a.settingsTailscale)
					ui.Show(func() bool { return a.settingsCategory.Get() == "paths" }, a.settingsPaths)
					ui.Show(func() bool { return a.settingsCategory.Get() == "agent" }, a.settingsAgent)
					ui.Show(func() bool { return a.settingsCategory.Get() == "backend-config" }, a.settingsBackendConfig)
				})
			})
		})
	})
}

func settingsSection(title, description string, body func()) {
	card(func() {
		ui.Column().Style(s.Gap(2)).Children(func() {
			ui.Text(title).Style(sectionTitleStyle).Role(ui.RoleHeading).Level(2)
			if description != "" {
				ui.Text(description).Style(smallMutedStyle)
			}
		})
		body()
	})
}

func (a *desktopApp) settingsBackend() {
	settingsSection("Backend role",
		"The backend owns channels, memory, schedules and model credentials. The desktop app is always a client.",
		func() {
			formField("Role", func() {
				ui.SelectNamed(a.sfRole, []string{desktopclient.BackendRoleApp, desktopclient.BackendRoleConnect}, func(value string) string {
					if value == desktopclient.BackendRoleApp {
						return "Run backend in this app"
					}
					return "Connect to existing backend"
				}).Style(settingsField).Label("Backend role")
			})
			ui.Show(func() bool { return a.sfRole.Get() == desktopclient.BackendRoleApp }, func() {
				ui.Text("The App starts a detached helper using the configured paths and single-instance lock.").Style(smallMutedStyle)
				ui.Checkbox(a.sfOpenAtLogin, "Open Botler at login")
				formField("Optional external helper binary", func() {
					ui.TextInput(a.sfHelperBinary).Placeholder("Bundled botler-desktop helper when empty").Style(settingsField).Label("Optional external helper binary")
				})
				ui.Text("Leave empty to use the backend helper built into this app. Set a path only to run another botler binary.").Style(smallMutedStyle)
				ui.Row().Style(settingsActionRow).Children(func() {
					ui.PrimaryButton("Start backend").OnClick(func() {
						a.applyProfile(false)
						a.startBackend()
					}).Disabled(func() bool { return a.backendActive() })
					ui.Button("Stop backend").OnClick(a.stopBackend).Disabled(func() bool { return !a.isOnline() })
					ui.Button("Restart backend").OnClick(func() {
						a.applyProfile(false)
						a.restartBackend()
					}).Disabled(func() bool { return !a.isOnline() })
				})
			}, func() {
				ui.Checkbox(a.sfConnectTS, "Connect to a remote backend via Tailscale")
				ui.Text(func() string {
					if a.sfConnectTS.Get() {
						return "Remote access uses an embedded tsnet node and Tailscale MagicDNS."
					}
					return "Local access uses 127.0.0.1 and the owner-only runtime file token."
				}).Style(smallMutedStyle)
				ui.Row().Style(settingsActionRow).Children(func() {
					ui.PrimaryButton("Test connection").OnClick(func() {
						a.applyProfile(false)
						a.connect()
					})
				})
			})
		})
	ui.Column().Style(settingsCard).Children(func() {
		ui.Text("Current backend").Style(sectionTitleStyle)
		ui.Text(func() string {
			return a.conn.Get() + " · " + a.connDetail.Get()
		})
		ui.Show(func() bool { return a.settingsStatus.Get() != "" }, func() {
			ui.Text(a.settingsStatus).Style(smallMutedStyle)
		})
		ui.Text(func() string {
			backend := a.sfBackend.Get()
			if backend.Version == "" {
				return "Connect to inspect backend features and providers."
			}
			return fmt.Sprintf("Botler %s · %s/%s · %d provider(s)", backend.Version, backend.Model.Provider, backend.Model.Model, len(backend.Providers))
		}).Style(smallMutedStyle)
	})
}

func (a *desktopApp) settingsTailscale() {
	settingsSection("Tailscale transport",
		"Tailscale is independent from the backend role. Loopback never requires Tailscale.",
		func() {
			ui.Show(func() bool { return a.sfRole.Get() == desktopclient.BackendRoleApp }, func() {
				ui.Checkbox(a.sfExpose, "Expose via Tailscale")
				ui.Show(a.sfExpose, func() {
					formField("Node name", func() {
						ui.TextInput(a.sfTSNode).Placeholder("botler-me").Style(settingsField).Label("Node name")
					})
					formField("Allowed owner login", func() {
						ui.TextInput(a.sfTSOwner).Placeholder("you@example.com").Style(settingsField).Label("Allowed owner login")
					})
					ui.Row().Style(settingsActionRow).Children(func() {
						ui.Button("Copy client connection link").OnClick(func() {
							port := 8901
							if raw, ok := a.sfBackend.Peek().Desktop["tsnet_port"].(float64); ok && raw > 0 {
								port = int(raw)
							}
							link := fmt.Sprintf("botler://%s:%d", strings.TrimSpace(a.sfTSNode.Peek()), port)
							mygo.Clipboard.WriteText(link)
							a.settingsStatus.Set("Copied " + link)
						})
					})
				}, func() {
					ui.Text("The helper remains loopback-only.").Style(smallMutedStyle)
				})
			}, func() {
				ui.Checkbox(a.sfConnectTS, "Connect via Tailscale")
				ui.Show(a.sfConnectTS, func() {
					formField("Client node name", func() {
						ui.TextInput(a.sfTSClient).Placeholder("botler-desktop").Style(settingsField).Label("Client node name")
					})
					formField("Server endpoint or connection link", func() {
						ui.TextInput(a.sfEndpoint).Placeholder("botler-me:8901").Style(settingsField).Label("Server endpoint or connection link")
					})
				}, func() {
					ui.Text("Local connections use the loopback runtime file only.").Style(smallMutedStyle)
				})
			})
			ui.Show(func() bool { return a.tailscaleURL.Get() != "" }, func() {
				ui.Text("Interactive login").Style(smallMutedStyle)
				ui.Text(a.tailscaleURL).Selectable().Style(s.Width(s.Fill), s.Padding(8), s.Background(s.Palette.Surface))
				ui.Row().Style(settingsActionRow).Children(func() {
					ui.Button("Open login link").OnClick(func() { _ = mygo.Shell.OpenExternal(a.tailscaleURL.Peek()) })
					ui.Button("Copy login link").OnClick(func() {
						mygo.Clipboard.WriteText(a.tailscaleURL.Peek())
						a.settingsStatus.Set("Copied Tailscale login link")
					})
				})
			})
		})
}

func (a *desktopApp) settingsPaths() {
	settingsSection("Local paths", "These paths configure the local helper and local native tools.", func() {
		for _, field := range []struct {
			label, placeholder string
			signal             *ui.Signal[string]
		}{
			{"DATA_ROOT", "/path/to/data", a.sfDataRoot},
			{"BOTLER_CONFIG_DIR", "~/.botler-agent", a.sfConfigDir},
			{"BOTLER_HOME_DIR", "~/botler-home", a.sfHomeDir},
		} {
			formField(field.label, func() {
				ui.TextInput(field.signal).Placeholder(field.placeholder).Style(settingsField).Label(field.label)
			})
		}
		ui.Text("Windows and cache files stay under the local desktop config directory.").Style(smallMutedStyle)
		ui.Button("Clear cache").OnClick(func() {
			if err := a.cache.Clear(); err != nil {
				a.settingsStatus.Set("Clear cache failed: " + err.Error())
			} else {
				a.settingsStatus.Set("Local message cache cleared")
				a.loadCachedTimeline()
			}
		})
	})
}

func (a *desktopApp) settingsAgent() {
	settingsSection("Local coding agent",
		"The agent runs in a native PTY tab on this computer. It is independent from Botler and Tailscale.",
		func() {
			formField("Command", func() {
				ui.TextInput(a.sfCodingAgent).Placeholder("codex").Style(settingsField).Label("Command")
			})
			ui.Text("The command is launched through the current user's login shell with DATA_ROOT and BOTLER_CONFIG_DIR in its environment. Closing the terminal tab ends the process.").Style(smallMutedStyle)
		})
}

func (a *desktopApp) settingsBackendConfig() {
	settingsSection("Models and features", "Provider secrets stay on the backend and are never sent to this client.", func() {
		ui.Show(func() bool { return a.sfBackend.Get().Version == "" }, func() {
			ui.Text("Connect to load backend settings.").Style(smallMutedStyle)
		}, func() {
			ui.Text(func() string {
				backend := a.sfBackend.Get()
				return fmt.Sprintf("Primary model: %s/%s", backend.Model.Provider, backend.Model.Model)
			})
			ui.For(func() []desktopclient.ProviderInfo {
				return a.sfBackend.Get().Providers
			}, func(provider desktopclient.ProviderInfo) string {
				return provider.ID
			}, func(provider desktopclient.ProviderInfo) {
				state := "no key"
				if provider.HasAPIKey {
					state = "key configured"
				}
				ui.Text(fmt.Sprintf("%s · %s · %s · %d model(s)", provider.ID, provider.API, state, len(provider.Models))).Style(smallMutedStyle)
			})
			ui.Text(func() string {
				backend := a.sfBackend.Get()
				return fmt.Sprintf("Archive: %v · History search: %v · Auto recall: %v",
					backend.Features["archive_enabled"], backend.Features["history_search_enabled"], backend.Features["history_auto_recall"])
			}).Style(smallMutedStyle)
		})
	})
	settingsSection("System prompt", "Stored as system-prompt.md on the backend and re-read on every task.", func() {
		ui.TextArea(a.sfSystemPrompt).Lines(5, 14).Style(s.Width(s.Fill), s.MinHeight(120))
		ui.Row().Style(settingsActionRow).Children(func() {
			ui.PrimaryButton("Save system prompt").OnClick(a.saveSystemPrompt).Disabled(func() bool { return !a.isOnline() })
			ui.Button("Reload").OnClick(a.loadSystemPromptAsync).Disabled(func() bool { return !a.isOnline() })
		})
	})
	settingsSection("Backups", "Restoring creates another backup of the current file first.", func() {
		ui.Show(func() bool { return len(a.sfBackups.Get()) == 0 }, func() {
			ui.Text("No configuration backups yet.").Style(smallMutedStyle)
		}, func() {
			for _, backup := range a.sfBackups.Get()[:min(10, len(a.sfBackups.Get()))] {
				backup := backup
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(8)).Children(func() {
					ui.Text(backup.File).Style(smallMutedStyle, s.Grow(1))
					ui.Button("Restore").OnClick(func() { a.restoreBackup(backup) })
				})
			}
		})
	})
	settingsSection("WeChat pairing", "Pairing uses the backend's existing iLink account flow.", func() {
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
			}).Style(s.Width(190), s.Height(190), s.Background(s.RGBA(255, 255, 255, 255)))
		})
		ui.Text(a.sfPairState).Style(smallMutedStyle)
		ui.Row().Style(settingsActionRow).Children(func() {
			ui.PrimaryButton("Start pairing").OnClick(a.startWeChatPairing).Disabled(func() bool { return !a.isOnline() })
			ui.Button("Refresh").OnClick(a.loadWechatAsync).Disabled(func() bool { return !a.isOnline() })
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
				a.settingsStatus.Set("System prompt save failed: " + err.Error())
			} else {
				a.settingsStatus.Set("System prompt saved")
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
				a.settingsStatus.Set("Restore failed: " + err.Error())
				return
			}
			a.settingsStatus.Set("Restored " + backup.File)
			a.loadBackupsAsync()
			a.loadSystemPromptAsync()
			a.loadSchedulesAsync()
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
