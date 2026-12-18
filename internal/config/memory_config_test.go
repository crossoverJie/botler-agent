package config

import (
	"path/filepath"
	"testing"
	"time"
)

func TestMemoryConfigDefaults(t *testing.T) {
	withEnv(t, map[string]string{
		"MEMORY_REFLECTION_ENABLED":           "",
		"MEMORY_REFLECTION_PROVIDER":          "",
		"MEMORY_REFLECTION_MODEL":             "",
		"MEMORY_REFLECTION_TIMEOUT":           "",
		"MEMORY_REFLECTION_MAX_CANDIDATES":    "",
		"MEMORY_REFLECTION_SESSION_COOLDOWN":  "",
		"MEMORY_REFLECTION_DAILY_BUDGET":      "",
		"MEMORY_REFLECTION_PERIODIC_EVERY":    "",
		"MEMORY_REFLECTION_NOTIFY":            "",
		"MEMORY_REFLECTION_RESULT_TTL":        "",
		"MEMORY_REFLECTION_RESULT_CACHE_SIZE": "",
	})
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
	if c.MemoryReflectionEnabled || c.MemoryReflectionNotify || c.MemoryReflectionProvider != "" || c.MemoryReflectionModel != "" {
		t.Fatalf("reflection must default off without a dedicated model: %+v", c)
	}
	if c.MemoryReflectionTimeout != 20*time.Second || c.MemoryReflectionMaxCandidates != 3 ||
		c.MemoryReflectionSessionCooldown != 10*time.Minute || c.MemoryReflectionDailyBudget != 50 ||
		c.MemoryReflectionPeriodicEvery != 0 || c.MemoryReflectionResultTTL != 10*time.Minute ||
		c.MemoryReflectionResultCacheSize != 128 {
		t.Fatalf("reflection defaults are wrong: %+v", c)
	}
}

