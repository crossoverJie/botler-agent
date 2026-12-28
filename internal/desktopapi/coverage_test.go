package desktopapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"tailscale.com/client/tailscale/apitype"
	"tailscale.com/tailcfg"
)

type whoisFunc func(context.Context, string) (*apitype.WhoIsResponse, error)

func (f whoisFunc) WhoIs(ctx context.Context, addr string) (*apitype.WhoIsResponse, error) {
	return f(ctx, addr)
}

func TestOwnerOnlyHandler(t *testing.T) {
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusNoContent)
	})
	handler := ownerOnlyHandler(next, whoisFunc(func(context.Context, string) (*apitype.WhoIsResponse, error) {
		return &apitype.WhoIsResponse{UserProfile: &tailcfg.UserProfile{LoginName: "OWNER@example.com"}}, nil
	}), "owner@example.com")
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "100.64.0.2:1234"
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || !nextCalled {
		t.Fatalf("matching owner got status %d, next=%v", rec.Code, nextCalled)
	}

	cases := []struct {
		name string
		who  *apitype.WhoIsResponse
		err  error
	}{
		{"wrong-owner", &apitype.WhoIsResponse{UserProfile: &tailcfg.UserProfile{LoginName: "other@example.com"}}, nil},
		{"tagged-device", &apitype.WhoIsResponse{}, nil},
		{"whois-error", nil, errors.New("not found")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			handler := ownerOnlyHandler(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				t.Fatal("unauthorized request reached next handler")
			}), whoisFunc(func(context.Context, string) (*apitype.WhoIsResponse, error) {
				return tc.who, tc.err
			}), "owner@example.com")
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403", rec.Code)
			}
		})
	}
}

func TestRunningUpdateInfoPersistsRuntimeFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runtime.json")
	running := &Running{
		runtimeFile: path,
		Info: RuntimeInfo{
			Version: 1,
			URL:     "http://127.0.0.1:1234",
			Port:    1234,
			Token:   "token",
			PID:     1,
		},
	}
	running.updateInfo(func(info *RuntimeInfo) {
		info.TSNetIP = "100.64.0.1"
		info.TSNetLastError = "retry"
	})
	info, err := ReadRuntimeInfo(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.TSNetIP != "100.64.0.1" || info.TSNetLastError != "retry" {
		t.Fatalf("updated runtime info = %+v", info)
	}
}

func TestStartRejectsInvalidAdvertisePort(t *testing.T) {
	cfg := &config.Config{
		DesktopAPIHost:          "127.0.0.1",
		DesktopAPIPort:          0,
		DesktopAPIAdvertisePort: 70000,
		DesktopRuntimeFile:      filepath.Join(t.TempDir(), "runtime.json"),
	}
	if _, err := Start(context.Background(), cfg); err == nil {
		t.Fatal("invalid advertise port must fail")
	}
}

