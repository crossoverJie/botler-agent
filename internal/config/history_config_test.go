package config

import (
	"testing"
	"time"
)

func TestHistorySearchConfig(t *testing.T) {
	withEnv(t, map[string]string{
		"HISTORY_SEARCH_ENABLED":     "1",
		"HISTORY_AUTO_RECALL":        "1",
		"HISTORY_INDEX_INTERVAL":     "15m",
		"HISTORY_MAX_DB_BYTES":       "12345",
		"HISTORY_BOUNDED_LIKE_LIMIT": "321",
		"HISTORY_RECALL_MAX_RESULTS": "2",
		"TASK_LOG_RETENTION":         "48h",
		"MEMORY_DIR":                 "/tmp/history-config-test",
	})
	cfg := Load()
	if !cfg.HistorySearchEnabled || !cfg.HistoryAutoRecall ||
		cfg.HistoryIndexInterval != 15*time.Minute ||
		cfg.HistoryMaxDBBytes != 12345 ||
		cfg.HistoryBoundedLikeLimit != 321 ||
		cfg.HistoryRecallMaxResults != 2 ||
		cfg.TaskLogRetention != 48*time.Hour {
		t.Fatalf("history config: %+v", cfg)
	}
}