func TestMemoryConfigParsing(t *testing.T) {
	withEnv(t, map[string]string{
		"MEMORY_INJECT_MAX_CHARS":             "2000",
		"MEMORY_PERSONAL_MAX_CHARS":           "500",
		"MEMORY_PROJECT_MAX_CHARS":            "300",
		"MEMORY_GLOBAL_MAX_CHARS":             "150",
		"MEMORY_ROUTE_GLOBAL_MAX_CHARS":       "250",
		"MEMORY_RECALL_MAX_CHARS":             "450",
		"PROJECT_LESSONS_MAX_CHARS":           "900",
		"MEMORY_GROUP_WRITE":                  "1",
		"MEMORY_STRICT_LOG":                   "1",
		"MEMORY_PRINCIPAL_ALIASES":            "telegram:42=owner, wechat:wxid_a=owner, badentry",
		"MEMORY_PROPOSAL_MAX_PENDING":         "5",
		"MEMORY_PROPOSAL_TTL":                 "24h",
		"MEMORY_PROPOSAL_RETENTION":           "48h",
		"MEMORY_REFLECTION_ENABLED":           "1",
		"MEMORY_REFLECTION_PROVIDER":          "reflect",
		"MEMORY_REFLECTION_MODEL":             "small",
		"MEMORY_REFLECTION_TIMEOUT":           "5s",
		"MEMORY_REFLECTION_MAX_CANDIDATES":    "2",
		"MEMORY_REFLECTION_SESSION_COOLDOWN":  "3m",
		"MEMORY_REFLECTION_DAILY_BUDGET":      "7",
		"MEMORY_REFLECTION_PERIODIC_EVERY":    "4",
		"MEMORY_REFLECTION_NOTIFY":            "1",
		"MEMORY_REFLECTION_RESULT_TTL":        "2m",
		"MEMORY_REFLECTION_RESULT_CACHE_SIZE": "16",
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
	if !c.MemoryReflectionEnabled || !c.MemoryReflectionNotify || c.MemoryReflectionProvider != "reflect" ||
		c.MemoryReflectionModel != "small" || c.MemoryReflectionTimeout != 5*time.Second ||
		c.MemoryReflectionMaxCandidates != 2 || c.MemoryReflectionSessionCooldown != 3*time.Minute ||
		c.MemoryReflectionDailyBudget != 7 || c.MemoryReflectionPeriodicEvery != 4 ||
		c.MemoryReflectionResultTTL != 2*time.Minute || c.MemoryReflectionResultCacheSize != 16 {
		t.Fatalf("reflection config not parsed: %+v", c)
	}
	// Invalid values fall back to defaults.
	withEnv(t, map[string]string{"MEMORY_INJECT_MAX_CHARS": "abc", "MEMORY_PERSONAL_MAX_CHARS": "-1"})
	c = Load()
	if c.MemoryInjectMaxChars != 1500 || c.MemoryPersonalMaxChars != 400 {
		t.Fatalf("invalid values must fall back: %d/%d", c.MemoryInjectMaxChars, c.MemoryPersonalMaxChars)
	}
}

func TestConversationArchiveConfigDefaultsAndParsing(t *testing.T) {
	withEnv(t, map[string]string{
		"CONVERSATION_ARCHIVE_ENABLED":           "",
		"CONVERSATION_ARCHIVE_RETENTION":         "",
		"CONVERSATION_ARCHIVE_SESSION_MAX_BYTES": "",
		"CONVERSATION_ARCHIVE_TOTAL_MAX_BYTES":   "",
		"CONVERSATION_ARCHIVE_SEGMENT_MAX_BYTES": "",
		"CONVERSATION_ARCHIVE_SEGMENT_MAX_AGE":   "",
		"CONVERSATION_ARCHIVE_CLEANUP_INTERVAL":  "",
		"CONVERSATION_SUMMARY_ENABLED":           "",
		"CONVERSATION_SUMMARY_PROVIDER":          "",
		"CONVERSATION_SUMMARY_MODEL":             "",
		"CONVERSATION_SUMMARY_TRIGGER_TURNS":     "",
		"CONVERSATION_SUMMARY_KEEP_TURNS":        "",
		"CONVERSATION_SUMMARY_MAX_CHARS":         "",
		"CONVERSATION_SUMMARY_INPUT_MAX_CHARS":   "",
		"CONVERSATION_SUMMARY_TIMEOUT":           "",
		"CONVERSATION_SUMMARY_RETRY_BACKOFF":     "",
	})
	c := Load()
	if c.ConversationArchiveEnabled || c.ConversationSummaryEnabled {
		t.Fatalf("archive and summary must default off: %v/%v", c.ConversationArchiveEnabled, c.ConversationSummaryEnabled)
	}
	if c.ConversationArchiveRetention != 720*time.Hour ||
		c.ConversationArchiveSessionMax != 20<<20 ||
		c.ConversationArchiveTotalMax != 200<<20 ||
		c.ConversationArchiveSegmentMax != 2<<20 ||
		c.ConversationArchiveSegmentMaxAge != 24*time.Hour ||
		c.ConversationArchiveCleanupEvery != time.Hour {
		t.Fatalf("archive defaults = %+v", c)
	}
	if c.ConversationSummaryTriggerTurns != 12 || c.ConversationSummaryKeepTurns != 5 ||
		c.ConversationSummaryMaxChars != 1200 || c.ConversationSummaryInputMaxChars != 8000 ||
		c.ConversationSummaryTimeout != 30*time.Second || c.ConversationSummaryRetryBackoff != 10*time.Minute {
		t.Fatalf("summary defaults = %+v", c)
	}
	if c.ConversationV2Dir != filepath.Join(UserConfigDir(), "conversations-v2") {
		t.Fatalf("ConversationV2Dir = %q", c.ConversationV2Dir)
	}

	withEnv(t, map[string]string{
		"CONVERSATION_ARCHIVE_ENABLED":           "1",
		"CONVERSATION_ARCHIVE_RETENTION":         "48h",
		"CONVERSATION_ARCHIVE_SESSION_MAX_BYTES": "1024",
		"CONVERSATION_ARCHIVE_TOTAL_MAX_BYTES":   "4096",
		"CONVERSATION_ARCHIVE_SEGMENT_MAX_BYTES": "256",
		"CONVERSATION_ARCHIVE_SEGMENT_MAX_AGE":   "2h",
		"CONVERSATION_ARCHIVE_CLEANUP_INTERVAL":  "15m",
		"CONVERSATION_SUMMARY_ENABLED":           "1",
		"CONVERSATION_SUMMARY_PROVIDER":          "summary-provider",
		"CONVERSATION_SUMMARY_MODEL":             "summary-model",
		"CONVERSATION_SUMMARY_TRIGGER_TURNS":     "6",
		"CONVERSATION_SUMMARY_KEEP_TURNS":        "0",
		"CONVERSATION_SUMMARY_MAX_CHARS":         "600",
		"CONVERSATION_SUMMARY_INPUT_MAX_CHARS":   "3000",
		"CONVERSATION_SUMMARY_TIMEOUT":           "5s",
		"CONVERSATION_SUMMARY_RETRY_BACKOFF":     "2m",
	})
	c = Load()
	if !c.ConversationArchiveEnabled || !c.ConversationSummaryEnabled ||
		c.ConversationArchiveRetention != 48*time.Hour || c.ConversationArchiveSessionMax != 1024 ||
		c.ConversationArchiveTotalMax != 4096 || c.ConversationArchiveSegmentMax != 256 ||
		c.ConversationArchiveSegmentMaxAge != 2*time.Hour || c.ConversationArchiveCleanupEvery != 15*time.Minute ||
		c.ConversationSummaryProvider != "summary-provider" || c.ConversationSummaryModel != "summary-model" ||
		c.ConversationSummaryTriggerTurns != 6 || c.ConversationSummaryKeepTurns != 0 ||
		c.ConversationSummaryMaxChars != 600 || c.ConversationSummaryInputMaxChars != 3000 ||
		c.ConversationSummaryTimeout != 5*time.Second || c.ConversationSummaryRetryBackoff != 2*time.Minute {
		t.Fatalf("parsed archive config = %+v", c)
	}

	withEnv(t, map[string]string{
		"CONVERSATION_SUMMARY_TRIGGER_TURNS": "4",
		"CONVERSATION_SUMMARY_KEEP_TURNS":    "9",
	})
	c = Load()
	if c.ConversationSummaryKeepTurns != 3 {
		t.Fatalf("keep >= trigger must clamp to trigger-1, got %d", c.ConversationSummaryKeepTurns)
	}
}
