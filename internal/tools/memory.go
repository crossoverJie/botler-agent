package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/agentrt"
	"github.com/crossoverJie/botler-agent/internal/memory"
)

// MemoryTool builds the single long-term memory tool. When writeAllowed is false (ordinary tasks)
// the schema only exposes list/read and write operations are rejected even if requested.
func MemoryTool(writeAllowed bool) agentrt.Tool {
	return &memoryTool{writeAllowed: writeAllowed}
}

type memoryTool struct {
	writeAllowed   bool
	budgetFailures int
}

func (*memoryTool) Name() string  { return "memory" }
func (*memoryTool) Label() string { return "Manage long-term memory" }

func (t *memoryTool) Description() string {
	base := "Manage long-term memory entries. Save only stable facts grounded in the conversation or tool results; never infer user traits, roles, skill levels, emotions or preferences from tone/topic/tools. Write declarative facts, not imperative instructions. One fact belongs to one scope only. Never save secrets or sensitive personal data unless the user explicitly asks. Use list/read to inspect entries (ids and versions are required for reliable patch/remove)."
	if !t.writeAllowed {
		return "Read-only long-term memory access for this task: list or read entries. Writes are not allowed because this request did not contain an explicit memory request. " + base
	}
	return base + " Writes in a normal task are staged and committed only if the task succeeds."
}

func (t *memoryTool) Schema() json.RawMessage {
	actions := `["list","read"]`
	if t.writeAllowed {
		actions = `["add","patch","remove","list","read"]`
	}
	return json.RawMessage(`{"type":"object","properties":{"scope":{"type":"string","enum":["personal","project","global"],"description":"Memory tier: personal (per-conversation/principal), project (shared project memory), global (owner-wide)."},"project":{"type":"string","description":"Optional project name for personal memory, required for project scope. Use \"\" for explicitly no project."},"operations":{"type":"array","description":"Atomic batch of operations; character limits are checked on the final result so entries can be removed/condensed and added in the same batch.","items":{"type":"object","properties":{"action":{"type":"string","enum":` + actions + `},"id":{"type":"string","description":"Stable entry id (preferred for patch/remove/read)."},"version":{"type":"integer","description":"Expected entry version for optimistic concurrency on patch/remove."},"content":{"type":"string","description":"Fact content for add, or full replacement content for patch."},"oldText":{"type":"string","description":"Unique substring locator (normalized) for patch/remove."},"newText":{"type":"string","description":"Replacement span for patch with oldText."},"cursor":{"type":"string","description":"Pagination cursor (offset string) for list."},"limit":{"type":"integer","description":"Page size for list (default 20, max 50)."}},"required":["action"]}},"required":["scope","operations"]}`)
}

func (t *memoryTool) Execute(_ context.Context, args json.RawMessage) (agentrt.ToolResult, error) {
	tc := GetTaskContext()
	if tc == nil || !tc.Identity.IsComplete() {
		return agentrt.ToolResult{}, errors.New("memory tool is not available for this task")
	}
	var in memory.ToolArgs
	if err := json.Unmarshal(args, &in); err != nil {
		return agentrt.ToolResult{}, err
	}
	acc := memory.Access{
		Identity:         tc.Identity,
		SelectedProjects: tc.Projects,
		WriteAllowed:     tc.MemoryWrite && t.writeAllowed,
	}
	writes := false
	for _, op := range in.Operations {
		switch op.Action {
		case "add", "patch", "remove":
			writes = true
		}
	}
	if writes {
		if !t.writeAllowed || !tc.MemoryWrite {
			return agentrt.ToolResult{}, errors.New("memory writes are only allowed for explicit memory requests")
		}
		res, err := memory.StageBatch(tc.TaskID, acc, in)
		if err != nil {
			if memory.IsBudgetError(err) {
				t.budgetFailures++
				if t.budgetFailures >= 3 {
					return agentrt.ToolResult{}, fmt.Errorf("%v\nSTOP: 3 consecutive memory budget failures in this task; do not call memory again. Report the limit to the user.", err)
				}
			}
			return agentrt.ToolResult{}, err
		}
		t.budgetFailures = 0
		return agentrt.ToolResult{
			Text:    formatStagedResult(res, in.Scope),
			Details: map[string]any{"scope": in.Scope, "actions": res.Actions, "ids": res.IDs, "staged": true},
		}, nil
	}
	res, err := memory.Query(acc, in)
	if err != nil {
		return agentrt.ToolResult{}, err
	}
	t.budgetFailures = 0
	return agentrt.ToolResult{
		Text:    formatQueryResult(res, in.Scope),
		Details: map[string]any{"scope": in.Scope, "actions": res.Actions, "ids": res.IDs},
	}, nil
}

func formatPercent(used, limit int) string {
	pct := 0
	if limit > 0 {
		pct = used * 100 / limit
	}
	return fmt.Sprintf("%d%% — %d/%d chars", pct, used, limit)
}

func formatStagedResult(res memory.ApplyResult, scope string) string {
	var ids []string
	for i, id := range res.IDs {
		v := 0
		if i < len(res.Versions) {
			v = res.Versions[i]
		}
		ids = append(ids, fmt.Sprintf("%s:v%d", id, v))
	}
	actionList := strings.Join(res.Actions, ",")
	return fmt.Sprintf("Staged memory changes (NOT saved yet; committed only if this task succeeds): scope=%s actions=[%s] ids=[%s] usage=%s entries=%d. Do not claim they are saved yet.",
		scope, actionList, strings.Join(ids, ","), formatPercent(res.UsedChars, res.LimitChars), res.EntryCount)
}

func formatQueryResult(res memory.ApplyResult, scope string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Memory (scope=%s) usage=%s entries=%d", scope, formatPercent(res.UsedChars, res.LimitChars), res.EntryCount)
	if len(res.Entries) == 0 {
		b.WriteString("\n(no entries)")
		return b.String()
	}
	for _, e := range res.Entries {
		fmt.Fprintf(&b, "\n- [%s:v%d] %s", e.ID, e.Version, e.Content)
	}
	return b.String()
}
