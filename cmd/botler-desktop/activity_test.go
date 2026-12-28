package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/desktopclient"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/egoist/mygo/ui"
)

func seededActivityApp(t *testing.T, items []logs.TaskLog) *desktopApp {
	t.Helper()
	profile := desktopclient.DefaultProfile()
	profile.BotlerHomeDir = t.TempDir()
	app := newDesktopApp(profile)
	app.conn.Set("External backend")
	app.client = desktopclient.NewClient("http://127.0.0.1:1", "", nil)
	app.activityLogs.Set(items)
	app.bumpActivityLogsRev()
	if len(items) > 0 {
		app.activitySelectedID.Set(items[0].ID)
	}
	return app
}

func TestActivityDetailRendersMarkdownAndDuration(t *testing.T) {
	item := logs.TaskLog{
		ID:          "log-1",
		TaskID:      "task-1",
		Status:      logs.StatusSuccess,
		StartedAt:   time.Now().UnixMilli(),
		DurationMs:  2400,
		UserMessage: "Summarize the notes",
		ReplyText:   "**bold reply** and `code`",
		Source:      "telegram",
		Provider:    "ypsx",
		Model:       "deepseek",
		Usage:       logs.TokenUsageLog{Total: 1234},
	}
	app := seededActivityApp(t, []logs.TaskLog{item})
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("bold reply") || tester.HasText("**bold reply**") {
		t.Fatalf("reply was not rendered as Markdown: %v", tester.Texts())
	}
	if !tester.HasText("Duration 2.4s") {
		t.Fatalf("task duration missing from detail header: %v", tester.Texts())
	}
	if !tester.HasText("2.4s") {
		t.Fatalf("task duration missing from task list: %v", tester.Texts())
	}
	if !tester.HasText("1.2K tokens") {
		t.Fatalf("token count was not human-readable: %v", tester.Texts())
	}
}

func TestActivityDetailStartsAtTop(t *testing.T) {
	longPrompt := "A short question " + strings.Repeat("that stays in the detail header only ", 5)
	item := logs.TaskLog{
		ID:          "log-1",
		Status:      logs.StatusSuccess,
		UserMessage: longPrompt,
		ReplyText:   "ok",
	}
	app := seededActivityApp(t, []logs.TaskLog{item})
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	list, ok := tester.AccessByRole(ui.RoleList, "Task runs")
	if !ok {
		t.Fatal("task list not found")
	}
	title, ok := tester.Find(strings.TrimSpace(longPrompt))
	if !ok {
		t.Fatalf("detail title not found: %v", tester.Texts())
	}
	if gap := title.Y - list.Bounds.Y; gap < 0 || gap > 140 {
		t.Fatalf("detail content is not top-aligned: title Y=%.1f list top Y=%.1f gap=%.1f",
			title.Y, list.Bounds.Y, gap)
	}
}

func TestActivitySelectionSwitchesDetailByClick(t *testing.T) {
	first := logs.TaskLog{ID: "log-1", Status: logs.StatusSuccess, UserMessage: "First question", ReplyText: "first reply"}
	second := logs.TaskLog{ID: "log-2", Status: logs.StatusSuccess, UserMessage: "Second question", ReplyText: "second reply"}
	app := seededActivityApp(t, []logs.TaskLog{second, first})
	app.activitySelectedID.Set(first.ID)
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("first reply") {
		t.Fatalf("first reply missing: %v", tester.Texts())
	}
	if err := tester.Click("Second question"); err != nil {
		t.Fatalf("clicking second task: %v", err)
	}
	tester.Frame()
	if got := app.activitySelectedID.Peek(); got != second.ID {
		t.Fatalf("selected id after click = %q, want %q", got, second.ID)
	}
	if !tester.HasText("second reply") {
		t.Fatalf("detail did not switch to the second task: %v", tester.Texts())
	}
}

