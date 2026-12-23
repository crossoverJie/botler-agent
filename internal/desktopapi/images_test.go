package desktopapi

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/paths"
)

func TestDesktopAPIServesDataImages(t *testing.T) {
	cfg := routeTestConfig(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	photos := filepath.Join(root, "cook", "photos")
	if err := os.MkdirAll(photos, 0o755); err != nil {
		t.Fatal(err)
	}
	pngData := []byte("\x89PNG\r\n\x1a\nfake-image-data")
	imagePath := filepath.Join(photos, "shot.png")
	if err := os.WriteFile(imagePath, pngData, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(photos, "notes.txt"), []byte("not an image"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.DataRoot = root
	paths.ResetCache()
	t.Cleanup(paths.ResetCache)

	api := New(context.Background(), Options{
		Token: "secret",
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			return dispatch.Result{Status: logs.StatusSuccess}
		},
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())

	got, err := client.Image(context.Background(), "cook/photos/shot.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, pngData) {
		t.Fatalf("image bytes = %q, want %q", got, pngData)
	}

	cases := []struct {
		name string
		path string
		want int
	}{
		{"missing path", "", http.StatusBadRequest},
		{"unsupported extension", "cook/photos/notes.txt", http.StatusBadRequest},
		{"traversal", "../outside.png", http.StatusForbidden},
		{"not found", "cook/photos/missing.png", http.StatusNotFound},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, _ := request(t, server.Client(), server.URL, "secret", http.MethodGet, "/v1/images?path="+url.QueryEscape(tc.path), "")
			if status != tc.want {
				t.Fatalf("status = %d, want %d", status, tc.want)
			}
		})
	}

	if _, err := client.Image(context.Background(), "../outside.png"); err == nil || !strings.Contains(err.Error(), "out of bounds") {
		t.Fatalf("client traversal error = %v", err)
	}
}
