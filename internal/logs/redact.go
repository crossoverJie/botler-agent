package logs

import (
	"encoding/json"
	"regexp"
)

const (
	memoryResultPlaceholder        = "[memory tool output redacted]"
	memoryContextPlaceholder       = "[memory-context redacted]"
	projectLessonsPlaceholder      = "[project-lessons redacted]"
	conversationSummaryPlaceholder = "[conversation-summary redacted]"
	historyContextPlaceholder      = "[history-context redacted]"
)

var (
	memoryContextRe    = regexp.MustCompile(`(?s)<memory-context>.*?</memory-context>`)
	lessonsRe          = regexp.MustCompile(`(?s)<project-lessons>.*?</project-lessons>`)
	summaryRe          = regexp.MustCompile(`(?s)<conversation-summary>.*?</conversation-summary>`)
	historyContextRe   = regexp.MustCompile(`(?s)<history-context>.*?</history-context>`)
	openMemoryContext  = regexp.MustCompile(`(?s)<memory-context>.*$`)
	openProjectLessons = regexp.MustCompile(`(?s)<project-lessons>.*$`)
	openSummary        = regexp.MustCompile(`(?s)<conversation-summary>.*$`)
	openHistoryContext = regexp.MustCompile(`(?s)<history-context>.*$`)
)

// stripInjectedForLog replaces injected memory/project-lessons blocks with placeholders before a
// task log can be persisted or exposed to the WebUI.
func stripInjectedForLog(s string) string {
	if s == "" {
		return ""
	}
	out := memoryContextRe.ReplaceAllString(s, memoryContextPlaceholder)
	out = lessonsRe.ReplaceAllString(out, projectLessonsPlaceholder)
	out = summaryRe.ReplaceAllString(out, conversationSummaryPlaceholder)
	out = historyContextRe.ReplaceAllString(out, historyContextPlaceholder)
	out = openMemoryContext.ReplaceAllString(out, memoryContextPlaceholder)
	out = openProjectLessons.ReplaceAllString(out, projectLessonsPlaceholder)
	out = openSummary.ReplaceAllString(out, conversationSummaryPlaceholder)
	out = openHistoryContext.ReplaceAllString(out, historyContextPlaceholder)
	return out
}

// sanitizeMemoryArguments keeps only scope/project/actions for a memory tool call; content, ids,
// versions, oldText and error echoes are dropped.
func sanitizeMemoryArguments(raw json.RawMessage) json.RawMessage {
	var in struct {
		Scope      string  `json:"scope"`
		Project    *string `json:"project"`
		Operations []struct {
			Action string `json:"action"`
		} `json:"operations"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return json.RawMessage(`{"redacted":true}`)
	}
	actions := make([]string, 0, len(in.Operations))
	for _, op := range in.Operations {
		actions = append(actions, op.Action)
	}
	out := map[string]any{"scope": in.Scope, "actions": actions}
	if in.Project != nil {
		out["project"] = *in.Project
	}
	body, err := json.Marshal(out)
	if err != nil {
		return json.RawMessage(`{"redacted":true}`)
	}
	return body
}

// RedactForStrictLog strips user-visible body text, conversation and tool payloads, keeping only
// status, tool names and counts (the optional MEMORY_STRICT_LOG mode for memory-intent tasks).
func RedactForStrictLog(l *TaskLog) {
	if l == nil {
		return
	}
	l.UserMessage = ""
	l.ReplyText = ""
	l.Conversation = []ConversationEntry{}
	l.SystemPrompt = ""
	l.Routing = nil
	for i := range l.Tools {
		l.Tools[i].Arguments = nil
		l.Tools[i].ResultText = ""
		l.Tools[i].Details = nil
		l.Tools[i].ResultChars = nil
		l.Tools[i].ResultTruncated = false
	}
}
