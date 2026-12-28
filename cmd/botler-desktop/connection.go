package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopapi"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/desktophelper"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func (a *desktopApp) helperBinary() (string, error) {
	if configured := strings.TrimSpace(a.profile.HelperBinary); configured != "" {
		if found, err := exec.LookPath(configured); err == nil {
			return found, nil
		}
		if _, err := os.Stat(configured); err == nil {
			return configured, nil
		}
		return "", errors.New("helper binary not found: " + configured)
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Clean(executable), nil
}

func (a *desktopApp) startBackend() {
	a.setSettingsStatus("Starting local backend…")
	binary, err := a.helperBinary()
	if err != nil {
		message := "Start failed: " + err.Error()
		a.setSettingsStatus(message)
		a.disconnect(message)
		return
	}
	a.setConnectionState("Connecting", "Starting App backend")
	profile := a.profile
	if profile.Role == desktopclient.RoleServerApp && profile.ExposeViaTailscale {
		a.tailscaleInfo.Set("Starting Tailscale…")
	}
	go func() {
		status, err := desktophelper.Start(a.rootCtx, desktophelper.StartOptions{
			Binary:      binary,
			Env:         profile.HelperEnv(),
			LogPath:     filepath.Join(profile.ConfigDir, "desktop-helper.log"),
			RuntimeFile: profile.RuntimeFile,
			Wait:        20 * time.Second,
		})
		a.postMain(func() {
			if err != nil {
				message := "Start failed: " + err.Error()
				a.setSettingsStatus(message)
				a.disconnect(message)
				return
			}
			a.setSettingsStatus("Backend running")
			if status.Info != nil {
				switch {
				case status.Info.TSNetAuthURL != "":
					a.tailscaleURL.Set(status.Info.TSNetAuthURL)
					a.tailscaleInfo.Set("Tailscale login required")
				case strings.TrimSpace(status.Info.TSNetLastError) != "":
					a.tailscaleInfo.Set("Tailscale: " + strings.TrimSpace(status.Info.TSNetLastError))
				case status.Info.TSNetIP != "":
					a.tailscaleInfo.Set("Tailscale connected · " + status.Info.TSNetIP)
				}
			}
			a.connect()
		})
		if profile.Role == desktopclient.RoleServerApp && profile.ExposeViaTailscale {
			a.watchHelperRuntime(profile)
		}
	}()
}

func (a *desktopApp) restartBackend() {
	if a.profile.Role != desktopclient.RoleServerApp {
		return
	}
	a.setSettingsStatus("Restarting local backend…")
	profile := a.profile
	go func() {
		ctx, cancel := context.WithTimeout(a.rootCtx, 15*time.Second)
		_, err := desktophelper.StopAt(ctx, profile.RuntimeFile)
		cancel()
		a.postMain(func() {
			if err != nil {
				message := "Restart failed: " + err.Error()
				a.setSettingsStatus(message)
				a.disconnect(message)
				return
			}
			a.startBackend()
		})
	}()
}

func (a *desktopApp) stopBackend() {
	a.setSettingsStatus("Stopping local backend…")
	profile := a.profile
	go func() {
		_, err := desktophelper.StopAt(a.rootCtx, profile.RuntimeFile)
		a.postMain(func() {
			if err != nil {
				a.setSettingsStatus("Stop failed: " + err.Error())
				return
			}
			a.setSettingsStatus("Backend stopped")
			a.disconnect("Stopped")
		})
	}()
}

func (a *desktopApp) watchHelperRuntime(profile desktopclient.Profile) {
	deadline := time.Now().Add(2 * time.Minute)
	lastURL, lastErr := "", ""
	for time.Now().Before(deadline) {
		select {
		case <-a.rootCtx.Done():
			return
		case <-time.After(time.Second):
		}
		info, err := desktopapi.ReadRuntimeInfo(profile.RuntimeFile)
		if err != nil {
			continue
		}
		if info.TSNetAuthURL != lastURL || info.TSNetLastError != lastErr {
			lastURL, lastErr = info.TSNetAuthURL, info.TSNetLastError
			a.postMain(func() {
				a.tailscaleURL.Set(lastURL)
				if lastErr != "" {
					a.tailscaleInfo.Set("Tailscale: " + lastErr)
					a.setSettingsStatus("Tailscale: " + lastErr)
				} else if lastURL != "" {
					a.tailscaleInfo.Set("Tailscale login required")
					a.setSettingsStatus("Tailscale login required")
				} else {
					a.tailscaleInfo.Set("Tailscale connected")
					a.setSettingsStatus("Tailscale connected")
				}
			})
		}
		if info.TSNetIP != "" && info.TSNetLastError == "" {
			a.postMain(func() {
				a.tailscaleURL.Set("")
				a.tailscaleInfo.Set("Tailscale connected · " + info.TSNetIP)
				a.setSettingsStatus("Tailscale connected · " + info.TSNetIP)
			})
			return
		}
	}
}

func connectionTargetLabel(profile desktopclient.Profile) string {
	if profile.Role == desktopclient.RoleClient {
		endpoint := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(profile.RemoteEndpoint), "botler://"))
		if endpoint == "" {
			return "remote backend"
		}
		return endpoint
	}
	return "local backend"
}

