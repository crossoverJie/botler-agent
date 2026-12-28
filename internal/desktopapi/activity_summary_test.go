package desktopapi

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/logs"
)

func TestActivityLogsSummaryAndGzip(t *testing.T) {
	cfg := routeTestConfig(t)
	now := time.Now().UnixMilli()
	logs.AppendTaskLog(logs.TaskLog{
		ID: "log-heavy", TaskID: "task-1", Phase: logs.PhaseExecute, Source: "desktop",
		Status: logs.StatusSuccess, StartedAt: now - 10, EndedAt: now, DurationMs: 10,
		UserMessage: "find the notes", ReplyText: "full reply",
		Usage:        logs.TokenUsageLog{Total: 1200},
		SystemPrompt: strings.Repeat("system prompt ", 500),
		Tools: []logs.ToolCallLog{{
			ID: "tool-1", Name: "read", Arguments: json.RawMessage(`{"path":"notes.md"}`),
		}},
		Conversation: []logs.ConversationEntry{{Role: "user", Text: activityTestStringPtr("find the notes")}},
		Routing:      &logs.RoutingInfo{Candidates: []string{"notes"}, Prompt: strings.Repeat("routing ", 500)},
	})
	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()

	gzipClient := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	fetch := func(path string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, server.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer secret")
		req.Header.Set("Accept-Encoding", "gzip")
		resp, err := gzipClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.Header.Get("Content-Encoding") != "gzip" {
			t.Fatalf("%s Content-Encoding = %q, want gzip", path, resp.Header.Get("Content-Encoding"))
		}
		zr, err := gzip.NewReader(resp.Body)
		if err != nil {
			t.Fatalf("%s gzip reader: %v", path, err)
		}
		raw, err := io.ReadAll(zr)
		if err != nil {
			t.Fatalf("%s read gzip: %v", path, err)
		}
		return resp, raw
	}

	_, raw := fetch("/v1/activity/logs?summary=1")
	if len(raw) > 3000 {
		t.Fatalf("summary log list is %d bytes, want a lightweight payload", len(raw))
	}
	var page logs.LogPage
	if err := json.Unmarshal(raw, &page); err != nil {
		t.Fatalf("decode summary page: %v", err)
	}
	if len(page.Logs) != 1 {
		t.Fatalf("summary logs = %d, want 1", len(page.Logs))
	}
	entry := page.Logs[0]
	if entry.ID != "log-heavy" || entry.UserMessage != "find the notes" || entry.Usage.Total != 1200 {
		t.Fatalf("summary entry lost list fields: %+v", entry)
	}
	if entry.ReplyText != "" || len(entry.Tools) != 0 || len(entry.Conversation) != 0 || entry.SystemPrompt != "" || entry.Routing != nil {
		t.Fatalf("summary entry kept heavy fields: %+v", entry)
	}

	_, fullRaw := fetch("/v1/activity/logs/log-heavy")
	var full logs.TaskLog
	if err := json.Unmarshal(fullRaw, &full); err != nil {
		t.Fatalf("decode full log: %v", err)
	}
	if full.ReplyText != "full reply" || len(full.Tools) != 1 || len(full.Conversation) != 1 || full.SystemPrompt == "" || full.Routing == nil {
		t.Fatalf("detail endpoint did not return the full log: tools=%d conversation=%d prompt=%d routing=%v",
			len(full.Tools), len(full.Conversation), len(full.SystemPrompt), full.Routing != nil)
	}
}

func activityTestStringPtr(v string) *string { return &v }