func TestActivityToolsTabExpandsPrettyJSON(t *testing.T) {
	item := logs.TaskLog{
		ID:        "log-1",
		Status:    logs.StatusSuccess,
		ReplyText: "done",
		Tools: []logs.ToolCallLog{{
			ID:          "call-1",
			Name:        "read",
			Arguments:   json.RawMessage(`{"path":"notes/today.md"}`),
			ResultText:  "file contents here",
			StartedAt:   time.Now().UnixMilli(),
			DurationMs:  120,
			ResultChars: intPtr(100),
		}},
	}
	app := seededActivityApp(t, []logs.TaskLog{item})
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if err := tester.Click("Tools (1)"); err != nil {
		t.Fatalf("clicking Tools tab: %v", err)
	}
	tester.Frame()
	if !tester.HasText("read") {
		t.Fatalf("tool row missing: %v", tester.Texts())
	}
	if tester.HasText("file contents here") {
		t.Fatalf("tool result showed before expanding: %v", tester.Texts())
	}
	if err := tester.Click("read"); err != nil {
		t.Fatalf("expanding tool row: %v", err)
	}
	tester.Frame()
	tester.Advance(250 * time.Millisecond)
	if !tester.HasText("file contents here") {
		t.Fatalf("tool result missing after expanding: %v", tester.Texts())
	}
	if !tester.HasText("notes/today.md") {
		t.Fatalf("tool arguments missing after expanding: %v", tester.Texts())
	}
}

func TestActivityRawTabShowsPrettyJSON(t *testing.T) {
	item := logs.TaskLog{ID: "log-1", TaskID: "task-1", Status: logs.StatusSuccess, UserMessage: "hello", ReplyText: "world"}
	app := seededActivityApp(t, []logs.TaskLog{item})
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if err := tester.Click("Raw"); err != nil {
		t.Fatalf("clicking Raw tab: %v", err)
	}
	tester.Frame()
	if !tester.HasText("taskId") || !tester.HasText("task-1") {
		t.Fatalf("pretty JSON missing from Raw tab: %v", tester.Texts())
	}
}

func TestActivitySummaryUsesHumanReadableCounts(t *testing.T) {
	app := seededActivityApp(t, nil)
	t.Cleanup(app.cancel)
	app.activitySummary.Set(logs.TaskSummary{
		TotalTasks:    1234,
		Token:         logs.SummaryToken{Total: 99434545},
		AvgDurationMs: 12400,
	})
	app.activityUsage.Set(logs.DiskUsageReport{TotalBytes: 1536})
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	for _, want := range []string{"94.8M", "1.2K", "1.5 KB", "12.4s"} {
		if !tester.HasText(want) {
			t.Errorf("summary missing human-readable %q: %v", want, tester.Texts())
		}
	}
	if tester.HasText("99434545") || tester.HasText("99434545 tokens") {
		t.Fatalf("raw token count leaked into summary: %v", tester.Texts())
	}
}

func TestActivityFormatters(t *testing.T) {
	if got := formatCompact(0); got != "0" {
		t.Errorf("formatCompact(0) = %q, want 0", got)
	}
	if got := formatCompact(99434545); got != "94.8M" {
		t.Errorf("formatCompact(99434545) = %q, want 94.8M", got)
	}
	if got := formatCompact(1234); got != "1.2K" {
		t.Errorf("formatCompact(1234) = %q, want 1.2K", got)
	}
	if got := formatExactCount(99434545); got != "99,434,545" {
		t.Errorf("formatExactCount = %q, want 99,434,545", got)
	}
	if got := formatExactCount(999); got != "999" {
		t.Errorf("formatExactCount(999) = %q, want 999", got)
	}
	if got := durationOrDash(0); got != "—" {
		t.Errorf("durationOrDash(0) = %q, want —", got)
	}
	if got := durationOrDash(12400); got != "12.4s" {
		t.Errorf("durationOrDash(12400) = %q, want 12.4s", got)
	}
	if got := statusLabel(logs.StatusValidationFailed); got != "Validation failed" {
		t.Errorf("statusLabel = %q, want Validation failed", got)
	}
}

func TestPrettyJSONAndFence(t *testing.T) {
	pretty := prettyJSONBytes(json.RawMessage(`{"b":1,"a":[2,3]}`))
	want := "{\n  \"b\": 1,\n  \"a\": [\n    2,\n    3\n  ]\n}"
	if pretty != want {
		t.Fatalf("prettyJSONBytes = %q, want %q", pretty, want)
	}
	fence := fencedCodeBlock("json", "```inside```")
	if !strings.HasPrefix(fence, "````json\n") || !strings.HasSuffix(fence, "\n````") {
		t.Fatalf("fence did not grow past inner backticks: %q", fence)
	}
}

