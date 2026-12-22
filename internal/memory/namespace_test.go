package memory

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

func setupMemoryConfig(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	for _, p := range []string{"cook", "notes"} {
		if err := os.MkdirAll(filepath.Join(root, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	conversationRoot := t.TempDir()
	config.Set(&config.Config{
		DataRoot:               root,
		MemoryDir:              filepath.Join(t.TempDir(), "memory"),
		ConversationDir:        filepath.Join(conversationRoot, "conversations"),
		ConversationV2Dir:      filepath.Join(conversationRoot, "conversations-v2"),
		MemoryInjectMaxChars:   1500,
		MemoryPersonalMaxChars: 400,
		MemoryProjectMaxChars:  400,
		MemoryGlobalMaxChars:   200,
	})
}

func strp(s string) *string { return &s }

func TestResolveTierOwnership(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()

	dm := identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}
	ns, err := Resolve(Access{Identity: dm}, ScopePersonal, nil, cfg)
	if err != nil || ns.Key() != "personal|telegram|7|" {
		t.Fatalf("private personal = %+v err=%v", ns, err)
	}
	ns, err = Resolve(Access{Identity: dm, SelectedProjects: []string{"cook"}}, ScopePersonal, nil, cfg)
	if err != nil || ns.Key() != "personal|telegram|7|cook" {
		t.Fatalf("single-project personal default = %+v err=%v", ns, err)
	}
	ns, err = Resolve(Access{Identity: dm, SelectedProjects: []string{"cook", "notes"}}, ScopePersonal, strp(""), cfg)
	if err != nil || ns.Key() != "personal|telegram|7|" {
		t.Fatalf("explicit empty project personal = %+v err=%v", ns, err)
	}
	if _, err := Resolve(Access{Identity: dm, SelectedProjects: []string{"cook", "notes"}}, ScopePersonal, nil, cfg); err == nil {
		t.Fatal("multi-project personal without project must error")
	}
	ns, err = Resolve(Access{Identity: dm}, ScopeGlobal, nil, cfg)
	if err != nil || ns.Key() != "global|telegram:7" {
		t.Fatalf("private global = %+v err=%v", ns, err)
	}
	ns, err = Resolve(Access{Identity: dm}, ScopeProject, strp("cook"), cfg)
	if err != nil || ns.Key() != "project|cook" {
		t.Fatalf("project = %+v err=%v", ns, err)
	}
	if _, err := Resolve(Access{Identity: dm, SelectedProjects: []string{"cook"}}, ScopeProject, strp("notes"), cfg); err == nil {
		t.Fatal("project must be one of the selected projects in a normal task")
	}
	if _, err := Resolve(Access{Identity: dm}, ScopeProject, strp("unknown"), cfg); err == nil {
		t.Fatal("unknown project must be rejected")
	}
	if _, err := Resolve(Access{Identity: dm}, ScopeProject, nil, cfg); err == nil {
		t.Fatal("project scope requires project")
	}
}

func TestDesktopUsesStandardMemoryTiers(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	desktop := identity.Identity{Channel: "desktop", ConversationID: "main", PrincipalID: "owner"}
	acc := Access{Identity: desktop, WriteAllowed: true}
	personal, err := Resolve(acc, ScopePersonal, nil, cfg)
	if err != nil || personal.Key() != "personal|desktop|owner|" {
		t.Fatalf("desktop personal = %+v, err = %v", personal, err)
	}
	global, err := Resolve(acc, ScopeGlobal, nil, cfg)
	if err != nil || global.Key() != "global|desktop:owner" {
		t.Fatalf("desktop global = %+v, err = %v", global, err)
	}
	if !Readable(acc, personal, cfg) || !Readable(acc, global, cfg) {
		t.Fatal("desktop identity must read its own personal and global memory")
	}
	if err := CheckWrite(acc, global, cfg); err != nil {
		t.Fatalf("desktop memory write denied: %v", err)
	}
	if DefaultScope(desktop) != ScopeGlobal {
		t.Fatal("desktop explicit remember must default to global")
	}
}

func TestResolveSchedulerRules(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	sched := identity.Identity{Channel: "scheduler"}
	if _, err := Resolve(Access{Identity: sched}, ScopePersonal, nil, cfg); err == nil {
		t.Fatal("scheduler personal must be denied")
	}
	if _, err := Resolve(Access{Identity: sched}, ScopeGlobal, nil, cfg); err == nil {
		t.Fatal("scheduler global must be denied")
	}
	if _, err := Resolve(Access{Identity: sched}, ScopeProject, nil, cfg); err == nil {
		t.Fatal("scheduler project needs explicit project")
	}
	if ns, err := Resolve(Access{Identity: sched}, ScopeProject, strp("cook"), cfg); err != nil || ns.Key() != "project|cook" {
		t.Fatalf("scheduler project = %+v err=%v", ns, err)
	}
}

func TestResolveMissingIdentityFailsClosed(t *testing.T) {
	setupMemoryConfig(t)
	if _, err := Resolve(Access{Identity: identity.Identity{Channel: "telegram"}}, ScopePersonal, nil, config.C()); err == nil {
		t.Fatal("incomplete identity must be denied")
	}
	acc := Access{Identity: identity.Identity{Channel: "telegram", ConversationID: "1"}, WriteAllowed: true}
	if err := CheckWrite(acc, Namespace{Scope: ScopePersonal}, config.C()); err == nil {
		t.Fatal("incomplete identity write must be denied")
	}
}

func TestResolveAliasesAndCLI(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:7": "owner", "cli:local": "owner"}
	dm := identity.Identity{Channel: "telegram", ConversationID: "42", PrincipalID: "7"}
	ns, err := Resolve(Access{Identity: dm}, ScopeGlobal, nil, cfg)
	if err != nil || ns.Key() != "global|owner" {
		t.Fatalf("aliased global = %+v err=%v", ns, err)
	}
	cli := identity.Identity{Channel: "cli", PrincipalID: "local"}
	ns, err = Resolve(Access{Identity: cli}, ScopeGlobal, nil, cfg)
	if err != nil || ns.Key() != "global|owner" {
		t.Fatalf("cli aliased global = %+v err=%v", ns, err)
	}
	ns, err = Resolve(Access{Identity: cli}, ScopePersonal, nil, cfg)
	if err != nil || ns.Key() != "personal|cli|local|" {
		t.Fatalf("cli personal = %+v err=%v", ns, err)
	}
}

func TestDefaultScope(t *testing.T) {
	if DefaultScope(identity.Identity{Channel: "telegram", PrincipalID: "1", ConversationID: "1"}) != ScopeGlobal {
		t.Fatal("private explicit remember defaults to global")
	}
	if DefaultScope(identity.Identity{Channel: "scheduler"}) != ScopeProject {
		t.Fatal("scheduler defaults to project")
	}
}

func TestReadableEnforcesOwnership(t *testing.T) {
	setupMemoryConfig(t)
	cfg := config.C()
	cfg.MemoryPrincipalAliases = map[string]string{"telegram:1": "owner", "telegram:2": "other"}
	dm := identity.Identity{Channel: "telegram", ConversationID: "1", PrincipalID: "1"}
	other := identity.Identity{Channel: "telegram", ConversationID: "2", PrincipalID: "2"}

	ownerGlobal, _ := Resolve(Access{Identity: dm}, ScopeGlobal, nil, cfg)
	otherGlobal, _ := Resolve(Access{Identity: other}, ScopeGlobal, nil, cfg)
	if !Readable(Access{Identity: dm}, ownerGlobal, cfg) {
		t.Fatal("owner should read own global namespace")
	}
	if Readable(Access{Identity: other}, ownerGlobal, cfg) {
		t.Fatal("other private user must not read A's global namespace")
	}
	if Readable(Access{Identity: other}, otherGlobal, cfg) == false {
		t.Fatal("other should read its own global namespace")
	}
	dmPersonal, _ := Resolve(Access{Identity: dm}, ScopePersonal, strp("cook"), cfg)
	if !Readable(Access{Identity: dm}, dmPersonal, cfg) {
		t.Fatal("owner should read own personal namespace")
	}
	if Readable(Access{Identity: other}, dmPersonal, cfg) {
		t.Fatal("other private user must not read A's personal namespace")
	}
	if Readable(Access{}, dmPersonal, cfg) {
		t.Fatal("missing identity cannot read")
	}
	if !Readable(Access{Identity: other}, Namespace{Scope: ScopeProject, Project: "cook"}, cfg) {
		t.Fatal("project tier 2 remains shared across complete identities")
	}
}
