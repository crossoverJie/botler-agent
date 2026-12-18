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

const importManifestVersion = 2

// ImportOptions controls an explicit task-log import into the global history index.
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

type importRoot struct {
	Path   string
	Device int64
	Inode  int64
}

type importManifest struct {
	FormatVersion int                     `json:"format_version"`
	Sources       map[string]importSource `json:"sources"`
}

type importSource struct {
	Path             string              `json:"path"`
	Fingerprint      string              `json:"fingerprint"`
	Deadline         int64               `json:"source_deadline"`
	Batches          []string            `json:"batches"`
	BatchRecords     map[string][]string `json:"batch_records"`
	ImportRoot       string              `json:"import_root"`
	ImportRootDevice int64               `json:"import_root_device"`
	ImportRootInode  int64               `json:"import_root_inode"`
	LastError        string              `json:"last_error,omitempty"`
}

func (s importSource) root() importRoot {
	return importRoot{Path: s.ImportRoot, Device: s.ImportRootDevice, Inode: s.ImportRootInode}
}

func (r importRoot) matches(other importRoot) bool {
	return r.Path != "" && r.Path == other.Path && r.Device == other.Device && r.Inode == other.Inode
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

// ImportTaskLogs dry-runs or imports explicitly selected JSONL task logs into the global index.
func ImportTaskLogs(ctx context.Context, cfg *config.Config, sourcePath string, opts ImportOptions) (ImportReport, error) {
	if cfg == nil {
		cfg = config.C()
	}
	if cfg.TaskLogRetention <= 0 && opts.Until != nil {
		return ImportReport{}, errors.New("--until requires a positive TASK_LOG_RETENTION")
	}
	if err := rejectLegacyHistoryState(cfg); err != nil {
		return ImportReport{}, err
	}
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return ImportReport{}, err
	}
	if len(manifest.Sources) > 0 && !Exists(cfg) {
		return ImportReport{}, fmt.Errorf("%w: import manifest exists without a history database; run history rebuild explicitly", ErrUnavailable)
	}
	root, files, err := resolveImportInput(sourcePath)
	if err != nil {
		return ImportReport{}, err
	}
	report := ImportReport{DryRun: opts.DryRun}
	if len(files) == 0 {
		return report, nil
	}
	now := time.Now()
	parsed := make([]importFile, 0, len(files))
	for _, path := range files {
		item, err := parseImportFile(cfg, path, opts.Until, now, false)
		if err != nil {
			return ImportReport{}, err
		}
		item.sourceRef = sourceRef("tlog", path)
		for i := range item.candidates {
			item.candidates[i].sourceRef = item.sourceRef
			item.candidates[i].record.SourceRef = item.sourceRef
		}
		if opts.Until != nil && cfg.TaskLogRetention > 0 {
			for _, candidate := range item.candidates {
				if candidate.record.CreatedAt > 0 {
					deadline := sourceRetentionDeadline(candidate.record.CreatedAt, cfg.TaskLogRetention)
					if opts.Until.After(time.UnixMilli(deadline)) {
						return ImportReport{}, fmt.Errorf("%s: --until is later than the source retention deadline", path)
					}
				}
			}
		}
		parsed = append(parsed, item)
		report.Accepted += len(item.candidates)
		report.Skipped += item.skipped
		report.Corrupt += item.corrupt
		report.Expired += item.expired
		report.Reasons = append(report.Reasons, item.reasons...)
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
	newCount := 0
	for _, candidate := range unique {
		if !existing[candidate.record.ID] {
			newCount++
		}
	}
	report.Accepted = newCount
	report.Duplicate = candidateTotal - newCount
	if opts.DryRun {
		return report, nil
	}

	release, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
	if err != nil {
		return ImportReport{}, err
	}
	defer release()
	manifest, err = readImportManifest(cfg)
	if err != nil {
		return ImportReport{}, err
	}
	if err := validateImportRoot(manifest, root, parsed); err != nil {
		return ImportReport{}, err
	}

	bySource := map[string][]importCandidate{}
	for _, candidate := range unique {
		bySource[candidate.sourceRef] = append(bySource[candidate.sourceRef], candidate)
	}
	process := map[string][]importCandidate{}
	remove := map[string]bool{}
	for _, item := range parsed {
		previous := manifest.Sources[item.sourceRef]
		changed := previous.Fingerprint != "" && previous.Fingerprint != item.fingerprint
		candidates := bySource[item.sourceRef]
		hasNew := false
		for _, candidate := range candidates {
			if !existing[candidate.record.ID] {
				hasNew = true
				break
			}
		}
		switch {
		case len(candidates) == 0:
			if changed {
				remove[item.sourceRef] = true
			}
		case previous.Fingerprint == "" || changed || hasNew:
			process[item.sourceRef] = candidates
		}
	}
	if len(process) == 0 && len(remove) == 0 {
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
	refs := make([]string, 0, len(process)+len(remove))
	for ref := range process {
		refs = append(refs, ref)
	}
	for ref := range remove {
		refs = append(refs, ref)
	}
	sort.Strings(refs)
	for _, ref := range refs {
		previous := manifest.Sources[ref]
		for _, oldBatch := range previous.Batches {
			if err := deleteBatchRowsTx(ctx, tx, oldBatch); err != nil {
				return ImportReport{}, err
			}
		}
		if remove[ref] || len(process[ref]) == 0 {
			delete(manifest.Sources, ref)
			continue
		}
		batchID, err := newImportBatchID()
		if err != nil {
			return ImportReport{}, err
		}
		candidates := process[ref]
		sort.Slice(candidates, func(i, j int) bool { return candidates[i].record.ID < candidates[j].record.ID })
		recordIDs := make([]string, 0, len(candidates))
		deadline := int64(0)
		fingerprint := ""
		for _, candidate := range candidates {
			candidate.record.BatchID = batchID
			if err := upsertRecord(ctx, tx, candidate.record, nowMS); err != nil {
				return ImportReport{}, err
			}
			recordIDs = append(recordIDs, candidate.record.ID)
			if deadline == 0 || candidate.record.CreatedAt < deadline {
				deadline = candidate.record.CreatedAt
			}
		}
		for _, item := range parsed {
			if item.sourceRef == ref {
				fingerprint = item.fingerprint
				deadline = item.deadline
				break
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO history_batches
			(batch_id, source_ref, fingerprint, source_deadline, created_at, record_count, source_missing)
			VALUES(?,?,?,?,?,?,0)`,
			batchID, ref, fingerprint, deadline, nowMS, len(candidates)); err != nil {
			return ImportReport{}, err
		}
		itemPath := previous.Path
		for _, item := range parsed {
			if item.sourceRef == ref {
				itemPath = item.path
				break
			}
		}
		manifest.Sources[ref] = importSource{
			Path: itemPath, Fingerprint: fingerprint, Deadline: deadline,
			Batches: []string{batchID}, BatchRecords: map[string][]string{batchID: recordIDs},
			ImportRoot: root.Path, ImportRootDevice: root.Device, ImportRootInode: root.Inode,
		}
	}
	if err := tx.Commit(); err != nil {
		return ImportReport{}, err
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		return report, err
	}
	if err := db.enforceSizeLimit(); err != nil {
		return report, err
	}
	return report, nil
}

func resolveImportInput(sourcePath string) (importRoot, []string, error) {
	raw := strings.TrimSpace(sourcePath)
	if raw == "" {
		return importRoot{}, nil, errors.New("task-log source path is empty")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return importRoot{}, nil, err
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return importRoot{}, nil, err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return importRoot{}, nil, err
	}
	inputWasFile := !info.IsDir()
	rootPath := resolved
	if inputWasFile {
		rootPath = filepath.Dir(resolved)
	}
	rootInfo, err := os.Stat(rootPath)
	if err != nil {
		return importRoot{}, nil, err
	}
	if !rootInfo.IsDir() {
		return importRoot{}, nil, errors.New("task-log import root is not a directory")
	}
	dir, err := os.Open(rootPath)
	if err != nil {
		return importRoot{}, nil, fmt.Errorf("import root is not readable: %w", err)
	}
	_, readErr := dir.Readdirnames(1)
	closeErr := dir.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return importRoot{}, nil, fmt.Errorf("import root is not enumerable: %w", readErr)
	}
	if err := closeErr; err != nil {
		return importRoot{}, nil, err
	}
	device, inode, err := rootFileIdentity(rootInfo)
	if err != nil {
		return importRoot{}, nil, err
	}
	root := importRoot{Path: rootPath, Device: device, Inode: inode}
	if inputWasFile {
		if strings.EqualFold(filepath.Ext(resolved), ".jsonl") {
			return root, []string{resolved}, nil
		}
		return root, nil, nil
	}
	files, err := taskLogFiles(rootPath)
	if err != nil {
		return importRoot{}, nil, err
	}
	return root, files, nil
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
		if strings.EqualFold(filepath.Ext(entry.Name()), ".jsonl") {
			files = append(files, path)
		}
		return nil
	})
	sort.Strings(files)
	return files, err
}

func parseImportFile(cfg *config.Config, path string, until *time.Time, now time.Time, includeExpired bool) (importFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return importFile{}, fmt.Errorf("read %s: %w", path, err)
	}
	sum := sha256.Sum256(raw)
	item := importFile{
		path:        path,
		sourceRef:   sourceRef("tlog", path),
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
		deadline := int64(0)
		if cfg.TaskLogRetention > 0 {
			deadline = sourceRetentionDeadline(entry.StartedAt, cfg.TaskLogRetention)
		}
		if until != nil && (deadline == 0 || until.UnixMilli() < deadline) {
			deadline = until.UnixMilli()
		}
		if !includeExpired && deadline > 0 && deadline <= now.UnixMilli() {
			item.expired++
			continue
		}
		if deadline > 0 && (item.deadline == 0 || deadline < item.deadline) {
			item.deadline = deadline
		}
		contentHash := sha256.Sum256([]byte(text))
		id := deletion.ImportedTaskLogID(entry.TaskID, entry.Phase, entry.StartedAt, lineOrdinal, hex.EncodeToString(contentHash[:]))
		item.candidates = append(item.candidates, importCandidate{
			source: path, sourceRef: item.sourceRef,
			record: Record{
				ID:             id,
				SourceType:     SourceImportedTaskLog,
				SourceRecordID: id,
				SourceRef:      item.sourceRef,
				OriginSource:   entry.Source,
				TaskID:         entry.TaskID,
				Phase:          entry.Phase,
				Status:         string(entry.Status),
				Project:        importedProject(entry),
				CreatedAt:      entry.StartedAt,
				Text:           text,
				OriginalChars:  len([]rune(text)),
			},
		})
	}
	if err := scanner.Err(); err != nil {
		return importFile{}, fmt.Errorf("scan %s: %w", path, err)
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
	projects := uniqueTrimmed(entry.Projects)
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

func uniqueTrimmed(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" || strings.HasPrefix(value, "__") || seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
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
	manifest := importManifest{}
	raw, err := os.ReadFile(importManifestPath(cfg))
	if err != nil {
		if os.IsNotExist(err) {
			manifest.FormatVersion = importManifestVersion
			manifest.Sources = map[string]importSource{}
			return manifest, nil
		}
		return manifest, err
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return manifest, fmt.Errorf("%w: history import manifest is invalid: %v", ErrSchema, err)
	}
	if manifest.FormatVersion != importManifestVersion {
		return manifest, fmt.Errorf("%w: history import manifest version %d is unsupported; expected %d",
			ErrSchema, manifest.FormatVersion, importManifestVersion)
	}
	if manifest.Sources == nil {
		manifest.Sources = map[string]importSource{}
	}
	rootIdentities := map[string][2]int64{}
	for ref, source := range manifest.Sources {
		if source.Path == "" || !filepath.IsAbs(source.Path) ||
			source.ImportRoot == "" || !filepath.IsAbs(source.ImportRoot) ||
			source.ImportRootDevice == 0 || source.ImportRootInode == 0 ||
			len(source.Fingerprint) != sha256.Size*2 || len(source.Batches) == 0 ||
			len(source.BatchRecords) == 0 {
			return manifest, fmt.Errorf("%w: history import manifest entry %q is invalid", ErrSchema, ref)
		}
		if _, err := hex.DecodeString(source.Fingerprint); err != nil {
			return manifest, fmt.Errorf("%w: history import manifest fingerprint for %q is invalid", ErrSchema, ref)
		}
		identity := [2]int64{source.ImportRootDevice, source.ImportRootInode}
		if previous, ok := rootIdentities[source.ImportRoot]; ok && previous != identity {
			return manifest, fmt.Errorf("%w: history import root %s has inconsistent identities", ErrSchema, source.ImportRoot)
		}
		rootIdentities[source.ImportRoot] = identity
		for _, batchID := range source.Batches {
			if len(source.BatchRecords[batchID]) == 0 {
				return manifest, fmt.Errorf("%w: history import manifest batch %q is invalid", ErrSchema, batchID)
			}
		}
	}
	return manifest, nil
}

func writeImportManifest(cfg *config.Config, manifest importManifest) error {
	manifest.FormatVersion = importManifestVersion
	if manifest.Sources == nil {
		manifest.Sources = map[string]importSource{}
	}
	body, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	return deletion.WriteAtomic(importManifestPath(cfg), append(body, '\n'), 0o600)
}

func validateImportRoot(manifest importManifest, root importRoot, files []importFile) error {
	fileRoots := map[string]bool{}
	for _, file := range files {
		fileRoots[file.path] = true
	}
	for ref, source := range manifest.Sources {
		if !source.root().matches(root) && source.ImportRoot == root.Path {
			return fmt.Errorf("%w: import root %s changed filesystem identity; reanchor it explicitly before importing", ErrSchema, root.Path)
		}
		if fileRoots[source.Path] && (source.ImportRoot != root.Path || source.ImportRootDevice != root.Device || source.ImportRootInode != root.Inode) {
			return fmt.Errorf("%w: source %s belongs to a different import root (%s); reanchor it explicitly", ErrSchema, source.Path, ref)
		}
	}
	return nil
}

// SyncImportedSources removes expired source files and derived copies. Missing files are treated
// as real deletion requests only while the import root is healthy and the batch is not dominated
// by unexpected loss.
func SyncImportedSources(ctx context.Context, cfg *config.Config) error {
	if cfg == nil {
		cfg = config.C()
	}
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

	byRoot := map[string][]string{}
	roots := map[string]importRoot{}
	for ref, source := range manifest.Sources {
		key := source.ImportRoot
		byRoot[key] = append(byRoot[key], ref)
		roots[key] = source.root()
	}
	rootPaths := make([]string, 0, len(byRoot))
	for path := range byRoot {
		rootPaths = append(rootPaths, path)
	}
	sort.Strings(rootPaths)
	var problems []error
	var fatalErr error
	nowMS := time.Now().UnixMilli()
rootLoop:
	for _, rootPath := range rootPaths {
		refs := byRoot[rootPath]
		sort.Strings(refs)
		root := roots[rootPath]
		if problem := checkImportRoot(root); problem != nil {
			for _, ref := range refs {
				source := manifest.Sources[ref]
				source.LastError = problem.Error()
				manifest.Sources[ref] = source
			}
			changed = true
			problems = append(problems, problem)
			continue
		}
		unexpectedMissing := 0
		for _, ref := range refs {
			source := manifest.Sources[ref]
			expired := source.Deadline > 0 && source.Deadline <= nowMS
			if !expired {
				if _, statErr := os.Stat(source.Path); os.IsNotExist(statErr) {
					unexpectedMissing++
				}
			}
		}
		if len(refs) >= 2 && unexpectedMissing*2 >= len(refs) {
			err := fmt.Errorf("import root %s lost %d of %d tracked sources unexpectedly; deletion paused",
				rootPath, unexpectedMissing, len(refs))
			for _, ref := range refs {
				source := manifest.Sources[ref]
				source.LastError = err.Error()
				manifest.Sources[ref] = source
			}
			changed = true
			problems = append(problems, err)
			continue
		}
		for _, ref := range refs {
			source := manifest.Sources[ref]
			expired := source.Deadline > 0 && source.Deadline <= nowMS
			info, statErr := os.Stat(source.Path)
			missing := os.IsNotExist(statErr)
			if statErr != nil && !missing {
				problem := fmt.Errorf("check imported source %s: %w", source.Path, statErr)
				source.LastError = problem.Error()
				manifest.Sources[ref] = source
				changed = true
				problems = append(problems, problem)
				continue
			}
			if !missing && info != nil && info.IsDir() {
				problem := fmt.Errorf("imported source %s is not a file; deletion paused", source.Path)
				source.LastError = problem.Error()
				manifest.Sources[ref] = source
				changed = true
				problems = append(problems, problem)
				continue
			}
			if missing || expired {
				var intentPaths []string
				for _, batchID := range source.Batches {
					intentPath, err := db.hideAndDeleteBatch(ctx, cfg, batchID)
					if err != nil {
						fatalErr = err
						break rootLoop
					}
					intentPaths = append(intentPaths, intentPath)
				}
				if !missing {
					if err := os.Remove(source.Path); err != nil {
						problem := fmt.Errorf("remove expired source %s: %w", source.Path, err)
						source.LastError = problem.Error()
						manifest.Sources[ref] = source
						changed = true
						problems = append(problems, problem)
						continue
					}
				}
				for _, intentPath := range intentPaths {
					if err := deletion.Complete(cfg, intentPath, deletion.ConsumerHistorySearch, time.Now()); err != nil {
						fatalErr = err
						break rootLoop
					}
				}
				delete(manifest.Sources, ref)
				changed = true
				continue
			}
			fingerprint, err := fileFingerprint(source.Path)
			if err != nil {
				problem := fmt.Errorf("read imported source %s: %w", source.Path, err)
				source.LastError = problem.Error()
				manifest.Sources[ref] = source
				changed = true
				problems = append(problems, problem)
				continue
			}
			if fingerprint != source.Fingerprint {
				problem := fmt.Errorf("imported source changed; re-import it explicitly: %s", source.Path)
				source.LastError = problem.Error()
				manifest.Sources[ref] = source
				changed = true
				problems = append(problems, problem)
			} else if source.LastError != "" {
				source.LastError = ""
				manifest.Sources[ref] = source
				changed = true
			}
		}
	}
	if changed {
		if err := writeImportManifest(cfg, manifest); err != nil {
			fatalErr = errors.Join(fatalErr, err)
		}
	}
	return errors.Join(errors.Join(problems...), fatalErr)
}

func checkImportRoot(root importRoot) error {
	info, err := os.Stat(root.Path)
	if err != nil {
		return fmt.Errorf("import root %s is unavailable: %w", root.Path, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("import root %s is not a directory", root.Path)
	}
	dir, err := os.Open(root.Path)
	if err != nil {
		return fmt.Errorf("import root %s is not readable: %w", root.Path, err)
	}
	_, readErr := dir.Readdirnames(1)
	closeErr := dir.Close()
	if readErr != nil && !errors.Is(readErr, io.EOF) {
		return fmt.Errorf("import root %s is not enumerable: %w", root.Path, readErr)
	}
	if closeErr != nil {
		return closeErr
	}
	device, inode, err := rootFileIdentity(info)
	if err != nil {
		return err
	}
	if device != root.Device || inode != root.Inode {
		return fmt.Errorf("import root %s identity changed; run history reanchor-source explicitly", root.Path)
	}
	return nil
}

// ReanchorSource validates still-active manifest files and atomically accepts a new filesystem
// identity for one previously imported root.
func ReanchorSource(cfg *config.Config, sourcePath string) (int, error) {
	if cfg == nil {
		cfg = config.C()
	}
	root, _, err := resolveImportInput(sourcePath)
	if err != nil {
		return 0, err
	}
	release, err := filelock.Lock(importLockPath(cfg), 2*time.Second)
	if err != nil {
		return 0, err
	}
	defer release()
	manifest, err := readImportManifest(cfg)
	if err != nil {
		return 0, err
	}
	matched := 0
	for ref, source := range manifest.Sources {
		if source.ImportRoot != root.Path {
			continue
		}
		fileInfo, statErr := os.Stat(source.Path)
		if os.IsNotExist(statErr) && source.Deadline > 0 && source.Deadline <= time.Now().UnixMilli() {
			source.ImportRootDevice = root.Device
			source.ImportRootInode = root.Inode
			source.LastError = ""
			manifest.Sources[ref] = source
			matched++
			continue
		}
		if statErr != nil {
			return 0, fmt.Errorf("source %s must exist before reanchoring: %w", source.Path, statErr)
		}
		if fileInfo.IsDir() {
			return 0, fmt.Errorf("source %s is not a file", source.Path)
		}
		fingerprint, readErr := fileFingerprint(source.Path)
		if readErr != nil {
			return 0, fmt.Errorf("read source %s before reanchoring: %w", source.Path, readErr)
		}
		if fingerprint != source.Fingerprint {
			return 0, fmt.Errorf("source %s changed; import it explicitly before reanchoring", source.Path)
		}
		source.ImportRootDevice = root.Device
		source.ImportRootInode = root.Inode
		source.LastError = ""
		manifest.Sources[ref] = source
		matched++
	}
	if matched == 0 {
		return 0, fmt.Errorf("no imported source is tracked under %s", root.Path)
	}
	if err := writeImportManifest(cfg, manifest); err != nil {
		return 0, err
	}
	return matched, nil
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

func (d *DB) hideAndDeleteBatch(ctx context.Context, cfg *config.Config, batchID string) (string, error) {
	if _, err := d.sql.ExecContext(ctx, `UPDATE history_batches SET source_missing=1 WHERE batch_id=?`, batchID); err != nil {
		return "", sqliteError(err)
	}
	intent := deletion.Intent{
		OperationID: deletion.NewOperationID(),
		SourceType:  SourceImportedTaskLog,
		BatchID:     batchID,
		Consumers:   []deletion.Consumer{{Name: deletion.ConsumerHistorySearch}},
	}
	intentPath, err := deletion.Save(cfg, &intent)
	if err != nil {
		return "", err
	}
	if err := d.applyDeletionIntent(ctx, intent); err != nil {
		return intentPath, err
	}
	return intentPath, nil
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
