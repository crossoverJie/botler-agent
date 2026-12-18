package reflection

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

const (
	budgetSchemaVersion = 1
	maxCheckedRecords   = 2048
	maxSessionRecords   = 1024
)

type checkedRecord struct {
	JobHash    string `json:"job"`
	TimeBucket int64  `json:"time_bucket"`
	Results    int    `json:"results"`
}

type sessionRecord struct {
	SessionHash string `json:"session"`
	LastBucket  int64  `json:"last_bucket"`
}

type persistedBudget struct {
	SchemaVersion int             `json:"schema_version"`
	Day           string          `json:"day"`
	Calls         int             `json:"calls"`
	Qualified     int             `json:"qualified"`
	Checked       []checkedRecord `json:"checked,omitempty"`
	Sessions      []sessionRecord `json:"sessions,omitempty"`
}

type budgetStore struct {
	now func() time.Time
}

func newBudgetStore(now func() time.Time) *budgetStore {
	if now == nil {
		now = time.Now
	}
	return &budgetStore{now: now}
}

func reflectionMemoryDir(cfg *config.Config) string {
	if cfg != nil && cfg.MemoryDir != "" {
		return cfg.MemoryDir
	}
	return filepath.Join(config.UserConfigDir(), "memory")
}

func budgetPath(cfg *config.Config) string {
	return filepath.Join(reflectionMemoryDir(cfg), "reflection-state.json")
}

func budgetLockPath(cfg *config.Config) string {
	return filepath.Join(reflectionMemoryDir(cfg), "reflection-state.lock")
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:12])
}

func reflectionDay(now time.Time) string {
	return now.Format("2006-01-02")
}

func (s *budgetStore) withState(cfg *config.Config, fn func(*persistedBudget, time.Time) error) error {
	dir := reflectionMemoryDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	release, err := filelock.Lock(budgetLockPath(cfg), 2*time.Second)
	if err != nil {
		return err
	}
	defer release()

	path := budgetPath(cfg)
	state := persistedBudget{SchemaVersion: budgetSchemaVersion}
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if json.Unmarshal(raw, &state) != nil || state.SchemaVersion != budgetSchemaVersion {
			return errors.New("reflection budget state is corrupt")
		}
	case os.IsNotExist(err):
	default:
		return err
	}
	now := s.now()
	day := reflectionDay(now)
	if state.Day != day {
		state.Day = day
		state.Calls = 0
		state.Qualified = 0
	}
	if err := fn(&state, now); err != nil {
		return err
	}
	body, err := json.MarshalIndent(&state, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeBudgetAtomic(path, body)
}

func writeBudgetAtomic(path string, body []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".reflection-state-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(name)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(name, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func pruneBudgetState(state *persistedBudget, now time.Time) {
	cutoff := now.Add(-7 * 24 * time.Hour).Unix()
	kept := state.Checked[:0]
	for _, rec := range state.Checked {
		if rec.TimeBucket >= cutoff {
			kept = append(kept, rec)
		}
	}
	if len(kept) > maxCheckedRecords {
		kept = kept[len(kept)-maxCheckedRecords:]
	}
	state.Checked = kept

	sort.SliceStable(state.Sessions, func(i, j int) bool {
		return state.Sessions[i].LastBucket > state.Sessions[j].LastBucket
	})
	if len(state.Sessions) > maxSessionRecords {
		state.Sessions = state.Sessions[:maxSessionRecords]
	}
}

func (s *budgetStore) noteQualified(cfg *config.Config) (bool, error) {
	every := cfg.MemoryReflectionPeriodicEvery
	if every <= 0 {
		return false, nil
	}
	due := false
	err := s.withState(cfg, func(state *persistedBudget, now time.Time) error {
		pruneBudgetState(state, now)
		state.Qualified++
		due = state.Qualified%every == 0
		return nil
	})
	return due, err
}

// peek performs the lightweight trigger-time budget/cooldown check without consuming a call or
// writing the state file. The authoritative reservation happens again immediately before the
// model call.
func (s *budgetStore) peek(cfg *config.Config, sessionKey string) (bool, error) {
	dir := reflectionMemoryDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	release, err := filelock.Lock(budgetLockPath(cfg), 2*time.Second)
	if err != nil {
		return false, err
	}
	defer release()

	state := persistedBudget{SchemaVersion: budgetSchemaVersion}
	raw, err := os.ReadFile(budgetPath(cfg))
	switch {
	case err == nil:
		if json.Unmarshal(raw, &state) != nil || state.SchemaVersion != budgetSchemaVersion {
			return false, errors.New("reflection budget state is corrupt")
		}
	case os.IsNotExist(err):
		return true, nil
	default:
		return false, err
	}
	now := s.now()
	calls := state.Calls
	if state.Day != reflectionDay(now) {
		calls = 0
	}
	if cfg.MemoryReflectionDailyBudget > 0 && calls >= cfg.MemoryReflectionDailyBudget {
		return false, nil
	}
	cooldown := cfg.MemoryReflectionSessionCooldown
	if cooldown <= 0 {
		cooldown = 10 * time.Minute
	}
	sessionHash := shortHash(sessionKey)
	for _, rec := range state.Sessions {
		if rec.SessionHash != sessionHash {
			continue
		}
		elapsed := now.Sub(time.Unix(rec.LastBucket, 0))
		if elapsed < 0 || elapsed < cooldown {
			return false, nil
		}
	}
	return true, nil
}

// reserve atomically checks the persistent daily budget, per-session cooldown and checked-job
// set, then counts this model call. Metadata only: ID hashes, integer time buckets and counts.
func (s *budgetStore) reserve(cfg *config.Config, jobID, sessionKey string) (bool, error) {
	jobHash := shortHash(jobID)
	sessionHash := shortHash(sessionKey)
	cooldown := cfg.MemoryReflectionSessionCooldown
	if cooldown <= 0 {
		cooldown = 10 * time.Minute
	}
	allowed := false
	err := s.withState(cfg, func(state *persistedBudget, now time.Time) error {
		pruneBudgetState(state, now)
		for _, rec := range state.Checked {
			if rec.JobHash == jobHash {
				return nil
			}
		}
		if cfg.MemoryReflectionDailyBudget > 0 && state.Calls >= cfg.MemoryReflectionDailyBudget {
			return nil
		}
		for _, rec := range state.Sessions {
			if rec.SessionHash != sessionHash {
				continue
			}
			elapsed := now.Sub(time.Unix(rec.LastBucket, 0))
			if elapsed < 0 || elapsed < cooldown {
				return nil
			}
			break
		}
		state.Calls++
		state.Sessions = append(state.Sessions, sessionRecord{
			SessionHash: sessionHash,
			LastBucket:  now.Unix(),
		})
		allowed = true
		return nil
	})
	return allowed, err
}

// markChecked records only a successful model call whose strict output was parsed. Provider
// failures/timeouts never reach this method and therefore do not permanently suppress a task.
func (s *budgetStore) markChecked(cfg *config.Config, jobID string, results int) error {
	jobHash := shortHash(jobID)
	return s.withState(cfg, func(state *persistedBudget, now time.Time) error {
		pruneBudgetState(state, now)
		for i := range state.Checked {
			if state.Checked[i].JobHash == jobHash {
				state.Checked[i].TimeBucket = now.Unix()
				state.Checked[i].Results = results
				return nil
			}
		}
		state.Checked = append(state.Checked, checkedRecord{
			JobHash:    jobHash,
			TimeBucket: now.Unix(),
			Results:    results,
		})
		return nil
	})
}
