package desktopapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
)

func newDataTestServer(t *testing.T) (*config.Config, *httptest.Server) {
	t.Helper()
	cfg := routeTestConfig(t)
	home := filepath.Join(t.TempDir(), "botler-home")
	cfg.BotlerHomeDir = home
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	t.Cleanup(server.Close)
	return cfg, server
}

func TestDataProjectsListsBackendLibrary(t *testing.T) {
	cfg, server := newDataTestServer(t)
	raw, err := json.Marshal(map[string]any{
		"projects": []map[string]string{
			{"id": "notes", "name": "Notes", "path": "notes/"},
			{"id": "site", "name": "Site", "url": "https://example.com"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.BotlerHomeDir, "projects.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	status, body := request(t, server.Client(), server.URL, "secret", http.MethodGet, "/v1/data/projects", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", status, body)
	}
	var got struct {
		HomeDir  string        `json:"home_dir"`
		Projects []DataProject `json:"projects"`
	}
	if err := json.Unmarshal(body, &got); err != nil {
		t.Fatal(err)
	}
	if got.HomeDir != cfg.BotlerHomeDir {
		t.Fatalf("home_dir = %q, want %q", got.HomeDir, cfg.BotlerHomeDir)
	}
	if len(got.Projects) != 2 || got.Projects[0].ID != "notes" || got.Projects[1].URL != "https://example.com" {
		t.Fatalf("projects = %+v", got.Projects)
	}
	var rawResp struct {
		HasProjectsFile bool `json:"has_projects_file"`
	}
	if err := json.Unmarshal(body, &rawResp); err != nil || !rawResp.HasProjectsFile {
		t.Fatalf("has_projects_file = %v, want true", rawResp.HasProjectsFile)
	}
}

func TestDataProjectsMissingFileIsEmptyLibrary(t *testing.T) {
	_, server := newDataTestServer(t)
	status, body := request(t, server.Client(), server.URL, "secret", http.MethodGet, "/v1/data/projects", "")
	if status != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", status, body)
	}
	var got struct {
		Projects        []DataProject `json:"projects"`
		HasProjectsFile bool          `json:"has_projects_file"`
	}
	if err := json.Unmarshal(body, &got); err != nil || len(got.Projects) != 0 || got.HasProjectsFile {
		t.Fatalf("response = %s, err = %v", body, err)
	}
}

func TestDataProjectsWithoutHomeDirIsBadRequest(t *testing.T) {
	cfg, server := newDataTestServer(t)
	cfg.BotlerHomeDir = ""
	status, _ := request(t, server.Client(), server.URL, "secret", http.MethodGet, "/v1/data/projects", "")
	if status != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400", status)
	}
}

func TestDataProjectServesFilesInsideProject(t *testing.T) {
	cfg, server := newDataTestServer(t)
	notes := filepath.Join(cfg.BotlerHomeDir, "notes")
	assets := filepath.Join(notes, "assets")
	if err := os.MkdirAll(assets, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notes, "index.html"), []byte("<h1>Notes</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(assets, "app.js"), []byte("console.log(1)"), 0o644); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"projects": []map[string]string{
			{"id": "notes", "name": "Notes", "path": "notes/"},
			{"id": "remote", "name": "Remote", "url": "https://example.com"},
		},
	})
	if err := os.WriteFile(filepath.Join(cfg.BotlerHomeDir, "projects.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	client := server.Client()

	status, body := request(t, client, server.URL, "secret", http.MethodGet, "/v1/data/projects/notes/", "")
	if status != http.StatusOK || !strings.Contains(string(body), "Notes") {
		t.Fatalf("index status=%d body=%s", status, body)
	}
	resp, err := client.Get(server.URL + "/v1/data/projects/notes/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Fatal("data endpoint served without the bearer token")
	}
	req, _ := http.NewRequest(http.MethodGet, server.URL+"/v1/data/projects/notes/assets/app.js", nil)
	req.Header.Set("Authorization", "Bearer secret")
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("asset status = %d", resp.StatusCode)
	}
	if got := resp.Header.Get("Cache-Control"); got != "no-store" {
		t.Fatalf("Cache-Control = %q, want no-store", got)
	}

	status, _ = request(t, client, server.URL, "secret", http.MethodGet, "/v1/data/projects/remote/index.html", "")
	if status != http.StatusNotFound {
		t.Fatalf("external URL project status = %d, want 404", status)
	}
	status, _ = request(t, client, server.URL, "secret", http.MethodGet, "/v1/data/projects/missing/index.html", "")
	if status != http.StatusNotFound {
		t.Fatalf("unknown project status = %d, want 404", status)
	}
}

func TestDataProjectRejectsEscapingPaths(t *testing.T) {
	cfg, server := newDataTestServer(t)
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "secret.txt"), []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	notes := filepath.Join(cfg.BotlerHomeDir, "notes")
	if err := os.MkdirAll(notes, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(notes, "index.html"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(notes, "leak.txt")); err != nil {
		t.Fatal(err)
	}
	escape := filepath.Join(cfg.BotlerHomeDir, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(map[string]any{
		"projects": []map[string]string{
			{"id": "notes", "name": "Notes", "path": "notes/"},
			{"id": "parent", "name": "Parent", "path": "../"},
			{"id": "escape", "name": "Escape", "path": "escape/"},
		},
	})
	if err := os.WriteFile(filepath.Join(cfg.BotlerHomeDir, "projects.json"), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	client := server.Client()
	for _, path := range []string{
		"/v1/data/projects/notes/leak.txt",
		"/v1/data/projects/notes/..%2f..%2fsecret.txt",
		"/v1/data/projects/parent/index.html",
		"/v1/data/projects/escape/secret.txt",
	} {
		req, _ := http.NewRequest(http.MethodGet, server.URL+path, nil)
		req.Header.Set("Authorization", "Bearer secret")
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK || strings.Contains(string(raw), "secret") {
			t.Errorf("%s leaked content: status=%d body=%s", path, resp.StatusCode, raw)
		}
	}
}
