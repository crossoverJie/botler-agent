package history

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// Rebuild builds a complete replacement database first, then installs it only after every
// authoritative source and pending history deletion has been validated. It never scans a
// task-log root for new files or accepts newly appended content.
func Rebuild(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		cfg = config.C()
	}
	if err := rejectLegacyHistoryState(cfg); err != nil {
		return err
	}
	releaseImport, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	defer func() {
		if releaseImport != nil {
			releaseImport()
		}
	}()
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return err
	}
	if err := validateRebuildDatabase(cfg); err != nil {
		return err
	}
	if err := preflightImportManifest(manifest); err != nil {
		return err
	}
	pendingDeletions, err := pendingHistoryDeletionIntents(cfg)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(historyDir(cfg), 0o700); err != nil {
		return err
	}
	stageDir, err := os.MkdirTemp(historyDir(cfg), ".rebuild-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stageDir)
	stageCfg := *cfg
	stageCfg.MemoryDir = stageDir
	if err := buildStagedHistory(ctx, &stageCfg, manifest, pendingDeletions); err != nil {
		return err
	}
	if err := swapStagedDatabase(cfg, DBPath(&stageCfg)); err != nil {
		return err
	}
	releaseImport()
	releaseImport = nil
	for _, entry := range pendingDeletions {
		if err := deletion.Complete(cfg, entry.Path, deletion.ConsumerHistorySearch, time.Now()); err != nil {
			return err
		}
	}
	return nil
}

func preflightImportManifest(manifest importManifest) error {
	roots := map[string]importRoot{}
	for _, source := range manifest.Sources {
		roots[source.ImportRoot] = source.root()
	}
	rootPaths := make([]string, 0, len(roots))
	for path := range roots {
		rootPaths = append(rootPaths, path)
	}
	sort.Strings(rootPaths)
	for _, path := range rootPaths {
		if err := checkImportRoot(roots[path]); err != nil {
			return err
		}
	}
	refs := make([]string, 0, len(manifest.Sources))
	for ref := range manifest.Sources {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		source := manifest.Sources[ref]
		info, err := os.Stat(source.Path)
		if err != nil {
			return fmt.Errorf("tracked import source %s is unavailable: %w", source.Path, err)
		}
		if info.IsDir() {
			return fmt.Errorf("tracked import source %s is not a file", source.Path)
		}
	}
	return nil
}

func buildStagedHistory(ctx context.Context, cfg *config.Config, manifest importManifest, pending []deletion.StoredIntent) error {
	if err := IndexArchives(ctx, cfg); err != nil {
		return err
	}
	db, err := Open(cfg)
	if err != nil {
		return err
	}
	if err := replayImportManifest(ctx, db, cfg, manifest); err != nil {
		_ = db.Close()
		return err
	}
	for _, entry := range pending {
		if err := db.applyDeletionIntent(ctx, entry.Intent); err != nil {
			_ = db.Close()
			return err
		}
	}
	if _, err := db.sql.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`); err != nil {
		_ = db.Close()
		return err
	}
	var journalMode string
	if err := db.sql.QueryRowContext(ctx, `PRAGMA journal_mode=DELETE`).Scan(&journalMode); err != nil {
		_ = db.Close()
		return err
	}
	if !strings.EqualFold(journalMode, "delete") {
		_ = db.Close()
		return fmt.Errorf("seal rebuilt history database: journal_mode=%s", journalMode)
	}
	return db.Close()
}

func swapStagedDatabase(cfg *config.Config, stagedPath string) error {
	release, err := filelock.Lock(lockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()
	livePath := DBPath(cfg)
	stamp := fmt.Sprintf(".rebuild-%d", time.Now().UnixNano())
	type move struct {
		from string
		to   string
	}
	var moved []move
	rollback := func() error {
		var rollbackErr error
		for i := len(moved) - 1; i >= 0; i-- {
			if err := os.Rename(moved[i].to, moved[i].from); err != nil {
				rollbackErr = errors.Join(rollbackErr, err)
			}
		}
		return rollbackErr
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		path := livePath + suffix
		if _, statErr := os.Stat(path); statErr == nil {
			backup := path + stamp
			if err := os.Rename(path, backup); err != nil {
				return errors.Join(err, rollback())
			}
			moved = append(moved, move{from: path, to: backup})
		}
	}
	if err := os.Rename(stagedPath, livePath); err != nil {
		return errors.Join(err, rollback())
	}
	if err := os.Chmod(livePath, 0o600); err != nil {
		_ = os.Remove(livePath)
		return errors.Join(err, rollback())
	}
	return nil
}

func validateRebuildDatabase(cfg *config.Config) error {
	if !Exists(cfg) {
		return nil
	}
	if st, err := os.Stat(DBPath(cfg)); err == nil && st.Size() == 0 {
		return nil
	}
	db, err := sql.Open("sqlite", DBPath(cfg))
	if err != nil {
		return err
	}
	defer db.Close()
	version, versionErr := readSchemaVersion(db)
	if versionErr == nil {
		if version != SchemaVersion {
			return fmt.Errorf("%w: database schema version is %d; move the derived v1 database aside before rebuilding",
				ErrSchema, version)
		}
		return nil
	}
	if errors.Is(versionErr, ErrSchema) {
		return versionErr
	}
	if containsFold(versionErr.Error(), "malformed") ||
		containsFold(versionErr.Error(), "not a database") ||
		containsFold(versionErr.Error(), "database disk image") {
		return nil
	}
	return versionErr
}

func replayImportManifest(ctx context.Context, db *DB, cfg *config.Config, manifest importManifest) error {
	refs := make([]string, 0, len(manifest.Sources))
	for ref := range manifest.Sources {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, ref := range refs {
		source := manifest.Sources[ref]
		info, statErr := os.Stat(source.Path)
		if statErr != nil {
			return fmt.Errorf("tracked import source %s is unavailable: %w", source.Path, statErr)
		}
		if info.IsDir() {
			return fmt.Errorf("imported source %s is not a file", source.Path)
		}
		parsed, err := parseImportFile(cfg, source.Path, nil, time.Now(), true)
		if err != nil {
			return err
		}
		byID := map[string]importCandidate{}
		for _, candidate := range parsed.candidates {
			byID[candidate.record.ID] = candidate
		}
		for _, batchID := range source.Batches {
			ids := source.BatchRecords[batchID]
			records := make([]importCandidate, 0, len(ids))
			for _, id := range ids {
				candidate, ok := byID[id]
				if !ok {
					return fmt.Errorf("record %s from manifest batch %s is no longer present in %s; re-import explicitly",
						id, batchID, source.Path)
				}
				records = append(records, candidate)
			}
			sort.Slice(records, func(i, j int) bool { return records[i].record.ID < records[j].record.ID })
			if _, err := tx.ExecContext(ctx, `INSERT INTO history_batches
				(batch_id, source_ref, fingerprint, source_deadline, created_at, record_count, source_missing)
				VALUES(?,?,?,?,?,?,0)`,
				batchID, ref, source.Fingerprint, source.Deadline, time.Now().UnixMilli(), len(records)); err != nil {
				return err
			}
			for _, candidate := range records {
				candidate.record.BatchID = batchID
				candidate.record.SourceRef = ref
				if err := upsertRecord(ctx, tx, candidate.record, time.Now().UnixMilli()); err != nil {
					return err
				}
			}
		}
	}
	return tx.Commit()
}

// RemoveDatabase deletes only the derived database files. The import manifest and source logs
// remain authoritative and may recreate the v2 index through an explicit rebuild.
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
	return nil
}
