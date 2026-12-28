package desktopapi

import (
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/logs"
)

func TestLoopbackAuthStreamingAndCancel(t *testing.T) {
	started := make(chan struct{})
	root, cancelRoot := context.WithCancel(context.Background())
	defer cancelRoot()
	api := New(root, Options{
		Token: "secret",
		Dispatch: func(ctx context.Context, message string, opts dispatch.Options) dispatch.Result {
			close(started)
			opts.OnDelta("partial")
			<-ctx.Done()
			return dispatch.Result{Status: logs.StatusCancelled, Images: []string{}}
		},
		Config: func() *config.Config {
			return &config.Config{Provider: "test", Model: "m", DesktopRuntimeFile: filepath.Join(t.TempDir(), "runtime.json")}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()

	bad := desktopclient.NewClient(server.URL, "wrong", server.Client())
	if _, err := bad.Health(context.Background()); err == nil {
		t.Fatal("wrong token must be rejected")
	} else {
		var apiErr *desktopclient.APIError
		if !errors.As(err, &apiErr) || apiErr.Status != 401 {
			t.Fatalf("wrong-token error = %v", err)
		}
	}

	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	if health, err := client.Health(context.Background()); err != nil || !health.OK {
		t.Fatalf("health = %+v, err = %v", health, err)
	}
	taskID, err := client.Submit(context.Background(), "", "hello", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("task did not start")
	}

	events := make(chan desktopclient.StreamEvent, 8)
	streamDone := make(chan error, 1)
	go func() {
		streamDone <- client.Stream(context.Background(), taskID, func(event desktopclient.StreamEvent) {
			events <- event
		})
	}()

	var sawDelta bool
	for !sawDelta {
		select {
		case event := <-events:
			if event.Type == "text.delta" {
				sawDelta = event.Text == "partial"
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no text.delta event")
		}
	}
	if err := client.Cancel(context.Background(), taskID); err != nil {
		t.Fatal(err)
	}

	var failed desktopclient.TaskSnapshot
	for failed.Status == "" {
		select {
		case event := <-events:
			if event.Type == "turn.failed" {
				failed = event.Snapshot
			}
		case <-time.After(2 * time.Second):
			t.Fatal("no turn.failed event")
		}
	}
	if failed.Reason != "cancelled" || failed.Status != "failed" || failed.Partial != "partial" {
		t.Fatalf("unexpected cancelled snapshot: %+v", failed)
	}
	if err := <-streamDone; err != nil {
		t.Fatalf("stream error: %v", err)
	}
}

func TestTaskCompletionIsFetchableByID(t *testing.T) {
	api := New(context.Background(), Options{
		Token: "secret",
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			return dispatch.Result{Text: "done", Images: []string{}, Status: logs.StatusSuccess}
		},
		Config: func() *config.Config { return &config.Config{} },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	taskID, err := client.Submit(context.Background(), "", "hello", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var terminal desktopclient.TaskSnapshot
	if err := client.Stream(context.Background(), taskID, func(event desktopclient.StreamEvent) {
		if event.Type == "turn.completed" {
			terminal = event.Snapshot
		}
	}); err != nil {
		t.Fatal(err)
	}
	if terminal.Status != "completed" || terminal.Text != "done" {
		t.Fatalf("unexpected terminal snapshot: %+v", terminal)
	}
	again, err := client.Task(context.Background(), taskID)
	if err != nil || again.Text != "done" {
		t.Fatalf("task fetch = %+v, err = %v", again, err)
	}
}

func TestStartLoopbackPublishesOwnerRuntimeFile(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		DesktopAPIHost:     "127.0.0.1",
		DesktopAPIPort:     0,
		DesktopRuntimeFile: filepath.Join(dir, "desktop-runtime.json"),
		Provider:           "p",
		Model:              "m",
		BotlerHomeDir:      dir,
	}
	ctx, cancel := context.WithCancel(context.Background())
	running, err := Start(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	info, err := ReadRuntimeInfo(cfg.DesktopRuntimeFile)
	if err != nil {
		t.Fatal(err)
	}
	if info.Port <= 0 || info.Token == "" || info.PID != os.Getpid() {
		t.Fatalf("unexpected runtime info: %+v", info)
	}
	client := desktopclient.NewClient(info.URL, info.Token, nil)
	if health, err := client.Health(context.Background()); err != nil || health.Provider != "p" {
		t.Fatalf("health = %+v, err = %v", health, err)
	}
	cancel()
	running.Close()
	if _, err := os.Stat(cfg.DesktopRuntimeFile); !os.IsNotExist(err) {
		t.Fatalf("runtime file was not removed: %v", err)
	}
}

func TestSearchReportsDisabledWhenFeatureIsOff(t *testing.T) {
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{HistorySearchEnabled: false} },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	result, err := client.Search(context.Background(), "anything", nil, nil, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if result.Enabled || len(result.Results) != 0 {
		t.Fatalf("disabled search response = %+v", result)
	}
}
