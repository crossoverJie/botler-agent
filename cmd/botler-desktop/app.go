package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/control"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/scheduler"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type chatMessage struct {
	id        string
	createdAt int64
	role      string
	source    string
	project   string
	taskID    string
	status    *ui.Signal[string]
	text      *ui.Signal[string]
	done      *ui.Signal[bool]
}

func newChatMessage(item desktopclient.TimelineItem) *chatMessage {
	return &chatMessage{
		id:        item.ID,
		createdAt: item.CreatedAt,
		role:      item.Role,
		source:    item.Source,
		project:   item.Project,
		taskID:    item.TaskID,
		status:    ui.NewSignal(item.Status),
		text:      ui.NewSignal(item.Text),
		done:      ui.NewSignal(true),
	}
}

type chatAttachment struct {
	path     string
	name     string
	mimeType string
	data     []byte
	thumb    *ui.Bitmap
}

type homeProject struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Icon  string `json:"icon"`
	Desc  string `json:"desc"`
	Color string `json:"color"`
	BG    string `json:"bg"`
	Path  string `json:"path"`
	URL   string `json:"url"`
}

type desktopApp struct {
	rootCtx context.Context
	cancel  context.CancelFunc
	profile desktopclient.Profile
	cache   *desktopclient.CacheStore

	win         *mygo.Window
	settingsWin *mygo.Window
	remote      *desktopclient.RemoteConnector
	client      *desktopclient.Client
	connecting  bool
	connectSeq  int
	connectStop context.CancelFunc
	watchStop   context.CancelFunc

	conn           *ui.Signal[string]
	connDetail     *ui.Signal[string]
	health         *ui.Signal[desktopclient.Health]
	archiveEnabled *ui.Signal[bool]
	historyEnabled *ui.Signal[bool]
	nav            *ui.Signal[string]
	pal            *command.State

	messages         *ui.Signal[[]*chatMessage]
	timelineCursor   *ui.Signal[string]
	timelineHasMore  *ui.Signal[bool]
	draft            *ui.Signal[string]
	attachments      *ui.Signal[[]chatAttachment]
	sending          *ui.Signal[bool]
	streaming        *ui.Signal[bool]
	activeTaskID     *ui.Signal[string]
	cancelRequested  *ui.Signal[bool]
	chatError        *ui.Signal[string]
	chatList         *ui.ListElement[*chatMessage, string]
	pending          map[string]*chatMessage
	scrollLatestOnce bool

	searchQuery   *ui.Signal[string]
	searchFrom    *ui.Signal[string]
	searchTo      *ui.Signal[string]
	searchResults *ui.Signal[[]desktopclient.SearchItem]
	searchCursor  *ui.Signal[string]
	searchMode    *ui.Signal[string]
	searchNotice  *ui.Signal[string]
	searchLoading *ui.Signal[bool]

	schedules        *ui.Signal[[]scheduler.Schedule]
	scheduleSelected *ui.Signal[string]
	scheduleMessage  *ui.Signal[string]
	scheduleKind     *ui.Signal[string]
	scheduleExpr     *ui.Signal[string]
	scheduleTZ       *ui.Signal[string]
	scheduleEnabled  *ui.Signal[bool]
	schedulePreview  *ui.Signal[string]
	scheduleError    *ui.Signal[string]
	scheduleRuns     *ui.Signal[[]logs.TaskLog]

	activityLogs    *ui.Signal[[]logs.TaskLog]
	activityDetail  *ui.Signal[string]
	activitySummary *ui.Signal[logs.TaskSummary]
	activityUsage   *ui.Signal[logs.DiskUsageReport]
	activityHealth  *ui.Signal[map[string]any]
	activityError   *ui.Signal[string]

	projects      *ui.Signal[[]homeProject]
	activeProject *ui.Signal[string]
	projectError  *ui.Signal[string]
	webview       *mygo.WebView
	webRules      *mygo.ContentRules
	webServer     *httpServer

	settingsCategory *ui.Signal[string]
	settingsStatus   *ui.Signal[string]
	tailscaleURL     *ui.Signal[string]
	sfRole           *ui.Signal[string]
	sfLocation       *ui.Signal[string]
	sfExpose         *ui.Signal[bool]
	sfConnectTS      *ui.Signal[bool]
	sfEndpoint       *ui.Signal[string]
	sfTSNode         *ui.Signal[string]
	sfTSClient       *ui.Signal[string]
	sfTSOwner        *ui.Signal[string]
	sfHelperBinary   *ui.Signal[string]
	sfDataRoot       *ui.Signal[string]
	sfConfigDir      *ui.Signal[string]
	sfHomeDir        *ui.Signal[string]
	sfCodingAgent    *ui.Signal[string]
	sfOpenAtLogin    *ui.Signal[bool]
	sfSystemPrompt   *ui.Signal[string]
	sfBackups        *ui.Signal[[]control.BackupEntry]
	sfPairQR         *ui.Signal[*ui.Bitmap]
	sfPairState      *ui.Signal[string]
	sfWeChat         *ui.Signal[desktopclient.WeChatStatus]
	sfBackend        *ui.Signal[desktopclient.Settings]

	terminalOpen    *ui.Signal[bool]
	terminalExited  *ui.Signal[bool]
	terminalTitle   *ui.Signal[string]
	terminalPrepare *ui.Signal[bool]
	terminalError   *ui.Signal[string]
	terminalSeq     int
	terminal        *terminalSession
}