func TestChatImagePayloadReachesDispatch(t *testing.T) {
	imageData := []byte{1, 2, 3, 4}
	gotImages := make(chan []agentrt.InboundImage, 2)
	api := New(context.Background(), Options{
		Token: "secret",
		Config: func() *config.Config {
			return &config.Config{Provider: "p", Model: "m"}
		},
		Dispatch: func(_ context.Context, _ string, opts dispatch.Options) dispatch.Result {
			gotImages <- opts.InboundImages
			return dispatch.Result{Text: "ok", Images: []string{}, Status: logs.StatusSuccess}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	taskID, err := client.Submit(context.Background(), "", "", "", []desktopclient.ImageInput{{
		Data:     imageData,
		MimeType: "image/png",
	}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case images := <-gotImages:
		if len(images) != 1 || images[0].MimeType != "image/png" || string(images[0].Data) != string(imageData) {
			t.Fatalf("dispatch images = %+v", images)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch did not receive image")
	}
	if err := client.Stream(context.Background(), taskID, func(desktopclient.StreamEvent) {}); err != nil {
		t.Fatal(err)
	}
	pngData := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0, 0, 0}
	taskID, err = client.Submit(context.Background(), "", "", "", []desktopclient.ImageInput{{Data: pngData}})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case images := <-gotImages:
		if len(images) != 1 || images[0].MimeType != "image/png" {
			t.Fatalf("sniffed image = %+v", images)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("dispatch did not receive sniffed image")
	}
	if err := client.Stream(context.Background(), taskID, func(desktopclient.StreamEvent) {}); err != nil {
		t.Fatal(err)
	}
}

func TestSearchEnabledQueriesDerivedIndex(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		HistorySearchEnabled:    true,
		MemoryDir:               filepath.Join(dir, "memory"),
		HistoryBoundedLikeLimit: 1000,
	}
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	result, err := client.Search(context.Background(), "hello", nil, nil, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Enabled || len(result.Results) != 0 {
		t.Fatalf("unexpected empty search result: %+v", result)
	}
}

func TestTaskManagerEvictsCompletedTasks(t *testing.T) {
	gate := make(chan struct{})
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{} },
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			<-gate
			return dispatch.Result{Text: "done", Images: []string{}, Status: logs.StatusSuccess}
		},
	})
	for i := 0; i < 130; i++ {
		api.tasks.submit(SubmitInput{Message: "x"})
	}
	close(gate)
	deadline := time.Now().Add(3 * time.Second)
	allDone := false
	for time.Now().Before(deadline) {
		api.tasks.mu.Lock()
		tasks := make([]*desktopTask, 0, len(api.tasks.tasks))
		for _, task := range api.tasks.tasks {
			tasks = append(tasks, task)
		}
		api.tasks.mu.Unlock()
		done := 0
		for _, task := range tasks {
			task.mu.Lock()
			if task.closed {
				done++
			}
			task.mu.Unlock()
		}
		if done == 130 && len(tasks) == 130 {
			allDone = true
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !allDone {
		t.Fatal("tasks did not complete before eviction check")
	}
	api.tasks.submit(SubmitInput{Message: "trigger eviction"})
	api.tasks.mu.Lock()
	count := len(api.tasks.tasks)
	api.tasks.mu.Unlock()
	if count > 128 {
		t.Fatalf("task registry grew to %d, want at most 128", count)
	}
}

func TestFailedTaskAndRequestValidation(t *testing.T) {
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{} },
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			return dispatch.Result{Text: "boom", Images: []string{}, Status: logs.StatusError}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPost, "/v1/chat", "{"); status != http.StatusBadRequest {
		t.Fatalf("invalid JSON status = %d", status)
	}
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodGet, "/v1/schedules/s1/runs?from=bad", ""); status != http.StatusBadRequest {
		t.Fatalf("invalid from status = %d", status)
	}
	client := desktopclient.NewClient(server.URL, "secret", httpClient)
	taskID, err := client.Submit(context.Background(), "", "fail", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	var failed desktopclient.TaskSnapshot
	if err := client.Stream(context.Background(), taskID, func(event desktopclient.StreamEvent) {
		if event.Type == "turn.failed" {
			failed = event.Snapshot
		}
	}); err != nil {
		t.Fatal(err)
	}
	if failed.Status != TaskFailed || failed.Reason != "error" || failed.Error != "boom" {
		t.Fatalf("failed snapshot = %+v", failed)
	}
}

