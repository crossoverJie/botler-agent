package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type fakeRemoteConnection struct {
	mu                sync.Mutex
	defaultClient     *desktopclient.Client
	clientForEndpoint func(string) (*desktopclient.Client, error)
	calls             int
	closes            int
}

func (f *fakeRemoteConnection) Client() *desktopclient.Client {
	return f.defaultClient
}

func (f *fakeRemoteConnection) ClientForEndpoint(endpoint string) (*desktopclient.Client, error) {
	f.mu.Lock()
	f.calls++
	f.mu.Unlock()
	if f.clientForEndpoint != nil {
		return f.clientForEndpoint(endpoint)
	}
	return f.defaultClient, nil
}

func (f *fakeRemoteConnection) Close() {
	f.mu.Lock()
	f.closes++
	f.mu.Unlock()
}

func (f *fakeRemoteConnection) counts() (calls, closes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls, f.closes
}

func testClientApp(t *testing.T) *desktopApp {
	t.Helper()
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	profile := desktopclient.DefaultProfile()
	profile.Role = desktopclient.RoleClient
	profile.RemoteEndpoint = "botler-cj:8901"
	profile.TailscaleClient = "botler-desktop"
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	return app
}

func newHealthServer(t *testing.T, status int, body string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/health" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{}`)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestManualConnectionTestReusesExistingNodeAndPersistsSuccess(t *testing.T) {
	server := newHealthServer(t, http.StatusOK, `{"ok":true,"version":"2.0.2","provider":"ypsx","model":"deepseek-v4-pro"}`)
	app := testClientApp(t)
	app.conn.Set("External backend")
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	remote := &fakeRemoteConnection{
		clientForEndpoint: func(string) (*desktopclient.Client, error) {
			return desktopclient.NewClient(server.URL, "", server.Client()), nil
		},
	}
	app.remote = remote
	app.remoteKey = remoteProfileKey(app.profile)
	app.connectRemoteFn = func(context.Context, desktopclient.Profile, desktopclient.ConnectCallbacks) (remoteConnection, error) {
		t.Error("manual test must reuse the running tsnet node")
		return nil, errors.New("unexpected new connector")
	}
	posted := make(chan func(), 128)
	app.uiPost = func(fn func()) { posted <- fn }

	app.connectWith(connTriggerTest)
	waitFor(t, posted, 5*time.Second, "manual test success", func() bool {
		return app.connTest.Peek().State == connStateSuccess
	})

	calls, closes := remote.counts()
	if calls != 1 || closes != 0 {
		t.Fatalf("remote calls=%d closes=%d, want one client and no close", calls, closes)
	}
	st := app.connTest.Peek()
	if st.Trigger != connTriggerTest || st.Target != "botler-cj:8901" {
		t.Fatalf("attempt = %+v", st)
	}
	if !strings.Contains(st.Detail, "2.0.2") || !strings.Contains(st.Detail, "ypsx/deepseek-v4-pro") {
		t.Fatalf("attempt detail = %q", st.Detail)
	}
	if st.DurationMs < 0 || st.FinishedAt == 0 {
		t.Fatalf("attempt timing not recorded: %+v", st)
	}
	if !app.isOnline() || app.client == nil {
		t.Fatal("successful test did not leave the client online")
	}
	if app.connectionInfo.Peek() != "Connected to botler-cj:8901 via Tailscale" {
		t.Fatalf("connectionInfo = %q", app.connectionInfo.Peek())
	}
	if app.toast.Peek().kind != toastKindSuccess {
		t.Fatalf("Connected toast kind = %q, want success", app.toast.Peek().kind)
	}
}

func TestManualConnectionTestFailureKeepsWorkingConnection(t *testing.T) {
	app := testClientApp(t)
	app.conn.Set("External backend")
	liveClient := desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.client = liveClient
	app.connectionInfo.Set("Connected to botler-cj:8901 via Tailscale")
	remote := &fakeRemoteConnection{
		clientForEndpoint: func(string) (*desktopclient.Client, error) {
			return nil, errors.New("boom")
		},
	}
	app.remote = remote
	app.remoteKey = remoteProfileKey(app.profile)
	posted := make(chan func(), 128)
	app.uiPost = func(fn func()) { posted <- fn }

	app.connectWith(connTriggerTest)
	waitFor(t, posted, 5*time.Second, "manual test failure", func() bool {
		return app.connTest.Peek().State == connStateFailed
	})

	st := app.connTest.Peek()
	if st.Error != "boom" || st.Trigger != connTriggerTest {
		t.Fatalf("attempt = %+v", st)
	}
	if app.client != liveClient || !app.isOnline() || app.conn.Peek() != "External backend" {
		t.Fatalf("working connection was dropped: conn=%q online=%v client=%p", app.conn.Peek(), app.isOnline(), app.client)
	}
	if app.connectionInfo.Peek() != "Connected to botler-cj:8901 via Tailscale" {
		t.Fatalf("live connectionInfo overwritten: %q", app.connectionInfo.Peek())
	}
	_, closes := remote.counts()
	if closes != 0 {
		t.Fatalf("reused remote closed %d times on failed test", closes)
	}
	if app.toast.Peek().kind != toastKindError {
		t.Fatalf("failure toast kind = %q, want error", app.toast.Peek().kind)
	}
}

