package dispatch

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/agentrt/fake"
	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/paths"
	"github.com/crossoverJie/botler-agent/internal/runner"
)

func setupMemory(t *testing.T, maxTurns int) string {
	t.Helper()
	root := setup(t, maxTurns)
	cfg := config.C()
	cfg.MemoryDir = filepath.Join(t.TempDir(), "memory")
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner", "telegram:8": "owner"}
	cfg.MemoryStrictLog = false
	return root
}

func tgID() identity.Identity {
	return identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}
}

func accFor(id identity.Identity) memory.Access {
	return memory.Access{Identity: id, WriteAllowed: true}
}

func lastTaskLog(t *testing.T) logs.TaskLog {
	t.Helper()
	page := logs.QueryLogs(logs.LogQuery{})
	if page.Total == 0 {
		t.Fatal("no task log found")
	}
	return page.Logs[0]
}

func TestDispatchPureMemoryIntentCommitsAndIsRedactedInLogs(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"secret-fact"}]}`)}}},
		{Text: "已记住"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住我喜欢简洁回复", Options{Source: "telegram", Identity: id, ID: "tg:pure-mem"})
	if res.Status != logs.StatusSuccess || res.Text != "已记住" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if rt.CallCount() != 2 {
		t.Fatalf("pure memory route should run only the execution loop (tool + final reply), calls=%d", rt.CallCount())
	}
	req := rt.Calls[0]
	if strings.Contains(req.System, "你是路由助手") {
		t.Fatal("pure memory route must skip the routing LLM")
	}
	if !strings.Contains(req.System, "长期记忆") {
		t.Fatalf("memory instructions missing from system prompt")
	}
	if strings.Contains(req.System, "记账项目") {
		t.Fatalf("pure memory route must not include data project conventions")
	}
	if len(req.Tools) != 1 || req.Tools[0].Name != "memory" {
		t.Fatalf("pure memory route must expose only the memory tool: %+v", req.Tools)
	}
	if !strings.Contains(string(req.Tools[0].Schema), `"add"`) {
		t.Fatalf("pure memory route must expose write actions: %s", req.Tools[0].Schema)
	}

	// Committed after ExecutionOK=true.
	entries, err := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if err != nil || len(entries.Entries) != 1 || entries.Entries[0].Content != "secret-fact" {
		t.Fatalf("memory not committed: %+v err=%v", entries.Entries, err)
	}
	if memory.HasPending("tg:pure-mem") {
		t.Fatal("pending staging must be cleaned after commit")
	}

	// Task log: memory tool arguments/results and injected blocks are redacted.
	log := lastTaskLog(t)
	raw, _ := json.Marshal(log)
	if strings.Contains(string(raw), "secret-fact") {
		t.Fatalf("task log leaked memory content: %s", raw)
	}
	if log.ExecutionOK == nil || !*log.ExecutionOK || log.StopReason != agentrt.StopStop {
		t.Fatalf("execution audit fields wrong: %+v / %q", log.ExecutionOK, log.StopReason)
	}
	if log.Project != nil || len(log.Projects) != 1 || log.Projects[0] != "__memory__" {
		t.Fatalf("memory virtual project log fields = project:%v projects:%v", log.Project, log.Projects)
	}

	// Conversation history recorded under the isolated session key.
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	if len(turns) != 1 || turns[0].Assistant != "已记住" {
		t.Fatalf("conversation turn missing: %+v", turns)
	}
}

func TestDispatchNormalTaskInjectsMemoryButLogRedactsIt(t *testing.T) {
	root := setupMemory(t, 20)
	id := tgID()
	// Seed memory + project lessons.
	if _, err := memory.ApplyDirect(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "add", Content: "secret-pref"}}}); err != nil {
		t.Fatal(err)
	}
	projectsDir := filepath.Join(config.C().MemoryDir, "projects")
	if err := os.MkdirAll(projectsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectsDir, "cook.md"), []byte("secret-lesson"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = root

	rt := &fake.Runtime{Steps: []fake.Step{{Text: "done"}}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "读一下", Options{Source: "telegram", Identity: id, ID: "tg:normal-mem"})
	if res.Status != logs.StatusSuccess || res.Text != "done" {
		t.Fatalf("unexpected result: %+v", res)
	}
	req := rt.Calls[0]
	if !strings.Contains(req.System, "secret-pref") || !strings.Contains(req.System, "secret-lesson") {
		t.Fatalf("memory/project-lessons injection missing")
	}
	var memSchema string
	hasMemoryTool := false
	for _, tool := range req.Tools {
		if tool.Name == "memory" {
			hasMemoryTool = true
			memSchema = string(tool.Schema)
		}
	}
	if !hasMemoryTool {
		t.Fatal("ordinary data task should expose read-only memory tool")
	}
	if strings.Contains(memSchema, `"add"`) {
		t.Fatalf("ordinary task memory tool must be read-only: %s", memSchema)
	}
	log := lastTaskLog(t)
	if strings.Contains(log.SystemPrompt, "secret-pref") || strings.Contains(log.SystemPrompt, "secret-lesson") {
		t.Fatalf("log system prompt leaked injected blocks: %s", log.SystemPrompt)
	}
	if !strings.Contains(log.SystemPrompt, "[memory-context redacted]") || !strings.Contains(log.SystemPrompt, "[project-lessons redacted]") {
		t.Fatalf("expected redaction placeholders: %s", log.SystemPrompt)
	}
}

func TestDispatchNormalTaskRejectsUngatedMemoryWrite(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"should-not-save"}]}`)}}},
		{Text: "done"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "读一下", Options{Source: "telegram", Identity: id, ID: "tg:ungated"})
	if res.Status != logs.StatusSuccess {
		t.Fatalf("unexpected status: %+v", res)
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 0 {
		t.Fatalf("ungated write leaked: %+v", entries.Entries)
	}
	// The model saw a tool error for the rejected call.
	if !strings.Contains(rt.Calls[0].System, "长期记忆") {
		t.Fatal("memory instructions should still be present")
	}
}