func localBackendFailureLabel(profile desktopclient.Profile) string {
	if strings.TrimSpace(profile.RuntimeFile) != "" {
		return "local runtime file " + profile.RuntimeFile
	}
	return "local backend"
}

func localTailscaleStatus(info desktopapi.RuntimeInfo) string {
	switch {
	case strings.TrimSpace(info.TSNetLastError) != "":
		return "Docker Tailscale: " + strings.TrimSpace(info.TSNetLastError)
	case strings.TrimSpace(info.TSNetIP) != "":
		return "Docker Tailscale connected · " + strings.TrimSpace(info.TSNetIP)
	case strings.TrimSpace(info.TSNetAuthURL) != "":
		return "Docker Tailscale login required"
	case info.TSNetEnabled:
		return "Docker Tailscale starting…"
	default:
		return "Docker Tailscale is not enabled."
	}
}

func (a *desktopApp) connect() {
	if a.connectStop != nil {
		a.connectStop()
	}
	if a.watchStop != nil {
		a.watchStop()
		a.watchStop = nil
	}
	a.connectSeq++
	seq := a.connectSeq
	ctx, cancel := context.WithCancel(a.rootCtx)
	a.connectStop = cancel
	a.connecting = true
	a.conn.Set("Connecting")
	a.connDetail.Set("Contacting backend")
	a.setSettingsStatus("Connecting…")
	profile := a.profile
	target := connectionTargetLabel(profile)
	if profile.Role == desktopclient.RoleClient {
		a.connectionInfo.Set("Connecting to " + target + " via Tailscale…")
	} else {
		a.connectionInfo.Set("Connecting to local backend…")
	}

	go func() {
		defer cancel()
		var (
			client      *desktopclient.Client
			remote      *desktopclient.RemoteConnector
			err         error
			targetLabel = target
			runtimeInfo desktopapi.RuntimeInfo
		)
		if profile.Role == desktopclient.RoleClient {
			remote, err = desktopclient.ConnectRemote(ctx, profile, func(loginURL string) {
				a.postMain(func() {
					if seq != a.connectSeq {
						return
					}
					a.tailscaleURL.Set(loginURL)
					a.connDetail.Set("Waiting for Tailscale login")
					a.connectionInfo.Set("Waiting for Tailscale login for " + target)
					a.setSettingsStatus("Open the Tailscale login link")
				})
			})
			if err == nil {
				client = remote.Client()
			}
		} else {
			runtimeInfo, err = desktopapi.ReadRuntimeInfo(profile.RuntimeFile)
			if err == nil {
				if strings.TrimSpace(runtimeInfo.URL) != "" {
					targetLabel = runtimeInfo.URL
				}
				client = desktopclient.NewClient(runtimeInfo.URL, runtimeInfo.Token, nil)
			} else {
				targetLabel = localBackendFailureLabel(profile)
			}
		}
		var health desktopclient.Health
		if err == nil {
			health, err = client.Health(ctx)
		}
		a.postMain(func() {
			if seq != a.connectSeq {
				if remote != nil {
					remote.Close()
				}
				return
			}
			a.connecting = false
			if err != nil {
				if remote != nil {
					remote.Close()
				}
				a.setSettingsStatus("Connection failed: " + err.Error())
				a.connectionInfo.Set("Connection failed (" + targetLabel + "): " + err.Error())
				a.markOffline(err)
				return
			}
			oldRemote := a.remote
			a.remote = remote
			if oldRemote != nil && oldRemote != remote {
				oldRemote.Close()
			}
			a.client = client
			label := "External backend"
			if profile.Role == desktopclient.RoleServerApp {
				label = "App backend"
			}
			a.conn.Set(label)
			a.connDetail.Set(fmt.Sprintf("%s · %s/%s", health.Version, health.Provider, health.Model))
			a.health.Set(health)
			a.archiveEnabled.Set(health.ArchiveEnabled)
			a.historyEnabled.Set(health.HistorySearchEnabled)
			switch profile.Role {
			case desktopclient.RoleClient:
				a.tailscaleURL.Set("")
				a.tailscaleInfo.Set("Tailscale connected")
				a.connectionInfo.Set("Connected to " + targetLabel + " via Tailscale")
			case desktopclient.RoleServerLocal:
				a.tailscaleURL.Set(runtimeInfo.TSNetAuthURL)
				a.tailscaleInfo.Set(localTailscaleStatus(runtimeInfo))
				a.connectionInfo.Set("Connected to local backend at " + targetLabel)
			default:
				a.connectionInfo.Set("Connected to App backend at " + targetLabel)
			}
			a.setSettingsStatus("Connected")
			a.chatError.Set("")
			a.watchConnection(client, seq)
			a.afterConnected()
		})
	}()
}