func TestRuntimeEdgeBranches(t *testing.T) {
	var nilRunning *Running
	nilRunning.Close()
	if _, err := Start(context.Background(), &config.Config{
		DesktopAPIHost:     "bad host",
		DesktopRuntimeFile: filepath.Join(t.TempDir(), "runtime.json"),
	}); err == nil {
		t.Fatal("invalid listen host must fail")
	}
	path := filepath.Join(t.TempDir(), "runtime.json")
	if err := os.WriteFile(path, []byte(`{"version":1,"url":"x","port":70000,"token":"t"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadRuntimeInfo(path); err == nil {
		t.Fatal("out-of-range runtime port must fail validation")
	}
	otherPath := filepath.Join(t.TempDir(), "other-runtime.json")
	if err := writeRuntimeInfo(otherPath, RuntimeInfo{
		Version: 1, URL: "http://127.0.0.1:1234", Port: 1234, Token: "other",
	}); err != nil {
		t.Fatal(err)
	}
	owner := &Running{runtimeFile: otherPath, Info: RuntimeInfo{Token: "ours"}}
	owner.removeRuntimeFile()
	if _, err := os.Stat(otherPath); err != nil {
		t.Fatalf("mismatched token runtime file was removed: %v", err)
	}

	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Start(context.Background(), &config.Config{
		DesktopAPIHost:     "127.0.0.1",
		DesktopAPIPort:     0,
		DesktopRuntimeFile: filepath.Join(blocker, "runtime.json"),
	}); err == nil {
		t.Fatal("unwritable runtime file location must fail startup")
	}
}

func TestEnabledSearchErrorsAndScheduleValidation(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{
		HistorySearchEnabled:    true,
		MemoryDir:               filepath.Join(dir, "memory"),
		HistoryBoundedLikeLimit: 1000,
		SchedulesFile:           filepath.Join(dir, "schedules.json"),
		LogDir:                  filepath.Join(dir, "logs"),
		Provider:                "p",
		Model:                   "m",
	}
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodGet, "/v1/search?q=x&from=2&to=1", ""); status != http.StatusBadRequest {
		t.Fatalf("inverted search range status = %d", status)
	}
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodGet, "/v1/search?q=x&from=bad", ""); status != http.StatusBadRequest {
		t.Fatalf("invalid search timestamp status = %d", status)
	}
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodGet, "/v1/search?q=", ""); status != http.StatusBadRequest {
		t.Fatalf("empty search query status = %d", status)
	}
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPut, "/v1/schedules", `{"schedules":[{"id":"bad","enabled":true,"timezone":"UTC","message":"x","cron":"not a cron"}]}`); status != http.StatusBadRequest {
		t.Fatalf("invalid schedule status = %d", status)
	}
}

func TestSettingsBodyAndBackupValidation(t *testing.T) {
	cfg := routeTestConfig(t)
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()
	longPrompt, _ := json.Marshal(map[string]string{"content": strings.Repeat("x", maxSystemPromptRunes+1)})
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPut, "/v1/config/system-prompt", string(longPrompt)); status != http.StatusBadRequest {
		t.Fatalf("oversized prompt status = %d", status)
	}
	oversized := strings.Repeat(" ", maxJSONBody+1)
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPut, "/v1/config/system-prompt", oversized); status != http.StatusBadRequest {
		t.Fatalf("oversized body status = %d", status)
	}
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPost, "/v1/config/backups/restore", `{"name":"../../etc/passwd","file":"x"}`); status != http.StatusBadRequest {
		t.Fatalf("invalid backup restore status = %d", status)
	}
}

func TestWeChatPairingRouteOutcomes(t *testing.T) {
	oldStart := startWeChatPairing
	t.Cleanup(func() { startWeChatPairing = oldStart })
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{} },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()

	startWeChatPairing = func(context.Context) (wechatPairingOutcome, error) {
		return wechatPairingOutcome{OK: true, State: "pending", QRImage: "data:image/png;base64,AA=="}, nil
	}
	status, raw := request(t, httpClient, server.URL, "secret", http.MethodPost, "/v1/wechat/pair", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"state":"pending"`) {
		t.Fatalf("pair success = %d %s", status, raw)
	}

	startWeChatPairing = func(context.Context) (wechatPairingOutcome, error) {
		return wechatPairingOutcome{}, errors.New("pair failed")
	}
	status, raw = request(t, httpClient, server.URL, "secret", http.MethodPost, "/v1/wechat/pair", "")
	if status != http.StatusOK || !strings.Contains(string(raw), `"ok":false`) || !strings.Contains(string(raw), "pair failed") {
		t.Fatalf("pair error = %d %s", status, raw)
	}
}

func TestDefaultWeChatPairingHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := defaultStartWeChatPairing(ctx); err == nil {
		t.Fatal("cancelled pairing context must fail instead of contacting the network")
	}
}