func TestDispatchMixedMemoryIntentCommitsAfterValidation(t *testing.T) {
	root := setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{
			{ID: "c1", Name: "memory", Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"用户喜欢简洁"}]}`)},
			{ID: "c2", Name: "write", Arguments: json.RawMessage(`{"path":"cook/a.json","content":{"x":1}}`)},
		}},
		{Text: "done"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住我喜欢简洁，顺便记一笔账", Options{Source: "telegram", Identity: id, ID: "tg:mixed"})
	if res.Status != logs.StatusSuccess || res.Text != "done" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if _, err := os.Stat(filepath.Join(root, "cook", "a.json")); err != nil {
		t.Fatalf("data write missing: %v", err)
	}
	entries, err := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if err != nil || len(entries.Entries) != 1 || entries.Entries[0].Content != "用户喜欢简洁" {
		t.Fatalf("mixed memory not committed: %+v err=%v", entries.Entries, err)
	}
	// memory tool in this request had write actions
	memTool := findTool(rt.Calls[0].Tools, "memory")
	if memTool == nil || !strings.Contains(string(memTool.Schema), `"add"`) {
		t.Fatalf("mixed task must expose writable memory tool: %+v", memTool)
	}
}

func findTool(tools []agentrt.ToolDef, name string) *agentrt.ToolDef {
	for i := range tools {
		if tools[i].Name == name {
			return &tools[i]
		}
	}
	return nil
}

func TestDispatchDiscardsStagedMemoryOnExecutionError(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"bad-fact"}]}`)}}},
		{StopReason: agentrt.StopError, ErrorMessage: "boom"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住 bad-fact", Options{Source: "telegram", Identity: id, ID: "tg:fail-mem"})
	if !strings.Contains(res.Text, "未保存") || !strings.Contains(res.Text, "Task did not complete successfully") {
		t.Fatalf("expected failure plus correction, got %q", res.Text)
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 0 {
		t.Fatalf("failed task committed memory: %+v", entries.Entries)
	}
	if memory.HasPending("tg:fail-mem") {
		t.Fatal("pending staging must be discarded")
	}
}

func TestDispatchDiscardsStagedMemoryOnValidationFailureAndSelfHealHasNoMemoryTool(t *testing.T) {
	root := setupMemory(t, 20)
	if err := os.WriteFile(filepath.Join(root, "cook", "data.json"), []byte(`{"ok":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{
			{ID: "c1", Name: "memory", Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"bad-fact"}]}`)},
			{ID: "c2", Name: "edit", Arguments: json.RawMessage(`{"path":"cook/data.json","oldText":":true","newText":":oops"}`)},
		}},
		{Text: "done"},
		{Text: "cannot fix"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住 bad-fact，然后记一笔账", Options{Source: "telegram", Identity: id, ID: "tg:val-fail"})
	if res.Status != logs.StatusValidationFailed {
		t.Fatalf("status = %q", res.Status)
	}
	if !strings.Contains(res.Text, "Could not save safely") || !strings.Contains(res.Text, "未保存") {
		t.Fatalf("expected validation failure + correction: %q", res.Text)
	}
	if len(rt.Calls) < 3 {
		t.Fatalf("expected execute loop + self-heal calls, got %d", len(rt.Calls))
	}
	healReq := rt.Calls[len(rt.Calls)-1]
	if findTool(healReq.Tools, "memory") != nil {
		t.Fatalf("self-heal must not expose the memory tool: %+v", healReq.Tools)
	}
	if strings.Contains(healReq.System, "<memory-context>") {
		t.Fatal("self-heal must not inject memory blocks")
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 0 {
		t.Fatalf("validation failure committed memory: %+v", entries.Entries)
	}
	if memory.HasPending("tg:val-fail") {
		t.Fatal("pending staging must be discarded after validation failure")
	}
}

func TestDispatchMemoryCommandIsDeterministicAndMinimalLogged(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{{Text: "should not be called"}}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "/memory add 秘密内容", Options{Source: "telegram", Identity: id, ID: "tg:cmd"})
	if rt.CallCount() != 0 {
		t.Fatalf("/memory must not call the model, calls=%d", rt.CallCount())
	}
	if res.Status != logs.StatusSuccess || !strings.Contains(res.Text, "已保存记忆") {
		t.Fatalf("unexpected command result: %+v", res)
	}
	log := lastTaskLog(t)
	raw, _ := json.Marshal(log)
	if strings.Contains(string(raw), "秘密内容") {
		t.Fatalf("/memory task log leaked entry content: %s", raw)
	}
	if log.UserMessage != "/memory" || log.ReplyText != "" {
		t.Fatalf("command log should be minimal: user=%q reply=%q", log.UserMessage, log.ReplyText)
	}
	if len(log.Tools) != 1 || log.Tools[0].Name != "memory" || !strings.Contains(string(log.Tools[0].Arguments), `"subcommand":"add"`) {
		t.Fatalf("command metadata missing: %+v", log.Tools)
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 1 || entries.Entries[0].Content != "秘密内容" {
		t.Fatalf("command did not persist memory: %+v", entries.Entries)
	}
}

func TestDispatchProposalCommandsDoNotLogCandidateContent(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{{Text: "should not be called"}}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	p, err := memory.SubmitProjectLessonProposal("cook", "候选经验秘密内容\n", "敏感理由")
	if err != nil {
		t.Fatalf("submit lesson: %v", err)
	}
	for _, msg := range []string{"/memory pending", "/memory show " + p.ID} {
		res := Dispatch(context.Background(), msg, Options{Source: "telegram", Identity: id, ID: "tg:prop:" + p.ID + msg})
		if res.Status != logs.StatusSuccess {
			t.Fatalf("%s failed: %+v", msg, res)
		}
		log := lastTaskLog(t)
		raw, _ := json.Marshal(log)
		for _, secret := range []string{"候选经验秘密内容", "敏感理由"} {
			if strings.Contains(string(raw), secret) {
				t.Fatalf("%s task log leaked %q: %s", msg, secret, raw)
			}
		}
	}
	if rt.CallCount() != 0 {
		t.Fatalf("proposal commands must not call the model, calls=%d", rt.CallCount())
	}
}

func TestDispatchStrictLogRedactsMemoryIntentTask(t *testing.T) {
	setupMemory(t, 20)
	config.C().MemoryStrictLog = true
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"工具秘密"}]}`)}}},
		{Text: "已记住"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住这个秘密", Options{Source: "telegram", Identity: id, ID: "tg:strict"})
	if res.Status != logs.StatusSuccess {
		t.Fatalf("unexpected result: %+v", res)
	}
	log := lastTaskLog(t)
	raw, _ := json.Marshal(log)
	for _, secret := range []string{"记住这个秘密", "已记住", "工具秘密"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("strict log leaked %q: %s", secret, raw)
		}
	}
	if log.UserMessage != "" || log.ReplyText != "" || len(log.Conversation) != 0 {
		t.Fatalf("strict log should drop body fields: %+v", log)
	}
	if len(log.Tools) != 1 || log.Tools[0].Name != "memory" {
		t.Fatalf("strict log should keep tool names: %+v", log.Tools)
	}
}

func TestDispatchSessionIsolationByIdentity(t *testing.T) {
	setupMemory(t, 20)
	runner.SetRuntimeForTest(&fake.Runtime{Steps: []fake.Step{{Text: "ok"}}})
	dm1 := identity.Identity{Channel: "telegram", ConversationID: "1", PrincipalID: "7"}
	dm2 := identity.Identity{Channel: "telegram", ConversationID: "2", PrincipalID: "8"}
	group := identity.Identity{Channel: "telegram", ConversationID: "1", PrincipalID: "7", IsGroup: true}
	Dispatch(context.Background(), "first", Options{Source: "telegram", Identity: dm1, ID: "iso:1"})
	Dispatch(context.Background(), "second", Options{Source: "telegram", Identity: dm2, ID: "iso:2"})
	Dispatch(context.Background(), "group", Options{Source: "telegram", Identity: group, ID: "iso:3"})
	if turns := conversation.LoadRecentTurns("telegram:dm:1", 5); len(turns) != 1 || turns[0].User != "first" {
		t.Fatalf("dm1 history = %+v", turns)
	}
	if turns := conversation.LoadRecentTurns("telegram:dm:2", 5); len(turns) != 1 || turns[0].User != "second" {
		t.Fatalf("dm2 history = %+v", turns)
	}
	if turns := conversation.LoadRecentTurns("telegram:group:1", 5); len(turns) != 1 || turns[0].User != "group" {
		t.Fatalf("group history = %+v", turns)
	}
}

func TestDispatchCleansEchoedMemoryBlockFromReply(t *testing.T) {
	setupMemory(t, 20)
	id := tgID()
	if _, err := memory.ApplyDirect(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "add", Content: "secret-pref"}}}); err != nil {
		t.Fatal(err)
	}
	rt := &fake.Runtime{Steps: []fake.Step{{Text: "答案\n<memory-context>secret-pref</memory-context>\n结束"}}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "读一下", Options{Source: "telegram", Identity: id, ID: "tg:echo"})
	if strings.Contains(res.Text, "memory-context") || strings.Contains(res.Text, "secret-pref") {
		t.Fatalf("echoed block not stripped: %q", res.Text)
	}
	if !strings.Contains(res.Text, "答案") || !strings.Contains(res.Text, "结束") {
		t.Fatalf("normal reply text lost: %q", res.Text)
	}
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	if len(turns) != 1 || strings.Contains(turns[0].Assistant, "secret-pref") {
		t.Fatalf("echo stored in conversation history: %+v", turns)
	}
}

func TestDispatchCleansEchoedConversationSummaryFromReply(t *testing.T) {
	setupMemory(t, 20)
	id := tgID()
	rt := &fake.Runtime{Steps: []fake.Step{{Text: "答案\n<conversation-summary>old-summary</conversation-summary>\n结束"}}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "继续", Options{Source: "telegram", Identity: id, ID: "tg:summary-echo"})
	if strings.Contains(res.Text, "conversation-summary") || strings.Contains(res.Text, "old-summary") {
		t.Fatalf("echoed summary block not stripped: %q", res.Text)
	}
	if !strings.Contains(res.Text, "答案") || !strings.Contains(res.Text, "结束") {
		t.Fatalf("normal reply text lost: %q", res.Text)
	}
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	if len(turns) != 1 || strings.Contains(turns[0].Assistant, "old-summary") {
		t.Fatalf("summary echo stored in conversation history: %+v", turns)
	}
}

func TestDispatchPureMemoryWorksWithoutDataProjects(t *testing.T) {
	root := t.TempDir()
	config.Set(&config.Config{
		DataRoot:                 root,
		Provider:                 "custom",
		Model:                    "test-model",
		LogDir:                   filepath.Join(t.TempDir(), "task-logs"),
		ConversationDir:          filepath.Join(t.TempDir(), "conversations"),
		ConversationContextOn:    true,
		ConversationContextTurns: 5,
		ConversationTurnMaxChars: 4000,
		ConversationContextMax:   12000,
		MaxToolTurns:             20,
		MemoryDir:                filepath.Join(t.TempDir(), "memory"),
	})
	paths.ResetCache()
	t.Cleanup(paths.ResetCache)
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"用户喜欢茶"}]}`)}}},
		{Text: "ok"},
	}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住我喜欢茶", Options{Source: "telegram", Identity: id, ID: "tg:no-projects"})
	if res.Status != logs.StatusSuccess || res.Text != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 1 {
		t.Fatalf("memory not saved without data projects: %+v", entries.Entries)
	}
}

