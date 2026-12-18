package deletion

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

const (
	ConsumerConversationSummary = "conversation_summary"
	ConsumerHistorySearch       = "history_search"
)

// SeqRange is an inclusive source sequence interval.
type SeqRange struct {
	Epoch uint64 `json:"epoch"`
	First uint64 `json:"first"`
	Last  uint64 `json:"last"`
}

// Intent is the body-free durable deletion shared by archives, task logs and derived indexes.
type Intent struct {
	OperationID string     `json:"operation_id"`
	SourceType  string     `json:"source_type"`
	RecordIDs   []string   `json:"record_ids"`
	SessionRef  string     `json:"session_ref"`
	SeqRanges   []SeqRange `json:"seq_ranges"`
	BatchID     string     `json:"batch_id"`
	CreatedAt   int64      `json:"created_at"`
	Consumers   []Consumer `json:"consumers"`
}

// Consumer is one storage layer that must confirm a deletion.
type Consumer struct {
	Name        string `json:"name"`
	Done        bool   `json:"done"`
	ConfirmedAt int64  `json:"confirmed_at,omitempty"`
}

// Dir returns the durable deletion-intent directory.
func Dir(cfg *config.Config) string {
	return filepath.Join(MemoryDir(cfg), "history-deletions")
}

// MemoryDir returns the shared external configuration memory directory.
func MemoryDir(cfg *config.Config) string {
	if cfg == nil {
		cfg = config.C()
	}
	base := cfg.MemoryDir
	if base == "" {
		base = filepath.Join(config.UserConfigDir(), "memory")
	}
	return base
}

// DBExists reports whether an M3 history database is installed.
func DBExists(cfg *config.Config) bool {
	_, err := os.Stat(filepath.Join(MemoryDir(cfg), "history.sqlite"))
	return err == nil
}

// NewOperationID creates a stable random operation identifier.
func NewOperationID() string {
	var data [8]byte
	if _, err := rand.Read(data[:]); err != nil {
		return fmt.Sprintf("del_%d", time.Now().UnixNano())
	}
	return "del_" + hex.EncodeToString(data[:])
}

// Save atomically persists an intent without user-visible text.
func Save(cfg *config.Config, intent *Intent) (string, error) {
	dir := Dir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if intent.OperationID == "" {
		intent.OperationID = NewOperationID()
	}
	if intent.CreatedAt == 0 {
		intent.CreatedAt = time.Now().UnixMilli()
	}
	body, err := json.MarshalIndent(intent, "", "  ")
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, intent.OperationID+".json")
	return path, WriteAtomic(path, append(body, '\n'), 0o600)
}

// Complete marks one consumer done. The lock and re-read prevent lost updates between the
// conversation summary worker, the history worker and cleanup processes.
func Complete(cfg *config.Config, path string, consumer string, now time.Time) error {
	dir := Dir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	release, err := filelock.Lock(filepath.Join(dir, ".lock"), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var intent Intent
	if err := json.Unmarshal(raw, &intent); err != nil {
		return err
	}
	found := false
	allDone := len(intent.Consumers) > 0
	for i := range intent.Consumers {
		if intent.Consumers[i].Name == consumer {
			intent.Consumers[i].Done = true
			intent.Consumers[i].ConfirmedAt = now.UnixMilli()
			found = true
		}
		if !intent.Consumers[i].Done {
			allDone = false
		}
	}
	if !found {
		return fmt.Errorf("deletion intent %s has no consumer %q", intent.OperationID, consumer)
	}
	if allDone {
		return os.Remove(path)
	}
	body, err := json.MarshalIndent(&intent, "", "  ")
	if err != nil {
		return err
	}
	return WriteAtomic(path, append(body, '\n'), 0o600)
}

// StoredIntent is an intent plus its on-disk path.
type StoredIntent struct {
	Path   string
	Intent Intent
}

// List returns every readable deletion intent. Unreadable files are reported as an error so
// callers do not mistake a permission failure for an empty pending set.
func List(cfg *config.Config) ([]StoredIntent, error) {
	dir := Dir(cfg)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	out := make([]StoredIntent, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || filepath.Ext(entry.Name()) != ".json" {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var intent Intent
		if err := json.Unmarshal(raw, &intent); err != nil {
			return nil, fmt.Errorf("decode deletion intent %s: %w", entry.Name(), err)
		}
		out = append(out, StoredIntent{Path: path, Intent: intent})
	}
	return out, nil
}

// WriteAtomic writes a private file inside a private directory and fsyncs both file and directory.
func WriteAtomic(path string, body []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return err
	}
	if handle, err := os.Open(dir); err == nil {
		_ = handle.Sync()
		_ = handle.Close()
	}
	return nil
}
