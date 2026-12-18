package conversation

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// DeletionIntent is the body-free, durable record that a set of archive records is being removed.
type DeletionIntent struct {
	OperationID string             `json:"operation_id"`
	SourceType  string             `json:"source_type"`
	RecordIDs   []string           `json:"record_ids"`
	SessionRef  string             `json:"session_ref"`
	SeqRanges   []SeqRange         `json:"seq_ranges"`
	BatchID     string             `json:"batch_id"`
	CreatedAt   int64              `json:"created_at"`
	Consumers   []DeletionConsumer `json:"consumers"`
}

// DeletionConsumer is one storage layer that must confirm a deletion.
type DeletionConsumer struct {
	Name        string `json:"name"`
	Done        bool   `json:"done"`
	ConfirmedAt int64  `json:"confirmed_at,omitempty"`
}

func deletionDir(cfg *config.Config) string {
	base := cfg.MemoryDir
	if base == "" {
		base = filepath.Join(config.UserConfigDir(), "memory")
	}
	return filepath.Join(base, "history-deletions")
}

func newOperationID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("del_%d", time.Now().UnixNano())
	}
	return "del_" + hex.EncodeToString(b[:])
}

func saveDeletionIntent(intent *DeletionIntent) (string, error) {
	dir := deletionDir(config.C())
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if intent.OperationID == "" {
		intent.OperationID = newOperationID()
	}
	body, err := json.MarshalIndent(intent, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, intent.OperationID+".json")
	return path, writeFileAtomic(path, append(body, '\n'), 0o600)
}

func completeDeletionIntent(path string, intent *DeletionIntent, consumer string, now time.Time) error {
	for i := range intent.Consumers {
		if intent.Consumers[i].Name == consumer {
			intent.Consumers[i].Done = true
			intent.Consumers[i].ConfirmedAt = now.UnixMilli()
		}
	}
	allDone := len(intent.Consumers) > 0
	for _, c := range intent.Consumers {
		if !c.Done {
			allDone = false
			break
		}
	}
	if allDone {
		return os.Remove(path)
	}
	body, err := json.MarshalIndent(intent, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(path, append(body, '\n'), 0o600)
}

func intentForRecords(sessionRef, batchID string, records []Turn) *DeletionIntent {
	intent := &DeletionIntent{
		OperationID: newOperationID(),
		SourceType:  "conversation_archive",
		SessionRef:  sessionRef,
		BatchID:     batchID,
		CreatedAt:   time.Now().UnixMilli(),
		Consumers:   []DeletionConsumer{{Name: "conversation_summary"}},
	}
	for _, r := range records {
		intent.RecordIDs = append(intent.RecordIDs, r.ID)
		intent.SeqRanges = mergeSeqRange(intent.SeqRanges, SeqRange{Epoch: r.Epoch, First: r.Seq, Last: r.Seq})
	}
	return intent
}

func mergeSeqRange(ranges []SeqRange, add SeqRange) []SeqRange {
	if add.First == 0 || add.Last < add.First {
		return ranges
	}
	all := append(append([]SeqRange(nil), ranges...), add)
	sort.Slice(all, func(i, j int) bool {
		if all[i].Epoch != all[j].Epoch {
			return all[i].Epoch < all[j].Epoch
		}
		if all[i].First != all[j].First {
			return all[i].First < all[j].First
		}
		return all[i].Last < all[j].Last
	})
	out := all[:0]
	for _, r := range all {
		if len(out) == 0 {
			out = append(out, r)
			continue
		}
		last := &out[len(out)-1]
		if last.Epoch == r.Epoch && r.First <= last.Last+1 {
			if r.Last > last.Last {
				last.Last = r.Last
			}
			continue
		}
		out = append(out, r)
	}
	return out
}

func summaryReferencesAny(summary *Summary, ids map[string]bool) bool {
	if summary == nil {
		return false
	}
	for _, src := range summary.SourceRecords {
		if ids[src.ID] {
			return true
		}
	}
	return false
}

func filterPendingDeletionRecords(sessionDir string, records []Turn) []Turn {
	dir := deletionDir(config.C())
	entries, err := os.ReadDir(dir)
	if err != nil {
		return records
	}
	sessionRef := filepath.Base(sessionDir)
	ids := map[string]bool{}
	var ranges []SeqRange
	for _, ent := range entries {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".json" {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, ent.Name()))
		if err != nil {
			continue
		}
		var intent DeletionIntent
		if json.Unmarshal(raw, &intent) != nil || intent.SourceType != "conversation_archive" ||
			intent.SessionRef != sessionRef {
			continue
		}
		for _, id := range intent.RecordIDs {
			ids[id] = true
		}
		ranges = append(ranges, intent.SeqRanges...)
	}
	if len(ids) == 0 && len(ranges) == 0 {
		return records
	}
	out := make([]Turn, 0, len(records))
	for _, r := range records {
		if ids[r.ID] {
			continue
		}
		hidden := false
		for _, rg := range ranges {
			if rg.Epoch == r.Epoch && r.Seq >= rg.First && r.Seq <= rg.Last {
				hidden = true
				break
			}
		}
		if !hidden {
			out = append(out, r)
		}
	}
	return out
}

