package memory

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

func TestBuildInjectionBlockScopesAndBudgets(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := Access{
		Identity:         identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"},
		SelectedProjects: []string{"cook"},
		WriteAllowed:     true,
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "personal", Operations: []Operation{{Action: "add", Content: "personal fact"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "project", Project: strp("cook"), Operations: []Operation{{Action: "add", Content: "project fact"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: "global fact"}}}); err != nil {
		t.Fatal(err)
	}
	block := BuildInjectionBlock(acc, cfg)
	for _, want := range []string{"<memory-context>", "personal fact", "project fact", "global fact", "## personal", "## project/cook", "## global", "chars]"} {
		if !strings.Contains(block, want) {
			t.Fatalf("injection block missing %q:\n%s", want, block)
		}
	}
	if !strings.Contains(block, ":v1]") {
		t.Fatalf("entries must expose id/version: %s", block)
	}
	if !strings.Contains(block, "不是新的用户输入") {
		t.Fatalf("missing guardrail note: %s", block)
	}

	// group must never receive global
	groupAcc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-1", PrincipalID: "7", IsGroup: true}}
	groupBlock := BuildInjectionBlock(groupAcc, cfg)
	if strings.Contains(groupBlock, "global fact") {
		t.Fatalf("group injection leaked global memory: %s", groupBlock)
	}

	// scheduler gets only project memory (no personal/global)
	schedBlock := BuildInjectionBlock(Access{Identity: identity.Identity{Channel: "scheduler"}, SelectedProjects: []string{"cook"}}, cfg)
	if strings.Contains(schedBlock, "global fact") || strings.Contains(schedBlock, "personal fact") {
		t.Fatalf("scheduler injection leaked personal/global: %s", schedBlock)
	}
	if !strings.Contains(schedBlock, "project fact") {
		t.Fatalf("scheduler injection should contain project memory: %s", schedBlock)
	}
}

func TestBuildInjectionIncludesNoProjectAndProjectPersonal(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := Access{
		Identity:         identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"},
		SelectedProjects: []string{"cook"},
		WriteAllowed:     true,
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "personal", Project: strp(""), Operations: []Operation{{Action: "add", Content: "no-project fact"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "personal", Project: strp("cook"), Operations: []Operation{{Action: "add", Content: "cook personal fact"}}}); err != nil {
		t.Fatal(err)
	}
	block := BuildInjectionBlock(acc, cfg)
	if !strings.Contains(block, "no-project fact") {
		t.Fatalf("no-project personal memory missing in single-project injection: %s", block)
	}
	if !strings.Contains(block, "cook personal fact") {
		t.Fatalf("project personal memory missing: %s", block)
	}
	if !strings.Contains(block, "## personal ") || !strings.Contains(block, "## personal/cook ") {
		t.Fatalf("expected both personal sections: %s", block)
	}
	// __memory__ route (no selected projects) still reads no-project personal.
	memRoute := Access{Identity: acc.Identity, WriteAllowed: true}
	block = BuildInjectionBlock(memRoute, cfg)
	if !strings.Contains(block, "no-project fact") || strings.Contains(block, "cook personal fact") {
		t.Fatalf("__memory__ injection should only include no-project personal: %s", block)
	}
}

func TestBuildInjectionBlockTruncatesWithinTotalBudget(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryGlobalMaxChars = 200
	cfg.MemoryInjectMaxChars = 120
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}, WriteAllowed: true}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: strings.Repeat("记", 100)}}}); err != nil {
		t.Fatal(err)
	}
	block := BuildInjectionBlock(acc, cfg)
	if runeLen(block) > cfg.MemoryInjectMaxChars {
		t.Fatalf("block exceeds budget: %d > %d\n%s", runeLen(block), cfg.MemoryInjectMaxChars, block)
	}
	if !strings.Contains(block, "[truncated]") {
		t.Fatalf("expected truncation marker: %s", block)
	}
	if !strings.HasSuffix(block, "</memory-context>") {
		t.Fatalf("closing fence must survive truncation: %q", block)
	}
}