func TestDispatchMemoryRequestWithImageIsNotSwallowed(t *testing.T) {
	setupMemory(t, 20)
	rt := &fake.Runtime{Steps: []fake.Step{{Text: "done"}}}
	runner.SetRuntimeForTest(rt)
	id := tgID()
	res := Dispatch(context.Background(), "记住我住在上海", Options{
		Source:        "telegram",
		Identity:      id,
		ID:            "tg:image-mem",
		InboundImages: []agentrt.InboundImage{{Data: []byte("fake-image"), MimeType: "image/png"}},
	})
	if res.Status != logs.StatusSuccess {
		t.Fatalf("unexpected result: %+v", res)
	}
	req := rt.Calls[0]
	if strings.Contains(req.System, "__memory__/（长期记忆管理）") {
		t.Fatal("image-bearing memory request must not short-circuit to __memory__")
	}
	if !strings.Contains(req.System, "记账项目") {
		t.Fatal("image-bearing request should route to the data project")
	}
	memTool := findTool(req.Tools, "memory")
	if memTool == nil || !strings.Contains(string(memTool.Schema), `"add"`) {
		t.Fatal("mixed image memory request should expose writable memory tool")
	}
	matches, _ := filepath.Glob(filepath.Join(config.C().DataRoot, "cook", "photos", "*"))
	if len(matches) != 1 {
		t.Fatalf("inbound image was swallowed: %v", matches)
	}
	log := lastTaskLog(t)
	if len(log.Projects) != 1 || log.Projects[0] != "cook" {
		t.Fatalf("expected cook project, got %v", log.Projects)
	}
}

