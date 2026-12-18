package memory

import (
	"regexp"
	"strings"
)

// Intent is the deterministic memory-intent classification of a user message.
type Intent int

// Memory intent classes.
const (
	IntentNone Intent = iota
	IntentPure
	IntentMixed
)

var (
	explicitIntentZHRe = regexp.MustCompile(`记住|记下来|以后(都|总是|一直|始终|不要|别|回复|用|叫我)|忘掉|请忘记|忘记关于|别记住|别再记`)
	explicitIntentENRe = regexp.MustCompile(`(?i)\b(remember\s+(that|this|to\s+always|my)|please\s+remember|always\s+remember|from\s+now\s+on|forget\s+(that|about|my))\b`)
	strongDataCueRe    = regexp.MustCompile(`记账|记一笔|账单|账目|账本|把账|花费|支出|收入|查一下|查询|统计|汇总|报表|提醒我|定时|日程|安排|写入|添加一条|新增一条|删除|更新|修改|运行|执行脚本|导出|导入|备份|生成|计算`)
)

// HasExplicitIntent reports whether the message contains an explicit memory request marker.
func HasExplicitIntent(message string) bool {
	return explicitIntentZHRe.MatchString(message) || explicitIntentENRe.MatchString(message)
}

// ClassifyIntent deterministically classifies a message for the framework write gate:
//   - IntentNone: no explicit memory marker; do not expose memory writes.
//   - IntentPure: explicit memory request with no data-operation cue and no images; route to the
//     __memory__ virtual project before the single-project short-circuit.
//   - IntentMixed: explicit memory plus a data operation, or an image-bearing memory request;
//     route normally, but expose the memory tool for writes.
func ClassifyIntent(message string, hasImages bool) Intent {
	if !HasExplicitIntent(message) {
		return IntentNone
	}
	if hasImages {
		return IntentMixed
	}
	if strongDataCueRe.MatchString(strings.TrimSpace(message)) {
		return IntentMixed
	}
	return IntentPure
}
