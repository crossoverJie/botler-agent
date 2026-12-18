package memory

import (
	"strconv"
	"strings"
)

// CommandPrefix is the deterministic slash command prefix intercepted before routing/LLM.
const CommandPrefix = "/memory"

// IsCommand reports whether message is a /memory command (prefix followed by whitespace or end).
func IsCommand(message string) bool {
	t := strings.TrimSpace(message)
	if !strings.HasPrefix(t, CommandPrefix) {
		return false
	}
	rest := t[len(CommandPrefix):]
	if rest == "" {
		return true
	}
	return rest[0] == ' ' || rest[0] == '\t' || rest[0] == '\n' || rest[0] == '\r'
}

// CommandResult is the outcome of handling one /memory command.
type CommandResult struct {
	Reply      string
	Success    bool
	Subcommand string
	OpCount    int
	IDs        []string
}

const commandUsage = `用法：
/memory add [--scope=personal|project|global] [--project=名称] <内容>
/memory list [scope] [project] [cursor]
/memory read <id>
/memory delete <id>
/memory forget <id|--match 文本> --yes
/memory clear [scope] [project]
/memory pending|approve|reject`

// ExecuteCommand parses and executes a /memory command. Command writes are explicit and are
// applied directly (no LLM involvement).
func ExecuteCommand(acc Access, message string) CommandResult {
	trimmed := strings.TrimSpace(message)
	if !IsCommand(trimmed) {
		return CommandResult{Reply: "Not a memory command.", Success: false}
	}
	rest := strings.TrimSpace(strings.TrimPrefix(trimmed, CommandPrefix))
	if rest == "" {
		return CommandResult{Reply: commandUsage, Success: true, Subcommand: "help"}
	}
	fields := strings.Fields(rest)
	sub := strings.ToLower(fields[0])
	args := fields[1:]

	writeAcc := acc
	writeAcc.WriteAllowed = true

	switch sub {
	case "help":
		return CommandResult{Reply: commandUsage, Success: true, Subcommand: "help"}

	case "add":
		scope := DefaultScope(acc.Identity)
		var project *string
		contentFields := make([]string, 0, len(args))
		for i := 0; i < len(args); i++ {
			a := args[i]
			switch {
			case strings.HasPrefix(a, "--scope="):
				s, err := ParseScope(strings.TrimPrefix(a, "--scope="))
				if err != nil {
					return CommandResult{Reply: err.Error(), Success: false, Subcommand: sub}
				}
				scope = s
			case a == "--scope" && i+1 < len(args):
				i++
				s, err := ParseScope(args[i])
				if err != nil {
					return CommandResult{Reply: err.Error(), Success: false, Subcommand: sub}
				}
				scope = s
			case strings.HasPrefix(a, "--project="):
				v := strings.TrimPrefix(a, "--project=")
				project = &v
			case a == "--project" && i+1 < len(args):
				i++
				v := args[i]
				project = &v
			default:
				contentFields = append(contentFields, a)
			}
		}
		content := strings.TrimSpace(strings.Join(contentFields, " "))
		if content == "" {
			return CommandResult{Reply: "用法：/memory add [--scope=...] [--project=...] <内容>", Success: false, Subcommand: sub}
		}
		res, err := ApplyDirect(writeAcc, ToolArgs{
			Scope: string(scope), Project: project,
			Operations: []Operation{{Action: "add", Content: content}},
		})
		if err != nil {
			return CommandResult{Reply: "记忆保存失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		return CommandResult{
			Reply:      "已保存记忆 " + res.IDs[0] + "（scope: " + string(scope) + "，用量 " + usageString(res.UsedChars, res.LimitChars) + "）。",
			Success:    true,
			Subcommand: sub,
			OpCount:    1,
			IDs:        res.IDs,
		}

	case "list":
		scope, project, cursor, err := parseListArgs(args)
		if err != nil {
			return CommandResult{Reply: err.Error(), Success: false, Subcommand: sub}
		}
		res, err := Query(acc, ToolArgs{
			Scope: string(scope), Project: project,
			Operations: []Operation{{Action: "list", Cursor: cursor}},
		})
		if err != nil {
			return CommandResult{Reply: "记忆查询失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		var b strings.Builder
		b.WriteString("记忆列表（" + string(scope))
		if project != nil && *project != "" {
			b.WriteString(" / " + *project)
		}
		b.WriteString("）[" + usageString(res.UsedChars, res.LimitChars) + "]：")
		if len(res.Entries) == 0 {
			b.WriteString("\n（暂无条目）")
		}
		ids := make([]string, 0, len(res.Entries))
		for _, e := range res.Entries {
			ids = append(ids, e.ID)
			b.WriteString("\n[" + e.ID + ":v" + strconv.Itoa(e.Version) + "] " + e.Content)
		}
		return CommandResult{Reply: b.String(), Success: true, Subcommand: sub, OpCount: len(res.Entries), IDs: ids}

	case "read":
		if len(args) != 1 {
			return CommandResult{Reply: "用法：/memory read <id>", Success: false, Subcommand: sub}
		}
		e, err := ReadByID(acc, strings.TrimSpace(args[0]))
		if err != nil {
			return CommandResult{Reply: "记忆读取失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		reply := "[" + e.ID + ":v" + strconv.Itoa(e.Version) + "]（" + string(e.Scope)
		if e.Project != "" {
			reply += " / " + e.Project
		}
		reply += "）\n" + e.Content
		return CommandResult{Reply: reply, Success: true, Subcommand: sub, OpCount: 1, IDs: []string{e.ID}}

	case "delete":
		if len(args) != 1 {
			return CommandResult{Reply: "用法：/memory delete <id>", Success: false, Subcommand: sub}
		}
		e, err := DeleteByID(writeAcc, strings.TrimSpace(args[0]))
		if err != nil {
			return CommandResult{Reply: "记忆删除失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		return CommandResult{Reply: "已删除记忆 " + e.ID + "（已写入墓碑，历史摘要/备份可能仍有残留）。", Success: true, Subcommand: sub, OpCount: 1, IDs: []string{e.ID}}

	case "forget":
		yes := false
		var target string
		matchMode := false
		clean := make([]string, 0, len(args))
		for _, a := range args {
			if a == "--yes" {
				yes = true
				continue
			}
			clean = append(clean, a)
		}
		if len(clean) > 0 && clean[0] == "--match" {
			matchMode = true
			target = strings.TrimSpace(strings.Join(clean[1:], " "))
		} else if len(clean) > 0 {
			target = clean[0]
		}
		if target == "" {
			return CommandResult{Reply: "用法：/memory forget <id|--match 文本> --yes", Success: false, Subcommand: sub}
		}
		if !yes {
			return CommandResult{Reply: "彻底遗忘需要确认，请在命令末尾加 --yes（备份文件可能保留旧内容直到轮转）。", Success: false, Subcommand: sub}
		}
		if matchMode {
			n, err := ForgetMatch(writeAcc, target)
			if err != nil {
				return CommandResult{Reply: "彻底遗忘失败：" + err.Error(), Success: false, Subcommand: sub}
			}
			return CommandResult{Reply: "已彻底遗忘匹配的 " + strconv.Itoa(n) + " 条记忆（含墓碑、待提交操作；备份可能保留旧内容直到轮转）。", Success: true, Subcommand: sub, OpCount: n}
		}
		e, err := ForgetByID(writeAcc, target)
		if err != nil {
			return CommandResult{Reply: "彻底遗忘失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		return CommandResult{Reply: "已彻底遗忘记忆 " + e.ID + "（含墓碑、待提交操作；备份可能保留旧内容直到轮转）。", Success: true, Subcommand: sub, OpCount: 1, IDs: []string{e.ID}}

	case "clear":
		scope := DefaultScope(acc.Identity)
		var project *string
		if len(args) > 0 {
			if s, err := ParseScope(args[0]); err == nil {
				scope = s
				args = args[1:]
			}
		}
		if len(args) > 0 {
			v := args[0]
			project = &v
		}
		n, err := ClearNamespace(writeAcc, scope, project)
		if err != nil {
			return CommandResult{Reply: "清空记忆失败：" + err.Error(), Success: false, Subcommand: sub}
		}
		return CommandResult{Reply: "已清空 " + strconv.Itoa(n) + " 条记忆（scope: " + string(scope) + "，均已写入墓碑）。", Success: true, Subcommand: sub, OpCount: n}

	case "pending", "approve", "reject":
		return CommandResult{Reply: "当前没有待审批的记忆提案（后台反思为第三阶段功能）。", Success: true, Subcommand: sub}

	default:
		return CommandResult{Reply: "未知子命令 " + sub + "\n" + commandUsage, Success: false, Subcommand: sub}
	}
}

func parseListArgs(args []string) (Scope, *string, string, error) {
	scope := ScopePersonal
	if len(args) > 0 {
		if s, err := ParseScope(args[0]); err == nil {
			scope = s
			args = args[1:]
		}
	}
	var project *string
	cursor := ""
	if len(args) > 0 {
		if _, err := strconv.Atoi(args[0]); err == nil && scope != ScopeProject {
			cursor = args[0]
		} else {
			v := args[0]
			project = &v
			args = args[1:]
		}
	}
	if len(args) > 0 {
		cursor = args[0]
	}
	return scope, project, cursor, nil
}

func usageString(used, limit int) string {
	pct := 0
	if limit > 0 {
		pct = used * 100 / limit
	}
	return strconv.Itoa(pct) + "% — " + strconv.Itoa(used) + "/" + strconv.Itoa(limit) + " chars"
}
