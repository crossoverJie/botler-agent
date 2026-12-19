package history

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"time"
	"unicode"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/deletion"
)

// MaintenanceStatus is the content-free health state of the derived index.
type MaintenanceStatus struct {
	Available        bool   `json:"available"`
	StoreMode        string `json:"store_mode"`
	DBPath           string `json:"-"`
	DBSize           int64  `json:"db_size"`
	MaxDBBytes       int64  `json:"max_db_bytes"`
	SchemaVersion    int    `json:"schema_version"`
	Records          int64  `json:"records"`
	IndexedSources   int64  `json:"indexed_sources"`
	MissingSources   int64  `json:"missing_sources"`
	PendingDeletions int64  `json:"pending_deletions"`
	OldestDeletionAt int64  `json:"oldest_deletion_at,omitempty"`
	LastIndexedAt    int64  `json:"last_indexed_at,omitempty"`
	SizeLimitReached bool   `json:"size_limit_reached"`
	LastError        string `json:"last_error,omitempty"`
}

// Maintain processes mandatory deletions even when new indexing is disabled. New archive and log
// indexing runs only while the search feature is enabled.
func Maintain(ctx context.Context, cfg *config.Config) MaintenanceStatus {
	if cfg == nil {
		cfg = config.C()
	}
	status := Status(ctx, cfg)
	if _, err := ProcessDeletionIntents(ctx, cfg); err != nil {
		status.LastError = err.Error()
	}
	if cfg.HistorySearchEnabled {
		if err := IndexArchives(ctx, cfg); err != nil {
			status.LastError = err.Error()
		}
	}
	if Exists(cfg) {
		if err := SyncImportedSources(ctx, cfg); err != nil && status.LastError == "" {
			status.LastError = err.Error()
		}
	}
	after := Status(ctx, cfg)
	if after.LastError == "" {
		after.LastError = status.LastError
	}
	return after
}