func TestDispatchRoutingLLMMemoryCandidateAndRouteBlockRedaction(t *testing.T) {
	root := setupMemory(t, 20)
	if err := os.MkdirAll(filepath.Join(root, "vocab"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "vocab", "AGENTS.md"), []byte("# vocab\n单词\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	id := tgID()
	if _, err := memory.ApplyDirect(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "add", Content: "secret-route-pref"}}}); err != nil {
		t.Fatal(err)
	}
	rt := &fake.Runtime{Steps: []fake.Step{
		{Text: `{"projects":["__memory__"],"attachmentProject":null}`},
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"route-chosen fact"}]}`)}}},
		{Text: "ok"},
	}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "帮我存一下偏好", Options{Source: "telegram", Identity: id, ID: "tg:route-mem"})
	if res.Status != logs.StatusSuccess || res.Text != "ok" {
		t.Fatalf("unexpected result: %+v", res)
	}
	routeReq := rt.Calls[0]
	if !strings.Contains(routeReq.System, "__memory__") || !strings.Contains(routeReq.System, "secret-route-pref") {
		t.Fatalf("routing prompt missing memory candidate or route block: %s", routeReq.System)
	}
	log := lastTaskLog(t)
	if log.Routing == nil {
		t.Fatal("routing info missing")
	}
	if strings.Contains(log.Routing.Prompt, "secret-route-pref") || !strings.Contains(log.Routing.Prompt, "[memory-context redacted]") {
		t.Fatalf("routing prompt log leaked memory block: %s", log.Routing.Prompt)
	}
	entries, _ := memory.Query(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 2 {
		t.Fatalf("__memory__ route chosen by LLM should commit write: %+v", entries.Entries)
	}
}

func TestDispatchGroupChatMemoryIsReadOnlyByDefault(t *testing.T) {
	setupMemory(t, 20)
	group := identity.Identity{Channel: "telegram", ConversationID: "-100", PrincipalID: "7", IsGroup: true}
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"personal","project":"","operations":[{"action":"add","content":"group fact"}]}`)}}},
		{Text: "无法保存"},
	}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "记住群里的规则", Options{Source: "telegram", Identity: group, ID: "tg:group-mem"})
	if res.Status != logs.StatusSuccess {
		t.Fatalf("unexpected result: %+v", res)
	}
	entries, _ := memory.Query(accFor(group), memory.ToolArgs{Scope: "personal", Project: strP(""), Operations: []memory.Operation{{Action: "list"}}})
	if len(entries.Entries) != 0 {
		t.Fatalf("group memory write must be denied by default: %+v", entries.Entries)
	}
}