func TestAutoConnectionFailureRecordsPersistentResult(t *testing.T) {
	app := testClientApp(t)
	app.connectRemoteFn = func(context.Context, desktopclient.Profile, desktopclient.ConnectCallbacks) (remoteConnection, error) {
		return nil, errors.New("tailnet down")
	}
	posted := make(chan func(), 128)
	app.uiPost = func(fn func()) { posted <- fn }

	app.connect()
	waitFor(t, posted, 5*time.Second, "auto connect failure", func() bool {
		return app.connTest.Peek().State == connStateFailed
	})

	st := app.connTest.Peek()
	if st.Trigger != connTriggerAuto || st.Error != "tailnet down" || st.Target != "botler-cj:8901" {
		t.Fatalf("attempt = %+v", st)
	}
	if app.conn.Peek() != "Offline" {
		t.Fatalf("conn = %q, want Offline", app.conn.Peek())
	}
	if !strings.Contains(app.connectionInfo.Peek(), "Connection failed (botler-cj:8901): tailnet down") {
		t.Fatalf("connectionInfo = %q", app.connectionInfo.Peek())
	}
	if app.toast.Peek().kind != toastKindError {
		t.Fatalf("failure toast kind = %q, want error", app.toast.Peek().kind)
	}
}

func TestConnectionMarksLiveTailscaleNodeReplacedWithoutOverlap(t *testing.T) {
	server := newHealthServer(t, http.StatusOK, `{"ok":true,"version":"2.0.2","provider":"p","model":"m"}`)
	app := testClientApp(t)
	oldRemote := &fakeRemoteConnection{}
	app.remote = oldRemote
	app.remoteKey = "different-node"
	newRemote := &fakeRemoteConnection{defaultClient: desktopclient.NewClient(server.URL, "", server.Client())}
	app.connectRemoteFn = func(_ context.Context, _ desktopclient.Profile, callbacks desktopclient.ConnectCallbacks) (remoteConnection, error) {
		if callbacks.OnStage != nil {
			callbacks.OnStage(desktopclient.StageResolvingEndpoint)
		}
		return newRemote, nil
	}
	posted := make(chan func(), 128)
	app.uiPost = func(fn func()) { posted <- fn }

	app.connectWith(connTriggerAuto)
	waitFor(t, posted, 5*time.Second, "replacement connect", func() bool {
		return app.connTest.Peek().State == connStateSuccess
	})
	_, oldCloses := oldRemote.counts()
	if oldCloses == 0 {
		t.Fatal("old tsnet node was not closed before starting the replacement")
	}
	if app.remote != newRemote {
		t.Fatal("new connector was not adopted")
	}
	_, newCloses := newRemote.counts()
	if newCloses != 0 {
		t.Fatalf("new connector closed %d times while live", newCloses)
	}
}

func TestSavingConnectionSettingReconnects(t *testing.T) {
	app := testClientApp(t)
	called := make(chan struct{}, 1)
	app.connectRemoteFn = func(context.Context, desktopclient.Profile, desktopclient.ConnectCallbacks) (remoteConnection, error) {
		called <- struct{}{}
		return nil, errors.New("tailnet down")
	}
	posted := make(chan func(), 128)
	app.uiPost = func(fn func()) { posted <- fn }

	app.sfEndpoint.Set("botler-other:8901")
	app.applyProfile()

	select {
	case <-called:
	case <-time.After(5 * time.Second):
		t.Fatal("saving a new endpoint did not reconnect")
	}
	waitFor(t, posted, 5*time.Second, "auto reconnect after save", func() bool {
		return app.connTest.Peek().State == connStateFailed
	})
	st := app.connTest.Peek()
	if st.Trigger != connTriggerAuto || st.Target != "botler-other:8901" {
		t.Fatalf("attempt = %+v, want auto reconnect to the new endpoint", st)
	}
}