// StartMaintenance runs mandatory deletion reconciliation and optional indexing until ctx is done.
func StartMaintenance(ctx context.Context, cfg *config.Config, warnf func(string, ...any)) {
	if cfg == nil {
		cfg = config.C()
	}
	if !Exists(cfg) && !cfg.HistorySearchEnabled {
		return
	}
	interval := cfg.HistoryIndexInterval
	if interval <= 0 {
		interval = 5 * time.Minute
	}
	run := func() {
		status := Maintain(ctx, cfg)
		if status.LastError != "" && warnf != nil {
			warnf("[history] maintenance: %s", status.LastError)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

// ProcessDeletionIntents removes rows, auxiliary terms and FTS entries in one transaction, then
// confirms the durable intent. Database failure leaves the intent pending and search hides it.
func ProcessDeletionIntents(ctx context.Context, cfg *config.Config) (int, error) {
	pending, err := pendingHistoryDeletionIntents(cfg)
	if err != nil {
		return 0, err
	}
	if len(pending) == 0 {
		return 0, nil
	}
	db, err := Open(cfg)
	if err != nil {
		return 0, err
	}
	defer db.Close()
	completed := 0
	for _, entry := range pending {
		if err := db.applyDeletionIntent(ctx, entry.Intent); err != nil {
			return completed, err
		}
		if err := deletion.Complete(cfg, entry.Path, deletion.ConsumerHistorySearch, time.Now()); err != nil {
			return completed, err
		}
		completed++
	}
	return completed, nil
}

func pendingHistoryDeletionIntents(cfg *config.Config) ([]deletion.StoredIntent, error) {
	stored, err := deletion.List(cfg)
	if err != nil {
		return nil, err
	}
	pending := make([]deletion.StoredIntent, 0, len(stored))
	for _, entry := range stored {
		if !hasPendingConsumer(entry.Intent, deletion.ConsumerHistorySearch) {
			continue
		}
		pending = append(pending, entry)
	}
	return pending, nil
}

func hasPendingConsumer(intent deletion.Intent, name string) bool {
	for _, consumer := range intent.Consumers {
		if consumer.Name == name && !consumer.Done {
			return true
		}
	}
	return false
}

func (d *DB) applyDeletionIntent(ctx context.Context, intent deletion.Intent) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return sqliteError(err)
	}
	defer tx.Rollback()
	ids, err := selectIntentRecordIDs(ctx, tx, intent)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_bigrams WHERE record_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_unigrams WHERE record_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_fts WHERE record_id=?`, id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM history_records WHERE id=?`, id); err != nil {
			return err
		}
	}
	if intent.SourceType == SourceImportedTaskLog && intent.BatchID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE history_batches SET source_missing=1 WHERE batch_id=?`, intent.BatchID); err != nil {
			return err
		}
	}
	return sqliteError(tx.Commit())
}

func selectIntentRecordIDs(ctx context.Context, tx *sql.Tx, intent deletion.Intent) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	addRows := func(ctx context.Context, query string, args ...any) error {
		rows, err := tx.QueryContext(ctx, query, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			if !seen[id] {
				seen[id] = true
				out = append(out, id)
			}
		}
		return rows.Err()
	}
	for _, id := range intent.RecordIDs {
		if err := addRows(ctx, `SELECT id FROM history_records WHERE id=?`, id); err != nil {
			return nil, err
		}
	}
	for _, value := range intent.SeqRanges {
		if intent.SourceType == "" || intent.SessionRef == "" {
			continue
		}
		if err := addRows(ctx, `SELECT id FROM history_records
			WHERE source_type=? AND source_ref=? AND epoch=? AND seq>=? AND seq<=?`,
			intent.SourceType, intent.SessionRef, value.Epoch, value.First, value.Last); err != nil {
			return nil, err
		}
	}
	if intent.BatchID != "" {
		if err := addRows(ctx, `SELECT id FROM history_records WHERE batch_id=?`, intent.BatchID); err != nil {
			return nil, err
		}
	}
	if intent.SourceType == SourceConversationArchive && intent.SessionRef != "" &&
		len(intent.RecordIDs) == 0 && len(intent.SeqRanges) == 0 {
		if err := addRows(ctx, `SELECT id FROM history_records WHERE source_type=? AND source_ref=?`,
			intent.SourceType, intent.SessionRef); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// IndexArchives incrementally upserts committed conversation archive records. A failed or corrupt
// source never advances its watermark and never triggers deletion of that source's indexed rows.
func IndexArchives(ctx context.Context, cfg *config.Config) error {
	scan, err := conversation.ScanHistoryArchives()
	if err != nil {
		return err
	}
	db, err := Open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	grouped := map[string][]conversation.HistoryArchiveRecord{}
	for _, record := range scan.Records {
		grouped[record.SessionRef] = append(grouped[record.SessionRef], record)
	}
	refs := make([]string, 0, len(scan.Sources))
	for ref := range scan.Sources {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	var firstErr error
	for _, ref := range refs {
		records := grouped[ref]
		sort.Slice(records, func(i, j int) bool {
			if records[i].Seq != records[j].Seq {
				return records[i].Seq < records[j].Seq
			}
			return records[i].ID < records[j].ID
		})
		cursor, err := db.sourceCursor(ctx, SourceConversationArchive, ref)
		if err != nil {
			return err
		}
		if err := db.indexArchiveSource(ctx, ref, records, cursor); err != nil {
			if errors.Is(err, ErrTooLarge) {
				return err
			}
			_ = db.recordSourceError(ctx, SourceConversationArchive, ref, err)
			if firstErr == nil {
				firstErr = err
			}
		}
	}
	for ref, sourceErr := range scan.Failed {
		_ = db.recordSourceError(ctx, SourceConversationArchive, ref, sourceErr)
		if firstErr == nil {
			firstErr = sourceErr
		}
	}
	if err := db.reconcileMissingArchiveSources(ctx, scan); err != nil {
		return err
	}
	return firstErr
}

func (d *DB) sourceCursor(ctx context.Context, sourceType, sourceRef string) (uint64, error) {
	var cursor int64
	err := d.sql.QueryRowContext(ctx, `SELECT cursor_seq FROM history_sources
		WHERE source_type=? AND source_ref=?`, sourceType, sourceRef).Scan(&cursor)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, sqliteError(err)
	}
	if cursor < 0 {
		return 0, nil
	}
	return uint64(cursor), nil
}

func (d *DB) indexArchiveSource(ctx context.Context, ref string, records []conversation.HistoryArchiveRecord, cursor uint64) error {
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return sqliteError(err)
	}
	defer tx.Rollback()
	maxSeq := cursor
	committedSeq := cursor
	pending := 0
	for _, source := range records {
		if source.Seq <= cursor {
			continue
		}
		record := Record{
			ID:             "arc_" + source.ID,
			SourceType:     SourceConversationArchive,
			SourceRecordID: source.ID,
			SourceRef:      source.SessionRef,
			OriginSource:   SourceConversationArchive,
			Project:        source.Project,
			CreatedAt:      source.Time,
			Epoch:          source.Epoch,
			Seq:            source.Seq,
			Text:           source.Text,
			OriginalChars:  len([]rune(source.Text)),
		}
		if err := upsertRecord(ctx, tx, record, time.Now().UnixMilli()); err != nil {
			return err
		}
		if source.Seq > maxSeq {
			maxSeq = source.Seq
		}
		pending++
		if pending >= 200 {
			if err := tx.Commit(); err != nil {
				return sqliteError(err)
			}
			committedSeq = maxSeq
			if err := d.enforceSizeLimit(); err != nil {
				_ = d.recordSourceErrorWithCursor(ctx, SourceConversationArchive, ref, committedSeq, err)
				return err
			}
			tx, err = d.sql.BeginTx(ctx, nil)
			if err != nil {
				return sqliteError(err)
			}
			defer tx.Rollback()
			pending = 0
		}
	}
	now := time.Now().UnixMilli()
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_sources
		(source_type, source_ref, cursor_seq, source_missing, last_error, updated_at)
		VALUES(?,?,?,0,'',?)
		ON CONFLICT(source_type, source_ref) DO UPDATE SET
		cursor_seq=excluded.cursor_seq, source_missing=0, last_error='', updated_at=excluded.updated_at`,
		SourceConversationArchive, ref, int64(maxSeq), now); err != nil {
		return sqliteError(err)
	}
	if err := tx.Commit(); err != nil {
		return sqliteError(err)
	}
	committedSeq = maxSeq
	if err := d.enforceSizeLimit(); err != nil {
		_ = d.recordSourceErrorWithCursor(ctx, SourceConversationArchive, ref, committedSeq, err)
		return err
	}
	return nil
}

