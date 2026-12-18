package conversation

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

func archiveRetention(cfg *config.Config) time.Duration {
	if cfg.ConversationArchiveRetention > 0 {
		return cfg.ConversationArchiveRetention
	}
	return 720 * time.Hour
}

func archiveSessionMax(cfg *config.Config) int64 {
	if cfg.ConversationArchiveSessionMax > 0 {
		return cfg.ConversationArchiveSessionMax
	}
	return 20 << 20
}

func archiveTotalMax(cfg *config.Config) int64 {
	if cfg.ConversationArchiveTotalMax > 0 {
		return cfg.ConversationArchiveTotalMax
	}
	return 200 << 20
}

func archiveSegmentMax(cfg *config.Config) int64 {
	if cfg.ConversationArchiveSegmentMax > 0 {
		return cfg.ConversationArchiveSegmentMax
	}
	return 2 << 20
}

func archiveSegmentMaxAge(cfg *config.Config) time.Duration {
	if cfg.ConversationArchiveSegmentMaxAge > 0 {
		return cfg.ConversationArchiveSegmentMaxAge
	}
	return 24 * time.Hour
}

func cleanupInterval(cfg *config.Config) time.Duration {
	if cfg.ConversationArchiveCleanupEvery > 0 {
		return cfg.ConversationArchiveCleanupEvery
	}
	return time.Hour
}

func deleteSegmentLocked(dir string, state *archiveState, path string, now time.Time) error {
	meta, err := segmentMetadata(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if state.CurrentSegment == filepath.Base(path) {
		return nil
	}
	intent := intentForRecords(filepath.Base(dir), strings.TrimSuffix(filepath.Base(path), ".jsonl"), meta.records)
	intentPath, err := saveDeletionIntent(intent)
	if err != nil {
		return err
	}
	ids := make(map[string]bool, len(meta.records))
	for _, r := range meta.records {
		ids[r.ID] = true
		state.DeletedRanges = mergeSeqRange(state.DeletedRanges, SeqRange{
			Epoch: r.Epoch, First: r.Seq, Last: r.Seq,
		})
	}
	if summaryReferencesAny(state.Summary, ids) {
		state.Summary = nil
	}
	if err := saveArchiveState(dir, state); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return completeDeletionIntent(intentPath, "conversation_summary", now)
}

func rotateForCleanupLocked(dir string, state *archiveState, now time.Time) error {
	if state.CurrentSegment == "" {
		return nil
	}
	cfg := config.C()
	path := filepath.Join(segmentDir(dir), state.CurrentSegment)
	st, err := os.Stat(path)
	if err != nil {
		if os.IsNotExist(err) {
			state.CurrentSegment = ""
			state.SegmentStarted = 0
			return saveArchiveState(dir, state)
		}
		return err
	}
	ageDue := state.SegmentStarted > 0 &&
		now.UnixMilli()-state.SegmentStarted >= archiveSegmentMaxAge(cfg).Milliseconds()
	if !ageDue && st.Size() < archiveSegmentMax(cfg) {
		return nil
	}
	state.CurrentSegment = ""
	state.SegmentStarted = 0
	return saveArchiveState(dir, state)
}

func cleanupSessionLocked(dir string, state *archiveState, now time.Time) (removed int, err error) {
	if err := rotateForCleanupLocked(dir, state, now); err != nil {
		return 0, err
	}
	paths, err := listSegments(dir)
	if err != nil {
		return 0, err
	}
	cutoff := now.Add(-archiveRetention(config.C())).UnixMilli()
	metas := make([]segmentMeta, 0, len(paths))
	var total int64
	for _, path := range paths {
		size, lastTS, err := segmentCleanupStats(path)
		if err != nil {
			return removed, err
		}
		total += size
		metas = append(metas, segmentMeta{path: path, size: size, lastTS: lastTS})
	}
	sealCurrent := total > archiveSessionMax(config.C())
	if !sealCurrent && state.CurrentSegment != "" {
		for _, meta := range metas {
			if filepath.Base(meta.path) == state.CurrentSegment && meta.lastTS <= cutoff {
				sealCurrent = true
				break
			}
		}
	}
	if sealCurrent && state.CurrentSegment != "" {
		state.CurrentSegment = ""
		state.SegmentStarted = 0
		if err := saveArchiveState(dir, state); err != nil {
			return removed, err
		}
	}
	sort.Slice(metas, func(i, j int) bool {
		if metas[i].lastTS != metas[j].lastTS {
			return metas[i].lastTS < metas[j].lastTS
		}
		return metas[i].path < metas[j].path
	})
	for _, meta := range metas {
		if meta.lastTS > cutoff {
			continue
		}
		if err := deleteSegmentLocked(dir, state, meta.path, now); err != nil {
			return removed, err
		}
		total -= meta.size
		removed++
	}
	for _, meta := range metas {
		if total <= archiveSessionMax(config.C()) {
			break
		}
		if meta.lastTS <= cutoff {
			continue
		}
		if _, err := os.Stat(meta.path); err != nil {
			continue
		}
		if err := deleteSegmentLocked(dir, state, meta.path, now); err != nil {
			return removed, err
		}
		total -= meta.size
		removed++
	}
	return removed, nil
}

// CleanupArchives enforces retention, per-session and global byte limits even when archiving is
// currently disabled. It never creates a new conversation directory.
func CleanupArchives(now time.Time) error {
	cfg := config.C()
	root := archiveRoot(cfg)
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		return err
	}
	globalRelease, err := filelock.Lock(filepath.Join(root, ".cleanup.lock"), archiveLockTimeout)
	if err != nil {
		return err
	}
	defer globalRelease()
	recoverDeletionIntents(root, now)

	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		release, err := filelock.Lock(dataLockPath(dir), archiveLockTimeout)
		if err != nil {
			continue
		}
		state, ok, stateErr := readArchiveState(dir)
		if stateErr != nil {
			release()
			return stateErr
		}
		if ok {
			if _, err := scanArchiveLocked(dir, state, true); err != nil {
				release()
				return err
			}
			if _, err := cleanupSessionLocked(dir, state, now); err != nil {
				release()
				return err
			}
		}
		release()
		if !archiveFeaturesEnabled(cfg) {
			paths, _ := listSegments(dir)
			if len(paths) == 0 {
				_ = os.RemoveAll(dir)
			}
		}
	}
	return enforceTotalCapLocked(root, now)
}

