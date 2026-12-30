package scheduler

import (
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/conversation"
)

// TimelineSessionKey is the dedicated archive session holding scheduled task
// turns for the unified timeline. It is separate from every chat session so
// scheduler turns never enter a conversation's recent-turn context or its
// clear-conversation control, while conversation.TimelineBefore still merges
// them into the one timeline with source "scheduler".
const TimelineSessionKey = "scheduler:timeline"

// recordTimelineTurn appends the final outcome of one scheduled fire to the
// archive so the unified timeline (desktop) can show it after a refresh. It is
// a no-op when the conversation archive is disabled, and it records failed
// outcomes as well so failures stay visible for troubleshooting. Only the
// final attempt is recorded: retries return before reaching this call.
func recordTimelineTurn(s Schedule, res FireResult, text, taskID string, startedAt int64) {
	prompt := strings.TrimSpace(s.Message)
	if prompt == "" && s.Script != "" {
		prompt = "run " + s.Script
		if len(s.ScriptArgs) > 0 {
			prompt += " " + strings.Join(s.ScriptArgs, " ")
		}
	}
	assistant := strings.TrimSpace(text)
	if prompt == "" && assistant == "" && len(res.Images) == 0 {
		return
	}
	var project *string
	if p := strings.TrimSpace(s.Project); p != "" {
		project = &p
	}
	duration := time.Now().UnixMilli() - startedAt
	if duration < 0 {
		duration = 0
	}
	err := conversation.AppendTurnAtEpoch(TimelineSessionKey, conversation.Turn{
		TS:              startedAt,
		Project:         project,
		User:            prompt,
		Assistant:       assistant,
		AssistantImages: append([]string(nil), res.Images...),
		TaskID:          taskID,
		Source:          "scheduler",
		Status:          res.Status,
		DurationMs:      duration,
	}, 0, 0)
	if err != nil {
		warnf("%s record timeline failed: %v", s.ID, err)
	}
}
