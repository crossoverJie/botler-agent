package dispatch

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/logs"
	"github.com/crossoverJie/botler-agent/internal/memory"
	"github.com/crossoverJie/botler-agent/internal/safety"
)

func appendMemoryCorrection(reply, reason string) string {
	warning := "⚠️ 本轮记忆变更未保存：" + reason + "。请用 /memory list 核对。"
	if strings.TrimSpace(reply) == "" {
		return warning
	}
	return reply + "\n\n" + warning
}

// finalizeMemory commits or discards staged memory for the task and returns the reply with a
// correction appended when the changes could not be saved.
func finalizeMemory(taskID string, allow bool, reply string) string {
	if !memory.HasPending(taskID) {
		return reply
	}
	if allow {
		if _, err := memory.CommitPending(taskID); err == nil {
			return reply
		} else {
			memory.DiscardPending(taskID)
			fmt.Fprintf(os.Stderr, "[dispatch] memory commit failed: %s\n", memory.ErrorSummary(err))
			return appendMemoryCorrection(reply, "写入失败（"+memory.ErrorSummary(err)+"）")
		}
	}
	memory.DiscardPending(taskID)
	fmt.Fprintf(os.Stderr, "[dispatch] memory staged changes discarded: task not successful\n")
	return appendMemoryCorrection(reply, "任务未成功完成")
}

func gitWarning(results []safety.CommitResult) string {
	var parts []string
	for _, r := range results {
		if r.Failed() {
			parts = append(parts, r.Project+": "+r.Err)
			fmt.Fprintf(os.Stderr, "[dispatch] git commit failed for %s: %s\n", r.Project, r.Err)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return "⚠️ 数据已保存，但 Git 提交失败（" + strings.Join(parts, "; ") + "）"
}

func joinReply(reply, suffix string) string {
	if suffix == "" {
		return reply
	}
	if strings.TrimSpace(reply) == "" {
		return suffix
	}
	return reply + "\n\n" + suffix
}

// commandLogMetadata is the only payload persisted for a /memory command task: subcommand,
// operation count and ids (never entry content or replies that can contain memory text).
func commandLogMetadata(res memory.CommandResult) json.RawMessage {
	meta := map[string]any{
		"subcommand": res.Subcommand,
		"opCount":    res.OpCount,
		"ids":        res.IDs,
	}
	if len(res.Kinds) > 0 {
		meta["kinds"] = res.Kinds
	}
	if res.State != "" {
		meta["state"] = res.State
	}
	body, err := json.Marshal(meta)
	if err != nil {
		return json.RawMessage(`{}`)
	}
	return body
}

// maybeStrictRedact applies MEMORY_STRICT_LOG to memory-intent tasks (minimal task log).
func maybeStrictRedact(log *logs.TaskLog, message string, hasImages bool) {
	if log == nil || !config.C().MemoryStrictLog {
		return
	}
	if memory.ClassifyIntent(message, hasImages) == memory.IntentNone {
		return
	}
	logs.RedactForStrictLog(log)
}
