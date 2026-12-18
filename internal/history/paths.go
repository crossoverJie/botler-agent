package history

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
)

func historyDir(cfg *config.Config) string {
	return deletion.MemoryDir(cfg)
}

// DBPath returns the derived database path.
func DBPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history.sqlite")
}

func sourceRef(prefix, value string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(value)))
	return prefix + "_" + hex.EncodeToString(sum[:16])
}

func lockPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history.lock")
}
