package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryConfigDefaults(t *testing.T) {
	withEnv(t, map[string]string{})
	c := Load()
	if c.MemoryInjectMaxChars != 1500 {
		t.Fatalf("MemoryInjectMaxChars = %d", c.MemoryInjectMaxChars)
	}
	if c.MemoryPersonalMaxChars != 400 || c.MemoryProjectMaxChars != 400 || c.MemoryGlobalMaxChars != 200 {
		t.Fatalf("scope quotas = %d/%d/%d", c.MemoryPersonalMaxChars, c.MemoryProjectMaxChars, c.MemoryGlobalMaxChars)
	}
	if c.MemoryRouteGlobalMaxChars != 300 || c.MemoryRecallMaxChars != 500 || c.ProjectLessonsMaxChars != 800 {
		t.Fatalf("route/recall/lessons = %d/%d/%d", c.MemoryRouteGlobalMaxChars, c.MemoryRecallMaxChars, c.ProjectLessonsMaxChars)
	}
	if c.MemoryGroupWrite || c.MemoryStrictLog {
		t.Fatal("group write and strict log must default off")
	}
	if c.MemoryDir != filepath.Join(UserConfigDir(), "memory") {
		t.Fatalf("MemoryDir = %q", c.MemoryDir)
	}
	if c.MemoryProposalMaxPending != 100 || c.MemoryProposalTTL != 336*time.Hour || c.MemoryProposalRetention != 720*time.Hour {
		t.Fatalf("proposal defaults = %d / %s / %s", c.MemoryProposalMaxPending, c.MemoryProposalTTL, c.MemoryProposalRetention)
	}
}

func TestMemoryConfigParsing(t *testing.T) {
	withEnv(t, map[string]string{
		"MEMORY_INJECT_MAX_CHARS":       "2000",
		"MEMORY_PERSONAL_MAX_CHARS":     "500",
		"MEMORY_PROJECT_MAX_CHARS":      "300",
		"MEMORY_GLOBAL_MAX_CHARS":       "150",
		"MEMORY_ROUTE_GLOBAL_MAX_CHARS": "250",
		"MEMORY_RECALL_MAX_CHARS":       "450",
		"PROJECT_LESSONS_MAX_CHARS":     "900",
		"MEMORY_GROUP_WRITE":            "1",
		"MEMORY_STRICT_LOG":             "1",
		"MEMORY_PRINCIPAL_ALIASES":      "telegram:42=owner, wechat:wxid_a=owner, badentry",
		"MEMORY_PROPOSAL_MAX_PENDING":   "5",
		"MEMORY_PROPOSAL_TTL":           "24h",
		"MEMORY_PROPOSAL_RETENTION":     "48h",
	})
	c := Load()
	if c.MemoryInjectMaxChars != 2000 || c.MemoryPersonalMaxChars != 500 || c.MemoryProjectMaxChars != 300 ||
		c.MemoryGlobalMaxChars != 150 || c.MemoryRouteGlobalMaxChars != 250 || c.MemoryRecallMaxChars != 450 ||
		c.ProjectLessonsMaxChars != 900 {
		t.Fatalf("memory limits not parsed: %+v", c)
	}
	if !c.MemoryGroupWrite || !c.MemoryStrictLog {
		t.Fatalf("flags not parsed: group=%v strict=%v", c.MemoryGroupWrite, c.MemoryStrictLog)
	}
	if c.MemoryPrincipalAliases["telegram:42"] != "owner" || c.MemoryPrincipalAliases["wechat:wxid_a"] != "owner" {
		t.Fatalf("aliases = %+v", c.MemoryPrincipalAliases)
	}
	if len(c.MemoryPrincipalAliases) != 2 {
		t.Fatalf("malformed alias entry must be skipped: %+v", c.MemoryPrincipalAliases)
	}
	if c.MemoryProposalMaxPending != 5 || c.MemoryProposalTTL != 24*time.Hour || c.MemoryProposalRetention != 48*time.Hour {
		t.Fatalf("proposal config not parsed: %d / %s / %s", c.MemoryProposalMaxPending, c.MemoryProposalTTL, c.MemoryProposalRetention)
	}
	// Invalid values fall back to defaults.
	withEnv(t, map[string]string{"MEMORY_INJECT_MAX_CHARS": "abc", "MEMORY_PERSONAL_MAX_CHARS": "-1"})
	c = Load()
	if c.MemoryInjectMaxChars != 1500 || c.MemoryPersonalMaxChars != 400 {
		t.Fatalf("invalid values must fall back: %d/%d", c.MemoryInjectMaxChars, c.MemoryPersonalMaxChars)
	}
}
