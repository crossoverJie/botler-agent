package desktopclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/logs"
)

func TestClientCoversDesktopAPISurface(t *testing.T) {
	var chatImages int
	var chatRequestID string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer token" {
			t.Errorf("%s %s missing bearer token", r.Method, r.URL.Path)
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/health":
			_, _ = fmt.Fprint(w, `{"ok":true,"version":"1","provider":"p","model":"m"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/timeline":
			_, _ = fmt.Fprint(w, `{"items":[{"id":"1","created_at":10,"role":"assistant","text":"hi","duration_ms":1234}],"next_cursor":"next","has_more":true}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/chat":
			var body struct {
				RequestID string              `json:"request_id"`
				Images    []map[string]string `json:"images"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			chatRequestID = body.RequestID
			chatImages = len(body.Images)
			_, _ = fmt.Fprint(w, `{"task_id":"t1"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/tasks/t1":
			_, _ = fmt.Fprint(w, `{"task_id":"t1","status":"completed","text":"done"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/tasks/t1/cancel":
			w.WriteHeader(http.StatusAccepted)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/events":
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = fmt.Fprint(w, "event: text.delta\ndata: {\"delta\":\"do\",\"text\":\"do\"}\n\n")
			_, _ = fmt.Fprint(w, "event: turn.completed\ndata: {\"task_id\":\"t1\",\"status\":\"completed\",\"text\":\"done\"}\n\n")
		case r.Method == http.MethodGet && r.URL.Path == "/v1/search":
			_, _ = fmt.Fprint(w, `{"enabled":true,"result":{"results":[{"id":"s1","time":1,"text":"hit"}],"next_cursor":"c","index_lag_ms":2,"index_degraded":false}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/settings":
			_, _ = fmt.Fprint(w, `{"version":"1","model":{"provider":"p","model":"m"},"providers":[{"id":"p","api":"openai-completions","base_url":"https://api.example.com/v1","has_api_key":true,"models":[{"id":"m","name":"Model M","reasoning":true,"context_window":1048576,"max_tokens":393216,"vision":true}]}],"features":{"archive_enabled":true}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/config/system-prompt":
			_, _ = fmt.Fprint(w, `{"content":"prompt","is_default":true}`)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/config/system-prompt":
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/config/backups":
			_, _ = fmt.Fprint(w, `[{"name":"system-prompt.md","file":"system-prompt.md.20260101T000000"}]`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/config/backups/restore":
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/schedules":
			_, _ = fmt.Fprint(w, `[{"id":"s1","enabled":true,"timezone":"UTC","message":"hi","cron":"0 8 * * *"}]`)
		case r.Method == http.MethodPut && r.URL.Path == "/v1/schedules":
			_, _ = fmt.Fprint(w, `{"ok":true,"schedules":[{"id":"s1","enabled":true,"timezone":"UTC","message":"hi","cron":"0 8 * * *"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedules/preview":
			_, _ = fmt.Fprint(w, `{"ok":true,"next":99}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/schedules/s1/runs":
			_, _ = fmt.Fprint(w, `{"logs":[],"total":0}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/activity/logs":
			if got := r.URL.Query().Get("summary"); got != "1" {
				t.Errorf("activity logs summary query = %q, want 1", got)
			}
			_, _ = fmt.Fprint(w, `{"logs":[],"total":0}`)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/activity/logs/"):
			_, _ = fmt.Fprint(w, `{"id":"L1","taskId":"t1","status":"success"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/activity/summary":
			_, _ = fmt.Fprint(w, `{"totalTasks":1}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/activity/usage":
			_, _ = fmt.Fprint(w, `{"totalBytes":2}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/activity/token-stats":
			q := r.URL.Query()
			if q.Get("granularity") != "day" || q.Get("from") != "100" || q.Get("to") != "200" {
				t.Errorf("token-stats query = %v, want day from=100 to=200", q)
			}
			_, _ = fmt.Fprint(w, `{"granularity":"day","tz":"UTC","from":100,"to":200,"groups":[{"key":"(all)","buckets":[{"start":100,"end":200,"tasks":2,"input":900,"output":334,"total":1234}]}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/activity/cleanup":
			_, _ = fmt.Fprint(w, `{"deleted":[],"freedBytes":0}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/activity/health":
			_, _ = fmt.Fprint(w, `{"health":{"ok":true}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/wechat/status":
			_, _ = fmt.Fprint(w, `{"configured":false}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/wechat/pair":
			_, _ = fmt.Fprint(w, `{"ok":true,"state":"pending"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/v1/wechat/pair/status":
			_, _ = fmt.Fprint(w, `{"state":"pending"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/v1/wechat/pair/cancel":
			_, _ = fmt.Fprint(w, `{"ok":true}`)
		default:
			http.Error(w, "not found: "+r.Method+" "+r.URL.Path, http.StatusNotFound)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "token", server.Client())
	ctx := context.Background()

	if _, err := client.Health(ctx); err != nil {
		t.Fatal(err)
	}
	if page, err := client.Timeline(ctx, "c", 5); err != nil || len(page.Items) != 1 || page.NextCursor != "next" ||
		page.Items[0].DurationMs != 1234 {
		t.Fatalf("timeline = %+v, err = %v", page, err)
	}
	id, err := client.Submit(ctx, "req-1", "hello", "cook", []ImageInput{{Data: []byte{1}, MimeType: "image/png"}})
	if err != nil || id != "t1" || chatImages != 1 || chatRequestID != "req-1" {
		t.Fatalf("submit id=%q images=%d request_id=%q err=%v", id, chatImages, chatRequestID, err)
	}
	if task, err := client.Task(ctx, "t1"); err != nil || task.Text != "done" {
		t.Fatalf("task = %+v, err = %v", task, err)
	}
	if err := client.Cancel(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	var streamed string
	if err := client.Stream(ctx, "t1", func(event StreamEvent) {
		if event.Type == "text.delta" {
			streamed = event.Text
		}
	}); err != nil || streamed != "do" {
		t.Fatalf("streamed=%q err=%v", streamed, err)
	}
	if search, err := client.Search(ctx, "hit", nil, nil, "", 10); err != nil || len(search.Results) != 1 {
		t.Fatalf("search = %+v, err = %v", search, err)
	}
	if settings, err := client.Settings(ctx); err != nil || settings.Model.Model != "m" ||
		len(settings.Providers) != 1 || len(settings.Providers[0].Models) != 1 ||
		settings.Providers[0].Models[0].ContextWindow != 1048576 || !settings.Providers[0].Models[0].Vision {
		t.Fatalf("settings = %+v, err = %v", settings, err)
	}
	if prompt, err := client.SystemPrompt(ctx); err != nil || prompt.Content != "prompt" || !prompt.Default {
		t.Fatalf("prompt=%+v err=%v", prompt, err)
	}
	if err := client.SaveSystemPrompt(ctx, "new"); err != nil {
		t.Fatal(err)
	}
	if backups, err := client.Backups(ctx); err != nil || len(backups) != 1 {
		t.Fatalf("backups=%+v err=%v", backups, err)
	}
	if err := client.RestoreBackup(ctx, "system-prompt.md", "system-prompt.md.20260101T000000"); err != nil {
		t.Fatal(err)
	}
	items, err := client.Schedules(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("schedules=%+v err=%v", items, err)
	}
	if _, err := client.SaveSchedules(ctx, items); err != nil {
		t.Fatal(err)
	}
	if preview, err := client.PreviewSchedule(ctx, items[0]); err != nil || preview.Next == nil {
		t.Fatalf("preview=%+v err=%v", preview, err)
	}
	if runs, err := client.ScheduleRuns(ctx, "s1", 5, 0); err != nil || runs.Total != 0 {
		t.Fatalf("runs=%+v err=%v", runs, err)
	}
	if _, err := client.Logs(ctx, logs.LogQuery{Limit: 5, Summary: true}); err != nil {
		t.Fatal(err)
	}
	if entry, err := client.Log(ctx, "L1"); err != nil || entry.ID != "L1" {
		t.Fatalf("log=%+v err=%v", entry, err)
	}
	if _, err := client.Summary(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.DiskUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if series, err := client.TokenStats(ctx, 100, 200, "day"); err != nil || len(series.Groups) != 1 ||
		len(series.Groups[0].Buckets) != 1 || series.Groups[0].Buckets[0].Tasks != 2 ||
		series.Groups[0].Buckets[0].Total != 1234 {
		t.Fatalf("token stats = %+v, err = %v", series, err)
	}
	if _, err := client.CleanupLogs(ctx, logs.CleanupOptions{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.ActivityHealth(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WeChatStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.StartWeChatPairing(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := client.WeChatPairStatus(ctx); err != nil {
		t.Fatal(err)
	}
	if err := client.CancelWeChatPairing(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSubmitTimeoutScalesWithPayload(t *testing.T) {
	if got := submitTimeout(0); got != submitBaseTimeout {
		t.Fatalf("submitTimeout(0) = %v, want %v", got, submitBaseTimeout)
	}
	if got := submitTimeout(-1); got != submitBaseTimeout {
		t.Fatalf("submitTimeout(-1) = %v, want %v", got, submitBaseTimeout)
	}
	small := submitTimeout(1024)
	large := submitTimeout(12 << 20)
	if small <= submitBaseTimeout || large <= small {
		t.Fatalf("submitTimeout did not scale with payload: small=%v large=%v", small, large)
	}
	if large < 3*time.Minute {
		t.Fatalf("submitTimeout for a 12MB body = %v, want at least 3m", large)
	}
}