func signal[T comparable](value T) *ui.Signal[T] { return ui.NewSignal(value) }

func valueSignal[T any](value T) *ui.Signal[T] {
	return ui.NewSignalFunc(value, nil)
}

func newDesktopApp(profile desktopclient.Profile) *desktopApp {
	ctx, cancel := context.WithCancel(context.Background())
	app := &desktopApp{
		rootCtx:          ctx,
		cancel:           cancel,
		profile:          profile,
		cache:            desktopclient.NewCacheStore(desktopclient.CachePath()),
		conn:             signal("Offline"),
		connDetail:       signal("Not connected"),
		health:           signal(desktopclient.Health{}),
		archiveEnabled:   signal(false),
		historyEnabled:   signal(false),
		nav:              signal("chat"),
		pal:              command.NewState(),
		messages:         valueSignal([]*chatMessage{}),
		timelineCursor:   signal(""),
		timelineHasMore:  signal(false),
		draft:            signal(""),
		attachments:      valueSignal([]chatAttachment{}),
		sending:          signal(false),
		streaming:        signal(false),
		activeTaskID:     signal(""),
		cancelRequested:  signal(false),
		chatError:        signal(""),
		pending:          map[string]*chatMessage{},
		searchQuery:      signal(""),
		searchFrom:       signal(""),
		searchTo:         signal(""),
		searchResults:    valueSignal([]desktopclient.SearchItem{}),
		searchCursor:     signal(""),
		searchMode:       signal("Local cache"),
		searchNotice:     signal(""),
		searchLoading:    signal(false),
		schedules:        valueSignal([]scheduler.Schedule{}),
		scheduleSelected: signal(""),
		scheduleMessage:  signal(""),
		scheduleKind:     signal("cron"),
		scheduleExpr:     signal(""),
		scheduleTZ:       signal(scheduler.DefaultTZ),
		scheduleEnabled:  signal(true),
		schedulePreview:  signal(""),
		scheduleError:    signal(""),
		scheduleRuns:     valueSignal([]logs.TaskLog{}),
		activityLogs:     valueSignal([]logs.TaskLog{}),
		activityDetail:   signal(""),
		activitySummary:  valueSignal(logs.TaskSummary{}),
		activityUsage:    valueSignal(logs.DiskUsageReport{}),
		activityHealth:   valueSignal(map[string]any{}),
		activityError:    signal(""),
		projects:         valueSignal([]homeProject{}),
		activeProject:    signal(""),
		projectError:     signal(""),
		settingsCategory: signal("backend"),
		settingsStatus:   signal(""),
		tailscaleURL:     signal(""),
		sfRole:           signal(profile.BackendRole),
		sfLocation:       signal(profile.BackendLocation),
		sfExpose:         signal(profile.ExposeViaTailscale),
		sfConnectTS: signal(profile.ConnectViaTailscale ||
			profile.BackendLocation == desktopclient.BackendLocationRemote),
		sfEndpoint:      signal(profile.RemoteEndpoint),
		sfTSNode:        signal(profile.TailscaleNode),
		sfTSClient:      signal(profile.TailscaleClient),
		sfTSOwner:       signal(profile.TailscaleOwner),
		sfHelperBinary:  signal(profile.HelperBinary),
		sfDataRoot:      signal(profile.DataRoot),
		sfConfigDir:     signal(profile.ConfigDir),
		sfHomeDir:       signal(profile.BotlerHomeDir),
		sfCodingAgent:   signal(profile.CodingAgent),
		sfOpenAtLogin:   signal(profile.OpenAtLogin),
		sfSystemPrompt:  signal(""),
		sfBackups:       valueSignal([]control.BackupEntry{}),
		sfPairQR:        signal[*ui.Bitmap](nil),
		sfPairState:     signal("idle"),
		sfWeChat:        valueSignal(desktopclient.WeChatStatus{}),
		sfBackend:       valueSignal(desktopclient.Settings{}),
		terminalOpen:    signal(false),
		terminalExited:  signal(false),
		terminalTitle:   signal("Local coding agent"),
		terminalPrepare: signal(false),
		terminalError:   signal(""),
	}
	app.pal.Label = "Commands"
	return app
}