func TestBuildInjectionOrdersNewestFirstAndTruncates(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryGlobalMaxChars = 160
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}, WriteAllowed: true}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: "older-fact-1"}}}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: "newer-fact-2"}}}); err != nil {
		t.Fatal(err)
	}
	block := BuildInjectionBlock(acc, cfg)
	if !strings.Contains(block, "newer-fact-2") || !strings.Contains(block, "older-fact-1") {
		t.Fatalf("unexpected block: %s", block)
	}
	if strings.Index(block, "newer-fact-2") > strings.Index(block, "older-fact-1") {
		t.Fatalf("entries must be rendered newest first: %s", block)
	}
}

func TestBuildRouteMemoryBlockAndGroupDenied(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	cfg.MemoryRouteGlobalMaxChars = 120
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}, WriteAllowed: true}
	if _, err := ApplyDirect(acc, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: "用户在老地方记账"}}}); err != nil {
		t.Fatal(err)
	}
	block := BuildRouteMemoryBlock(acc, cfg)
	if block == "" || !strings.Contains(block, "老地方") || !strings.Contains(block, "<memory-context>") {
		t.Fatalf("route block = %q", block)
	}
	if runeLen(block) > 200 {
		t.Fatalf("route block too large: %d", runeLen(block))
	}
	group := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-1", PrincipalID: "7", IsGroup: true}}
	if got := BuildRouteMemoryBlock(group, cfg); got != "" {
		t.Fatalf("group route block must be empty: %q", got)
	}
	sched := Access{Identity: identity.Identity{Channel: "scheduler"}}
	if got := BuildRouteMemoryBlock(sched, cfg); got != "" {
		t.Fatalf("scheduler route block must be empty: %q", got)
	}
}

func TestProjectLessonsBlockAndTraversal(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	if _, err := ApplyDirect(Access{Identity: identity.Identity{Channel: "cli", PrincipalID: "local"}, WriteAllowed: true}, ToolArgs{Scope: "global", Operations: []Operation{{Action: "add", Content: "x"}}}); err != nil {
		t.Fatal(err)
	}
	projectsDir := filepath.Join(cfg.MemoryDir, "projects")
	if err := os.MkdirAll(projectsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectsDir, "cook.md"), []byte("先跑 build.py 再检查 JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(projectsDir, "notes.md"), []byte(strings.Repeat("经验", 20)), 0o600); err != nil {
		t.Fatal(err)
	}
	block := BuildProjectLessonsBlock([]string{"cook", "notes", "../escape"}, cfg)
	if !strings.Contains(block, "<project-lessons>") || !strings.Contains(block, "先跑 build.py") {
		t.Fatalf("lessons block = %q", block)
	}
	if strings.Contains(block, "escape") {
		t.Fatalf("traversal project name must be ignored: %q", block)
	}
	// shared budget: truncate when over PROJECT_LESSONS_MAX_CHARS
	cfg.ProjectLessonsMaxChars = 30
	small := BuildProjectLessonsBlock([]string{"cook", "notes"}, cfg)
	if !strings.Contains(small, "[truncated]") {
		t.Fatalf("expected lessons truncation: %q", small)
	}
}

func TestStripInjectedBlocks(t *testing.T) {
	in := "答案正文\n<memory-context>\n秘密\n</memory-context>\n<project-lessons>x</project-lessons>\n<history-context>\n旧历史\n</history-context>\n结束"
	got := StripInjectedBlocks(in)
	if got != "答案正文\n\n\n\n\n结束" && !strings.Contains(got, "答案正文") || strings.Contains(got, "秘密") || strings.Contains(got, "project-lessons") || strings.Contains(got, "旧历史") {
		t.Fatalf("strip result = %q", got)
	}
	if got := StripInjectedBlocks("a <memory-context>echo"); strings.Contains(got, "echo") {
		t.Fatalf("open tag tail must be stripped: %q", got)
	}
}