func TestToolSummaryPicksUsefulHint(t *testing.T) {
	tool := logs.ToolCallLog{Arguments: json.RawMessage(`{"path":"notes/today.md","content":"x"}`)}
	if got := toolSummary(tool); got != "notes/today.md" {
		t.Fatalf("toolSummary = %q, want path", got)
	}
	tool = logs.ToolCallLog{Arguments: json.RawMessage(`{"nested":{"x":1}}`)}
	if got := toolSummary(tool); !strings.Contains(got, "nested") {
		t.Fatalf("toolSummary fallback = %q", got)
	}
}

func TestActivityTabsRenderWithoutUntrackedReads(t *testing.T) {
	okFlag := false
	now := time.Now().UnixMilli()
	rich := logs.TaskLog{
		ID:          "log-1",
		TaskID:      "task-1",
		Phase:       logs.PhaseSelfHeal,
		Source:      "telegram",
		Provider:    "ypsx",
		Model:       "deepseek",
		Projects:    []string{"notes"},
		Status:      logs.StatusValidationFailed,
		StartedAt:   now,
		EndedAt:     now + 65000,
		DurationMs:  65000,
		UserMessage: "Rich task",
		ReplyText:   "**rich reply**",
		Images:      []string{"notes/a.png"},
		Mutated:     true,
		StopReason:  "end_turn",
		ExecutionOK: &okFlag,
		Tools: []logs.ToolCallLog{
			{ID: "call-1", Name: "read", Arguments: json.RawMessage(`{"path":"notes/a.md"}`), ResultText: "read result", DurationMs: 400},
			{ID: "call-2", Name: "edit", Arguments: json.RawMessage(`{"path":"notes/a.md"}`), ResultText: "edit failed", IsError: true, DurationMs: 1200, Details: json.RawMessage(`{"bytes":12}`)},
		},
		Conversation: []logs.ConversationEntry{
			{Role: "user", Timestamp: now, Text: stringPtr("hi")},
			{Role: "assistant", Timestamp: now + 10, Text: stringPtr("**working**"), Thinking: "some thought"},
			{Role: "tool", Timestamp: now + 20, Text: stringPtr("tool out"), ToolName: "read"},
		},
		Calls: []logs.CallUsage{
			{Timestamp: now, StopReason: "tool_use", Input: 1200, Output: 300, CacheRead: 400, Total: 1900},
		},
		Usage:        logs.TokenUsageLog{Input: 1200, Output: 300, CacheRead: 400, Total: 1900},
		SystemPrompt: "# Prompt\n\n**rule**",
		ModelCache:   logs.ModelCacheStats{Queries: 4, Hits: 2, HitRate: 0.5},
		Routing: &logs.RoutingInfo{
			Candidates: []string{"notes", "vocab"},
			Decision:   stringPtr("notes"),
			Usage:      logs.TokenUsageLog{Total: 200},
			Prompt:     "route prompt text",
		},
	}
	second := logs.TaskLog{ID: "log-2", Status: logs.StatusSuccess, UserMessage: "Second task", ReplyText: "second reply"}
	app := seededActivityApp(t, []logs.TaskLog{rich, second})
	t.Cleanup(app.cancel)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("activity reply tab has untracked reads: %v", untracked)
	}
	if !tester.HasText("Success") && !tester.HasText("Validation failed") {
		t.Fatalf("status missing: %v", tester.Texts())
	}
	if err := tester.Click("Tools (2)"); err != nil {
		t.Fatalf("clicking Tools tab: %v", err)
	}
	tester.Frame()
	if !tester.HasText("edit failed") {
		t.Fatalf("error tool should open by default: %v", tester.Texts())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("activity tools tab has untracked reads: %v", untracked)
	}
	if err := tester.Click("Trace (3)"); err != nil {
		t.Fatalf("clicking Trace tab: %v", err)
	}
	tester.Frame()
	for _, want := range []string{"Conversation", "Thinking", "Calls", "Routing", "System prompt", "Details"} {
		if !tester.HasText(want) {
			t.Errorf("trace tab missing %q: %v", want, tester.Texts())
		}
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("activity trace tab has untracked reads: %v", untracked)
	}
	// Switching the selected task returns to the Reply tab.
	app.activitySelectedID.Set(second.ID)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("second reply") {
		t.Fatalf("selection switch did not show the Reply tab of the other task: %v", tester.Texts())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("activity after switching has untracked reads: %v", untracked)
	}
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == "" {
			t.Errorf("activity button at %v has no accessible name", info.Bounds)
		}
		if info.Role == ui.RoleTextField && info.Name == "" {
			t.Errorf("activity text field at %v has no accessible name", info.Bounds)
		}
	}
}

