package history

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
	"github.com/crossoverJie/botler-agent/internal/logs"
)

// ImportOptions controls a local-only anonymous task-log import.
type ImportOptions struct {
	DryRun bool
	Until  *time.Time
}

// ImportReason reports one non-accepted record or source.
type ImportReason struct {
	Source string `json:"source,omitempty"`
	Line   int    `json:"line,omitempty"`
	Reason string `json:"reason"`
}

// ImportReport contains counts and metadata only, never imported text.
type ImportReport struct {
	DryRun    bool           `json:"dry_run"`
	Accepted  int            `json:"accepted"`
	Duplicate int            `json:"duplicate"`
	Skipped   int            `json:"skipped"`
	Corrupt   int            `json:"corrupt"`
	Expired   int            `json:"expired"`
	Reasons   []ImportReason `json:"reasons,omitempty"`
}

type importCandidate struct {
	record    Record
	source    string
	sourceRef string
}

type importFile struct {
	path        string
	sourceRef   string
	fingerprint string
	deadline    int64
	candidates  []importCandidate
	corrupt     int
	skipped     int
	expired     int
	reasons     []ImportReason
}

type importManifest struct {
	Sources map[string]importSource `json:"sources"`
}

type importSource struct {
	Path        string   `json:"path"`
	Fingerprint string   `json:"fingerprint"`
	Deadline    int64    `json:"source_deadline"`
	Batches     []string `json:"batches"`
	LastError   string   `json:"last_error,omitempty"`
}

func importManifestPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history-import-sources.json")
}

var manifestErrorCache struct {
	sync.Mutex
	path      string
	modTime   int64
	size      int64
	exists    bool
	hasErrors bool
}

func importManifestHasErrors(cfg *config.Config) bool {
	path := importManifestPath(cfg)
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		manifestErrorCache.Lock()
		if manifestErrorCache.path == path {
			manifestErrorCache.exists = false
		}
		manifestErrorCache.Unlock()
		return false
	}
	if err != nil {
		return true
	}
	modTime, size := info.ModTime().UnixNano(), info.Size()
	manifestErrorCache.Lock()
	defer manifestErrorCache.Unlock()
	if manifestErrorCache.exists && manifestErrorCache.path == path &&
		manifestErrorCache.modTime == modTime && manifestErrorCache.size == size {
		return manifestErrorCache.hasErrors
	}
	manifest, err := readImportManifest(cfg)
	hasErrors := err != nil
	if !hasErrors {
		for _, source := range manifest.Sources {
			if source.LastError != "" {
				hasErrors = true
				break
			}
		}
	}
	manifestErrorCache.path = path
	manifestErrorCache.modTime = modTime
	manifestErrorCache.size = size
	manifestErrorCache.exists = true
	manifestErrorCache.hasErrors = hasErrors
	return hasErrors
}

func importLockPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history-import.lock")
}