func (d *DB) recordSourceError(ctx context.Context, sourceType, sourceRef string, sourceErr error) error {
	message := ""
	if sourceErr != nil {
		message = sourceErr.Error()
	}
	_, err := d.sql.ExecContext(ctx, `INSERT INTO history_sources
		(source_type, source_ref, cursor_seq, source_missing, last_error, updated_at)
		VALUES(?,?,0,0,?,?)
		ON CONFLICT(source_type, source_ref) DO UPDATE SET
		last_error=excluded.last_error, updated_at=excluded.updated_at`,
		sourceType, sourceRef, message, time.Now().UnixMilli())
	return sqliteError(err)
}

func (d *DB) recordSourceErrorWithCursor(ctx context.Context, sourceType, sourceRef string, cursor uint64, sourceErr error) error {
	message := ""
	if sourceErr != nil {
		message = sourceErr.Error()
	}
	_, err := d.sql.ExecContext(ctx, `INSERT INTO history_sources
		(source_type, source_ref, cursor_seq, source_missing, last_error, updated_at)
		VALUES(?,?,?,0,?,?)
		ON CONFLICT(source_type, source_ref) DO UPDATE SET
		cursor_seq=excluded.cursor_seq, last_error=excluded.last_error, updated_at=excluded.updated_at`,
		sourceType, sourceRef, int64(cursor), message, time.Now().UnixMilli())
	return sqliteError(err)
}

