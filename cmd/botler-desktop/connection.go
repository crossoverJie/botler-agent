package main

import (
	"context"
	"errors"
	"fmt"
	"net"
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
		a.setSettingsStatusKind(message, toastKindError)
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
				a.setSettingsStatusKind(message, toastKindError)
				a.disconnect(message)
				return
			}
			a.setSettingsStatusKind("Backend running", toastKindSuccess)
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
				a.setSettingsStatusKind(message, toastKindError)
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
				a.setSettingsStatusKind("Stop failed: "+err.Error(), toastKindError)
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
					a.setSettingsStatusKind("Tailscale: "+lastErr, toastKindError)
				} else if lastURL != "" {
					a.tailscaleInfo.Set("Tailscale login required")
					a.setSettingsStatusKind("Tailscale login required", toastKindWarning)
				} else {
					a.tailscaleInfo.Set("Tailscale connected")
					a.setSettingsStatusKind("Tailscale connected", toastKindSuccess)
				}
			})
		}
		if info.TSNetIP != "" && info.TSNetLastError == "" {
			a.postMain(func() {
				a.tailscaleURL.Set("")
				a.tailscaleInfo.Set("Tailscale connected · " + info.TSNetIP)
				a.setSettingsStatusKind("Tailscale connected · "+info.TSNetIP, toastKindSuccess)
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
	a.connectWith(connTriggerAuto)
}

// testConnection is the manual "Test connection" / "Test local backend" path.
// A failed test keeps a working connection alive and only records the result.
func (a *desktopApp) testConnection() {
	if a.profile.Role == desktopclient.RoleServerApp {
		a.startBackend()
		return
	}
	a.connectWith(connTriggerTest)
}

func (a *desktopApp) connectWith(trigger string) {
	manual := trigger == connTriggerTest || trigger == connTriggerRetry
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
	prevDone := a.connectDone
	done := make(chan struct{})
	a.connectDone = done
	a.connecting = true

	profile := a.profile
	target := connectionTargetLabel(profile)
	liveRemote := a.remote
	liveKey := a.remoteKey
	preserveLive := manual && a.client != nil && a.isOnline()

	started := time.Now().UnixMilli()
	reusesNode := profile.Role == desktopclient.RoleClient && liveRemote != nil && liveKey == remoteProfileKey(profile)
	a.connTestDismissed.Set(false)
	a.connTest.Set(connectionAttempt{
		State:     connStateRunning,
		Trigger:   trigger,
		Stage:     initialConnectionStage(profile, reusesNode),
		Target:    target,
		StartedAt: started,
	})
	if !preserveLive {
		a.conn.Set("Connecting")
		a.connDetail.Set("Contacting backend")
		if profile.Role == desktopclient.RoleClient {
			a.connectionInfo.Set("Connecting to " + target + " via Tailscale…")
		} else {
			a.connectionInfo.Set("Connecting to local backend…")
		}
	}
	if trigger == connTriggerTest {
		a.setSettingsStatusKind("Testing connection…", toastKindInfo)
	} else {
		a.setSettingsStatusKind("Connecting…", toastKindInfo)
	}

	go func() {
		defer close(done)
		defer cancel()
		if prevDone != nil {
			select {
			case <-prevDone:
			case <-ctx.Done():
				return
			}
		}
		if ctx.Err() != nil {
			return
		}
		var (
			client      *desktopclient.Client
			remote      remoteConnection
			err         error
			targetLabel = target
			runtimeInfo desktopapi.RuntimeInfo
			reused      bool
			liveDropped bool
		)
		postStage := func(stage string) {
			a.postMain(func() {
				if seq != a.connectSeq {
					return
				}
				a.updateAttemptStage(stage)
				if !preserveLive || liveDropped {
					a.connDetail.Set(stage)
				}
			})
		}
		if profile.Role == desktopclient.RoleClient {
			key := remoteProfileKey(profile)
			if liveRemote != nil && liveKey == key {
				reused = true
				remote = liveRemote
				client, err = remote.ClientForEndpoint(profile.RemoteEndpoint)
			} else {
				if liveRemote != nil {
					// Two tsnet nodes on the same state dir fight over the node
					// identity and MagicDNS, so close the old one first.
					liveRemote.Close()
					liveDropped = true
				}
				callbacks := desktopclient.ConnectCallbacks{
					OnStage: func(stage desktopclient.ConnectStage) {
						postStage(connectStageText(stage))
					},
					OnLoginURL: func(loginURL string) {
						a.postMain(func() {
							if seq != a.connectSeq {
								return
							}
							a.tailscaleURL.Set(loginURL)
							a.connDetail.Set("Waiting for Tailscale login")
							a.connectionInfo.Set("Waiting for Tailscale login for " + target)
							a.updateAttemptStage("Waiting for Tailscale login…")
							a.setSettingsStatusKind("Open the Tailscale login link", toastKindWarning)
						})
					},
				}
				remote, err = a.connectRemote(ctx, profile, callbacks)
				if err == nil {
					client = remote.Client()
					if client == nil {
						err = errors.New("connection did not return an API client")
					}
				}
			}
		} else {
			if liveRemote != nil {
				liveRemote.Close()
				liveDropped = true
			}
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
			postStage("Checking backend health…")
			health, err = probeBackendHealth(ctx, client)
		}
		a.postMain(func() {
			if seq != a.connectSeq {
				if remote != nil && !reused && remote != liveRemote {
					remote.Close()
				}
				return
			}
			a.connecting = false
			a.finishConnectionAttempt(connectionOutcome{
				profile:      profile,
				trigger:      trigger,
				targetLabel:  targetLabel,
				health:       health,
				err:          err,
				remote:       remote,
				client:       client,
				liveRemote:   liveRemote,
				reused:       reused,
				liveDropped:  liveDropped,
				preserveLive: preserveLive,
				runtimeInfo:  runtimeInfo,
			})
		})
	}()
}

// connectionOutcome is the result of one connection attempt, handed from the
// background goroutine back to the UI loop.
type connectionOutcome struct {
	profile      desktopclient.Profile
	trigger      string
	targetLabel  string
	health       desktopclient.Health
	err          error
	remote       remoteConnection
	client       *desktopclient.Client
	liveRemote   remoteConnection
	reused       bool
	liveDropped  bool
	preserveLive bool
	runtimeInfo  desktopapi.RuntimeInfo
}

func (a *desktopApp) finishConnectionAttempt(out connectionOutcome) {
	finished := time.Now().UnixMilli()
	attempt := a.connTest.Peek()
	attempt.FinishedAt = finished
	if attempt.StartedAt > 0 {
		attempt.DurationMs = finished - attempt.StartedAt
	}
	if out.err != nil {
		a.finishFailedAttempt(&attempt, out)
		return
	}
	oldRemote := a.remote
	a.remote = out.remote
	if out.profile.Role == desktopclient.RoleClient {
		a.remoteKey = remoteProfileKey(out.profile)
	} else {
		a.remoteKey = ""
	}
	if oldRemote != nil && oldRemote != out.remote {
		oldRemote.Close()
	}
	a.client = out.client
	label := "External backend"
	if out.profile.Role == desktopclient.RoleServerApp {
		label = "App backend"
	}
	a.conn.Set(label)
	a.connDetail.Set(fmt.Sprintf("%s · %s/%s", out.health.Version, out.health.Provider, out.health.Model))
	a.health.Set(out.health)
	a.archiveEnabled.Set(out.health.ArchiveEnabled)
	a.historyEnabled.Set(out.health.HistorySearchEnabled)
	switch out.profile.Role {
	case desktopclient.RoleClient:
		a.tailscaleURL.Set("")
		a.tailscaleInfo.Set("Tailscale connected")
		a.connectionInfo.Set("Connected to " + out.targetLabel + " via Tailscale")
	case desktopclient.RoleServerLocal:
		a.tailscaleURL.Set(out.runtimeInfo.TSNetAuthURL)
		a.tailscaleInfo.Set(localTailscaleStatus(out.runtimeInfo))
		a.connectionInfo.Set("Connected to local backend at " + out.targetLabel)
	default:
		a.connectionInfo.Set("Connected to App backend at " + out.targetLabel)
	}
	attempt.State = connStateSuccess
	attempt.Trigger = out.trigger
	attempt.Stage = ""
	attempt.Target = out.targetLabel
	attempt.Detail = connectionHealthDetail(out.health)
	attempt.Error = ""
	a.connTest.Set(attempt)
	a.setSettingsStatusKind("Connected", toastKindSuccess)
	a.chatError.Set("")
	a.watchConnection(out.client, a.connectSeq)
	a.afterConnected()
}

func (a *desktopApp) finishFailedAttempt(attempt *connectionAttempt, out connectionOutcome) {
	if out.remote != nil && !out.reused && out.remote != out.liveRemote {
		out.remote.Close()
	}
	attempt.State = connStateFailed
	attempt.Stage = ""
	attempt.Target = out.targetLabel
	attempt.Detail = ""
	attempt.Error = out.err.Error()
	a.connTest.Set(*attempt)
	a.setSettingsStatusKind("Connection failed: "+out.err.Error(), toastKindError)
	if out.preserveLive && !out.liveDropped && a.client != nil && a.isOnline() {
		// Keep the working connection and resume its health watcher.
		a.watchConnection(a.client, a.connectSeq)
		return
	}
	a.connectionInfo.Set("Connection failed (" + out.targetLabel + "): " + out.err.Error())
	a.markOffline(out.err)
}

func (a *desktopApp) connectRemote(
	ctx context.Context,
	profile desktopclient.Profile,
	callbacks desktopclient.ConnectCallbacks,
) (remoteConnection, error) {
	if a.connectRemoteFn != nil {
		return a.connectRemoteFn(ctx, profile, callbacks)
	}
	return desktopclient.ConnectRemote(ctx, profile, callbacks)
}

func (a *desktopApp) updateAttemptStage(stage string) {
	cur := a.connTest.Peek()
	if cur.State != connStateRunning {
		return
	}
	cur.Stage = stage
	a.connTest.Set(cur)
}

// probeBackendHealth asks the backend for its health, retrying briefly when
// MagicDNS is still catching up: tsnet falls back to the system resolver and
// reports "no such host" for a node it can resolve moments later.
func probeBackendHealth(ctx context.Context, client *desktopclient.Client) (desktopclient.Health, error) {
	deadline := time.Now().Add(5 * time.Second)
	for {
		health, err := client.Health(ctx)
		if err == nil {
			return health, nil
		}
		if !isMagicDNSLookupError(err) {
			return health, err
		}
		if time.Now().After(deadline) {
			return health, fmt.Errorf(
				"Tailscale MagicDNS could not resolve the server node (check the endpoint, node name, and that the server is online): %w",
				err,
			)
		}
		select {
		case <-time.After(200 * time.Millisecond):
		case <-ctx.Done():
			return desktopclient.Health{}, ctx.Err()
		}
	}
}

func isMagicDNSLookupError(err error) bool {
	if err == nil {
		return false
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return dnsErr.IsNotFound || strings.Contains(strings.ToLower(dnsErr.Err), "no such host")
	}
	return strings.Contains(strings.ToLower(err.Error()), "no such host")
}

func remoteProfileKey(profile desktopclient.Profile) string {
	return profile.TailscaleClient + "\x00" + desktopclient.ClientNodeStateDir()
}

func initialConnectionStage(profile desktopclient.Profile, reusesNode bool) string {
	if profile.Role != desktopclient.RoleClient {
		return "Reading local backend runtime…"
	}
	if reusesNode {
		return "Checking backend health…"
	}
	return connectStageText(desktopclient.StageStartingNode)
}

func connectStageText(stage desktopclient.ConnectStage) string {
	switch stage {
	case desktopclient.StageStartingNode:
		return "Starting Tailscale node…"
	case desktopclient.StageWaitingForLogin:
		return "Waiting for Tailscale login…"
	case desktopclient.StageResolvingEndpoint:
		return "Resolving server via MagicDNS…"
	default:
		return string(stage)
	}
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
						detail := "Connection lost: " + err.Error()
						a.connectionInfo.Set(detail)
						a.recordConnectionLost(detail)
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
	a.refreshActivity()
	a.loadSettingsAsync()
	a.loadSystemPromptAsync()
	a.loadBackupsAsync()
	a.loadWechatAsync()
	if a.dataSourceBackend() {
		a.loadDataProjectsAsync()
	}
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
	a.cancelActivityLoad()
	a.cancelHeatmapLoad()
	a.activityHeatmap.Set(heatmapState{})
	a.bumpHeatmapRev()
	a.activityLogsSummary = false
	a.clearActivityDetail()
	a.cancelDataLoad()
	a.closeDataProxy()
	if a.dataSourceBackend() {
		a.projects.Set([]homeProject{})
		a.dataHomeDir.Set("")
		a.dataHasProjectsFile.Set(false)
		a.projectError.Set("")
		a.activeProject.Set("")
	}
	a.projectLoading.Set(false)
	a.client = nil
	if a.remote != nil {
		a.remote.Close()
		a.remote = nil
		a.remoteKey = ""
	}
	a.conn.Set("Offline")
	a.connDetail.Set(detail)
	if a.activeTaskID.Peek() == "" {
		a.loadCachedTimeline()
	}
}

// recordConnectionLost records a dropped connection as the latest attempt so
// the settings page can still explain what happened after the watchdog fires.
func (a *desktopApp) recordConnectionLost(message string) {
	now := time.Now().UnixMilli()
	a.connTest.Set(connectionAttempt{
		State:      connStateFailed,
		Trigger:    connTriggerAuto,
		Target:     connectionTargetLabel(a.profile),
		Error:      message,
		StartedAt:  now,
		FinishedAt: now,
	})
	a.connTestDismissed.Set(false)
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
				a.recordConnectionLost("Connection lost: " + err.Error())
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