type globalSegment struct {
	sessionDir string
	path       string
	size       int64
	lastTS     int64
}

func enforceTotalCapLocked(root string, now time.Time) error {
	limit := archiveTotalMax(config.C())
	entries, err := os.ReadDir(root)
	if err != nil {
		return err
	}
	var all []globalSegment
	var total int64
	for _, ent := range entries {
		if !ent.IsDir() {
			continue
		}
		dir := filepath.Join(root, ent.Name())
		paths, err := listSegments(dir)
		if err != nil {
			continue
		}
		for _, path := range paths {
			size, lastTS, err := segmentCleanupStats(path)
			if err != nil {
				continue
			}
			total += size
			all = append(all, globalSegment{
				sessionDir: dir,
				path:       path,
				size:       size,
				lastTS:     lastTS,
			})
		}
	}
	if total <= limit {
		return nil
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].lastTS != all[j].lastTS {
			return all[i].lastTS < all[j].lastTS
		}
		return all[i].path < all[j].path
	})
	for _, seg := range all {
		if total <= limit {
			break
		}
		release, err := filelock.Lock(dataLockPath(seg.sessionDir), archiveLockTimeout)
		if err != nil {
			continue
		}
		state, ok, stateErr := readArchiveState(seg.sessionDir)
		if stateErr == nil && ok {
			if state.CurrentSegment != "" && state.CurrentSegment == filepath.Base(seg.path) {
				state.CurrentSegment = ""
				state.SegmentStarted = 0
				if err := saveArchiveState(seg.sessionDir, state); err != nil {
					release()
					continue
				}
			}
			if err := deleteSegmentLocked(seg.sessionDir, state, seg.path, now); err == nil {
				total -= seg.size
			}
		}
		release()
	}
	return nil
}

func addDeletedRanges(state *archiveState, records []Turn) {
	for _, r := range records {
		state.DeletedRanges = mergeSeqRange(state.DeletedRanges, SeqRange{Epoch: r.Epoch, First: r.Seq, Last: r.Seq})
	}
}

func normalizedContains(text, query string) bool {
	norm := func(s string) string {
		return strings.ToLower(strings.Join(strings.Fields(s), " "))
	}
	return strings.Contains(norm(text), norm(query))
}

func rewriteSegmentWithout(path string, ids map[string]bool) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	var kept [][]byte
	removed := 0
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		trimmed := bytes.TrimSpace(line)
		if len(trimmed) == 0 {
			continue
		}
		var turn Turn
		if json.Unmarshal(trimmed, &turn) != nil {
			return 0, fmt.Errorf("%w: %s", ErrCorruptArchive, path)
		}
		if ids[turn.ID] {
			removed++
			continue
		}
		cp := append([]byte(nil), trimmed...)
		kept = append(kept, cp)
	}
	if removed == 0 {
		return 0, nil
	}
	var body bytes.Buffer
	for _, line := range kept {
		body.Write(line)
		body.WriteByte('\n')
	}
	if body.Len() == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return 0, err
		}
		return removed, nil
	}
	if err := writeFileAtomic(path, body.Bytes(), 0o600); err != nil {
		return 0, err
	}
	return removed, nil
}

// ForgetArchives removes matching source records from the caller's conversation archive and
// invalidates any summary referencing them. M2 tombstones are written by the caller before this
// hook. The session key is mandatory: a memory command in one conversation must never rewrite
// another user's or group's archive.
func ForgetArchives(sessionKey, query string) (int, error) {
	if strings.TrimSpace(query) == "" {
		return 0, nil
	}
	return removeArchives(sessionKey, false, query)
}

