package logs

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
)

func TestCollectRedactsMemoryInjectedBlocksAndToolPayloads(t *testing.T) {
	args := json.RawMessage(`{"scope":"global","operations":[{"action":"add","content":"secret-fact"}]}`)
	log := CollectTaskLog(CollectInput{
		ID: "1", TaskID: "1", Phase: PhaseExecute, Source: "telegram",
		SystemPrompt: "base\n<conversation-summary>\nsecret summary\n</conversation-summary>\n<memory-context>\nsecret memory\n</memory-context>\n<project-lessons>\nsecret lesson\n</project-lessons>\n<history-context>\nsecret history\n</history-context>\ntail",
		Messages: []agentrt.Message{
			{Role: agentrt.RoleUser, Timestamp: 1, Parts: []agentrt.Part{{Type: agentrt.PartText, Text: "remember"}}},
			{Role: agentrt.RoleAssistant, Timestamp: 2, StopReason: agentrt.StopStop,
				ToolCalls: []agentrt.ToolCall{{ID: "c1", Name: "memory", Arguments: args}}},
			{Role: agentrt.RoleTool, Timestamp: 3, ToolCallID: "c1", ToolName: "memory",
				Parts:   []agentrt.Part{{Type: agentrt.PartText, Text: "Staged secret-fact output"}},
				Details: json.RawMessage(`{"secret":"secret-fact"}`)},
			{Role: agentrt.RoleAssistant, Timestamp: 4, StopReason: agentrt.StopStop,
				Parts: []agentrt.Part{{Type: agentrt.PartText, Text: "done"}}},
		},
		RoutingCandidates: []string{"cook"}, RoutingPrompt: "route <conversation-summary>secret route</conversation-summary>",
	})
	raw, _ := json.Marshal(log)
	text := string(raw)
	for _, secret := range []string{"secret-fact", "secret summary", "secret memory", "secret lesson", "secret history", "secret route", "Staged secret"} {
		if strings.Contains(text, secret) {
			t.Fatalf("task log leaked %q: %s", secret, text)
		}
	}
	if !strings.Contains(log.SystemPrompt, memoryContextPlaceholder) || !strings.Contains(log.SystemPrompt, projectLessonsPlaceholder) ||
		!strings.Contains(log.SystemPrompt, conversationSummaryPlaceholder) || !strings.Contains(log.SystemPrompt, historyContextPlaceholder) {
		t.Fatalf("expected placeholders in system prompt: %q", log.SystemPrompt)
	}
	if log.Routing == nil || !strings.Contains(log.Routing.Prompt, conversationSummaryPlaceholder) {
		t.Fatalf("routing prompt not redacted: %+v", log.Routing)
	}
	if len(log.Tools) != 1 || log.Tools[0].Name != "memory" {
		t.Fatalf("memory tool entry missing: %+v", log.Tools)
	}
	var got map[string]any
	if err := json.Unmarshal(log.Tools[0].Arguments, &got); err != nil {
		t.Fatalf("arguments invalid json: %s", log.Tools[0].Arguments)
	}
	if got["scope"] != "global" {
		t.Fatalf("scope lost: %v", got)
	}
	if strings.Contains(string(log.Tools[0].Arguments), "secret") || log.Tools[0].ResultText != memoryResultPlaceholder || len(log.Tools[0].Details) != 0 {
		t.Fatalf("memory tool payload not redacted: %+v", log.Tools[0])
	}
	found := false
	for _, c := range log.Conversation {
		if c.Role == "toolResult" {
			found = true
			if c.Text == nil || *c.Text != memoryResultPlaceholder {
				t.Fatalf("conversation toolResult not redacted: %+v", c)
			}
		}
	}
	if !found {
		t.Fatal("toolResult conversation entry missing")
	}
}

func TestRedactForStrictLog(t *testing.T) {
	ok := true
	l := &TaskLog{
		TaskID: "t1", Status: StatusSuccess, UserMessage: "secret user", ReplyText: "secret reply",
		Conversation: []ConversationEntry{{Role: "user"}}, SystemPrompt: "secret prompt",
		Tools:   []ToolCallLog{{Name: "memory", Arguments: json.RawMessage(`{"x":1}`), ResultText: "r"}},
		Routing: &RoutingInfo{Prompt: "p"}, ExecutionOK: &ok,
	}
	RedactForStrictLog(l)
	raw, _ := json.Marshal(l)
	text := string(raw)
	for _, secret := range []string{"secret user", "secret reply", "secret prompt"} {
		if strings.Contains(text, secret) {
			t.Fatalf("strict log leaked %q: %s", secret, text)
		}
	}
	if l.Status != StatusSuccess || len(l.Tools) != 1 || l.Tools[0].Name != "memory" || l.Tools[0].ResultText != "" {
		t.Fatalf("metadata not preserved: %+v", l)
	}
	if l.ExecutionOK == nil || !*l.ExecutionOK {
		t.Fatal("executionOK must be preserved for audit")
	}
}