func (a *desktopApp) watchConnection(client *desktopclient.Client, seq int) {
	ctx, cancel := context.WithCancel(a.rootCtx)
	a.watchStop = cancel
	go func() {
		defer cancel()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			// Ride out a single transient blip before calling the backend
			// offline: one failed health check on a relayed tailnet link is
			// not a lost connection.
			var err error
			for attempt := 0; attempt < 2; attempt++ {
				if _, err = client.Health(ctx); err == nil {
					break
				}
				if ctx.Err() != nil {
					return
				}
				if attempt == 0 {
					select {
					case <-time.After(time.Second):
					case <-ctx.Done():
						return
					}
				}
			}
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				a.postMain(func() {
					if seq == a.connectSeq && a.client == client {
						a.connectionInfo.Set("Connection lost: " + err.Error())
						a.markOffline(err)
					}
				})
				return
			}
		}
	}()
}

func (a *desktopApp) afterConnected() {
	a.refreshTimeline()
	a.loadActivityAsync()
	a.loadSettingsAsync()
	a.loadSystemPromptAsync()
	a.loadBackupsAsync()
	a.loadWechatAsync()
	if a.activeTaskID.Peek() != "" && !a.streaming.Peek() {
		a.resumeActiveTask()
	}
	if strings.TrimSpace(a.searchQuery.Peek()) != "" {
		a.runSearch()
	}
}

func (a *desktopApp) disconnect(detail string) {
	if a.watchStop != nil {
		a.watchStop()
		a.watchStop = nil
	}
	a.client = nil
	a.conn.Set("Offline")
	a.connDetail.Set(detail)
	if a.activeTaskID.Peek() == "" {
		a.loadCachedTimeline()
	}
}

func (a *desktopApp) markOffline(err error) {
	detail := "Backend unavailable"
	if err != nil {
		detail = err.Error()
	}
	a.disconnect(detail)
	a.scheduleReconnect()
}

