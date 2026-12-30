package desktopclient

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDataProjectsLoadsBackendLibrary(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/data/projects" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_, _ = fmt.Fprint(w, `{"home_dir":"/srv/botler-home","projects":[{"id":"notes","name":"Notes","path":"notes/"}]}`)
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.URL, "token", server.Client())
	library, err := client.DataProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if library.HomeDir != "/srv/botler-home" || len(library.Projects) != 1 || library.Projects[0].ID != "notes" {
		t.Fatalf("library = %+v", library)
	}
}

func TestDataProxyForwardsFilesWithAuth(t *testing.T) {
	var gotPath, gotQuery, gotAuth, gotMethod string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.RawQuery
		gotAuth = r.Header.Get("Authorization")
		gotMethod = r.Method
		w.Header().Set("Content-Type", "text/html")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = fmt.Fprint(w, "<h1>index</h1>")
	}))
	t.Cleanup(server.Close)
	client := NewClient(server.URL, "token", server.Client())
	proxy, err := StartDataProxy(client)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(proxy.Close)
	if !strings.HasPrefix(proxy.Base, "http://127.0.0.1:") {
		t.Fatalf("proxy base = %q, want a loopback URL", proxy.Base)
	}
	resp, err := http.Get(proxy.Base + "/notes/assets/app.js?v=2")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || string(raw) != "<h1>index</h1>" {
		t.Fatalf("proxy response status=%d body=%q", resp.StatusCode, raw)
	}
	if gotPath != "/v1/data/projects/notes/assets/app.js" {
		t.Fatalf("forwarded path = %q", gotPath)
	}
	if gotQuery != "v=2" {
		t.Fatalf("forwarded query = %q, want v=2", gotQuery)
	}
	if gotAuth != "Bearer token" {
		t.Fatalf("forwarded auth = %q", gotAuth)
	}
	if gotMethod != http.MethodGet {
		t.Fatalf("forwarded method = %q", gotMethod)
	}
	post, err := http.Post(proxy.Base+"/notes/index.html", "text/plain", nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = post.Body.Close()
	if post.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("POST through proxy status = %d, want 405", post.StatusCode)
	}
}
