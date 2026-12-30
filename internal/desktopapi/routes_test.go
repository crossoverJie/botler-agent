package desktopapi

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/dispatch"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/prompt"
)

func routeTestConfig(t *testing.T) *config.Config {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("BOTLER_CONFIG_DIR", dir)
	cfg := &config.Config{
		Provider:                         "p",
		Model:                            "m",
		LogDir:                           filepath.Join(dir, "task-logs"),
		SchedulesFile:                    filepath.Join(dir, "schedules.json"),
		HolidaysFile:                     filepath.Join(dir, "holidays.json"),
		BotlerHomeDir:                    filepath.Join(dir, "botler-home"),
		DesktopRuntimeFile:               filepath.Join(dir, "desktop-runtime.json"),
		ConversationDir:                  filepath.Join(dir, "conversations"),
		ConversationV2Dir:                filepath.Join(dir, "conversations-v2"),
		ConversationContextOn:            true,
		ConversationContextTurns:         5,
		ConversationTurnMaxChars:         4000,
		ConversationContextMax:           12000,
		ConversationArchiveEnabled:       true,
		ConversationArchiveRetention:     100 * 365 * 24 * time.Hour,
		ConversationArchiveSessionMax:    20 << 20,
		ConversationArchiveTotalMax:      200 << 20,
		ConversationArchiveSegmentMax:    2 << 20,
		ConversationArchiveSegmentMaxAge: 24 * time.Hour,
		ConversationArchiveCleanupEvery:  time.Hour,
		TaskLogRetention:                 0,
	}
	old := config.C()
	config.Set(cfg)
	t.Cleanup(func() { config.Set(old) })
	return cfg
}