// PurgeArchives removes every committed record in one explicit local session history deletion.
func PurgeArchives(sessionKey string) (int, error) {
	return removeArchives(sessionKey, true, "")
}

func removeArchives(sessionKey string, all bool, query string) (int, error) {
	if sessionKey == "" {
		return 0, nil
	}
	dir, err := archiveSessionDir(sessionKey)
	if err != nil {
		return 0, err
	}
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	return removeArchiveDir(dir, all, query, "")
}

// PurgeProjectArchives removes every committed record assigned to one project across local
// conversation archives.
func PurgeProjectArchives(project string) (int, error) {
	project = strings.TrimSpace(project)
	if project == "" {
		return 0, nil
	}
	root := archiveRoot(config.C())
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	removed := 0
	for _, entry := range entries {
		if !entry.IsDir() || strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		n, err := removeArchiveDir(filepath.Join(root, entry.Name()), false, "", project)
		if err != nil {
			return removed, err
		}
		removed += n
	}
	return removed, nil
}

func removeArchiveDir(dir string, all bool, query, project string) (int, error) {
	root := archiveRoot(config.C())
	globalRelease, err := filelock.Lock(filepath.Join(root, ".cleanup.lock"), archiveLockTimeout)
	if err != nil {
		return 0, err
	}
	defer globalRelease()
	release, err := filelock.Lock(dataLockPath(dir), archiveLockTimeout)
	if err != nil {
		return 0, err
	}
	defer release()
	state, ok, stateErr := readArchiveState(dir)
	if stateErr != nil || !ok {
		return 0, stateErr
	}
	records, err := scanArchiveLocked(dir, state, true)
	if err != nil {
		return 0, err
	}
	records = filterPendingDeletionRecords(dir, records)
	var matched []Turn
	for _, r := range records {
		if archiveRecordMatches(r, all, query, project) {
			matched = append(matched, r)
		}
	}
	fallback := readFallback(dir)
	keptFallback := fallback[:0]
	fallbackRemoved := 0
	for _, r := range fallback {
		if archiveRecordMatches(r, all, query, project) {
			fallbackRemoved++
			continue
		}
		keptFallback = append(keptFallback, r)
	}
	if fallbackRemoved > 0 {
		if err := writeFallback(dir, keptFallback); err != nil {
			return 0, err
		}
	}
	if len(matched) == 0 {
		return fallbackRemoved, nil
	}
	intent := intentForRecords(filepath.Base(dir), "forget", matched)
	intentPath, err := saveDeletionIntent(intent)
	if err != nil {
		return 0, err
	}
	ids := make(map[string]bool, len(matched))
	for _, r := range matched {
		ids[r.ID] = true
	}
	if summaryReferencesAny(state.Summary, ids) {
		state.Summary = nil
	}
	addDeletedRanges(state, matched)
	paths, _ := listSegments(dir)
	removed := 0
	for _, path := range paths {
		n, rewriteErr := rewriteSegmentWithout(path, ids)
		if rewriteErr != nil {
			return 0, rewriteErr
		}
		removed += n
	}
	if state.CurrentSegment != "" {
		if _, err := os.Stat(filepath.Join(segmentDir(dir), state.CurrentSegment)); os.IsNotExist(err) {
			state.CurrentSegment = ""
			state.SegmentStarted = 0
		}
	}
	if err := saveArchiveState(dir, state); err != nil {
		return 0, err
	}
	if err := completeDeletionIntent(intentPath, "conversation_summary", time.Now()); err != nil {
		return 0, err
	}
	return removed + fallbackRemoved, nil
}

func archiveRecordMatches(r Turn, all bool, query, project string) bool {
	if all {
		return true
	}
	if project != "" {
		if r.Project != nil && *r.Project == project {
			return true
		}
		for _, value := range r.Projects {
			if value == project {
				return true
			}
		}
		return false
	}
	return normalizedContains(r.User+"\n"+r.Assistant+"\n"+strings.Join(r.Projects, " "), query)
}

// StartMaintenance runs the low-frequency archive cleanup and summary-retry loop until ctx is
// cancelled. A nil summarizer is valid (summary disabled or misconfigured).
func StartMaintenance(ctx context.Context, model Summarizer) {
	cfg := config.C()
	cleanupTicker := time.NewTicker(cleanupInterval(cfg))
	var summaryTicker *time.Ticker
	var summaryC <-chan time.Time
	if model != nil {
		summaryTicker = time.NewTicker(summaryRetryBackoff(cfg))
		summaryC = summaryTicker.C
	}
	go func() {
		defer cleanupTicker.Stop()
		if summaryTicker != nil {
			defer summaryTicker.Stop()
		}
		if model != nil {
			TrySummarizeAll(ctx, model)
		}
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-cleanupTicker.C:
				if err := CleanupArchives(now); err != nil {
					warnf("[conversation] archive cleanup failed: %v", err)
				}
			case <-summaryC:
				TrySummarizeAll(ctx, model)
			}
		}
	}()
}
