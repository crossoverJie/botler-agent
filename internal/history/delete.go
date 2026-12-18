package history

import (
	"context"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// DeleteSessionHistory removes one explicit session from its source archive and derived index.
func DeleteSessionHistory(ctx context.Context, cfg *config.Config, sessionKey string) (int, error) {
	count, err := conversation.PurgeArchives(sessionKey)
	if err != nil {
		return count, err
	}
	if Exists(cfg) {
		if _, err := ProcessDeletionIntents(ctx, cfg); err != nil {
			return count, err
		}
	}
	return count, nil
}

// DeleteProjectHistory removes matching records from local conversation archives, imported
// records, the derived index, and import tracking without touching M2 memory.
func DeleteProjectHistory(ctx context.Context, cfg *config.Config, project string) (int, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return 0, nil
	}
	release, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
	if err != nil {
		return 0, err
	}
	defer release()
	removed, err := conversation.PurgeProjectArchives(project)
	if err != nil {
		return removed, err
	}
	if !Exists(cfg) {
		return removed, nil
	}
	db, err := Open(cfg)
	if err != nil {
		return removed, err
	}
	rows, err := db.sql.QueryContext(ctx, `SELECT id, batch_id FROM history_records WHERE project=?`, project)
	if err != nil {
		db.Close()
		return removed, sqliteError(err)
	}
	var ids []string
	importedCount := 0
	batches := map[string]bool{}
	for rows.Next() {
		var id, batchID string
		if err := rows.Scan(&id, &batchID); err != nil {
			rows.Close()
			db.Close()
			return removed, err
		}
		ids = append(ids, id)
		if batchID != "" {
			importedCount++
			batches[batchID] = true
		}
	}
	rows.Close()
	db.Close()
	if err := rows.Err(); err != nil {
		return removed, err
	}
	if len(ids) > 0 {
		if _, err := deletion.Save(cfg, &deletion.Intent{
			SourceType: SourceImportedTaskLog,
			RecordIDs:  ids,
			Consumers:  []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
		}); err != nil {
			return removed, err
		}
		removed += importedCount
	}
	if len(batches) > 0 {
		manifest, err := readImportManifest(cfg)
		if err != nil {
			return removed, err
		}
		changed := false
		for sourceRef, source := range manifest.Sources {
			for _, batchID := range source.Batches {
				if batches[batchID] {
					delete(manifest.Sources, sourceRef)
					changed = true
					break
				}
			}
		}
		if changed {
			if err := writeImportManifest(cfg, manifest); err != nil {
				return removed, err
			}
		}
	}
	if _, err := ProcessDeletionIntents(ctx, cfg); err != nil {
		return removed, err
	}
	return removed, nil
}