func request(t *testing.T, client *http.Client, base, token, method, path string, body string) (int, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, base+path, bytes.NewBufferString(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

func TestDesktopAPIRoutes(t *testing.T) {
	cfg := routeTestConfig(t)
	now := time.Now().UnixMilli()
	logs.AppendTaskLog(logs.TaskLog{
		ID: "log-1", TaskID: "task-1", Phase: logs.PhaseExecute, Source: "desktop",
		Provider: "p", Model: "m", Projects: []string{}, Status: logs.StatusSuccess,
		StartedAt: now - 10, EndedAt: now, DurationMs: 10, UserMessage: "hello", ReplyText: "done",
	})
	if err := conversation.AppendTurn("desktop:dm:main", conversation.Turn{
		TS: now, User: "hello", Assistant: "done", TaskID: "task-1", Source: "desktop", Status: "success",
	}, 5); err != nil {
		t.Fatal(err)
	}

	api := New(context.Background(), Options{
		Token:  "secret",
		Config: func() *config.Config { return cfg },
		Dispatch: func(context.Context, string, dispatch.Options) dispatch.Result {
			return dispatch.Result{Text: "done", Images: []string{}, Status: logs.StatusSuccess}
		},
	})
	server := httptest.NewServer(api.LocalHandler("secret"))
	defer server.Close()
	httpClient := server.Client()
	expect := func(method, path, body string, status int) []byte {
		t.Helper()
		got, raw := request(t, httpClient, server.URL, "secret", method, path, body)
		if got != status {
			t.Fatalf("%s %s = %d, want %d (%s)", method, path, got, status, raw)
		}
		return raw
	}

	expect(http.MethodGet, "/v1/settings", "", http.StatusOK)
	defaultPromptRaw := expect(http.MethodGet, "/v1/config/system-prompt", "", http.StatusOK)
	var defaultPrompt struct {
		Content   string `json:"content"`
		IsDefault bool   `json:"is_default"`
	}
	if err := json.Unmarshal(defaultPromptRaw, &defaultPrompt); err != nil || !defaultPrompt.IsDefault || defaultPrompt.Content != prompt.DefaultSystemPrompt {
		t.Fatalf("default system prompt = %s, err = %v", defaultPromptRaw, err)
	}
	expect(http.MethodPut, "/v1/config/system-prompt", `{"content":"first prompt"}`, http.StatusOK)
	expect(http.MethodPut, "/v1/config/system-prompt", `{"content":"second prompt"}`, http.StatusOK)
	expect(http.MethodPut, "/v1/config/system-prompt", `{}`, http.StatusBadRequest)
	customPromptRaw := expect(http.MethodGet, "/v1/config/system-prompt", "", http.StatusOK)
	var customPrompt struct {
		Content   string `json:"content"`
		IsDefault bool   `json:"is_default"`
	}
	if err := json.Unmarshal(customPromptRaw, &customPrompt); err != nil || customPrompt.IsDefault || customPrompt.Content != "second prompt" {
		t.Fatalf("custom system prompt = %s, err = %v", customPromptRaw, err)
	}
	backupsRaw := expect(http.MethodGet, "/v1/config/backups", "", http.StatusOK)
	var backups []map[string]any
	if err := json.Unmarshal(backupsRaw, &backups); err != nil || len(backups) == 0 {
		t.Fatalf("backups = %s, err = %v", backupsRaw, err)
	}
	name, _ := backups[0]["name"].(string)
	file, _ := backups[0]["file"].(string)
	restoreBody, _ := json.Marshal(map[string]string{"name": name, "file": file})
	expect(http.MethodPost, "/v1/config/backups/restore", string(restoreBody), http.StatusOK)

	expect(http.MethodGet, "/v1/schedules", "", http.StatusOK)
	expect(http.MethodPut, "/v1/schedules", `{"schedules":[{"id":"s1","enabled":true,"timezone":"UTC","message":"run","cron":"0 8 * * *"}]}`, http.StatusOK)
	expect(http.MethodPut, "/v1/schedules", `[{"id":"s1","enabled":true,"timezone":"UTC","message":"run","cron":"0 8 * * *"}]`, http.StatusOK)
	expect(http.MethodPut, "/v1/schedules", `{"schedules":[]}`, http.StatusOK)
	expect(http.MethodPut, "/v1/schedules", `{"schedules":"bad"}`, http.StatusBadRequest)
	expect(http.MethodPut, "/v1/schedules", `{`, http.StatusBadRequest)
	expect(http.MethodPost, "/v1/schedules/preview", `{"cron":"0 8 * * *","timezone":"UTC"}`, http.StatusOK)
	expect(http.MethodPost, "/v1/schedules/preview", `{"cron":"bad"}`, http.StatusBadRequest)
	expect(http.MethodPost, "/v1/schedules/preview", `{`, http.StatusBadRequest)
	expect(http.MethodGet, "/v1/schedules/overview", "", http.StatusOK)
	expect(http.MethodGet, "/v1/schedules/history-index", "", http.StatusOK)
	expect(http.MethodGet, "/v1/schedules/s1/runs?limit=2", "", http.StatusOK)
	expect(http.MethodGet, "/v1/schedules/s1/stats", "", http.StatusOK)

	expect(http.MethodGet, "/v1/activity/logs?limit=2&q=hello", "", http.StatusOK)
	expect(http.MethodGet, "/v1/activity/logs?from=bad&to=bad&limit=bad&offset=bad", "", http.StatusOK)
	expect(http.MethodGet, "/v1/activity/logs/log-1", "", http.StatusOK)
	expect(http.MethodGet, "/v1/activity/logs/missing", "", http.StatusNotFound)
	expect(http.MethodGet, "/v1/activity/summary", "", http.StatusOK)
	expect(http.MethodGet, "/v1/activity/usage", "", http.StatusOK)
	expect(http.MethodGet, "/v1/activity/token-stats?granularity=day&groupBy=source", "", http.StatusOK)
	expect(http.MethodPost, "/v1/activity/cleanup", `{"dryRun":true}`, http.StatusOK)
	expect(http.MethodGet, "/v1/activity/health", "", http.StatusOK)

	expect(http.MethodGet, "/v1/timeline?limit=10", "", http.StatusOK)
	expect(http.MethodGet, "/v1/timeline?before=bad", "", http.StatusBadRequest)
	expect(http.MethodGet, "/v1/search?q=hello", "", http.StatusOK)
	expect(http.MethodGet, "/v1/wechat/status", "", http.StatusOK)
	expect(http.MethodGet, "/v1/wechat/pair/status", "", http.StatusOK)
	expect(http.MethodPost, "/v1/wechat/pair/cancel", "", http.StatusOK)

	expect(http.MethodGet, "/v1/tasks/missing", "", http.StatusNotFound)
	expect(http.MethodPost, "/v1/tasks/missing/cancel", "", http.StatusNotFound)
	expect(http.MethodGet, "/v1/events?task_id=missing", "", http.StatusNotFound)
	expect(http.MethodPost, "/v1/chat", `{}`, http.StatusBadRequest)
	expect(http.MethodPost, "/v1/chat", `{"images":[{"data":"bad","mime_type":"image/png"}]}`, http.StatusBadRequest)
	expect(http.MethodPost, "/v1/chat", `{"images":[{"data":"","mime_type":"image/png"}]}`, http.StatusBadRequest)
	expect(http.MethodPost, "/v1/chat", `{"images":[{"data":"AQ==","mime_type":"text/plain"}]}`, http.StatusBadRequest)
	chatRaw := expect(http.MethodPost, "/v1/chat", `{"message":"hello"}`, http.StatusAccepted)
	var submitted struct {
		TaskID string `json:"task_id"`
	}
	_ = json.Unmarshal(chatRaw, &submitted)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		raw := expect(http.MethodGet, "/v1/tasks/"+submitted.TaskID, "", http.StatusOK)
		var snapshot TaskSnapshot
		_ = json.Unmarshal(raw, &snapshot)
		if snapshot.Status == TaskCompleted {
			expect(http.MethodPost, "/v1/tasks/"+submitted.TaskID+"/cancel", "", http.StatusConflict)
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("submitted task did not complete")
}