func TestEventSubscriptionCancellationAndTaskCancelIdempotence(t *testing.T) {
	started := make(chan struct{})
	finish := make(chan struct{})
	api := New(context.Background(), Options{
		Token: "secret",
		Config: func() *config.Config {
			return &config.Config{}
		},
		Dispatch: func(ctx context.Context, _ string, _ dispatch.Options) dispatch.Result {
			close(started)
			<-ctx.Done()
			<-finish
			return dispatch.Result{Status: logs.StatusCancelled, Images: []string{}}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	client := desktopclient.NewClient(server.URL, "secret", server.Client())
	taskID, err := client.Submit(context.Background(), "", "wait", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	<-started

	streamCtx, cancelStream := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancelStream()
	if err := client.Stream(streamCtx, taskID, nil); err == nil {
		t.Fatal("expired event subscription must return an error")
	}
	task, _ := api.tasks.get(taskID)
	if !api.tasks.cancel(taskID) {
		t.Fatal("first cancel was rejected")
	}
	// A repeated cancel while cancellation is in flight is accepted without starting a second one.
	if !api.tasks.cancel(taskID) {
		t.Fatal("in-flight repeated cancel should remain accepted")
	}
	close(finish)
	cancelled := false
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		cancelled = task.snapshotValue().Status == TaskFailed
		if cancelled {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !cancelled {
		t.Fatal("task did not finish after cancellation")
	}
}

func TestChatSubmissionUsesRequestIDAsTaskID(t *testing.T) {
	var dispatched atomic.Int32
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{} },
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			dispatched.Add(1)
			return dispatch.Result{Text: "ok", Images: []string{}, Status: logs.StatusSuccess}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()
	client := desktopclient.NewClient(server.URL, "secret", httpClient)

	requestID := "11111111-1111-4111-8111-111111111111"
	first, err := client.Submit(context.Background(), requestID, "hello", "", nil)
	if err != nil || first != requestID {
		t.Fatalf("first submit id=%q err=%v, want %q", first, err, requestID)
	}
	// The same request id and payload return the existing task without
	// dispatching again.
	again, err := client.Submit(context.Background(), requestID, "hello", "", nil)
	if err != nil || again != requestID {
		t.Fatalf("duplicate submit id=%q err=%v, want %q", again, err, requestID)
	}
	if err := client.Stream(context.Background(), first, func(desktopclient.StreamEvent) {}); err != nil {
		t.Fatal(err)
	}
	if got := dispatched.Load(); got != 1 {
		t.Fatalf("dispatch count = %d, want 1 for a deduplicated submission", got)
	}

	// Reusing the id with different content is a conflict.
	_, err = client.Submit(context.Background(), requestID, "changed", "", nil)
	var apiErr *desktopclient.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict {
		t.Fatalf("conflicting submit error = %v, want HTTP 409", err)
	}

	// A malformed request id is rejected before dispatch.
	if status, _ := request(t, httpClient, server.URL, "secret", http.MethodPost, "/v1/chat", `{"request_id":"not-a-uuid","message":"hi"}`); status != http.StatusBadRequest {
		t.Fatalf("invalid request_id status = %d, want 400", status)
	}

	// A different id with the same payload is a new task.
	otherID := "22222222-2222-4222-8222-222222222222"
	other, err := client.Submit(context.Background(), otherID, "hello", "", nil)
	if err != nil || other != otherID || other == first {
		t.Fatalf("new request id submit id=%q err=%v", other, err)
	}
	if err := client.Stream(context.Background(), other, func(desktopclient.StreamEvent) {}); err != nil {
		t.Fatal(err)
	}
	if got := dispatched.Load(); got != 2 {
		t.Fatalf("dispatch count after second message = %d, want 2", got)
	}
}

func TestEvictedRequestIDsRejectLateRetries(t *testing.T) {
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return &config.Config{} },
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			return dispatch.Result{Text: "done", Images: []string{}, Status: logs.StatusSuccess}
		},
	})
	for i := 0; i < 130; i++ {
		if _, err := api.tasks.submit(SubmitInput{
			RequestID:   fmt.Sprintf("req-%03d", i),
			Fingerprint: "same",
			Message:     "x",
		}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		api.tasks.mu.Lock()
		total := len(api.tasks.tasks)
		done := 0
		for _, task := range api.tasks.tasks {
			task.mu.Lock()
			if task.closed {
				done++
			}
			task.mu.Unlock()
		}
		api.tasks.mu.Unlock()
		if total > 0 && done == total {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("tasks did not finish before eviction")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := api.tasks.submit(SubmitInput{RequestID: "req-130", Fingerprint: "same", Message: "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := api.tasks.submit(SubmitInput{RequestID: "req-000", Fingerprint: "same", Message: "x"}); !errors.Is(err, errRequestExpired) {
		t.Fatalf("late retry of evicted request = %v, want errRequestExpired", err)
	}
	if _, err := api.tasks.submit(SubmitInput{RequestID: "req-000", Fingerprint: "other", Message: "y"}); !errors.Is(err, errRequestConflict) {
		t.Fatalf("evicted request with other payload = %v, want errRequestConflict", err)
	}
	// Cover the bounded tombstone ring.
	api.tasks.mu.Lock()
	for i := 0; i < maxTombstones+5; i++ {
		api.tasks.recordTombstoneLocked(fmt.Sprintf("tomb-%d", i), "fp")
	}
	size := len(api.tasks.tombstones)
	api.tasks.mu.Unlock()
	if size > maxTombstones {
		t.Fatalf("tombstones grew to %d, want at most %d", size, maxTombstones)
	}
}
