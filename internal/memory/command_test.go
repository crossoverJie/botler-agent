package memory

import (
	"strings"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

func TestIsCommand(t *testing.T) {
	for _, c := range []struct {
		msg  string
		want bool
	}{
		{"/memory", true},
		{"/memory list", true},
		{"  /memory\tread x", true},
		{"/memoryfoo", false},
		{"please /memory list", false},
		{"hello", false},
	} {
		if got := IsCommand(c.msg); got != c.want {
			t.Errorf("IsCommand(%q) = %v, want %v", c.msg, got, c.want)
		}
	}
}

func TestMemoryCommandLifecycle(t *testing.T) {
	setupMemoryConfig(t)
	config.C().MemoryPrincipalAliases = map[string]string{"telegram:7": "owner"}
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}}

	r := ExecuteCommand(acc, "/memory add 我喜欢简洁回复")
	if !r.Success || r.OpCount != 1 || len(r.IDs) != 1 || r.Subcommand != "add" {
		t.Fatalf("add result = %+v", r)
	}
	id := r.IDs[0]

	r = ExecuteCommand(acc, "/memory list global")
	if !r.Success || len(r.IDs) != 1 || !strings.Contains(r.Reply, "我喜欢简洁回复") || !strings.Contains(r.Reply, "chars") {
		t.Fatalf("list result = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory read "+id)
	if !r.Success || !strings.Contains(r.Reply, id) {
		t.Fatalf("read result = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory delete "+id)
	if !r.Success {
		t.Fatalf("delete result = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory read "+id)
	if r.Success {
		t.Fatalf("deleted entry must not be readable: %+v", r)
	}

	// forget requires --yes
	r = ExecuteCommand(acc, "/memory add 咖啡")
	id2 := r.IDs[0]
	r = ExecuteCommand(acc, "/memory forget "+id2)
	if r.Success || !strings.Contains(r.Reply, "--yes") {
		t.Fatalf("forget without confirm = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory forget "+id2+" --yes")
	if !r.Success {
		t.Fatalf("forget with confirm = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory read "+id2)
	if r.Success {
		t.Fatalf("forgotten entry still readable: %+v", r)
	}

	// -y inside the match text is NOT a confirmation flag
	r = ExecuteCommand(acc, "/memory add 重要-y内容")
	if !r.Success {
		t.Fatalf("add = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory forget --match 重要-y内容")
	if r.Success || !strings.Contains(r.Reply, "--yes") {
		t.Fatalf("forget without --yes must fail even when text contains -y: %+v", r)
	}
	if r = ExecuteCommand(acc, "/memory forget --match 重要-y内容 --yes"); !r.Success {
		t.Fatalf("forget with --yes should succeed: %+v", r)
	}

	// match forget
	r = ExecuteCommand(acc, "/memory add 香蕉过敏")
	if !r.Success {
		t.Fatalf("add = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory forget --match 香蕉 --yes")
	if !r.Success || r.OpCount != 1 {
		t.Fatalf("forget match = %+v", r)
	}

	// clear
	ExecuteCommand(acc, "/memory add 记住一")
	ExecuteCommand(acc, "/memory add 记住二")
	r = ExecuteCommand(acc, "/memory clear global")
	if !r.Success || r.OpCount != 2 {
		t.Fatalf("clear = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory list global")
	if len(r.IDs) != 0 {
		t.Fatalf("clear left entries: %+v", r)
	}
}

func TestMemoryCommandFlagsAndErrors(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryGroupWrite = true
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "-1", PrincipalID: "7", IsGroup: true}}
	r := ExecuteCommand(acc, "/memory add --scope=personal --project=cook 群聊记忆")
	if !r.Success {
		t.Fatalf("group personal add with flag = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory list personal cook")
	if !r.Success || len(r.IDs) != 1 {
		t.Fatalf("group list = %+v", r)
	}
	// group cannot read global via command
	r = ExecuteCommand(acc, "/memory list global")
	if r.Success {
		t.Fatalf("group global list must fail: %+v", r)
	}
	r = ExecuteCommand(acc, "/memory bogus")
	if r.Success || !strings.Contains(r.Reply, "用法") {
		t.Fatalf("unknown command = %+v", r)
	}
	r = ExecuteCommand(acc, "/memory pending")
	if !r.Success || !strings.Contains(r.Reply, "待审批") {
		t.Fatalf("pending = %+v", r)
	}
	// project scope requires project in add
	priv := Access{Identity: identity.Identity{Channel: "cli", PrincipalID: "local"}}
	r = ExecuteCommand(priv, "/memory add --scope=project 没项目")
	if r.Success {
		t.Fatalf("project add without project must fail: %+v", r)
	}
	r = ExecuteCommand(priv, "/memory add --scope=project --project=cook 项目记忆")
	if !r.Success {
		t.Fatalf("project add = %+v", r)
	}
	// default scope for private/CLI is global
	r = ExecuteCommand(priv, "/memory add CLI记忆")
	if !r.Success {
		t.Fatalf("cli add = %+v", r)
	}
	list, _ := Query(priv, ToolArgs{Scope: "global", Operations: []Operation{{Action: "list"}}})
	if len(list.Entries) != 1 || list.Entries[0].Content != "CLI记忆" {
		t.Fatalf("cli default scope should be global: %+v", list.Entries)
	}
}