func (a *desktopApp) bootstrap() {
	a.loadCachedTimeline()
	a.loadProjectsLocal()
	if a.profile.BackendRole == desktopclient.BackendRoleApp {
		a.startBackend()
		return
	}
	a.connect()
}

func (a *desktopApp) setConnectionState(label, detail string) {
	a.win.Update(func() {
		a.conn.Set(label)
		a.connDetail.Set(detail)
	})
}

func (a *desktopApp) loadCachedTimeline() {
	items := a.cache.Recent()
	messages := make([]*chatMessage, 0, len(items))
	for _, item := range items {
		messages = append(messages, newChatMessage(item))
	}
	if active := a.activeTaskID.Peek(); active != "" {
		for _, message := range a.messages.Peek() {
			if message.taskID == active {
				messages = append(messages, message)
			}
		}
		sortChatMessages(messages)
	}
	a.messages.Set(messages)
	a.timelineCursor.Set("")
	a.timelineHasMore.Set(false)
	a.scrollLatestOnce = true
}

func (a *desktopApp) messagesFromTimeline(items []desktopclient.TimelineItem) []*chatMessage {
	out := make([]*chatMessage, 0, len(items))
	for _, item := range items {
		out = append(out, newChatMessage(item))
	}
	return out
}

func sortChatMessages(messages []*chatMessage) {
	sort.SliceStable(messages, func(i, j int) bool {
		if messages[i].createdAt == messages[j].createdAt {
			return messages[i].id < messages[j].id
		}
		return messages[i].createdAt < messages[j].createdAt
	})
}

func (a *desktopApp) replaceTimeline(page desktopclient.TimelineResponse) {
	serverMessages := a.messagesFromTimeline(page.Items)
	active := a.activeTaskID.Peek()
	var pending []*chatMessage
	if active != "" {
		for _, message := range a.messages.Peek() {
			if message.taskID == active {
				pending = append(pending, message)
			}
		}
	}
	all := append(serverMessages, pending...)
	sortChatMessages(all)
	a.messages.Set(all)
	a.timelineCursor.Set(page.NextCursor)
	a.timelineHasMore.Set(page.HasMore)
	a.archiveEnabled.Set(page.ArchiveEnabled)
	a.historyEnabled.Set(page.HistorySearchEnabled)
	a.scrollLatestOnce = true
}

func (a *desktopApp) formatTime(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("Jan 2, 15:04")
}