func (d *DB) reconcileMissingArchiveSources(ctx context.Context, scan conversation.HistoryArchiveScan) error {
	rows, err := d.sql.QueryContext(ctx, `SELECT source_ref FROM history_records
		WHERE source_type=? UNION SELECT source_ref FROM history_sources WHERE source_type=?`,
		SourceConversationArchive, SourceConversationArchive)
	if err != nil {
		return sqliteError(err)
	}
	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			rows.Close()
			return err
		}
		refs = append(refs, ref)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, ref := range refs {
		if _, ok := scan.Sources[ref]; ok {
			continue
		}
		if _, failed := scan.Failed[ref]; failed {
			continue
		}
		if _, err := os.Stat(d.archiveRootForRef(ref)); err == nil {
			continue
		}
		intent := deletion.Intent{
			OperationID: deletion.NewOperationID(),
			SourceType:  SourceConversationArchive,
			SessionRef:  ref,
			BatchID:     "source-missing",
			Consumers:   []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
		}
		if err := d.applyDeletionIntent(ctx, intent); err != nil {
			return err
		}
		if _, err := d.sql.ExecContext(ctx, `UPDATE history_sources SET source_missing=1, updated_at=?
			WHERE source_type=? AND source_ref=?`, time.Now().UnixMilli(), SourceConversationArchive, ref); err != nil {
			return sqliteError(err)
		}
	}
	return nil
}

func (d *DB) archiveRootForRef(ref string) string {
	base := d.cfg.ConversationV2Dir
	if base == "" {
		base = filepath.Join(config.UserConfigDir(), "conversations-v2")
	}
	return filepath.Join(base, ref)
}

func upsertRecord(ctx context.Context, tx *sql.Tx, record Record, indexedAt int64) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM history_bigrams WHERE record_id=?`, record.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM history_unigrams WHERE record_id=?`, record.ID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM history_fts WHERE record_id=?`, record.ID); err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(record.Text))
	record.ContentHash = hex.EncodeToString(sum[:])
	if _, err := tx.ExecContext(ctx, `INSERT INTO history_records
		(id, source_type, source_record_id, source_ref, origin_source, batch_id, task_id, phase, status,
		 project, content_hash,
		 created_at, epoch, seq, text, original_chars, indexed_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
		source_type=excluded.source_type, source_record_id=excluded.source_record_id,
		source_ref=excluded.source_ref, origin_source=excluded.origin_source,
		batch_id=excluded.batch_id, task_id=excluded.task_id,
		phase=excluded.phase, status=excluded.status,
		project=excluded.project, content_hash=excluded.content_hash, created_at=excluded.created_at,
		epoch=excluded.epoch, seq=excluded.seq, text=excluded.text,
		original_chars=excluded.original_chars, indexed_at=excluded.indexed_at`,
		record.ID, record.SourceType, record.SourceRecordID, record.SourceRef, record.OriginSource,
		record.BatchID,
		record.TaskID, record.Phase, record.Status,
		record.Project, record.ContentHash, record.CreatedAt, int64(record.Epoch),
		int64(record.Seq), record.Text, record.OriginalChars, indexedAt); err != nil {
		return err
	}
	bigrams, unigrams := hanTerms(record.Text)
	for _, term := range bigrams {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO history_bigrams(term, record_id) VALUES(?,?)`, term, record.ID); err != nil {
			return err
		}
	}
	for _, term := range unigrams {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO history_unigrams(term, record_id) VALUES(?,?)`, term, record.ID); err != nil {
			return err
		}
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO history_fts(record_id, body) VALUES(?,?)`, record.ID, record.Text)
	return err
}