func recoverDeletionIntents(root string, now time.Time) {
	dir := deletionDir(config.C())
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		if ent.IsDir() || filepath.Ext(ent.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var intent DeletionIntent
		if json.Unmarshal(raw, &intent) != nil || intent.SourceType != "conversation_archive" {
			continue
		}
		sessionDir := filepath.Join(root, intent.SessionRef)
		if _, statErr := os.Stat(sessionDir); os.IsNotExist(statErr) {
			_ = completeDeletionIntent(path, &intent, "conversation_summary", now)
			continue
		}
		release, err := filelock.Lock(dataLockPath(sessionDir), archiveLockTimeout)
		if err != nil {
			continue
		}
		state, ok, stateErr := readArchiveState(sessionDir)
		if stateErr == nil && ok {
			paths, _ := listSegments(sessionDir)
			records := []Turn{}
			scanOK := true
			if len(paths) > 0 {
				var scanErr error
				records, scanErr = scanArchiveLocked(sessionDir, state, true)
				scanOK = scanErr == nil
			}
			if scanOK {
				present := make(map[string]bool, len(records))
				for _, r := range records {
					present[r.ID] = true
				}
				remaining := false
				for _, id := range intent.RecordIDs {
					if present[id] {
						remaining = true
						break
					}
				}
				if !remaining {
					ids := make(map[string]bool, len(intent.RecordIDs))
					for _, id := range intent.RecordIDs {
						ids[id] = true
					}
					if summaryReferencesAny(state.Summary, ids) {
						state.Summary = nil
					}
					if state.CurrentSegment != "" {
						if _, err := os.Stat(filepath.Join(segmentDir(sessionDir), state.CurrentSegment)); os.IsNotExist(err) {
							state.CurrentSegment = ""
							state.SegmentStarted = 0
						}
					}
					_ = saveArchiveState(sessionDir, state)
					_ = completeDeletionIntent(path, &intent, "conversation_summary", now)
				} else {
					ids := make(map[string]bool, len(intent.RecordIDs))
					for _, id := range intent.RecordIDs {
						ids[id] = true
					}
					for _, segment := range paths {
						if _, removeErr := rewriteSegmentWithout(segment, ids); removeErr != nil {
							scanOK = false
							break
						}
					}
					if scanOK {
						if summaryReferencesAny(state.Summary, ids) {
							state.Summary = nil
						}
						for _, r := range records {
							if ids[r.ID] {
								state.DeletedRanges = mergeSeqRange(state.DeletedRanges, SeqRange{
									Epoch: r.Epoch, First: r.Seq, Last: r.Seq,
								})
							}
						}
						if state.CurrentSegment != "" {
							if _, err := os.Stat(filepath.Join(segmentDir(sessionDir), state.CurrentSegment)); os.IsNotExist(err) {
								state.CurrentSegment = ""
								state.SegmentStarted = 0
							}
						}
						if err := saveArchiveState(sessionDir, state); err == nil {
							_ = completeDeletionIntent(path, &intent, "conversation_summary", now)
						}
					}
				}
			}
		} else if os.IsNotExist(stateErr) {
			_ = completeDeletionIntent(path, &intent, "conversation_summary", now)
		} else if stateErr == nil && !ok {
			if _, statErr := os.Stat(sessionDir); os.IsNotExist(statErr) {
				_ = completeDeletionIntent(path, &intent, "conversation_summary", now)
			}
		}
		release()
	}
}