func TestActivityFilterQueriesBackendAndFallsBackSelection(t *testing.T) {
	first := logs.TaskLog{ID: "log-1", Status: logs.StatusSuccess, UserMessage: "needle task", ReplyText: "found"}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/activity/logs":
			if got := r.URL.Query().Get("q"); got != "needle" {
				t.Errorf("log query q = %q, want needle", got)
			}
			if got := r.URL.Query().Get("summary"); got != "1" {
				t.Errorf("log query summary = %q, want 1", got)
			}
			_ = json.NewEncoder(w).Encode(logs.LogPage{Logs: []logs.TaskLog{logs.ListEntry(first)}, Total: 1})
		case "/v1/activity/logs/log-1":
			_ = json.NewEncoder(w).Encode(first)
		case "/v1/activity/summary":
			_ = json.NewEncoder(w).Encode(logs.TaskSummary{})
		case "/v1/activity/usage":
			_ = json.NewEncoder(w).Encode(logs.DiskUsageReport{})
		case "/v1/activity/health":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	app := seededActivityApp(t, []logs.TaskLog{{ID: "log-2", Status: logs.StatusSuccess, UserMessage: "other task"}})
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	app.activityQuery.Set("needle")
	done := make(chan func(), 1)
	app.uiPost = func(fn func()) { done <- fn }
	app.loadActivityAsync()
	if !app.activityLoading.Peek() {
		t.Fatal("activity refresh did not set loading")
	}
	select {
	case fn := <-done:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("activity load did not finish")
	}
	if app.activityLoading.Peek() {
		t.Fatal("activity refresh left loading set")
	}
	if got := app.activityError.Peek(); got != "" {
		t.Fatalf("activity error after success = %q, want empty", got)
	}
	if got := len(app.activityLogs.Peek()); got != 1 {
		t.Fatalf("logs after filter = %d, want 1", got)
	}
	if got := app.activitySelectedID.Peek(); got != first.ID {
		t.Fatalf("selection after filter = %q, want %q", got, first.ID)
	}
}