func hanTerms(text string) (bigrams, unigrams []string) {
	var run []rune
	flush := func() {
		if len(run) == 0 {
			return
		}
		for _, r := range run {
			unigrams = appendUnique(unigrams, string(r))
		}
		if len(run) >= 2 {
			for i := 0; i+1 < len(run); i++ {
				bigrams = appendUnique(bigrams, string(run[i:i+2]))
			}
		}
		run = run[:0]
	}
	for _, r := range []rune(text) {
		if unicode.In(r, unicode.Han) {
			run = append(run, r)
			continue
		}
		flush()
	}
	flush()
	return bigrams, unigrams
}

// Status returns bounded metadata without user-visible history text.
func Status(ctx context.Context, cfg *config.Config) MaintenanceStatus {
	if cfg == nil {
		cfg = config.C()
	}
	status := MaintenanceStatus{
		DBPath:     DBPath(cfg),
		MaxDBBytes: cfg.HistoryMaxDBBytes,
		StoreMode:  StoreMode,
	}
	if err := rejectLegacyHistoryState(cfg); err != nil {
		status.LastError = err.Error()
		return withRawSchemaVersion(status, status.DBPath)
	}
	if !Exists(cfg) {
		if manifest, err := readImportManifest(cfg); err != nil {
			status.LastError = err.Error()
		} else if len(manifest.Sources) > 0 {
			status.LastError = "history import manifest exists without a history database; run history rebuild explicitly"
		}
		return status
	}
	if st, err := os.Stat(status.DBPath); err == nil {
		status.DBSize = st.Size()
	}
	stored, err := deletion.List(cfg)
	if err == nil {
		for _, entry := range stored {
			if !hasPendingConsumer(entry.Intent, deletion.ConsumerHistorySearch) {
				continue
			}
			status.PendingDeletions++
			if status.OldestDeletionAt == 0 || entry.Intent.CreatedAt < status.OldestDeletionAt {
				status.OldestDeletionAt = entry.Intent.CreatedAt
			}
		}
	} else {
		status.LastError = err.Error()
	}
	db, err := Open(cfg)
	if err != nil {
		status = withRawSchemaVersion(status, status.DBPath)
		if status.LastError == "" {
			status.LastError = err.Error()
		}
		return status
	}
	defer db.Close()
	status.Available = true
	status.SchemaVersion, _ = db.SchemaVersion()
	_ = db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_records`).Scan(&status.Records)
	_ = db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_sources`).Scan(&status.IndexedSources)
	_ = db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_sources WHERE source_missing=1`).Scan(&status.MissingSources)
	var missingBatches int64
	_ = db.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM history_batches WHERE source_missing=1`).Scan(&missingBatches)
	status.MissingSources += missingBatches
	var last sql.NullInt64
	_ = db.sql.QueryRowContext(ctx, `SELECT MAX(updated_at) FROM history_sources`).Scan(&last)
	if last.Valid {
		status.LastIndexedAt = last.Int64
	}
	var sourceError sql.NullString
	_ = db.sql.QueryRowContext(ctx, `SELECT last_error FROM history_sources
		WHERE last_error<>'' ORDER BY updated_at DESC LIMIT 1`).Scan(&sourceError)
	if sourceError.Valid && sourceError.String != "" {
		status.LastError = sourceError.String
	}
	status.SizeLimitReached = cfg.HistoryMaxDBBytes > 0 && status.DBSize > cfg.HistoryMaxDBBytes
	if manifest, manifestErr := readImportManifest(cfg); manifestErr == nil {
		for _, source := range manifest.Sources {
			if source.LastError != "" {
				status.LastError = source.LastError
				break
			}
		}
	} else if status.LastError == "" {
		status.LastError = manifestErr.Error()
	}
	return status
}

func withRawSchemaVersion(status MaintenanceStatus, path string) MaintenanceStatus {
	if st, err := os.Stat(path); err != nil || st.Size() == 0 {
		return status
	}
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String()+"?mode=ro")
	if err != nil {
		return status
	}
	defer db.Close()
	version, err := readSchemaVersion(db)
	if err == nil {
		status.SchemaVersion = version
	}
	return status
}
