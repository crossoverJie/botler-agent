package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/egoist/mygo/ui"
)

// drainPosted runs the UI updates a background goroutine posted, on the
// goroutine that owns the test's signals.
func drainPosted(posted <-chan func()) {
	for {
		select {
		case fn := <-posted:
			fn()
		default:
			return
		}
	}
}

func waitFor(t *testing.T, posted <-chan func(), timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		drainPosted(posted)
		if cond() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestSendChatShowsOptimisticEchoThenStreamsReply(t *testing.T) {
	postStarted := make(chan string, 1)
	releasePost := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
			var body struct {
				RequestID string `json:"request_id"`
				Message   string `json:"message"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			postStarted <- body.RequestID
			<-releasePost
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"task_id":%q}`, body.RequestID)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: text.delta\ndata: {\"delta\":\"已记账\",\"text\":\"已记账\"}\n\n")
			snapshot, _ := json.Marshal(map[string]any{
				"task_id":     r.URL.Query().Get("task_id"),
				"status":      "completed",
				"text":        "已记账",
				"created_at":  1000,
				"finished_at": 13400,
			})
			_, _ = fmt.Fprintf(w, "event: turn.completed\ndata: %s\n\n", snapshot)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	app := seededTimelineApp(t, 0, nil)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	posted := make(chan func(), 32)
	app.uiPost = func(fn func()) { posted <- fn }
	app.draft.Set("记账")
	app.sendChat()

	var requestID string
	select {
	case requestID = <-postStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("submit did not reach the server")
	}
	if !app.sending.Peek() {
		t.Fatal("sending should stay true while the upload is in flight")
	}
	messages := app.messages.Peek()
	if len(messages) != 2 {
		t.Fatalf("optimistic echo messages = %d, want 2", len(messages))
	}
	if messages[0].role != "user" || messages[0].text.Peek() != "记账" || messages[0].taskID != requestID {
		t.Fatalf("optimistic user message = %+v", messages[0])
	}
	if messages[1].role != "assistant" || messageStatus(messages[1]) != "sending" || messages[1].done.Peek() {
		t.Fatalf("optimistic assistant placeholder = %+v status=%q", messages[1], messageStatus(messages[1]))
	}
	if app.draft.Peek() != "记账" {
		t.Fatalf("draft was cleared before the backend accepted the message: %q", app.draft.Peek())
	}
	close(releasePost)

	waitFor(t, posted, 5*time.Second, "reply completion", func() bool {
		messages := app.messages.Peek()
		return len(messages) == 2 && messages[1].done.Peek() && !app.streaming.Peek() && !app.sending.Peek()
	})
	messages = app.messages.Peek()
	if messages[1].text.Peek() != "已记账" {
		t.Fatalf("reply text = %q, want 已记账", messages[1].text.Peek())
	}
	if got := messageDurationMs(messages[1]); got != 12400 {
		t.Fatalf("reply duration = %d, want 12400", got)
	}
	if app.draft.Peek() != "" {
		t.Fatalf("draft = %q, want cleared after acceptance", app.draft.Peek())
	}
	if app.pendingRequestID != "" || len(app.pending) != 0 || app.activeTaskID.Peek() != "" {
		t.Fatalf("task state not settled: request=%q pending=%d active=%q",
			app.pendingRequestID, len(app.pending), app.activeTaskID.Peek())
	}
}

func TestSendChatKeepsDraftAndReusesRequestIDAfterUnconfirmedFailure(t *testing.T) {
	var mu sync.Mutex
	var seenIDs []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
			var body struct {
				RequestID string `json:"request_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			seenIDs = append(seenIDs, body.RequestID)
			first := len(seenIDs) == 1
			mu.Unlock()
			if first {
				// Simulate a request that reached the backend while the
				// response was lost on a dropped tailnet link.
				if hijacker, ok := w.(http.Hijacker); ok {
					if conn, _, err := hijacker.Hijack(); err == nil {
						_ = conn.Close()
						return
					}
				}
				http.Error(w, `{"error":"dropped"}`, http.StatusBadGateway)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"task_id":%q}`, body.RequestID)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/tasks/"):
			http.Error(w, `{"error":"task not found"}`, http.StatusNotFound)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			snapshot, _ := json.Marshal(map[string]any{
				"task_id": r.URL.Query().Get("task_id"),
				"status":  "completed",
				"text":    "ok",
			})
			_, _ = fmt.Fprintf(w, "event: turn.completed\ndata: %s\n\n", snapshot)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	app := seededTimelineApp(t, 0, nil)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.conn.Set("External backend")
	posted := make(chan func(), 32)
	app.uiPost = func(fn func()) { posted <- fn }
	app.draft.Set("记账")
	app.sendChat()

	waitFor(t, posted, 5*time.Second, "unconfirmed send failure", func() bool {
		return app.chatError.Peek() != "" && !app.sending.Peek()
	})
	if !strings.Contains(app.chatError.Peek(), "safe to retry") {
		t.Fatalf("chatError = %q, want a retryable confirmation message", app.chatError.Peek())
	}
	if len(app.messages.Peek()) != 0 {
		t.Fatalf("failed optimistic echo was not removed: %d messages", len(app.messages.Peek()))
	}
	if app.draft.Peek() != "记账" {
		t.Fatalf("draft = %q, want kept for retry", app.draft.Peek())
	}
	if app.client == nil || !app.isOnline() {
		t.Fatal("a single unconfirmed submit must not mark the backend offline")
	}
	firstID := app.pendingRequestID
	if firstID == "" {
		t.Fatal("pending request id was not kept for retry")
	}

	app.sendChat()
	// sendChat's own UI updates run on the caller's goroutine; drain what the
	// first attempt left posted before the second attempt's background work.
	drainPosted(posted)
	waitFor(t, posted, 5*time.Second, "retry completion", func() bool {
		messages := app.messages.Peek()
		return len(messages) == 2 && messages[1].done.Peek() && !app.sending.Peek() && !app.streaming.Peek()
	})
	mu.Lock()
	got := append([]string(nil), seenIDs...)
	mu.Unlock()
	if len(got) != 2 || got[0] != firstID || got[1] != firstID {
		t.Fatalf("request ids across retry = %v, want both %q", got, firstID)
	}
	if app.pendingRequestID != "" || app.chatError.Peek() != "" || app.draft.Peek() != "" {
		t.Fatalf("state after retry: request=%q error=%q draft=%q",
			app.pendingRequestID, app.chatError.Peek(), app.draft.Peek())
	}
}

func TestDurationLabel(t *testing.T) {
	cases := []struct {
		ms   int64
		want string
	}{
		{0, ""},
		{-5, ""},
		{800, "0.8s"},
		{12400, "12.4s"},
		{65000, "1m 05s"},
		{3661000, "1h 01m"},
	}
	for _, tc := range cases {
		if got := durationLabel(tc.ms); got != tc.want {
			t.Errorf("durationLabel(%d) = %q, want %q", tc.ms, got, tc.want)
		}
	}
}

func TestTimelineRendersAssistantDuration(t *testing.T) {
	app := seededTimelineApp(t, 0, nil)
	now := time.Now().UnixMilli()
	app.replaceTimeline(desktopclient.TimelineResponse{
		ArchiveEnabled: true,
		Items: []desktopclient.TimelineItem{
			{ID: "u1", CreatedAt: now, Role: "user", Source: "desktop", TaskID: "t1", Text: "记账"},
			{ID: "a1", CreatedAt: now + 1, Role: "assistant", Source: "desktop", TaskID: "t1", Text: "好了", DurationMs: 12400},
		},
	})
	tester := ui.NewTester(app.view, 1180, 780)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("12.4s") {
		t.Fatalf("assistant duration not rendered; texts=%v", tester.Texts())
	}
}

func TestPrepareUploadImageScalesOversizedImages(t *testing.T) {
	small := testPNG(t)
	got, mime := prepareUploadImage(small, "image/png")
	if mime != "image/png" || !bytes.Equal(got, small) {
		t.Fatalf("small image was altered: mime=%q len=%d", mime, len(got))
	}
	if got, mime := prepareUploadImage([]byte("not an image"), "image/png"); mime != "image/png" || string(got) != "not an image" {
		t.Fatalf("non-image data was altered: mime=%q data=%q", mime, got)
	}

	large := sizedPNG(t, 4096, 1024)
	got, mime = prepareUploadImage(large, "image/png")
	if mime != "image/png" && mime != "image/jpeg" {
		t.Fatalf("oversized image mime = %q", mime)
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(got))
	if err != nil {
		t.Fatalf("prepared image is not decodable as %s: %v", mime, err)
	}
	if cfg.Width > uploadImageMaxSide || cfg.Height > uploadImageMaxSide {
		t.Fatalf("prepared image is still %dx%d", cfg.Width, cfg.Height)
	}
}
