package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

// uiPostQueue captures postMain callbacks so a test can run them on its own
// goroutine, mirroring the UI loop and keeping reactive signals single-threaded.
func uiPostQueue(app *desktopApp) <-chan func() {
	posted := make(chan func(), 8)
	app.uiPost = func(fn func()) { posted <- fn }
	return posted
}

func runPosted(t *testing.T, posted <-chan func()) {
	t.Helper()
	select {
	case fn := <-posted:
		fn()
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for a UI update")
	}
}

func newDataBackendServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v1/data/projects":
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"home_dir":"/srv/botler-home","has_projects_file":true,"projects":[{"id":"notes","name":"Notes","desc":"Personal notes","path":"notes/"}]}`)
		case "/v1/data/projects/notes/index.html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = fmt.Fprint(w, "<h1>Remote notes</h1>")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	return server
}

func TestDataPageBackendLoadsProjects(t *testing.T) {
	t.Setenv("BOTLER_DESKTOP_CONFIG_DIR", t.TempDir())
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/data/projects" {
			<-release
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprint(w, `{"home_dir":"/srv/botler-home","has_projects_file":true,"projects":[{"id":"notes","name":"Notes","desc":"Personal notes","path":"notes/"}]}`)
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "token", server.Client())
	app.conn.Set("External backend")
	posted := uiPostQueue(app)

	app.loadDataProjectsAsync()
	// While the request is in flight the page shows the loading state.
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Loading data projects…") {
		t.Fatalf("data page missing loading state: %v", tester.Texts())
	}

	close(release)
	runPosted(t, posted)
	if got := app.projects.Peek(); len(got) != 1 || app.dataLoading.Peek() {
		t.Fatalf("backend projects not applied: projects=%+v loading=%v", got, app.dataLoading.Peek())
	}
	if got := app.dataHomeDir.Peek(); got != "/srv/botler-home" {
		t.Fatalf("data home dir = %q, want /srv/botler-home", got)
	}
	if got := app.dataPageSubtitle(); got != "Backend · /srv/botler-home" {
		t.Fatalf("subtitle = %q", got)
	}
	tester.Frame()
	if !tester.HasText("Notes") || !tester.HasText("Backend · /srv/botler-home") {
		t.Fatalf("data page did not render backend projects: %v", tester.Texts())
	}
}

func TestDataPageOfflineBackendShowsLoading(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Loading data projects…") {
		t.Fatalf("offline backend data page missing loading state: %v", tester.Texts())
	}
	if !app.dataWaiting() {
		t.Fatal("offline backend data page should report waiting")
	}
}

func TestDataPageLocalSourceReadsLocalHome(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	home := t.TempDir()
	profile.BotlerHomeDir = home
	profile.DataHomeSource = desktopclient.DataHomeLocal
	raw := `{"projects":[{"id":"notes","name":"Local Notes","path":"notes/"}]}`
	if err := os.WriteFile(filepath.Join(home, "projects.json"), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.reloadDataProjects()
	if got := app.projects.Peek(); len(got) != 1 || got[0].Name != "Local Notes" {
		t.Fatalf("projects = %+v", got)
	}
	if got := app.dataPageSubtitle(); got != "This computer · "+home {
		t.Fatalf("subtitle = %q, want This computer · %s", got, home)
	}
	if app.dataWaiting() {
		t.Fatal("local data source must not wait for the backend")
	}
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Local Notes") {
		t.Fatalf("data page missing local project: %v", tester.Texts())
	}
}

func TestBackendProjectURLUsesLoopbackProxy(t *testing.T) {
	server := newDataBackendServer(t)
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "token", server.Client())
	target, err := app.openProjectURL(homeProject{ID: "notes", Name: "Notes", Path: "notes/"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(target, "http://127.0.0.1:") {
		t.Fatalf("project URL = %q, want loopback proxy", target)
	}
	resp, err := http.Get(target)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("proxy status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}
	app.closeDataProxy()
	if app.dataProxy != nil || app.dataProxyClient != nil {
		t.Fatal("closeDataProxy left the proxy reference behind")
	}
}

func TestDisconnectClearsBackendProjectsAndProxy(t *testing.T) {
	server := newDataBackendServer(t)
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "token", server.Client())
	app.conn.Set("External backend")
	if _, err := app.ensureDataProxy(); err != nil {
		t.Fatal(err)
	}
	app.projects.Set([]homeProject{{ID: "notes", Name: "Notes"}})
	app.dataHomeDir.Set("/srv/botler-home")
	app.activeProject.Set("notes")
	app.disconnect("Stopped")
	if app.dataProxy != nil {
		t.Fatal("disconnect left the data proxy running")
	}
	if got := app.projects.Peek(); len(got) != 0 {
		t.Fatalf("projects after disconnect = %+v, want empty", got)
	}
	if app.activeProject.Peek() != "" || app.dataHomeDir.Peek() != "" {
		t.Fatalf("disconnect kept remote data state: active=%q home=%q", app.activeProject.Peek(), app.dataHomeDir.Peek())
	}
}

func TestDisconnectKeepsLocalProjects(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.DataHomeSource = desktopclient.DataHomeLocal
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.projects.Set([]homeProject{{ID: "notes", Name: "Notes"}})
	app.disconnect("Stopped")
	if len(app.projects.Peek()) != 1 {
		t.Fatalf("local projects cleared on disconnect: %+v", app.projects.Peek())
	}
}

func TestSettingsDataSourceSelectionSaves(t *testing.T) {
	app := testSettingsApp(t)
	app.uiPost = func(func()) {}
	if got := app.sfDataHomeSource.Peek(); got != desktopclient.DataHomeBackend {
		t.Fatalf("default data source = %q, want backend", got)
	}
	found := false
	for _, section := range settingsSections(app) {
		for _, row := range section.Rows {
			if row.ID == "data-source" {
				found = true
				if len(row.Options) != 2 || row.OptionName(desktopclient.DataHomeBackend) != "Backend" ||
					row.OptionName(desktopclient.DataHomeLocal) != "This computer" {
					t.Fatalf("data source row options = %v", row.Options)
				}
			}
		}
	}
	if !found {
		t.Fatal("settings table is missing the data-source row")
	}
	tester := ui.NewTester(app.settingsView, 820, 660)
	tester.Frame()
	app.settingsCategory.Set("paths")
	tester.Frame()
	if !tester.HasText("Data source") {
		t.Fatalf("paths page missing Data source: %v", tester.Texts())
	}
	app.sfDataHomeSource.Set(desktopclient.DataHomeLocal)
	tester.Frame()
	saved, err := desktopclient.LoadProfile()
	if err != nil {
		t.Fatal(err)
	}
	if saved.DataHomeSource != desktopclient.DataHomeLocal {
		t.Fatalf("saved data source = %q, want local", saved.DataHomeSource)
	}
}

func TestRunAgentWarnsPureClientWithoutDataRoot(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.Role = desktopclient.RoleClient
	profile.DataRoot = ""
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	var launched []localAgent
	app.agentLauncher = func(agent localAgent) { launched = append(launched, agent) }
	app.agentPaths.Set(map[string]string{"codex": "/opt/homebrew/bin/codex"})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	app.pickLocalAgent()
	tester.Frame()
	if len(launched) != 0 {
		t.Fatalf("agent launched before warning: %+v", launched)
	}
	if !app.agentDataRootPrompt.Peek() {
		t.Fatal("DATA_ROOT warning did not open")
	}
	if !tester.HasText("DATA_ROOT is not set") {
		t.Fatalf("warning dialog missing: %v", tester.Texts())
	}
	if err := tester.Click("Continue anyway"); err != nil {
		t.Fatalf("clicking Continue anyway: %v", err)
	}
	tester.Frame()
	if len(launched) != 1 || launched[0].ID != "codex" {
		t.Fatalf("launched = %+v, want codex after confirmation", launched)
	}
	if app.agentDataRootPrompt.Peek() {
		t.Fatal("warning dialog stayed open")
	}
	// A second Run starts without warning once the user confirmed.
	app.launchAgent(localAgents[1])
	if len(launched) != 2 {
		t.Fatalf("second launch waited for the warning again: %+v", launched)
	}
}

func TestRunAgentWarnsOnMissingDataRootFolder(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.Role = desktopclient.RoleClient
	profile.DataRoot = filepath.Join(t.TempDir(), "missing")
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	if !app.dataRootUnavailable() {
		t.Fatal("missing DATA_ROOT folder should warn")
	}
	profile.DataRoot = t.TempDir()
	profile2 := profile
	app2 := newDesktopApp(profile2)
	t.Cleanup(app2.cancel)
	if app2.dataRootUnavailable() {
		t.Fatal("existing DATA_ROOT folder should not warn")
	}
}

func TestRunAgentDoesNotWarnServerRoles(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	profile.Role = desktopclient.RoleServerLocal
	profile.DataRoot = ""
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	var launched []localAgent
	app.agentLauncher = func(agent localAgent) { launched = append(launched, agent) }
	app.launchAgent(localAgents[0])
	if len(launched) != 1 || app.agentDataRootPrompt.Peek() {
		t.Fatalf("server role should launch without warning: launched=%+v prompt=%v", launched, app.agentDataRootPrompt.Peek())
	}
}

func TestLocalAgentEnvOmitsEmptyValues(t *testing.T) {
	if got := localAgentEnv(desktopclient.Profile{}); len(got) != 0 {
		t.Fatalf("empty profile env = %v, want no overrides", got)
	}
	profile := desktopclient.Profile{DataRoot: "/data", ConfigDir: "/cfg"}
	got := localAgentEnv(profile)
	if len(got) != 2 || got[0] != "DATA_ROOT=/data" || got[1] != "BOTLER_CONFIG_DIR=/cfg" {
		t.Fatalf("env = %v", got)
	}
}

func TestDataPageBackendMissingProjectsFileShowsBackendPath(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/data/projects" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprint(w, `{"home_dir":"/srv/botler-home","has_projects_file":false,"projects":[]}`)
	}))
	t.Cleanup(server.Close)
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "token", server.Client())
	app.conn.Set("External backend")
	posted := uiPostQueue(app)
	app.loadDataProjectsAsync()
	runPosted(t, posted)
	if app.dataLoading.Peek() {
		t.Fatal("backend library load did not finish")
	}
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("No projects.json in the backend's BOTLER_HOME_DIR (/srv/botler-home). Create projects.json there, or set BOTLER_HOME_DIR on the backend.") {
		t.Fatalf("missing projects.json message missing: %v", tester.Texts())
	}
	if !tester.HasText("Backend · /srv/botler-home") {
		t.Fatalf("data page subtitle missing backend path: %v", tester.Texts())
	}
}

func TestDataPageBackendErrorShowsErrorInsteadOfEmptyState(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = fmt.Fprint(w, `{"error":"not found"}`)
	}))
	t.Cleanup(server.Close)
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "token", server.Client())
	app.conn.Set("External backend")
	posted := uiPostQueue(app)
	app.loadDataProjectsAsync()
	runPosted(t, posted)
	if app.dataLoading.Peek() || app.projectError.Peek() == "" {
		t.Fatalf("error state not applied: loading=%v err=%q", app.dataLoading.Peek(), app.projectError.Peek())
	}
	app.nav.Set("data")
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	if !tester.HasText("Data projects could not be loaded") {
		t.Fatalf("error state missing: %v", tester.Texts())
	}
	if tester.HasText("No projects.json in the backend's BOTLER_HOME_DIR") || tester.HasText("No botler-home projects found") {
		t.Fatalf("error state still shows empty-library prompt: %v", tester.Texts())
	}
}

func TestSettingsPathsExplainsRoleSpecificBackendEnv(t *testing.T) {
	for _, tc := range []struct {
		role string
		want string
	}{
		{desktopclient.RoleServerLocal, "The Docker/CLI backend does not read these settings."},
		{desktopclient.RoleClient, "The remote backend uses its own DATA_ROOT, BOTLER_CONFIG_DIR and BOTLER_HOME_DIR."},
		{desktopclient.RoleServerApp, "The in-app backend helper receives these values when it starts."},
	} {
		app := testSettingsApp(t)
		app.sfRole.Set(tc.role)
		app.settingsCategory.Set("paths")
		tester := ui.NewTester(app.settingsView, 820, 660)
		tester.Frame()
		if !tester.HasText(tc.want) {
			t.Errorf("%s paths page missing backend env note %q: %v", tc.role, tc.want, tester.Texts())
		}
	}
}

func TestProjectViewShowsLoadingStateWhileNavigating(t *testing.T) {
	profile := desktopclient.DefaultProfile()
	app := newDesktopApp(profile)
	t.Cleanup(app.cancel)
	app.projects.Set([]homeProject{{ID: "notes", Name: "Notes", Path: "notes/"}})
	tester := ui.NewTester(app.view, 1180, 780)
	app.nav.Set("data")
	tester.Frame()
	app.activeProject.Set("notes")
	app.projectLoading.Set(true)
	tester.Frame()
	if !tester.HasText("Loading project…") {
		t.Fatalf("project view missing loading state: %v", tester.Texts())
	}
	app.projectLoading.Set(false)
	tester.Frame()
	if tester.HasText("Loading project…") {
		t.Fatalf("project loading state stayed after load finished: %v", tester.Texts())
	}
}

func TestDisconnectClearsProjectLoading(t *testing.T) {
	app := newDesktopApp(desktopclient.DefaultProfile())
	t.Cleanup(app.cancel)
	app.projectLoading.Set(true)
	app.disconnect("Stopped")
	if app.projectLoading.Peek() {
		t.Fatal("disconnect left project loading active")
	}
}