// scheduleReconnect brings a remote Tailscale client back on its own after a
// dropped connection, backing off between attempts. Local backends keep the
// manual Retry button so a deliberately stopped backend is not restarted.
func (a *desktopApp) scheduleReconnect() {
	if a.reconnectActive || a.profile.Role != desktopclient.RoleClient || a.rootCtx.Err() != nil {
		return
	}
	a.reconnectActive = true
	delays := []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 20 * time.Second, 30 * time.Second, 30 * time.Second}
	go func() {
		defer a.postMain(func() { a.reconnectActive = false })
		for _, delay := range delays {
			select {
			case <-time.After(delay):
			case <-a.rootCtx.Done():
				return
			}
			state := make(chan string, 1)
			a.postMain(func() {
				switch {
				case a.client != nil:
					state <- "online"
				case a.profile.Role != desktopclient.RoleClient:
					state <- "stop"
				case a.connecting:
					state <- "wait"
				default:
					a.connect()
					state <- "started"
				}
			})
			switch <-state {
			case "online", "stop":
				return
			}
		}
	}()
}

func (a *desktopApp) refreshTimeline() {
	client := a.client
	if client == nil {
		a.loadCachedTimeline()
		return
	}
	go func() {
		page, err := client.Timeline(a.rootCtx, "", 100)
		if err != nil {
			a.postMain(func() {
				a.markOffline(err)
			})
			return
		}
		a.cache.Merge(page.Items)
		a.postMain(func() {
			a.replaceTimeline(page)
		})
	}()
}

func (a *desktopApp) cacheLatestTimeline() {
	client := a.client
	if client == nil {
		return
	}
	go func() {
		page, err := client.Timeline(a.rootCtx, "", 100)
		if err == nil {
			a.cache.Merge(page.Items)
		}
	}()
}

// loadOlderTimeline asks the backend for the page of messages before the
// oldest one loaded. It says while the page is on its way, so that the
// reader is not asked for it again. The answer is posted to the view
// that asked for it, which may be gone by then: what is posted to a
// window that is closed is dropped.
func (a *desktopApp) loadOlderTimeline() {
	client := a.client
	cursor := a.timelineCursor.Peek()
	if client == nil || cursor == "" || a.timelineLoading.Peek() {
		return
	}
	c := ui.Current()
	a.timelineLoading.Set(true)
	go func() {
		page, err := client.Timeline(a.rootCtx, cursor, 100)
		if err != nil {
			c.Post(func() {
				a.timelineLoading.Set(false)
				a.chatError.Set("Could not load older messages: " + err.Error())
			})
			return
		}
		a.cache.Merge(page.Items)
		c.Post(func() {
			a.timelineLoading.Set(false)
			a.applyOlderTimeline(page)
		})
	}()
}

// applyOlderTimeline prepends a page of older messages while keeping the
// message that was at the top of the viewport in place.
func (a *desktopApp) applyOlderTimeline(page desktopclient.TimelineResponse) {
	anchorID := ""
	if a.chatList != nil && a.chatList.Valid() {
		first, last := a.chatList.Visible()
		messages := a.messages.Peek()
		if first >= 0 && first < last && first < len(messages) {
			anchorID = messages[first].id
		}
	}
	seen := map[string]bool{}
	added := make([]*chatMessage, 0, len(page.Items))
	merged := make([]*chatMessage, 0, len(page.Items)+len(a.messages.Peek()))
	for _, item := range page.Items {
		if !seen[item.ID] {
			seen[item.ID] = true
			message := newChatMessage(item)
			added = append(added, message)
			merged = append(merged, message)
		}
	}
	a.loadTimelineImages(added...)
	for _, message := range a.messages.Peek() {
		if !seen[message.id] {
			seen[message.id] = true
			merged = append(merged, message)
		}
	}
	sortChatMessages(merged)
	a.messages.Set(merged)
	a.timelineCursor.Set(page.NextCursor)
	a.timelineHasMore.Set(page.HasMore)
	if anchorID == "" || a.chatList == nil || !a.chatList.Valid() {
		return
	}
	for i, message := range merged {
		if message.id == anchorID {
			a.chatList.ScrollTo(i, s.Start)
			break
		}
	}
}
