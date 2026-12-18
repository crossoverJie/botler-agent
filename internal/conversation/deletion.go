package conversation

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// DeletionIntent is the body-free, durable record that a set of archive records is being removed.
type DeletionIntent = deletion.Intent

// DeletionConsumer is one storage layer that must confirm a deletion.
type DeletionConsumer = deletion.Consumer

func deletionDir(cfg *config.Config) string {
	return deletion.Dir(cfg)
}

func newOperationID() string {
	return deletion.NewOperationID()
}

func saveDeletionIntent(intent *DeletionIntent) (string, error) {
	return deletion.Save(config.C(), intent)
}

func completeDeletionIntent(path, consumer string, now time.Time) error {
	return deletion.Complete(config.C(), path, consumer, now)
}

func intentForRecords(sessionRef, batchID string, records []Turn) *DeletionIntent {
	intent := &DeletionIntent{
		OperationID: newOperationID(),
		SourceType:  "conversation_archive",
		SessionRef:  sessionRef,
		BatchID:     batchID,
		CreatedAt:   time.Now().UnixMilli(),
		Consumers:   []DeletionConsumer{{Name: deletion.ConsumerConversationSummary}},
	}
	cfg := config.C()
	if cfg.HistorySearchEnabled || deletion.DBExists(cfg) {
		intent.Consumers = append(intent.Consumers, DeletionConsumer{Name: deletion.ConsumerHistorySearch})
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
			_ = completeDeletionIntent(path, "conversation_summary", now)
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
					_ = completeDeletionIntent(path, "conversation_summary", now)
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
							_ = completeDeletionIntent(path, "conversation_summary", now)
						}
					}
				}
			}
		} else if os.IsNotExist(stateErr) {
			_ = completeDeletionIntent(path, "conversation_summary", now)
		} else if stateErr == nil && !ok {
			if _, statErr := os.Stat(sessionDir); os.IsNotExist(statErr) {
				_ = completeDeletionIntent(path, "conversation_summary", now)
			}
		}
		release()
	}
}