func TestActivityShowsLoadingProgressAndRefreshing(t *testing.T) {
	app := seededActivityApp(t, nil)
	t.Cleanup(app.cancel)
	app.activityLoading.Set(true)
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("Loading activity…") {
		t.Fatalf("initial loading copy missing: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Loading activity logs"); !ok {
		t.Fatalf("loading spinner missing: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Activity refresh progress"); !ok {
		t.Fatalf("refresh progress bar missing: %v", tester.Texts())
	}

	app = seededActivityApp(t, []logs.TaskLog{{
		ID: "log-1", Status: logs.StatusSuccess, UserMessage: "Existing task", ReplyText: "existing reply",
	}})
	t.Cleanup(app.cancel)
	app.activityLoading.Set(true)
	tester = ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("Refreshing…") {
		t.Fatalf("refreshing label missing: %v", tester.Texts())
	}
	if !tester.HasText("existing reply") {
		t.Fatalf("refresh hid the loaded data: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleProgress, "Loading activity logs"); ok {
		t.Fatalf("refresh replaced the loaded data with the empty loading state: %v", tester.Texts())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Fatalf("loading state has untracked reads: %v", untracked)
	}
}

func TestActivityErrorShowsRetryAndKeepsData(t *testing.T) {
	app := seededActivityApp(t, nil)
	t.Cleanup(app.cancel)
	app.activityError.Set("The backend did not respond in time. Check the connection, then try again.")
	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("The backend did not respond in time. Check the connection, then try again.") {
		t.Fatalf("timeout message missing: %v", tester.Texts())
	}
	if !tester.HasText("Task logs could not be loaded") {
		t.Fatalf("empty error state missing: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Retry"); !ok {
		t.Fatalf("Retry button missing: %v", tester.Texts())
	}

	app = seededActivityApp(t, []logs.TaskLog{{
		ID: "log-1", Status: logs.StatusSuccess, UserMessage: "Existing task", ReplyText: "existing reply",
	}})
	t.Cleanup(app.cancel)
	app.activityError.Set("Some activity data could not be loaded: boom")
	tester = ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("existing reply") {
		t.Fatalf("error hid previously loaded data: %v", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleButton, "Dismiss activity error"); !ok {
		t.Fatalf("dismiss button missing: %v", tester.Texts())
	}
}

func TestActivityListLoadsFullLogOnSelection(t *testing.T) {
	summary := logs.TaskLog{
		ID: "log-1", TaskID: "task-1", Status: logs.StatusSuccess,
		UserMessage: "summary question", Usage: logs.TokenUsageLog{Total: 100},
	}
	full := summary
	full.ReplyText = "**full reply**"
	full.Tools = []logs.ToolCallLog{{ID: "tool-1", Name: "read", Arguments: json.RawMessage(`{"path":"notes.md"}`)}}

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/activity/logs":
			if got := r.URL.Query().Get("summary"); got != "1" {
				t.Errorf("log list summary = %q, want 1", got)
			}
			_ = json.NewEncoder(w).Encode(logs.LogPage{Logs: []logs.TaskLog{logs.ListEntry(summary)}, Total: 1})
		case "/v1/activity/logs/log-1":
			_ = json.NewEncoder(w).Encode(full)
		case "/v1/activity/summary":
			_ = json.NewEncoder(w).Encode(logs.TaskSummary{})
		case "/v1/activity/usage":
			_ = json.NewEncoder(w).Encode(logs.DiskUsageReport{})
		case "/v1/activity/health":
			_ = json.NewEncoder(w).Encode(map[string]any{})
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	app := seededActivityApp(t, nil)
	t.Cleanup(app.cancel)
	app.client = desktopclient.NewClient(server.URL, "", server.Client())
	done := make(chan func(), 8)
	app.uiPost = func(fn func()) { done <- fn }
	app.loadActivityAsync()
	select {
	case fn := <-done:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("activity list load did not finish")
	}

	tester := ui.NewTester(app.activityView, 1180, 780)
	tester.Frame()
	if !tester.HasText("Loading task log…") {
		t.Fatalf("selected row did not show the full-log loading state: %v", tester.Texts())
	}
	if tester.HasText("full reply") {
		t.Fatal("summary list unexpectedly carried the full reply")
	}

	select {
	case fn := <-done:
		fn()
	case <-time.After(5 * time.Second):
		t.Fatal("detail log load did not finish")
	}
	tester.Frame()
	if !tester.HasText("full reply") {
		t.Fatalf("detail did not show the full reply: %v", tester.Texts())
	}
	if !tester.HasText("Tools (1)") {
		t.Fatalf("detail tabs were not rebuilt from the full log: %v", tester.Texts())
	}
	if untracked := tester.Untracked(); len(untracked) > 0 {
		t.Errorf("detail load left untracked reads: %v", untracked)
	}
}

func TestActivityLoadErrorMapsTimeout(t *testing.T) {
	msg := activityLoadError(context.DeadlineExceeded)
	if strings.Contains(msg, "context deadline exceeded") || !strings.Contains(msg, "did not respond in time") {
		t.Fatalf("timeout message = %q", msg)
	}
	msg = activityLoadError(errors.New("boom"))
	if !strings.Contains(msg, "Some activity data could not be loaded: boom") {
		t.Fatalf("generic message = %q", msg)
	}
}

func stringPtr(v string) *string { return &v }

func intPtr(v int) *int { return &v }