func strP(s string) *string { return &s }

func TestDispatchToolCapFallbackDoesNotLeakMemoryContent(t *testing.T) {
	setupMemory(t, 1)
	id := tgID()
	if _, err := memory.ApplyDirect(accFor(id), memory.ToolArgs{Scope: "global", Operations: []memory.Operation{{Action: "add", Content: "secret-toolcap"}}}); err != nil {
		t.Fatal(err)
	}
	rt := &fake.Runtime{Steps: []fake.Step{
		{ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory",
			Arguments: json.RawMessage(`{"scope":"global","operations":[{"action":"list"}]}`)}}},
	}}
	runner.SetRuntimeForTest(rt)
	res := Dispatch(context.Background(), "读一下", Options{Source: "telegram", Identity: id, ID: "tg:toolcap"})
	if !strings.Contains(res.Text, "Reached the tool-call limit") {
		t.Fatalf("expected tool-cap fallback, got %q", res.Text)
	}
	if strings.Contains(res.Text, "secret-toolcap") {
		t.Fatalf("tool-cap fallback leaked memory content: %q", res.Text)
	}
	if !strings.Contains(res.Text, "[memory tool output redacted]") {
		t.Fatalf("expected redacted marker: %q", res.Text)
	}
	turns := conversation.LoadRecentTurns(id.SessionKey(), 5)
	for _, turn := range turns {
		if strings.Contains(turn.Assistant, "secret-toolcap") {
			t.Fatalf("conversation history leaked memory content: %+v", turns)
		}
	}
	log := lastTaskLog(t)
	raw, _ := json.Marshal(log)
	if strings.Contains(string(raw), "secret-toolcap") {
		t.Fatalf("task log leaked memory content: %s", raw)
	}
}