func (a *desktopApp) profileFromSignals() desktopclient.Profile {
	profile := a.profile
	profile.BackendRole = a.sfRole.Peek()
	profile.BackendLocation = a.sfLocation.Peek()
	profile.ExposeViaTailscale = a.sfExpose.Peek()
	profile.ConnectViaTailscale = a.sfConnectTS.Peek()
	if profile.BackendRole == desktopclient.BackendRoleConnect {
		if profile.ConnectViaTailscale {
			profile.BackendLocation = desktopclient.BackendLocationRemote
		} else {
			profile.BackendLocation = desktopclient.BackendLocationLocal
		}
	}
	profile.RemoteEndpoint = strings.TrimSpace(a.sfEndpoint.Peek())
	profile.TailscaleNode = strings.TrimSpace(a.sfTSNode.Peek())
	profile.TailscaleClient = strings.TrimSpace(a.sfTSClient.Peek())
	profile.TailscaleOwner = strings.TrimSpace(a.sfTSOwner.Peek())
	profile.HelperBinary = desktopclient.ExpandPath(a.sfHelperBinary.Peek())
	profile.DataRoot = desktopclient.ExpandPath(a.sfDataRoot.Peek())
	profile.ConfigDir = desktopclient.ExpandPath(a.sfConfigDir.Peek())
	profile.BotlerHomeDir = desktopclient.ExpandPath(a.sfHomeDir.Peek())
	profile.CodingAgent = strings.TrimSpace(a.sfCodingAgent.Peek())
	profile.OpenAtLogin = a.sfOpenAtLogin.Peek()
	if profile.ConfigDir != "" {
		profile.RuntimeFile = filepath.Join(profile.ConfigDir, "desktop-runtime.json")
	}
	return profile
}

func (a *desktopApp) applyProfile(reconnect bool) {
	profile := a.profileFromSignals()
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.settingsStatus.Set("Save failed: " + err.Error())
		return
	}
	a.profile = profile
	if err := mygo.App.SetOpenAtLogin(profile.OpenAtLogin); err != nil {
		a.settingsStatus.Set("Saved, but login-item update failed: " + err.Error())
	} else {
		a.settingsStatus.Set("Saved")
	}
	if reconnect {
		if profile.BackendRole == desktopclient.BackendRoleApp {
			a.startBackend()
		} else {
			a.connect()
		}
	}
	a.loadProjectsLocal()
	if active := a.activeProject.Peek(); active != "" {
		if _, ok := a.projectByID(active); !ok {
			a.activeProject.Set("")
		}
	}
}

func (a *desktopApp) loadProjectsLocal() {
	path := filepath.Join(a.profile.BotlerHomeDir, "projects.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		a.projectError.Set("Cannot read " + path + ": " + err.Error())
		a.projects.Set([]homeProject{})
		return
	}
	var doc struct {
		Projects []homeProject `json:"projects"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		a.projectError.Set("Invalid projects.json: " + err.Error())
		a.projects.Set([]homeProject{})
		return
	}
	for i := range doc.Projects {
		if doc.Projects[i].Path == "" && doc.Projects[i].URL == "" {
			doc.Projects[i].Path = doc.Projects[i].ID + "/"
		}
	}
	a.projectError.Set("")
	a.projects.Set(doc.Projects)
}

func (a *desktopApp) isOnline() bool {
	state := a.conn.Get()
	return a.client != nil && (state == "App backend" || state == "External backend")
}

func (a *desktopApp) backendStatusLabel() string {
	switch a.conn.Get() {
	case "App backend":
		return "App backend · Connected"
	case "External backend":
		return "External backend · Connected"
	case "Connecting":
		return "Backend · Connecting"
	default:
		return "Backend · Offline"
	}
}

func (a *desktopApp) backendActive() bool {
	switch a.conn.Get() {
	case "App backend", "External backend", "Connecting":
		return true
	default:
		return false
	}
}

func saveProfileQuietly(profile desktopclient.Profile) error {
	return desktopclient.SaveProfile(profile)
}

func (a *desktopApp) projectByID(id string) (homeProject, bool) {
	for _, project := range a.projects.Peek() {
		if project.ID == id {
			return project, true
		}
	}
	return homeProject{}, false
}

func truncateText(value string, limit int) string {
	runes := []rune(strings.TrimSpace(value))
	if len(runes) <= limit {
		return string(runes)
	}
	return string(runes[:limit]) + "…"
}

func formatBytes(size int64) string {
	switch {
	case size >= 1<<30:
		return fmt.Sprintf("%.1f GB", float64(size)/(1<<30))
	case size >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(size)/(1<<20))
	case size >= 1<<10:
		return fmt.Sprintf("%.1f KB", float64(size)/(1<<10))
	default:
		return fmt.Sprintf("%d B", size)
	}
}
