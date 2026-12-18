package history

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// Rebuild archives the derived database and reconstructs it from current trusted sources. The
// installation scope key is intentionally retained: rotating or deleting it would make existing
// scopes unverifiable.
func Rebuild(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		cfg = config.C()
	}
	if Exists(cfg) {
		if _, err := os.Stat(keyPath(cfg)); os.IsNotExist(err) {
			return fmt.Errorf("%w: history scope key is missing; refusing to rotate scopes", ErrUnavailable)
		}
		if _, err := ensureKey(cfg); err != nil {
			return fmt.Errorf("%w: history scope key is invalid", ErrUnavailable)
		}
	}
	if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
		return err
	}
	release, err := filelock.Lock(lockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	manifest, _ := readImportManifest(cfg)
	path := DBPath(cfg)
	stamp := fmt.Sprintf(".rebuild-%d", time.Now().Unix())
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, statErr := os.Stat(path + suffix); statErr == nil {
			if err := os.Rename(path+suffix, path+suffix+stamp); err != nil {
				release()
				return err
			}
		}
	}
	release()
	if err := IndexArchives(ctx, cfg); err != nil {
		return err
	}
	for _, source := range manifest.Sources {
		if source.Deadline > 0 && source.Deadline <= time.Now().UnixMilli() {
			continue
		}
		if _, err := os.Stat(source.Path); err != nil {
			continue
		}
		until := time.UnixMilli(source.Deadline)
		if _, err := ImportTaskLogs(ctx, cfg, source.Path, ImportOptions{Until: &until}); err != nil {
			return err
		}
	}
	if _, err := ProcessDeletionIntents(ctx, cfg); err != nil {
		return err
	}
	return SyncImportedSources(ctx, cfg)
}

// RemoveDatabase deletes only the derived database files. Sources and the scope key remain.
func RemoveDatabase(cfg *config.Config) error {
	if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
		return err
	}
	release, err := filelock.Lock(lockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()
	path := DBPath(cfg)
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if removeErr := os.Remove(path + suffix); removeErr != nil && !os.IsNotExist(removeErr) {
			return removeErr
		}
	}
	_ = os.Remove(filepath.Join(historyDir(cfg), "history-import-sources.json"))
	return nil
}
