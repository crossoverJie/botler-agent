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
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/command"
)

type chatImage struct {
	key    string
	bitmap *ui.Bitmap
}

type chatMessage struct {
	id        string
	createdAt int64
	role      string
	source    string
	project   string
	taskID    string
	// durationMs is the backend task execution time of a reply, shown next
	// to the assistant name once the task finishes.
	durationMs *ui.Signal[int64]
	status     *ui.Signal[string]
	text       *ui.Signal[string]
	done       *ui.Signal[bool]
	// images are the DATA_ROOT-relative paths of the user's images from the
	// timeline; bitmaps holds what the row shows: the local echo's attachments
	// or the timeline images loaded from the backend.
	images  []string
	bitmaps *ui.Signal[[]chatImage]
	// revealed is true once the reply's Markdown shows all of its text,
	// done fading in; the copy button waits for it so that it neither
	// lands in the middle of the words nor moves them as they come.
	revealed *ui.Signal[bool]
}

func newChatMessage(item desktopclient.TimelineItem) *chatMessage {
	return &chatMessage{
		id:         item.ID,
		createdAt:  item.CreatedAt,
		role:       item.Role,
		source:     item.Source,
		project:    item.Project,
		taskID:     item.TaskID,
		durationMs: valueSignal(item.DurationMs),
		status:     ui.NewSignal(item.Status),
		text:       ui.NewSignal(item.Text),
		done:       ui.NewSignal(true),
		revealed:   ui.NewSignal(false),
		images:     append([]string(nil), item.Images...),
		bitmaps:    valueSignal([]chatImage{}),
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
	// mainShellRadius and settingsShellRadius are the radii the windows'
	// shell cards draw with, kept concentric with the window's corners
	// (see shellCardRadius). Without a window (tests) they stay cardRadius.
	mainShellRadius     *ui.Signal[float32]
	settingsShellRadius *ui.Signal[float32]
	// uiPost runs background updates on the UI loop; tests replace it
	// to receive them without a window.
	uiPost      func(func())
	remote      remoteConnection
	remoteKey   string
	client      *desktopclient.Client
	connecting  bool
	connectSeq  int
	connectStop context.CancelFunc
	connectDone chan struct{}
	watchStop   context.CancelFunc
	// connectRemoteFn replaces the embedded Tailscale connector in tests.
	connectRemoteFn func(context.Context, desktopclient.Profile, desktopclient.ConnectCallbacks) (remoteConnection, error)
	// reconnectActive guards the background reconnect loop of a remote client.
	reconnectActive bool

	conn       *ui.Signal[string]
	connDetail *ui.Signal[string]
	// connTest is the latest connection attempt, kept after it finishes so the
	// settings page and main window can show the last result. connTestDismissed
	// hides the main-window result banner until the next attempt.
	connTest          *ui.Signal[connectionAttempt]
	connTestDismissed *ui.Signal[bool]
	// notifier delivers system notifications and the Dock badge; tests inject
	// a fake. frontmostFn reports whether the app and main window are in front,
	// also replaceable in tests.
	notifier       desktopNotifier
	frontmostFn    func() bool
	unreadTasks    map[string]bool
	unreadCount    *ui.Signal[int]
	health         *ui.Signal[desktopclient.Health]
	archiveEnabled *ui.Signal[bool]
	historyEnabled *ui.Signal[bool]
	nav            *ui.Signal[string]
	pal            *command.State
	paletteSel     *ui.Signal[string]
	paletteList    *ui.ListElement[paletteEntry, string]
	paletteMRU     []string

	messages        *ui.Signal[[]*chatMessage]
	timelineCursor  *ui.Signal[string]
	timelineHasMore *ui.Signal[bool]
	timelineLoading *ui.Signal[bool]
	draft           *ui.Signal[string]
	composerFocused *ui.Signal[bool]
	// composerInput is the chat text area, focused after a quick message
	// fills it.
	composerInput *ui.TextAreaElement
	attachments   *ui.Signal[[]chatAttachment]
	sending       *ui.Signal[bool]
	// quickMessages are the desktop's saved chat phrases; quickManagerOpen
	// shows the dialog that edits them, with the add/edit form in the
	// quickForm* signals.
	quickMessages    *ui.Signal[[]quickMessage]
	quickManagerOpen *ui.Signal[bool]
	quickFormID      *ui.Signal[string]
	quickFormLabel   *ui.Signal[string]
	quickFormText    *ui.Signal[string]
	quickFormError   *ui.Signal[string]
	// pendingRequestID is kept across a failed send so retrying the same
	// text and attachments reuses the backend request id (idempotent).
	pendingRequestID   string
	pendingRequestHash string
	streaming          *ui.Signal[bool]
	activeTaskID       *ui.Signal[string]
	cancelRequested    *ui.Signal[bool]
	chatError          *ui.Signal[string]
	chatList           *ui.ListElement[*chatMessage, string]
	pending            map[string]*chatMessage
	scrollLatestOnce   bool
	// previewing shows previewImage in a lightbox dialog.
	previewing   *ui.Signal[bool]
	previewImage *ui.Signal[*chatImage]

	// timelineView is what the timeline showed in its last frame, for the
	// strip naming the day in view and the button back to the latest
	// message; copiedMessageID is the message just copied.
	timelineView    *ui.Signal[timelineView]
	copiedMessageID *ui.Signal[string]
	// dayDividers are the day dividers the messages made, by the message
	// they stand above, so that the strip naming the day in view knows
	// whether the divider itself shows it.
	dayDividers map[string]ui.Element
	// timelineMount counts the lists the chat has made, telling the view
	// of the list in place from one left by a list gone. timelineTopRow
	// is the row the view showed last, so that arriving at the top is
	// told from staying there. timelineReachedEnd says the reader has
	// been at the end of the timeline, which the button back to the
	// latest message waits for: a list opening at its top is about to be
	// scrolled there. timelinePlace keeps the reader's place across the
	// chat page being unmounted and mounted again.
	timelineMount      int
	timelineTopRow     int
	timelineReachedEnd bool
	// timelinePlace is where the reader left the timeline, so that a
	// list mounted again after another page was shown opens there.
	timelinePlace timelinePlace

	searchQuery   *ui.Signal[string]
	searchDates   *ui.Signal[ui.DateRange]
	searchResults *ui.Signal[[]desktopclient.SearchItem]
	searchCursor  *ui.Signal[string]
	searchMode    *ui.Signal[string]
	searchNotice  *ui.Signal[string]
	searchLoading *ui.Signal[bool]
	// searchPerformed distinguishes "not searched yet" from "searched, no matches".
	searchPerformed *ui.Signal[bool]

	activityLogs *ui.Signal[[]logs.TaskLog]
	// activityLogsRev bumps whenever the log list is replaced, so the
	// detail view remakes for the log shown under a stable selection.
	activityLogsRev    *ui.Signal[int]
	activitySelectedID *ui.Signal[string]
	activityTab        *ui.Signal[int]
	activitySplitWidth *ui.Signal[float32]
	activityQuery      *ui.Signal[string]
	// activityToolOpen holds each tool call's expanded state in the detail
	// view, keyed by log ID and tool key.
	activityToolOpen map[string]*ui.Signal[bool]
	// activityLoading is true while an activity refresh is in flight;
	// activityLoadSeq rejects results of a superseded refresh and
	// activityCancel stops the request it started.
	activityLoading *ui.Signal[bool]
	activityLoadSeq int
	activityCancel  context.CancelFunc
	activitySummary *ui.Signal[logs.TaskSummary]
	activityUsage   *ui.Signal[logs.DiskUsageReport]
	activityHealth  *ui.Signal[map[string]any]
	activityError   *ui.Signal[string]
	// activityHeatmap holds the day cells shared by the sidebar's recent
	// activity grid and the Activity page's yearly grid; heatmapRev
	// remakes those grids whenever the cells or the chosen metric change.
	activityHeatmap    *ui.Signal[heatmapState]
	activityHeatmapRev *ui.Signal[int]
	heatmapMetric      *ui.Signal[int]
	heatmapHover       *ui.Signal[heatmapHover]
	// sidebarDay is the day cell ("2006-01-02") chosen in the sidebar's
	// recent activity grid or its Last 7 days bars; empty follows today.
	sidebarDay     *ui.Signal[string]
	heatmapLoadSeq int
	heatmapCancel  context.CancelFunc
	// activityDetail is the full log of the selected task, fetched on demand
	// because the list only carries lightweight entries.
	activityDetail        *ui.Signal[logs.TaskLog]
	activityDetailRev     *ui.Signal[int]
	activityDetailLoading *ui.Signal[bool]
	activityDetailError   *ui.Signal[string]
	activityDetailSeq     int
	activityDetailCancel  context.CancelFunc
	// activityLogsSummary is true when the current list came from the
	// lightweight summary endpoint and the selected row still needs its
	// full log fetched.
	activityLogsSummary bool

	projects      *ui.Signal[[]homeProject]
	activeProject *ui.Signal[string]
	// sidebarProjectNav marks the navigation change a project shortcut
	// makes, so the Data nav watcher does not clear the project it opened.
	sidebarProjectNav bool
	projectError      *ui.Signal[string]
	// dataHomeDir is the home directory the backend reported for the Data
	// page; dataLoading tracks an in-flight backend project load and
	// dataLoadSeq rejects results of a superseded one.
	dataLoading         *ui.Signal[bool]
	dataHomeDir         *ui.Signal[string]
	dataHasProjectsFile *ui.Signal[bool]
	dataLoadSeq         int
	dataCancel          context.CancelFunc
	// dataProxy serves backend project pages to the WebView over loopback.
	dataProxy       *desktopclient.DataProxy
	dataProxyClient *desktopclient.Client
	// projectLoading is true while the project WebView is navigating, so a
	// slow Tailscale project load shows a spinner over the page.
	projectLoading *ui.Signal[bool]
	webview        *mygo.WebView
	webRules       *mygo.ContentRules
	webServer      *httpServer

	settingsCategory *ui.Signal[string]
	settingsStatus   *ui.Signal[string]
	// settingsSaveTimer and settingsSavePending debounce text edits in
	// Settings: a keystroke pause writes the profile, and closing the
	// window flushes an edit that has not landed yet.
	settingsSaveTimer   *time.Timer
	settingsSavePending bool
	// settingsSaveSeq rejects a timer callback that was superseded by a
	// newer edit or an immediate save.
	settingsSaveSeq int
	// closeSettingsWindowFn replaces closing the settings window in tests.
	closeSettingsWindowFn func()
	sfAppearance          *ui.Signal[string]
	showStatusBar         *ui.Signal[bool]
	sfDisplayName         *ui.Signal[string]
	sfAvatarKind          *ui.Signal[string]
	sfAvatarPreset        *ui.Signal[string]
	avatarRev             *ui.Signal[int]
	tailscaleURL          *ui.Signal[string]
	tailscaleInfo         *ui.Signal[string]
	connectionInfo        *ui.Signal[string]
	sfRole                *ui.Signal[string]
	sfExpose              *ui.Signal[bool]
	sfEndpoint            *ui.Signal[string]
	sfTSNode              *ui.Signal[string]
	sfTSClient            *ui.Signal[string]
	sfTSOwner             *ui.Signal[string]
	sfHelperBinary        *ui.Signal[string]
	sfDataRoot            *ui.Signal[string]
	sfConfigDir           *ui.Signal[string]
	sfHomeDir             *ui.Signal[string]
	sfDataHomeSource      *ui.Signal[string]
	sfOpenAtLogin         *ui.Signal[bool]
	sfSystemPrompt        *ui.Signal[string]
	// sfSystemPromptDefault is true when the backend had no system-prompt.md
	// and the shown prompt is its built-in default. sfSystemPromptError
	// carries a failed load so the page does not look silently empty.
	sfSystemPromptDefault *ui.Signal[bool]
	sfSystemPromptError   *ui.Signal[string]
	sfBackups             *ui.Signal[[]control.BackupEntry]
	sfPairQR              *ui.Signal[*ui.Bitmap]
	sfPairState           *ui.Signal[string]
	sfWeChat              *ui.Signal[desktopclient.WeChatStatus]
	sfBackend             *ui.Signal[desktopclient.Settings]
	// providerOpen holds each provider's expanded state in the Backend
	// Config accordion, keyed by provider ID.
	providerOpen map[string]*ui.Signal[bool]

	// agentPaths is the resolved command path of each installed built-in
	// agent, keyed by agent ID, as the login shell's PATH resolves it.
	agentPaths    *ui.Signal[map[string]string]
	agentShown    map[string]*ui.Signal[bool]
	agentOff      *ui.Signal[bool]
	agentPicker   *ui.Signal[bool]
	agentScanning bool
	// agentLauncher replaces opening the terminal tab in tests.
	agentLauncher func(localAgent)
	// agentDataRootPrompt warns a pure client that Run Agent will start
	// without DATA_ROOT; pendingAgent is the launch waiting for the answer.
	agentDataRootPrompt *ui.Signal[bool]
	pendingAgent        localAgent
	dataRootConfirmed   bool

	terminalOpen    *ui.Signal[bool]
	terminalExited  *ui.Signal[bool]
	terminalTitle   *ui.Signal[string]
	terminalPrepare *ui.Signal[bool]
	terminalError   *ui.Signal[string]
	terminalSeq     int
	terminal        *terminalSession
	// terminalAgent is the agent the open terminal tab was started with,
	// so Run again and Retry relaunch the same one.
	terminalAgent localAgent

	// toast is the brief bottom-center confirmation of the active window;
	// toastSeq rejects the expiry timer of a toast replaced mid-flight.
	toast      *ui.Signal[toastState]
	toastSeq   int
	toastTimer *time.Timer
}

func signal[T comparable](value T) *ui.Signal[T] { return ui.NewSignal(value) }

func valueSignal[T any](value T) *ui.Signal[T] {
	return ui.NewSignalFunc(value, nil)
}

// syncShellRadius matches sig to the corners win is drawn with, so the
// window's shell cards stay concentric with them. A window that is not
// created yet or is gone leaves the base radius in place.
func syncShellRadius(win *mygo.Window, sig *ui.Signal[float32]) {
	if win == nil || win.IsDestroyed() {
		return
	}
	win.Update(func() {
		if win.IsDestroyed() {
			return
		}
		sig.Set(shellCardRadius(win.CornerRadius()))
	})
}

func newDesktopApp(profile desktopclient.Profile) *desktopApp {
	profile.DataHomeSource = desktopclient.NormalizeDataHomeSource(profile.DataHomeSource)
	ctx, cancel := context.WithCancel(context.Background())
	app := &desktopApp{
		rootCtx:               ctx,
		cancel:                cancel,
		profile:               profile,
		mainShellRadius:       signal(float32(cardRadius)),
		settingsShellRadius:   signal(float32(cardRadius)),
		cache:                 desktopclient.NewCacheStore(desktopclient.CachePath()),
		conn:                  signal("Offline"),
		connDetail:            signal("Not connected"),
		connTest:              valueSignal(connectionAttempt{State: connStateIdle}),
		connTestDismissed:     signal(false),
		unreadTasks:           map[string]bool{},
		unreadCount:           signal(0),
		health:                signal(desktopclient.Health{}),
		archiveEnabled:        signal(false),
		historyEnabled:        signal(false),
		nav:                   signal("chat"),
		pal:                   command.NewState(),
		paletteSel:            signal(""),
		messages:              valueSignal([]*chatMessage{}),
		timelineCursor:        signal(""),
		timelineHasMore:       signal(false),
		timelineLoading:       signal(false),
		timelineView:          signal(timelineView{}),
		dayDividers:           map[string]ui.Element{},
		copiedMessageID:       signal(""),
		draft:                 signal(""),
		composerFocused:       signal(false),
		attachments:           valueSignal([]chatAttachment{}),
		sending:               signal(false),
		quickMessages:         valueSignal(loadQuickMessages(desktopclient.QuickMessagesPath())),
		quickManagerOpen:      signal(false),
		quickFormID:           signal(""),
		quickFormLabel:        signal(""),
		quickFormText:         signal(""),
		quickFormError:        signal(""),
		streaming:             signal(false),
		activeTaskID:          signal(""),
		cancelRequested:       signal(false),
		chatError:             signal(""),
		pending:               map[string]*chatMessage{},
		previewing:            signal(false),
		previewImage:          signal[*chatImage](nil),
		searchQuery:           signal(""),
		searchDates:           signal(ui.DateRange{}),
		searchResults:         valueSignal([]desktopclient.SearchItem{}),
		searchCursor:          signal(""),
		searchMode:            signal("Local cache"),
		searchNotice:          signal(""),
		searchLoading:         signal(false),
		searchPerformed:       signal(false),
		activityLogs:          valueSignal([]logs.TaskLog{}),
		activityLogsRev:       signal(0),
		activitySelectedID:    signal(""),
		activityTab:           signal(0),
		activitySplitWidth:    signal(activityListDefaultWidth),
		activityQuery:         signal(""),
		activityToolOpen:      map[string]*ui.Signal[bool]{},
		activityLoading:       signal(false),
		activitySummary:       valueSignal(logs.TaskSummary{}),
		activityUsage:         valueSignal(logs.DiskUsageReport{}),
		activityHealth:        valueSignal(map[string]any{}),
		activityError:         signal(""),
		activityHeatmap:       valueSignal(heatmapState{}),
		activityHeatmapRev:    signal(0),
		heatmapMetric:         signal(heatmapMetricTasks),
		heatmapHover:          valueSignal(heatmapHover{}),
		sidebarDay:            signal(""),
		activityDetail:        valueSignal(logs.TaskLog{}),
		activityDetailRev:     signal(0),
		activityDetailLoading: signal(false),
		activityDetailError:   signal(""),
		projects:              valueSignal([]homeProject{}),
		activeProject:         signal(""),
		projectError:          signal(""),
		dataLoading:           signal(false),
		dataHomeDir:           signal(""),
		dataHasProjectsFile:   signal(false),
		projectLoading:        signal(false),
		settingsCategory:      signal("backend"),
		settingsStatus:        signal(""),
		sfAppearance:          signal(normalizeAppearance(profile.Appearance)),
		showStatusBar:         signal(profile.ShowStatusBar),
		sfDisplayName:         signal(profile.DisplayName),
		sfAvatarKind:          signal(profile.AvatarKind),
		sfAvatarPreset:        signal(profile.AvatarPreset),
		avatarRev:             signal(0),
		tailscaleURL:          signal(""),
		tailscaleInfo:         signal(""),
		connectionInfo:        signal(""),
		sfRole:                signal(profile.Role),
		sfExpose:              signal(profile.ExposeViaTailscale),
		sfEndpoint:            signal(profile.RemoteEndpoint),
		sfTSNode:              signal(profile.TailscaleNode),
		sfTSClient:            signal(profile.TailscaleClient),
		sfTSOwner:             signal(profile.TailscaleOwner),
		sfHelperBinary:        signal(profile.HelperBinary),
		sfDataRoot:            signal(profile.DataRoot),
		sfConfigDir:           signal(profile.ConfigDir),
		sfHomeDir:             signal(profile.BotlerHomeDir),
		sfDataHomeSource:      signal(desktopclient.NormalizeDataHomeSource(profile.DataHomeSource)),
		sfOpenAtLogin:         signal(profile.OpenAtLogin),
		sfSystemPrompt:        signal(""),
		sfSystemPromptDefault: signal(false),
		sfSystemPromptError:   signal(""),
		sfBackups:             valueSignal([]control.BackupEntry{}),
		sfPairQR:              signal[*ui.Bitmap](nil),
		sfPairState:           signal("idle"),
		sfWeChat:              valueSignal(desktopclient.WeChatStatus{}),
		sfBackend:             valueSignal(desktopclient.Settings{}),
		providerOpen:          map[string]*ui.Signal[bool]{},
		agentPaths:            valueSignal(map[string]string{}),
		agentOff:              signal(false),
		agentPicker:           signal(false),
		agentDataRootPrompt:   signal(false),
		terminalOpen:          signal(false),
		terminalExited:        signal(false),
		terminalTitle:         signal("Local Agent"),
		terminalPrepare:       signal(false),
		terminalError:         signal(""),
		toast:                 signal(toastState{}),
	}
	hiddenAgents := map[string]bool{}
	for _, id := range profile.HiddenAgents {
		hiddenAgents[id] = true
	}
	app.agentShown = make(map[string]*ui.Signal[bool], len(localAgents))
	for _, agent := range localAgents {
		app.agentShown[agent.ID] = signal(!hiddenAgents[agent.ID])
	}
	app.pal.Label = "Commands"
	return app
}

func (a *desktopApp) bootstrap() {
	a.detectAgentsAsync()
	a.loadCachedTimeline()
	a.reloadDataProjects()
	if a.profile.Role == desktopclient.RoleServerApp {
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
	a.loadTimelineImages(messages...)
	a.timelineCursor.Set("")
	a.timelineHasMore.Set(false)
	a.scrollLatestOnce = true
	a.resetTimelineContext()
}

// postMain runs fn on the UI loop.
func (a *desktopApp) postMain(fn func()) {
	if a.uiPost != nil {
		a.uiPost(fn)
		return
	}
	if a.win != nil {
		a.win.Update(fn)
		return
	}
	fn()
}

// loadTimelineImages fetches the images of messages read from the backend
// timeline and shows them once decoded. The files live on the backend, so the
// desktop asks the API for each path listed on a message.
func (a *desktopApp) loadTimelineImages(messages ...*chatMessage) {
	client := a.client
	if client == nil {
		return
	}
	for _, message := range messages {
		if message == nil || len(message.images) == 0 || message.bitmaps == nil || len(message.bitmaps.Peek()) > 0 {
			continue
		}
		paths := append([]string(nil), message.images...)
		go func(message *chatMessage, paths []string) {
			loaded := make([]chatImage, 0, len(paths))
			for _, path := range paths {
				raw, err := a.fetchMessageImage(client, path)
				if err != nil {
					continue
				}
				bitmap, err := ui.DecodeBitmapScaled(raw, messageImageMaxSide)
				if err != nil {
					continue
				}
				loaded = append(loaded, chatImage{key: path, bitmap: bitmap})
			}
			if len(loaded) == 0 {
				return
			}
			a.postMain(func() { message.bitmaps.Set(loaded) })
		}(message, paths)
	}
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
	a.loadTimelineImages(serverMessages...)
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
	a.resetTimelineContext()
}

func (a *desktopApp) formatTime(ms int64) string {
	if ms == 0 {
		return ""
	}
	return time.UnixMilli(ms).Local().Format("Jan 2, 15:04")
}

func (a *desktopApp) profileFromSignals() desktopclient.Profile {
	profile := a.profile
	profile.Appearance = normalizeAppearance(a.sfAppearance.Get())
	profile.ShowStatusBar = a.showStatusBar.Get()
	profile.DisplayName = desktopclient.NormalizeDisplayName(a.sfDisplayName.Get())
	profile.AvatarKind = a.sfAvatarKind.Get()
	profile.AvatarPreset = a.sfAvatarPreset.Get()
	profile.Role = a.sfRole.Get()
	profile.ExposeViaTailscale = a.sfExpose.Get()
	profile.RemoteEndpoint = strings.TrimSpace(a.sfEndpoint.Get())
	profile.TailscaleNode = strings.TrimSpace(a.sfTSNode.Get())
	profile.TailscaleClient = strings.TrimSpace(a.sfTSClient.Get())
	profile.TailscaleOwner = strings.TrimSpace(a.sfTSOwner.Get())
	profile.HelperBinary = desktopclient.ExpandPath(a.sfHelperBinary.Get())
	profile.DataRoot = desktopclient.ExpandPath(a.sfDataRoot.Get())
	profile.ConfigDir = desktopclient.ExpandPath(a.sfConfigDir.Get())
	profile.BotlerHomeDir = desktopclient.ExpandPath(a.sfHomeDir.Get())
	profile.DataHomeSource = desktopclient.NormalizeDataHomeSource(a.sfDataHomeSource.Get())
	profile.HiddenAgents = a.hiddenAgentIDs()
	profile.OpenAtLogin = a.sfOpenAtLogin.Get()
	if profile.ConfigDir != "" {
		profile.RuntimeFile = filepath.Join(profile.ConfigDir, "desktop-runtime.json")
	}
	return profile
}

// connectionProfileChanged reports whether a save touched a field that feeds
// the connection: the backend role, how the client reaches the server, which
// helper runs, or the paths the helper reads its configuration from.
func connectionProfileChanged(previous, next desktopclient.Profile) bool {
	return previous.Role != next.Role ||
		previous.ExposeViaTailscale != next.ExposeViaTailscale ||
		previous.RuntimeFile != next.RuntimeFile ||
		previous.RemoteEndpoint != next.RemoteEndpoint ||
		previous.TailscaleNode != next.TailscaleNode ||
		previous.TailscaleClient != next.TailscaleClient ||
		previous.TailscaleOwner != next.TailscaleOwner ||
		previous.HelperBinary != next.HelperBinary ||
		previous.DataRoot != next.DataRoot ||
		previous.ConfigDir != next.ConfigDir ||
		previous.BotlerHomeDir != next.BotlerHomeDir
}

// applyProfile saves the settings form. Changing a connection-relevant field
// re-applies the new settings at once (starts the local backend or reconnects),
// while unrelated saves leave the live connection alone.
func (a *desktopApp) applyProfile() {
	a.cancelPendingSettingsSave()
	a.saveProfile(true, true)
}

// saveProfileOnly saves the settings form without reconnecting. Connection
// actions (start, restart, test) use it because they drive the connection
// themselves right after the save.
func (a *desktopApp) saveProfileOnly() {
	a.cancelPendingSettingsSave()
	a.saveProfile(false, true)
}

// saveProfile persists the form. announce shows the "Saved" toast; automatic
// saves stay quiet and only report failures or connection changes' own status.
func (a *desktopApp) saveProfile(applyConnectionChanges, announce bool) {
	previous := a.profile
	profile := a.profileFromSignals()
	if err := desktopclient.SaveProfile(profile); err != nil {
		a.setSettingsStatus("Save failed: " + err.Error())
		return
	}
	a.profile = profile
	if a.sfDisplayName.Peek() != profile.DisplayName {
		a.sfDisplayName.Set(profile.DisplayName)
	}
	if a.sfAvatarKind.Peek() != profile.AvatarKind {
		a.sfAvatarKind.Set(profile.AvatarKind)
	}
	if a.sfAvatarPreset.Peek() != profile.AvatarPreset {
		a.sfAvatarPreset.Set(profile.AvatarPreset)
	}
	if a.win != nil {
		applyAppearance(profile.Appearance)
	}
	// Only touch the system login item when the preference actually
	// changed: an unpackaged build cannot register one, and unrelated
	// saves must not report that as a failure.
	status := "Saved"
	loginChanged := profile.OpenAtLogin != previous.OpenAtLogin
	if loginChanged {
		if err := mygo.App.SetOpenAtLogin(profile.OpenAtLogin); err != nil {
			status = "Saved, but login-item update failed: " + err.Error()
		}
	}
	if announce || (loginChanged && status != "Saved") {
		a.setSettingsStatus(status)
	}
	if applyConnectionChanges && connectionProfileChanged(previous, profile) {
		a.connectionInfo.Set("")
		if profile.Role == desktopclient.RoleServerApp {
			a.startBackend()
		} else {
			a.connect()
		}
	}
	sourceChanged := previous.DataHomeSource != profile.DataHomeSource
	if sourceChanged {
		a.closeDataProxy()
		a.activeProject.Set("")
	}
	switch profile.DataHomeSource {
	case desktopclient.DataHomeLocal:
		if sourceChanged {
			a.cancelDataLoad()
			a.dataHomeDir.Set("")
		}
		a.loadProjectsLocal()
	default:
		if sourceChanged {
			a.loadDataProjectsAsync()
		}
	}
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