func TestSavingUnrelatedSettingKeepsLiveConnection(t *testing.T) {
	app := testClientApp(t)
	called := make(chan struct{}, 1)
	app.connectRemoteFn = func(context.Context, desktopclient.Profile, desktopclient.ConnectCallbacks) (remoteConnection, error) {
		called <- struct{}{}
		return nil, errors.New("unexpected reconnect")
	}
	app.conn.Set("External backend")
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.agentShown["claude-code"].Set(false)

	app.applyProfile()

	select {
	case <-called:
		t.Fatal("saving an unrelated setting reconnected")
	case <-time.After(100 * time.Millisecond):
	}
	if !app.isOnline() || app.connTest.Peek().State != connStateIdle {
		t.Fatalf("connection changed after unrelated save: online=%v attempt=%+v", app.isOnline(), app.connTest.Peek())
	}
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.HiddenAgents) != 1 || saved.HiddenAgents[0] != "claude-code" {
		t.Fatalf("saved HiddenAgents = %v, want [claude-code]", saved.HiddenAgents)
	}
}

func TestConnectionProfileChanged(t *testing.T) {
	base := desktopclient.DefaultProfile()
	if connectionProfileChanged(base, base) {
		t.Fatal("identical profiles reported a connection change")
	}
	changes := map[string]func(*desktopclient.Profile){
		"role":             func(p *desktopclient.Profile) { p.Role = desktopclient.RoleClient },
		"endpoint":         func(p *desktopclient.Profile) { p.RemoteEndpoint = "other:8901" },
		"helper binary":    func(p *desktopclient.Profile) { p.HelperBinary = "/opt/botler" },
		"data root":        func(p *desktopclient.Profile) { p.DataRoot = "/data" },
		"config dir":       func(p *desktopclient.Profile) { p.ConfigDir = "/cfg" },
		"runtime file":     func(p *desktopclient.Profile) { p.RuntimeFile = "/cfg/runtime.json" },
		"expose":           func(p *desktopclient.Profile) { p.ExposeViaTailscale = true },
		"tailscale client": func(p *desktopclient.Profile) { p.TailscaleClient = "other" },
		"tailscale node":   func(p *desktopclient.Profile) { p.TailscaleNode = "other" },
		"tailscale owner":  func(p *desktopclient.Profile) { p.TailscaleOwner = "a@example.com" },
		"home dir":         func(p *desktopclient.Profile) { p.BotlerHomeDir = "/home" },
	}
	for name, mutate := range changes {
		next := base
		mutate(&next)
		if !connectionProfileChanged(base, next) {
			t.Errorf("%s change not treated as connection-relevant", name)
		}
	}
	unrelated := base
	unrelated.OpenAtLogin = true
	unrelated.DisplayName = "Alice"
	unrelated.WindowWidth = 999
	unrelated.HiddenAgents = []string{"pi"}
	unrelated.DataHomeSource = desktopclient.DataHomeLocal
	if connectionProfileChanged(base, unrelated) {
		t.Fatal("unrelated profile changes reported as connection-relevant")
	}
}

func TestDisconnectClosesRemoteNode(t *testing.T) {
	app := testClientApp(t)
	remote := &fakeRemoteConnection{}
	app.remote = remote
	app.remoteKey = "key"
	app.disconnect("Stopped")
	_, closes := remote.counts()
	if closes != 1 {
		t.Fatalf("remote closes = %d, want 1", closes)
	}
	if app.remote != nil || app.remoteKey != "" {
		t.Fatalf("remote reference leaked: %v key=%q", app.remote, app.remoteKey)
	}
}

