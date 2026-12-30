package desktopclient

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/logs"
)

func TestClientErrorAndStreamBranches(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/health":
			http.Error(w, `{"error":"boom"}`, http.StatusInternalServerError)
		case "/v1/timeline":
			_, _ = fmt.Fprint(w, `{bad json`)
		case "/v1/events":
			switch r.URL.Query().Get("task_id") {
			case "forbidden":
				http.Error(w, `{"error":"denied"}`, http.StatusForbidden)
			case "truncated":
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "event: text.delta\ndata: {\"text\":\"x\"}\n\n")
			case "malformed":
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "event: text.delta\ndata: {bad}\n\n")
			}
		case "/v1/activity/logs":
			q := r.URL.Query()
			for _, key := range []string{"from", "to", "project", "source", "scheduleId", "phase", "q", "limit", "offset"} {
				if q.Get(key) == "" {
					t.Errorf("missing query %s in %s", key, r.URL.RawQuery)
				}
			}
			_, _ = fmt.Fprint(w, `{"logs":[],"total":0}`)
		case "/v1/search":
			q := r.URL.Query()
			if q.Get("from") == "" || q.Get("to") == "" || q.Get("cursor") == "" || q.Get("limit") == "" {
				t.Errorf("missing search query parameters: %s", r.URL.RawQuery)
			}
			_, _ = fmt.Fprint(w, `{"enabled":true,"result":{"results":[]}}`)
		}
	}))
	defer server.Close()
	client := NewClient(server.URL, "", server.Client())
	ctx := context.Background()

	if _, err := client.Health(ctx); err == nil {
		t.Fatal("500 health response must fail")
	}
	if _, err := client.Timeline(ctx, "", 10); err == nil {
		t.Fatal("invalid timeline JSON must fail")
	}
	if err := client.Stream(ctx, "forbidden", nil); err == nil {
		t.Fatal("forbidden stream must fail")
	}
	if err := client.Stream(ctx, "truncated", nil); err == nil {
		t.Fatal("truncated stream must fail")
	}
	if err := client.Stream(ctx, "malformed", nil); err == nil {
		t.Fatal("malformed SSE data must fail")
	}

	from, to := int64(1), int64(2)
	if _, err := client.Logs(ctx, logs.LogQuery{
		From: &from, To: &to, Project: "cook", Source: "desktop",
		ScheduleID: "s1", Phase: "execute", Q: "x", Limit: 5, Offset: 10,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := client.Search(ctx, "x", &from, &to, "cursor", 5); err != nil {
		t.Fatal(err)
	}
}