// ImportTaskLogs dry-runs or imports explicitly selected JSONL task logs as anonymous records.
// It accepts no identity guess: every accepted row uses the fixed imported_anonymous scope.
func ImportTaskLogs(ctx context.Context, cfg *config.Config, sourcePath string, opts ImportOptions) (ImportReport, error) {
	if cfg == nil {
		cfg = config.C()
	}
	if cfg.TaskLogRetention <= 0 {
		if opts.DryRun {
			return ImportReport{
				DryRun: true,
				Reasons: []ImportReason{{
					Source: sourcePath,
					Reason: "task-log source retention is undefined; configure TASK_LOG_RETENTION before importing",
				}},
			}, nil
		}
		return ImportReport{}, errors.New("task-log import requires TASK_LOG_RETENTION so the derived copy cannot outlive its source")
	}
	root, err := filepath.Abs(strings.TrimSpace(sourcePath))
	if err != nil {
		return ImportReport{}, err
	}
	files, err := taskLogFiles(root)
	if err != nil {
		return ImportReport{}, err
	}
	if len(files) == 0 {
		return ImportReport{}, errors.New("no .jsonl task-log files found")
	}
	key := make([]byte, 32)
	now := time.Now()
	var parsed []importFile
	report := ImportReport{DryRun: opts.DryRun}
	for _, path := range files {
		item, err := parseImportFile(cfg, key, path, opts.Until, now)
		if err != nil {
			return ImportReport{}, err
		}
		if opts.Until != nil && item.deadline > 0 && opts.Until.After(time.UnixMilli(item.deadline)) {
			return ImportReport{}, fmt.Errorf("%s: --until is later than the source retention deadline", path)
		}
		parsed = append(parsed, item)
		report.Accepted += len(item.candidates)
		report.Skipped += item.skipped
		report.Corrupt += item.corrupt
		report.Expired += item.expired
		report.Reasons = append(report.Reasons, item.reasons...)
	}
	if !opts.DryRun {
		release, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
		if err != nil {
			return ImportReport{}, err
		}
		defer release()
	}

	seen := map[string]bool{}
	candidateTotal := report.Accepted
	unique := make([]importCandidate, 0, report.Accepted)
	for _, item := range parsed {
		for _, candidate := range item.candidates {
			if seen[candidate.record.ID] {
				continue
			}
			seen[candidate.record.ID] = true
			unique = append(unique, candidate)
		}
	}
	existing, err := existingHistoryIDs(ctx, cfg, unique)
	if err != nil {
		return ImportReport{}, err
	}
	if opts.DryRun {
		newCount := 0
		for _, candidate := range unique {
			if !existing[candidate.record.ID] {
				newCount++
			}
		}
		report.Accepted = newCount
		report.Duplicate = candidateTotal - newCount
		return report, nil
	}
	if len(unique) == 0 {
		report.Accepted = 0
		report.Duplicate = 0
		if !Exists(cfg) {
			return report, nil
		}
		if _, err := os.Stat(keyPath(cfg)); os.IsNotExist(err) {
			return ImportReport{}, fmt.Errorf("%w: history scope key is missing; rebuild explicitly rather than rotating scopes", ErrUnavailable)
		}
		key, err = ensureKey(cfg)
		if err != nil {
			return ImportReport{}, err
		}
		manifest, err := readImportManifest(cfg)
		if err != nil {
			return report, err
		}
		changedSources := map[string]bool{}
		for _, item := range parsed {
			sourceRef := opaqueScopeID(key, "import_source", item.path)
			previous := manifest.Sources[sourceRef]
			if previous.Fingerprint != "" && previous.Fingerprint != item.fingerprint {
				changedSources[sourceRef] = true
			}
		}
		if len(changedSources) == 0 {
			return report, nil
		}
		db, err := Open(cfg)
		if err != nil {
			return report, err
		}
		tx, err := db.sql.BeginTx(ctx, nil)
		if err != nil {
			db.Close()
			return report, err
		}
		for sourceRef := range changedSources {
			for _, batchID := range manifest.Sources[sourceRef].Batches {
				if err := deleteBatchRowsTx(ctx, tx, batchID); err != nil {
					_ = tx.Rollback()
					db.Close()
					return report, err
				}
			}
			delete(manifest.Sources, sourceRef)
		}
		if err := tx.Commit(); err != nil {
			db.Close()
			return report, err
		}
		db.Close()
		if err := writeImportManifest(cfg, manifest); err != nil {
			return report, err
		}
		return report, nil
	}
	if Exists(cfg) {
		if _, err := os.Stat(keyPath(cfg)); os.IsNotExist(err) {
			return ImportReport{}, fmt.Errorf("%w: history scope key is missing; rebuild explicitly rather than rotating scopes", ErrUnavailable)
		}
	}
	key, err = ensureKey(cfg)
	if err != nil {
		return ImportReport{}, err
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return report, err
	}
	refByPath := make(map[string]string, len(parsed))
	changedSources := map[string]bool{}
	for i := range parsed {
		parsed[i].sourceRef = opaqueScopeID(key, "import_source", parsed[i].path)
		refByPath[parsed[i].path] = parsed[i].sourceRef
		if previous := manifest.Sources[parsed[i].sourceRef]; previous.Fingerprint != "" &&
			previous.Fingerprint != parsed[i].fingerprint {
			changedSources[parsed[i].sourceRef] = true
		}
		for j := range parsed[i].candidates {
			parsed[i].candidates[j].sourceRef = parsed[i].sourceRef
			parsed[i].candidates[j].record.SourceRef = parsed[i].sourceRef
			parsed[i].candidates[j].record.ScopeID = AnonymousScope(key)
		}
	}
	insert := make([]importCandidate, 0, len(unique))
	for i := range unique {
		unique[i].sourceRef = refByPath[unique[i].source]
		unique[i].record.SourceRef = unique[i].sourceRef
		unique[i].record.ScopeID = AnonymousScope(key)
		if !existing[unique[i].record.ID] || changedSources[unique[i].sourceRef] {
			insert = append(insert, unique[i])
		}
	}
	sort.Slice(insert, func(i, j int) bool { return insert[i].record.ID < insert[j].record.ID })
	report.Accepted = len(insert)
	report.Duplicate = candidateTotal - len(insert)
	if len(insert) == 0 {
		return report, nil
	}

	db, err := Open(cfg)
	if err != nil {
		return ImportReport{}, err
	}
	defer db.Close()
	tx, err := db.sql.BeginTx(ctx, nil)
	if err != nil {
		return ImportReport{}, err
	}
	defer tx.Rollback()
	nowMS := now.UnixMilli()
	bySource := map[string][]importCandidate{}
	for _, candidate := range insert {
		bySource[candidate.sourceRef] = append(bySource[candidate.sourceRef], candidate)
	}
	sourceList := make([]string, 0, len(bySource))
	for sourceRef := range bySource {
		sourceList = append(sourceList, sourceRef)
	}
	sort.Strings(sourceList)
	batches := map[string]string{}
	for _, sourceRef := range sourceList {
		batchID, err := newImportBatchID()
		if err != nil {
			return ImportReport{}, err
		}
		batches[sourceRef] = batchID
		candidates := bySource[sourceRef]
		deadline := int64(0)
		fingerprint := ""
		for _, candidate := range candidates {
			candidate.record.BatchID = batchID
			if err := upsertRecord(ctx, tx, candidate.record, nowMS); err != nil {
				return ImportReport{}, err
			}
			for _, item := range parsed {
				if item.sourceRef == sourceRef {
					if deadline == 0 || item.deadline < deadline {
						deadline = item.deadline
					}
					fingerprint = item.fingerprint
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_batches
			(batch_id, source_ref, fingerprint, source_deadline, created_at, record_count, source_missing)
			VALUES(?,?,?,?,?,?,0)`,
			batchID, sourceRef, fingerprint, deadline, nowMS, len(candidates)); err != nil {
			return ImportReport{}, err
		}
		for _, oldBatch := range manifest.Sources[sourceRef].Batches {
			if oldBatch == batchID {
				continue
			}
			if err := deleteBatchRowsTx(ctx, tx, oldBatch); err != nil {
				return ImportReport{}, err
			}
		}
	}
	for _, item := range parsed {
		if len(item.candidates) == 0 {
			continue
		}
		batchID := batches[item.sourceRef]
		if batchID == "" {
			continue
		}
		entry := manifest.Sources[item.sourceRef]
		entry.Path = item.path
		entry.Fingerprint = item.fingerprint
		entry.Deadline = item.deadline
		entry.Batches = []string{batchID}
		entry.LastError = ""
		manifest.Sources[item.sourceRef] = entry
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		return report, err
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	if err := db.enforceSizeLimit(); err != nil {
		return report, err
	}
	return report, nil
}

func taskLogFiles(root string) ([]string, error) {
	st, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !st.IsDir() {
		return []string{root}, nil
	}
	var files []string
	err = filepath.WalkDir(root, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		if strings.HasSuffix(strings.ToLower(entry.Name()), ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func parseImportFile(cfg *config.Config, key []byte, path string, until *time.Time, now time.Time) (importFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return importFile{}, fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(raw)
	item := importFile{
		path:        path,
		sourceRef:   opaqueScopeID(key, "import_source", path),
		fingerprint: hex.EncodeToString(sum[:]),
	}
	scanner := bufio.NewScanner(strings.NewReader(string(raw)))
	scanner.Buffer(make([]byte, 0, 64*1024), 32<<20)
	lineOrdinal := 0
	for scanner.Scan() {
		lineOrdinal++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry logs.TaskLog
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			item.corrupt++
			item.reasons = append(item.reasons, ImportReason{Source: path, Line: lineOrdinal, Reason: "invalid JSON"})
			continue
		}
		text, ok := importedVisibleText(entry)
		if !ok {
			item.skipped++
			continue
		}
		deadline := sourceRetentionDeadline(entry.StartedAt, cfg.TaskLogRetention)
		if until != nil && until.Before(time.UnixMilli(deadline)) {
			deadline = until.UnixMilli()
		}
		if deadline <= now.UnixMilli() {
			item.expired++
			continue
		}
		if item.deadline == 0 || deadline < item.deadline {
			item.deadline = deadline
		}
		contentHash := sha256.Sum256([]byte(text))
		id := deletion.ImportedTaskLogID(entry.TaskID, entry.Phase, entry.StartedAt, lineOrdinal, hex.EncodeToString(contentHash[:]))
		item.candidates = append(item.candidates, importCandidate{
			source: path, sourceRef: item.sourceRef,
			record: Record{
				ID:                id,
				SourceType:        SourceImportedTaskLog,
				SourceRecordID:    id,
				SourceRef:         item.sourceRef,
				OriginSource:      entry.Source,
				TaskID:            entry.TaskID,
				Phase:             entry.Phase,
				Status:            string(entry.Status),
				ScopeID:           AnonymousScope(key),
				Project:           importedProject(entry),
				CreatedAt:         entry.StartedAt,
				Text:              text,
				OriginalChars:     len([]rune(text)),
				ImportedAnonymous: true,
			},
		})
	}
	if err := scanner.Err(); err != nil {
		return importFile{}, fmt.Errorf("scan %s: %w", path, err)
	}
	if item.deadline == 0 && len(item.candidates) > 0 {
		item.deadline = now.Add(cfg.TaskLogRetention).UnixMilli()
	}
	return item, nil
}

func importedVisibleText(entry logs.TaskLog) (string, bool) {
	if entry.Phase != logs.PhaseExecute {
		return "", false
	}
	switch entry.Status {
	case logs.StatusSuccess, logs.StatusAutoFixed, logs.StatusUnknownProject:
	default:
		return "", false
	}
	user := strings.TrimSpace(entry.UserMessage)
	reply := strings.TrimSpace(entry.ReplyText)
	if user == "" && reply == "" {
		return "", false
	}
	if strings.HasPrefix(user, "/") && reply == "" {
		return "", false
	}
	return deletion.ImportedVisibleText(user, reply), true
}

func importedProject(entry logs.TaskLog) string {
	projects := uniqueProjects(entry.Projects)
	if len(projects) == 1 {
		return projects[0]
	}
	if len(projects) == 0 && entry.Project != nil {
		value := strings.TrimSpace(*entry.Project)
		if value != "" && !strings.HasPrefix(value, "__") {
			return value
		}
	}
	return ""
}

func sourceRetentionDeadline(startedAt int64, retention time.Duration) int64 {
	t := time.UnixMilli(startedAt).In(time.Local)
	nextDay := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, time.Local)
	return nextDay.Add(retention).UnixMilli()
}

func existingHistoryIDs(ctx context.Context, cfg *config.Config, candidates []importCandidate) (map[string]bool, error) {
	out := map[string]bool{}
	if len(candidates) == 0 || !Exists(cfg) {
		return out, nil
	}
	db, err := openReadOnly(cfg)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.record.ID)
	}
	for start := 0; start < len(ids); start += 400 {
		end := start + 400
		if end > len(ids) {
			end = len(ids)
		}
		marks, args := placeholders(ids[start:end])
		rows, err := db.QueryContext(ctx, `SELECT id FROM history_records WHERE id IN (`+marks+`)`, args...)
		if err != nil {
			return nil, sqliteError(err)
		}
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = true
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func newImportBatchID() (string, error) {
	var data [12]byte
	if _, err := rand.Read(data[:]); err != nil {
		return "", err
	}
	return "impbatch_" + hex.EncodeToString(data[:]), nil
}

func readImportManifest(cfg *config.Config) (importManifest, error) {
	manifest := importManifest{Sources: map[string]importSource{}}
	raw, err := os.ReadFile(importManifestPath(cfg))
	if err != nil {
		if os.IsNotExist(err) {
			return manifest, nil
		}
		return manifest, err
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return manifest, err
	}
	if manifest.Sources == nil {
		manifest.Sources = map[string]importSource{}
	}
	return manifest, nil
}

func writeImportManifest(cfg *config.Config, manifest importManifest) error {
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return deletion.WriteAtomic(importManifestPath(cfg), append(body, '\n'), 0o600)
}

// SyncImportedSources hides and deletes batches whose source file disappeared or whose retention
// deadline passed. Permission failures keep the rows available and report an error.
func SyncImportedSources(ctx context.Context, cfg *config.Config) error {
	release, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return err
	}
	if len(manifest.Sources) == 0 {
		return nil
	}
	db, err := Open(cfg)
	if err != nil {
		return err
	}
	defer db.Close()
	changed := false
	var problems []error
	for sourceRef, source := range manifest.Sources {
		expired := source.Deadline > 0 && source.Deadline <= time.Now().UnixMilli()
		_, statErr := os.Stat(source.Path)
		missing := os.IsNotExist(statErr)
		if statErr != nil && !os.IsNotExist(statErr) {
			problem := fmt.Errorf("check imported source: %w", statErr)
			source.LastError = problem.Error()
			manifest.Sources[sourceRef] = source
			changed = true
			problems = append(problems, problem)
			continue
		}
		if missing || expired {
			for _, batchID := range source.Batches {
				if err := db.hideAndDeleteBatch(ctx, batchID); err != nil {
					return err
				}
			}
			delete(manifest.Sources, sourceRef)
			changed = true
			continue
		}
		fingerprint, err := fileFingerprint(source.Path)
		if err != nil {
			problem := fmt.Errorf("read imported source: %w", err)
			source.LastError = problem.Error()
			manifest.Sources[sourceRef] = source
			changed = true
			problems = append(problems, problem)
			continue
		}
		if fingerprint != source.Fingerprint {
			problem := fmt.Errorf("imported source changed; re-import it explicitly: %s", source.Path)
			source.LastError = problem.Error()
			manifest.Sources[sourceRef] = source
			changed = true
			problems = append(problems, problem)
		} else if source.LastError != "" {
			source.LastError = ""
			manifest.Sources[sourceRef] = source
			changed = true
		}
	}
	if changed {
		if err := writeImportManifest(cfg, manifest); err != nil {
			return err
		}
	}
	return errors.Join(problems...)
}

func fileFingerprint(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (d *DB) hideAndDeleteBatch(ctx context.Context, batchID string) error {
	if _, err := d.sql.ExecContext(ctx, `UPDATE history_batches SET source_missing=1 WHERE batch_id=?`, batchID); err != nil {
		return sqliteError(err)
	}
	intent := deletion.Intent{
		OperationID: deletion.NewOperationID(),
		SourceType:  SourceImportedTaskLog,
		BatchID:     batchID,
		Consumers:   []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
	}
	return d.applyDeletionIntent(ctx, intent)
}

func deleteBatchRowsTx(ctx context.Context, tx *sql.Tx, batchID string) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM history_records WHERE batch_id=?`, batchID)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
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
	_, err = tx.ExecContext(ctx, `DELETE FROM history_batches WHERE batch_id=?`, batchID)
	return err
}