func TestMagicDNSLookupErrorDetection(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"dns not found", &net.DNSError{Err: "no such host", IsNotFound: true}, true},
		{"wrapped url error", &url.Error{Op: "Get", URL: "http://botler-cj:8901/v1/health", Err: &net.DNSError{Err: "no such host", IsNotFound: true}}, true},
		{"plain text", errors.New("dial tcp: lookup botler-cj: no such host"), true},
		{"other", errors.New("connection refused"), false},
	}
	for _, tc := range cases {
		if got := isMagicDNSLookupError(tc.err); got != tc.want {
			t.Errorf("%s: isMagicDNSLookupError = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestConnectionResultPersistsInSettings(t *testing.T) {
	app := testSettingsApp(t)
	app.sfRole.Set(desktopclient.RoleClient)
	app.settingsCategory.Set("tailscale")
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()

	now := time.Now().UnixMilli()
	app.connTest.Set(connectionAttempt{
		State:     connStateRunning,
		Trigger:   connTriggerTest,
		Stage:     "Checking backend health…",
		Target:    "botler-cj:8901",
		StartedAt: now,
	})
	tester.Frame()
	if !tester.HasText("Testing connection…") || !tester.HasText("Checking backend health…") {
		t.Fatalf("running test result missing: %v", tester.Texts())
	}
	busyButton, ok := tester.AccessByRole(ui.RoleButton, "Testing…")
	if !ok || !busyButton.Disabled {
		t.Fatalf("Test connection button should show Testing… and be disabled: found=%v info=%+v", ok, busyButton)
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Connection attempt in progress"); !ok {
		t.Fatalf("running test result has no progress indicator: %v", tester.Texts())
	}

	app.connTest.Set(connectionAttempt{
		State:      connStateSuccess,
		Trigger:    connTriggerTest,
		Target:     "botler-cj:8901",
		Detail:     "2.0.2 · ypsx/deepseek-v4-pro",
		StartedAt:  now - 820,
		FinishedAt: now,
		DurationMs: 820,
	})
	tester.Frame()
	if !tester.HasText("Connected to botler-cj:8901") || !tester.HasText("2.0.2 · ypsx/deepseek-v4-pro") {
		t.Fatalf("success result missing: %v", tester.Texts())
	}

	app.connTest.Set(connectionAttempt{
		State:      connStateFailed,
		Trigger:    connTriggerTest,
		Target:     "botler-cj:8901",
		Error:      "dial tcp: lookup botler-cj: no such host",
		StartedAt:  now - 1300,
		FinishedAt: now,
		DurationMs: 1300,
	})
	tester.Frame()
	if !tester.HasText("Connection failed") || !tester.HasText("dial tcp: lookup botler-cj: no such host") {
		t.Fatalf("failure result missing: %v", tester.Texts())
	}

	app.settingsCategory.Set("backend")
	tester.Frame()
	app.settingsCategory.Set("tailscale")
	tester.Frame()
	if !tester.HasText("Connection failed") || !tester.HasText("dial tcp: lookup botler-cj: no such host") {
		t.Fatalf("last result did not persist across page switches: %v", tester.Texts())
	}
}

func TestMainWindowShowsManualConnectionTestResultAndDismisses(t *testing.T) {
	app := testClientApp(t)
	app.conn.Set("External backend")
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	now := time.Now().UnixMilli()
	app.connTest.Set(connectionAttempt{
		State:      connStateFailed,
		Trigger:    connTriggerRetry,
		Target:     "botler-cj:8901",
		Error:      "boom",
		StartedAt:  now - 100,
		FinishedAt: now,
		DurationMs: 100,
	})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Connection test failed — still connected: boom") {
		t.Fatalf("main window missing failed test banner: %v", tester.Texts())
	}
	if err := tester.Click("Dismiss"); err != nil {
		t.Fatalf("dismiss result banner: %v", err)
	}
	tester.Frame()
	if tester.HasText("Connection test failed — still connected: boom") {
		t.Fatal("dismissed result banner stayed visible")
	}
}

func TestConnectionBusyShowsSpinnerInComposerAndBanner(t *testing.T) {
	app := testClientApp(t)
	app.connTest.Set(connectionAttempt{State: connStateRunning, Trigger: connTriggerRetry, Stage: "Starting Tailscale node…", Target: "botler-cj:8901", StartedAt: time.Now().UnixMilli()})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Connecting to the backend…") {
		t.Fatalf("offline banner missing connecting state: %v", tester.Texts())
	}
	if !tester.HasText("Reconnecting to the backend…") {
		t.Fatalf("composer missing reconnecting state: %v", tester.Texts())
	}
}

func TestToastKindsMapToSemanticColors(t *testing.T) {
	checks := []struct {
		kind string
		want s.Color
	}{
		{toastKindSuccess, tokens.Success},
		{toastKindError, tokens.Danger},
		{toastKindWarning, tokens.Warning},
		{toastKindInfo, tokens.Accent},
	}
	for _, tc := range checks {
		if got, want := tokenColor(toastDotColor(tc.kind), false), tokenColor(tc.want, false); got != want {
			t.Errorf("toastDotColor(%q) = %v, want %v", tc.kind, got, want)
		}
	}
	app := testSettingsApp(t)
	app.setSettingsStatusKind("Connected", toastKindSuccess)
	if app.toast.Peek().kind != toastKindSuccess || app.settingsStatus.Peek() != "Connected" {
		t.Fatalf("toast = %+v status=%q", app.toast.Peek(), app.settingsStatus.Peek())
	}
}

func TestConnectionStateColorsAreDistinct(t *testing.T) {
	if tokenColor(connectionStateColor(connStateSuccess), false) != tokenColor(tokens.Success, false) {
		t.Fatal("success color is not the green Success token")
	}
	if tokenColor(connectionStateColor(connStateFailed), false) != tokenColor(tokens.Danger, false) {
		t.Fatal("failed color is not the Danger token")
	}
	running := tokenColor(connectionStateColor(connStateRunning), false)
	if running == tokenColor(connectionStateColor(connStateSuccess), false) {
		t.Fatal("running state shares the success green")
	}
	if running != tokenColor(tokens.TextMuted, false) {
		t.Fatal("running state should use the neutral muted text color")
	}
}
