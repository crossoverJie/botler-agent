package memory

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/conversation"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// ErrCorrupt is returned when an existing memory file cannot be read or parsed. Writes refuse to
// continue instead of overwriting it as empty.
var ErrCorrupt = errors.New("memory store is corrupt or unreadable")

// EntryNotFoundError reports that a memory entry id does not exist.
type EntryNotFoundError struct{ Msg string }

func (e *EntryNotFoundError) Error() string { return e.Msg }

const lockTimeout = 2 * time.Second

// VersionConflictError is an optimistic-concurrency failure on a memory entry.
type VersionConflictError struct{ Msg string }

func (e *VersionConflictError) Error() string { return e.Msg }

// ConcurrentChangeError reports that a staged target disappeared before commit.
type ConcurrentChangeError struct{ Msg string }

func (e *ConcurrentChangeError) Error() string { return e.Msg }

// BudgetError reports that a write batch would exceed the scope's character budget.
type BudgetError struct {
	Used    int
	Limit   int
	Entries []Entry
}

func (e *BudgetError) Error() string {
	over := e.Used - e.Limit
	if over < 0 {
		over = 0
	}
	return fmt.Sprintf("memory limit exceeded by %d chars (used %d/%d); current entries: %s. Remove or condense entries in the same batch and retry.",
		over, e.Used, e.Limit, formatEntriesSummary(e.Entries, 10))
}

// IsBudgetError reports whether err is a budget error.
func IsBudgetError(err error) bool {
	var b *BudgetError
	return errors.As(err, &b)
}

// TombstoneError reports a semantic refusal to resurrect a deleted fact.
type TombstoneError struct{ Msg string }

func (e *TombstoneError) Error() string { return e.Msg }

// StoreReadError reports that an existing memory file could not be read. Unlike ErrCorrupt, the
// content is not known to be invalid (transient I/O or permission failure).
type StoreReadError struct {
	Path string
	Err  error
}

func (e *StoreReadError) Error() string {
	return fmt.Sprintf("%s: cannot read %s (%v); refusing to overwrite (backup: %s.bak)", ErrCorrupt, e.Path, e.Err, e.Path)
}

func (e *StoreReadError) Unwrap() error { return e.Err }

// ErrorSummary returns a metadata-only description of a memory error (never entry content), for
// dispatch stderr logging and user corrections.
func ErrorSummary(err error) string {
	if err == nil {
		return ""
	}
	switch {
	case IsBudgetError(err):
		return "memory budget exceeded"
	case errors.As(err, new(*StoreReadError)):
		return "memory store corrupt or unreadable"
	case errors.As(err, new(*TombstoneError)):
		return "content matches a deleted memory tombstone"
	case errors.Is(err, ErrCorrupt):
		return "memory store corrupt or unreadable"
	}
	var vc *VersionConflictError
	if errors.As(err, &vc) {
		return "version conflict"
	}
	var cc *ConcurrentChangeError
	if errors.As(err, &cc) {
		return "entry changed concurrently"
	}
	var nf *EntryNotFoundError
	if errors.As(err, &nf) {
		return "entry not found"
	}
	return "memory write failed"
}

// StagedOp is one concrete mutation stored in a task's pending file.
type StagedOp struct {
	Action     string `json:"action"`
	ID         string `json:"id"`
	Version    int    `json:"version"`
	Content    string `json:"content,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	Trust      string `json:"trust,omitempty"`
	CreatedAt  int64  `json:"createdAt,omitempty"`
	UpdatedAt  int64  `json:"updatedAt,omitempty"`
}

type pendingBatch struct {
	Namespace Namespace  `json:"namespace"`
	Ops       []StagedOp `json:"ops"`
}

type pendingFile struct {
	TaskID    string         `json:"taskId"`
	OwnerPID  int            `json:"ownerPid,omitempty"`
	UpdatedAt int64          `json:"updatedAt,omitempty"`
	Batches   []pendingBatch `json:"batches"`
}

type doc struct {
	Namespace  Namespace   `json:"namespace"`
	Entries    []Entry     `json:"entries"`
	Tombstones []Tombstone `json:"tombstones,omitempty"`
}

func (d *doc) clone() *doc {
	out := &doc{Namespace: d.Namespace}
	out.Entries = append([]Entry(nil), d.Entries...)
	out.Tombstones = append([]Tombstone(nil), d.Tombstones...)
	return out
}

// ApplyResult is the outcome of one memory batch.
type ApplyResult struct {
	Actions    []string
	Entries    []Entry
	IDs        []string
	Versions   []int
	EntryCount int
	UsedChars  int
	LimitChars int
	Staged     bool
	Mutated    bool
}

func memoryDir(cfg *config.Config) string {
	if cfg != nil && cfg.MemoryDir != "" {
		return cfg.MemoryDir
	}
	return filepath.Join(config.UserConfigDir(), "memory")
}

func scopeLimit(scope Scope, cfg *config.Config) int {
	var def, v int
	switch scope {
	case ScopePersonal:
		def = 400
		if cfg != nil {
			v = cfg.MemoryPersonalMaxChars
		}
	case ScopeProject:
		def = 400
		if cfg != nil {
			v = cfg.MemoryProjectMaxChars
		}
	default:
		def = 200
		if cfg != nil {
			v = cfg.MemoryGlobalMaxChars
		}
	}
	if v <= 0 {
		return def
	}
	return v
}

func hashName(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func namespaceFile(ns Namespace, cfg *config.Config) string {
	return filepath.Join(memoryDir(cfg), "store", hashName(ns.Key())+".json")
}

func pendingPath(taskID string, cfg *config.Config) string {
	return filepath.Join(memoryDir(cfg), "pending", hashName(taskID)+".json")
}

func newEntryID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("mem_%d", time.Now().UnixNano())
	}
	return "mem_" + hex.EncodeToString(b[:])
}

func writeAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if err := tmp.Chmod(perm); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func decodeDoc(raw []byte, path string) (*doc, error) {
	var d doc
	if err := json.Unmarshal(raw, &d); err != nil {
		return nil, fmt.Errorf("%w: %s is not valid memory JSON (%v); refusing to overwrite (backup: %s.bak)", ErrCorrupt, path, err, path)
	}
	if d.Namespace.Scope == "" || d.Namespace.Key() == "" {
		return nil, fmt.Errorf("%w: %s has no namespace header; refusing to overwrite (backup: %s.bak)", ErrCorrupt, path, path)
	}
	seen := map[string]bool{}
	for i := range d.Entries {
		e := &d.Entries[i]
		if e.ID == "" || seen[e.ID] || e.Version < 1 || strings.TrimSpace(e.Content) == "" || e.UpdatedAt == 0 {
			return nil, fmt.Errorf("%w: %s has an invalid entry; refusing to overwrite (backup: %s.bak)", ErrCorrupt, path, path)
		}
		if e.Scope == "" {
			e.Scope = d.Namespace.Scope
		}
		if e.Namespace == "" {
			e.Namespace = d.Namespace.Key()
		}
		seen[e.ID] = true
	}
	if d.Entries == nil {
		d.Entries = []Entry{}
	}
	return &d, nil
}

func loadDocFile(path string, ns Namespace) (*doc, bool, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &doc{Namespace: ns, Entries: []Entry{}}, false, nil
		}
		return nil, false, &StoreReadError{Path: path, Err: err}
	}
	d, err := decodeDoc(raw, path)
	if err != nil {
		return nil, true, err
	}
	if d.Namespace.Key() != ns.Key() {
		return nil, true, fmt.Errorf("%w: %s belongs to namespace %q, expected %q; refusing to overwrite", ErrCorrupt, path, d.Namespace.Key(), ns.Key())
	}
	return d, true, nil
}

func saveDocFile(path string, d *doc) error {
	body, err := json.MarshalIndent(d, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	// Keep a backup of the previous readable file before replacing it.
	if old, err := os.ReadFile(path); err == nil {
		_ = writeAtomic(path+".bak", old, 0o600)
	}
	return writeAtomic(path, body, 0o600)
}

// lockMemory acquires the single cross-process memory lock (memory/.lock). All memory
// read-modify-write paths serialize on it; using one lock file avoids hundreds of stray .lock
// files and lets multi-namespace commits validate everything before writing anything.
func lockMemory(cfg *config.Config) (func(), error) {
	dir := memoryDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	release, err := filelock.Lock(filepath.Join(dir, ".lock"), lockTimeout)
	if err != nil {
		return nil, err
	}
	// Any write/approval path first resolves stale applying proposals so a crashed approval can
	// never leave the queue split between intent and target.
	recoverAllApplyingLocked(cfg)
	return release, nil
}

func withDocLock(ns Namespace, cfg *config.Config, fn func(d *doc, path string) (bool, error)) error {
	release, err := lockMemory(cfg)
	if err != nil {
		return err
	}
	defer release()
	path := namespaceFile(ns, cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	d, _, err := loadDocFile(path, ns)
	if err != nil {
		return err
	}
	changed, err := fn(d, path)
	if err != nil {
		return err
	}
	if !changed {
		return nil
	}
	return saveDocFile(path, d)
}

// readDoc reads a namespace without creating directories or lock files when the namespace has
// never been written (injection/history reads on every task must not litter the memory dir).
func readDoc(ns Namespace, cfg *config.Config) (*doc, error) {
	path := namespaceFile(ns, cfg)
	if _, err := os.Stat(path); err != nil {
		if os.IsNotExist(err) {
			return &doc{Namespace: ns, Entries: []Entry{}}, nil
		}
		return nil, &StoreReadError{Path: path, Err: err}
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return nil, err
	}
	defer release()
	d, _, err := loadDocFile(path, ns)
	if err != nil {
		return nil, err
	}
	return d, nil
}

func formatEntriesSummary(entries []Entry, max int) string {
	if len(entries) == 0 {
		return "(none)"
	}
	parts := make([]string, 0, max)
	for i, e := range entries {
		if i >= max {
			parts = append(parts, fmt.Sprintf("… (%d more)", len(entries)-max))
			break
		}
		parts = append(parts, fmt.Sprintf("[%s:v%d] %q", e.ID, e.Version, truncateRunes(e.Content, 80)))
	}
	return strings.Join(parts, "; ")
}

func closestEntriesError(entries []Entry, query string) error {
	near := entries
	sort.SliceStable(near, func(i, j int) bool {
		// Prefer entries sharing a first character with the query.
		qi := strings.HasPrefix(near[i].Content, firstRune(query))
		qj := strings.HasPrefix(near[j].Content, firstRune(query))
		if qi != qj {
			return qi
		}
		return near[i].UpdatedAt > near[j].UpdatedAt
	})
	return errf("no memory entry matched %q; closest entries: %s", truncateRunes(query, 60), formatEntriesSummary(near, 5))
}

func firstRune(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return ""
	}
	return string(r[:1])
}

func addTombstone(tombs *[]Tombstone, fp, id string, now int64) {
	if fp == "" {
		return
	}
	for _, t := range *tombs {
		if t.Fingerprint == fp {
			return
		}
	}
	*tombs = append(*tombs, Tombstone{Fingerprint: fp, ID: id, DeletedAt: now})
}

func removeTombstone(tombs *[]Tombstone, fp string) {
	kept := (*tombs)[:0]
	for _, t := range *tombs {
		if t.Fingerprint != fp {
			kept = append(kept, t)
		}
	}
	*tombs = kept
}

func hasTombstone(tombs []Tombstone, fp string) bool {
	for _, t := range tombs {
		if t.Fingerprint == fp {
			return true
		}
	}
	return false
}

func isExplicitProvenance(p string) bool {
	switch p {
	case "", "user_explicit", "group_member":
		return true
	}
	return false
}

type applyOpts struct {
	now        int64
	provenance string
	trust      string
	explicit   bool
	limit      int
}

type applyOutcome struct {
	actions   []string
	entries   []Entry
	ids       []string
	versions  []int
	mutations int
	stagedOps []StagedOp
}

func hasMutation(ops []Operation) bool {
	for _, op := range ops {
		switch op.Action {
		case "add", "patch", "remove":
			return true
		}
	}
	return false
}

func execOps(d *doc, committed []Entry, ns Namespace, ops []Operation, opts applyOpts) (applyOutcome, error) {
	if len(ops) == 0 {
		return applyOutcome{}, errf("operations must not be empty")
	}
	entries := append([]Entry(nil), d.Entries...)
	tombs := append([]Tombstone(nil), d.Tombstones...)
	initialUsed := contentChars(d.Entries)
	var out applyOutcome

	findIndex := func(id string) int {
		for i := range entries {
			if entries[i].ID == id {
				return i
			}
		}
		return -1
	}
	findByOldText := func(oldText string) (int, error) {
		var matches []int
		for i := range entries {
			if findNormalized(entries[i].Content, oldText) {
				matches = append(matches, i)
			}
		}
		if len(matches) == 0 {
			return -1, closestEntriesError(entries, oldText)
		}
		if len(matches) > 1 {
			ids := make([]string, 0, len(matches))
			for _, i := range matches {
				ids = append(ids, entries[i].ID)
			}
			return -1, errf("oldText matches %d entries (%s); use id + version to target one", len(matches), strings.Join(ids, ", "))
		}
		return matches[0], nil
	}
	locate := func(op Operation) (int, error) {
		if strings.TrimSpace(op.ID) != "" {
			idx := findIndex(op.ID)
			if idx == -1 {
				return -1, &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found; %s", op.ID, formatEntriesSummary(entries, 5))}
			}
			if op.Version != nil && *op.Version != entries[idx].Version {
				return -1, &VersionConflictError{Msg: fmt.Sprintf("version conflict for %s: expected %d, current %d; call read/list and retry", op.ID, *op.Version, entries[idx].Version)}
			}
			return idx, nil
		}
		if strings.TrimSpace(op.OldText) != "" {
			idx, err := findByOldText(op.OldText)
			if err != nil {
				return -1, err
			}
			if op.Version != nil && *op.Version != entries[idx].Version {
				return -1, &VersionConflictError{Msg: fmt.Sprintf("version conflict for %s: expected %d, current %d; call read/list and retry", entries[idx].ID, *op.Version, entries[idx].Version)}
			}
			return idx, nil
		}
		return -1, errf("%s requires id or old_text", op.Action)
	}

	for _, op := range ops {
		switch op.Action {
		case "add":
			content := strings.TrimSpace(op.Content)
			if content == "" {
				return applyOutcome{}, errf("add requires non-empty content")
			}
			if err := scanContent(content); err != nil {
				return applyOutcome{}, err
			}
			fp := fingerprint(content)
			if hasTombstone(tombs, fp) {
				if !opts.explicit && !isExplicitProvenance(opts.provenance) {
					return applyOutcome{}, errf("content matches a deleted memory tombstone; automatic write refused")
				}
				removeTombstone(&tombs, fp)
			}
			id := newEntryID()
			for findIndex(id) != -1 {
				id = newEntryID()
			}
			e := Entry{
				ID:         id,
				Version:    1,
				Scope:      ns.Scope,
				Namespace:  ns.Key(),
				Project:    ns.Project,
				Content:    content,
				Provenance: opts.provenance,
				Trust:      opts.trust,
				CreatedAt:  opts.now,
				UpdatedAt:  opts.now,
			}
			entries = append(entries, e)
			out.actions = append(out.actions, "add")
			out.ids = append(out.ids, e.ID)
			out.versions = append(out.versions, e.Version)
			out.mutations++
			out.stagedOps = append(out.stagedOps, StagedOp{
				Action: "add", ID: e.ID, Version: 1, Content: e.Content,
				Provenance: e.Provenance, Trust: e.Trust, CreatedAt: e.CreatedAt, UpdatedAt: e.UpdatedAt,
			})

		case "patch":
			idx, err := locate(op)
			if err != nil {
				return applyOutcome{}, err
			}
			e := &entries[idx]
			old := *e
			var nextContent string
			switch {
			case strings.TrimSpace(op.OldText) != "":
				next, ok := replaceNormalizedSpan(e.Content, op.OldText, op.NewText)
				if !ok {
					return applyOutcome{}, errf("oldText not found in entry %s", e.ID)
				}
				nextContent = strings.TrimSpace(next)
			case strings.TrimSpace(op.Content) != "":
				nextContent = strings.TrimSpace(op.Content)
			default:
				return applyOutcome{}, errf("patch requires content, or old_text with new_text")
			}
			if nextContent == "" {
				return applyOutcome{}, errf("patch would make entry %s empty", e.ID)
			}
			if err := scanContent(nextContent); err != nil {
				return applyOutcome{}, err
			}
			oldFp, newFp := fingerprint(old.Content), fingerprint(nextContent)
			if oldFp != newFp {
				addTombstone(&tombs, oldFp, e.ID, opts.now)
			}
			removeTombstone(&tombs, newFp)
			oldVersion := e.Version
			e.Content = nextContent
			e.Version = oldVersion + 1
			e.UpdatedAt = opts.now
			out.actions = append(out.actions, "patch")
			out.ids = append(out.ids, e.ID)
			out.versions = append(out.versions, e.Version)
			out.mutations++
			out.stagedOps = append(out.stagedOps, StagedOp{
				Action: "patch", ID: e.ID, Version: oldVersion, Content: nextContent, UpdatedAt: opts.now,
			})

		case "remove":
			idx, err := locate(op)
			if err != nil {
				return applyOutcome{}, err
			}
			e := entries[idx]
			addTombstone(&tombs, fingerprint(e.Content), e.ID, opts.now)
			oldVersion := e.Version
			entries = append(entries[:idx], entries[idx+1:]...)
			out.actions = append(out.actions, "remove")
			out.ids = append(out.ids, e.ID)
			out.versions = append(out.versions, oldVersion)
			out.mutations++
			out.stagedOps = append(out.stagedOps, StagedOp{Action: "remove", ID: e.ID, Version: oldVersion, UpdatedAt: opts.now})

		case "list":
			offset := 0
			if strings.TrimSpace(op.Cursor) != "" {
				n, err := strconv.Atoi(strings.TrimSpace(op.Cursor))
				if err != nil || n < 0 {
					return applyOutcome{}, errf("invalid list cursor %q", op.Cursor)
				}
				offset = n
			}
			limit := op.Limit
			if limit <= 0 {
				limit = 20
			}
			if limit > 50 {
				limit = 50
			}
			src := committed
			if src == nil {
				src = entries
			}
			if offset > len(src) {
				offset = len(src)
			}
			end := offset + limit
			if end > len(src) {
				end = len(src)
			}
			out.entries = append(out.entries, src[offset:end]...)
			out.actions = append(out.actions, "list")

		case "read":
			id := strings.TrimSpace(op.ID)
			if id == "" {
				return applyOutcome{}, errf("read requires id")
			}
			src := committed
			if src == nil {
				src = entries
			}
			found := false
			for _, e := range src {
				if e.ID == id {
					out.entries = append(out.entries, e)
					found = true
					break
				}
			}
			if !found {
				return applyOutcome{}, &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found; %s", id, formatEntriesSummary(src, 5))}
			}
			out.actions = append(out.actions, "read")

		default:
			return applyOutcome{}, errf("unknown memory action %q", op.Action)
		}
	}

	// The budget only rejects writes that make an over-limit namespace worse (or exceed the limit
	// from below). A pure deletion/condense batch must still be allowed when the namespace was
	// already over the (possibly lowered) limit.
	if out.mutations > 0 && opts.limit > 0 {
		used := contentChars(entries)
		if used > opts.limit && used > initialUsed {
			return applyOutcome{}, &BudgetError{Used: used, Limit: opts.limit, Entries: append([]Entry(nil), entries...)}
		}
	}
	d.Entries = entries
	d.Tombstones = tombs
	return out, nil
}

func replayStagedOps(d *doc, ns Namespace, ops []StagedOp, explicit bool) error {
	entries := append([]Entry(nil), d.Entries...)
	tombs := append([]Tombstone(nil), d.Tombstones...)
	findIndex := func(id string) int {
		for i := range entries {
			if entries[i].ID == id {
				return i
			}
		}
		return -1
	}
	for _, op := range ops {
		switch op.Action {
		case "add":
			id := strings.TrimSpace(op.ID)
			if id == "" {
				return errf("staged add is missing id")
			}
			if findIndex(id) != -1 {
				return errf("staged add id conflict: %s", id)
			}
			content := strings.TrimSpace(op.Content)
			if content == "" {
				return errf("staged add %s has empty content", id)
			}
			if err := scanContent(content); err != nil {
				return err
			}
			fp := fingerprint(content)
			if hasTombstone(tombs, fp) {
				if !explicit && !isExplicitProvenance(op.Provenance) {
					return errf("content matches a deleted memory tombstone; automatic write refused")
				}
				removeTombstone(&tombs, fp)
			}
			entries = append(entries, Entry{
				ID: id, Version: 1, Scope: ns.Scope, Namespace: ns.Key(), Project: ns.Project,
				Content: content, Provenance: op.Provenance, Trust: op.Trust,
				CreatedAt: op.CreatedAt, UpdatedAt: op.UpdatedAt,
			})
		case "patch":
			idx := findIndex(strings.TrimSpace(op.ID))
			if idx == -1 {
				return &ConcurrentChangeError{Msg: fmt.Sprintf("pending patch target %s no longer exists (concurrent change); memory not saved", op.ID)}
			}
			e := &entries[idx]
			if e.Version != op.Version {
				return &VersionConflictError{Msg: fmt.Sprintf("version conflict applying pending patch to %s: expected %d, current %d; memory not saved", e.ID, op.Version, e.Version)}
			}
			content := strings.TrimSpace(op.Content)
			if content == "" {
				return errf("staged patch %s has empty content", op.ID)
			}
			if err := scanContent(content); err != nil {
				return err
			}
			oldFp, newFp := fingerprint(e.Content), fingerprint(content)
			if oldFp != newFp {
				addTombstone(&tombs, oldFp, e.ID, op.UpdatedAt)
			}
			removeTombstone(&tombs, newFp)
			e.Content = content
			e.Version++
			e.UpdatedAt = op.UpdatedAt
		case "remove":
			idx := findIndex(strings.TrimSpace(op.ID))
			if idx == -1 {
				return &ConcurrentChangeError{Msg: fmt.Sprintf("pending remove target %s no longer exists (concurrent change); memory not saved", op.ID)}
			}
			e := entries[idx]
			if e.Version != op.Version {
				return &VersionConflictError{Msg: fmt.Sprintf("version conflict applying pending remove to %s: expected %d, current %d; memory not saved", e.ID, op.Version, e.Version)}
			}
			addTombstone(&tombs, fingerprint(e.Content), e.ID, op.UpdatedAt)
			entries = append(entries[:idx], entries[idx+1:]...)
		default:
			return errf("unknown staged memory action %q", op.Action)
		}
	}
	d.Entries = entries
	d.Tombstones = tombs
	return nil
}

func provenanceFor(acc Access) string {
	ch := strings.ToLower(strings.TrimSpace(acc.Identity.Channel))
	if (ch == "telegram" || ch == "wechat") && acc.Identity.IsGroup {
		return "group_member"
	}
	return "user_explicit"
}

func trustFor(acc Access) string {
	if provenanceFor(acc) == "group_member" {
		return "group_member"
	}
	return "user"
}

// Query runs read-only operations (list/read) against committed memory.
func Query(acc Access, args ToolArgs) (ApplyResult, error) {
	cfg := config.C()
	scope, err := ParseScope(args.Scope)
	if err != nil {
		return ApplyResult{}, err
	}
	ns, err := Resolve(acc, scope, args.Project, cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	if hasMutation(args.Operations) {
		return ApplyResult{}, errf("Query only accepts list/read operations")
	}
	limit := scopeLimit(scope, cfg)
	d, err := readDoc(ns, cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	committed := append([]Entry(nil), d.Entries...)
	out, err := execOps(d, committed, ns, args.Operations, applyOpts{
		now: time.Now().UnixMilli(), provenance: provenanceFor(acc), trust: trustFor(acc), explicit: true, limit: limit,
	})
	if err != nil {
		return ApplyResult{}, err
	}
	return ApplyResult{
		Actions: out.actions, Entries: out.entries, IDs: out.ids, Versions: out.versions,
		EntryCount: len(d.Entries), UsedChars: contentChars(d.Entries), LimitChars: limit,
	}, nil
}

// ApplyDirect applies a batch immediately (used by /memory commands). Mutations require an
// explicit write-allowed access and are persisted atomically under the cross-process lock.
func ApplyDirect(acc Access, args ToolArgs) (ApplyResult, error) {
	cfg := config.C()
	scope, err := ParseScope(args.Scope)
	if err != nil {
		return ApplyResult{}, err
	}
	ns, err := Resolve(acc, scope, args.Project, cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	mutating := hasMutation(args.Operations)
	if args.Operations == nil {
		return ApplyResult{}, errf("operations must not be empty")
	}
	if mutating {
		if err := CheckWrite(acc, ns, cfg); err != nil {
			return ApplyResult{}, err
		}
	}
	limit := scopeLimit(scope, cfg)
	now := time.Now().UnixMilli()
	var res ApplyResult
	err = withDocLock(ns, cfg, func(cur *doc, _ string) (bool, error) {
		committed := append([]Entry(nil), cur.Entries...)
		out, err := execOps(cur, committed, ns, args.Operations, applyOpts{
			now: now, provenance: provenanceFor(acc), trust: trustFor(acc), explicit: true, limit: limit,
		})
		if err != nil {
			return false, err
		}
		res = ApplyResult{
			Actions: out.actions, Entries: out.entries, IDs: out.ids, Versions: out.versions,
			EntryCount: len(cur.Entries), UsedChars: contentChars(cur.Entries), LimitChars: limit,
			Mutated: out.mutations > 0,
		}
		return out.mutations > 0, nil
	})
	if err != nil {
		return ApplyResult{}, err
	}
	return res, nil
}

func loadPending(taskID string, cfg *config.Config) (*pendingFile, bool, error) {
	path := pendingPath(taskID, cfg)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &pendingFile{TaskID: taskID}, false, nil
		}
		return nil, false, err
	}
	var pf pendingFile
	if err := json.Unmarshal(raw, &pf); err != nil {
		return nil, true, fmt.Errorf("%w: pending file %s is corrupt (%v)", ErrCorrupt, path, err)
	}
	return &pf, true, nil
}

func savePending(pf *pendingFile, cfg *config.Config) error {
	body, err := json.MarshalIndent(pf, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeAtomic(pendingPath(pf.TaskID, cfg), body, 0o600)
}

// StageBatch validates a memory tool write batch and stores it in the task's pending file.
// Nothing is visible in committed memory until CommitPending succeeds.
func StageBatch(taskID string, acc Access, args ToolArgs) (ApplyResult, error) {
	cfg := config.C()
	scope, err := ParseScope(args.Scope)
	if err != nil {
		return ApplyResult{}, err
	}
	ns, err := Resolve(acc, scope, args.Project, cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	if !hasMutation(args.Operations) {
		return Query(acc, args)
	}
	if err := CheckWrite(acc, ns, cfg); err != nil {
		return ApplyResult{}, err
	}
	if strings.TrimSpace(taskID) == "" {
		return ApplyResult{}, errf("staging requires a task id")
	}
	limit := scopeLimit(scope, cfg)
	now := time.Now().UnixMilli()

	release, err := lockMemory(cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	defer release()

	pf, _, err := loadPending(taskID, cfg)
	if err != nil {
		return ApplyResult{}, err
	}
	batchIdx := -1
	for i := range pf.Batches {
		if pf.Batches[i].Namespace.Key() == ns.Key() {
			batchIdx = i
			break
		}
	}
	var existing []StagedOp
	if batchIdx >= 0 {
		existing = pf.Batches[batchIdx].Ops
	}

	nsPath := namespaceFile(ns, cfg)
	live, _, err := loadDocFile(nsPath, ns)
	if err != nil {
		return ApplyResult{}, err
	}
	working := live.clone()
	if len(existing) > 0 {
		if err := replayStagedOps(working, ns, existing, true); err != nil {
			return ApplyResult{}, err
		}
	}
	committed := append([]Entry(nil), live.Entries...)
	out, err := execOps(working, committed, ns, args.Operations, applyOpts{
		now: now, provenance: provenanceFor(acc), trust: trustFor(acc), explicit: true, limit: limit,
	})
	if err != nil {
		return ApplyResult{}, err
	}
	if out.mutations > 0 {
		existing = append(existing, out.stagedOps...)
		if batchIdx >= 0 {
			pf.Batches[batchIdx].Ops = existing
		} else {
			pf.Batches = append(pf.Batches, pendingBatch{Namespace: ns, Ops: existing})
		}
		pf.OwnerPID = os.Getpid()
		pf.UpdatedAt = now
		if err := savePending(pf, cfg); err != nil {
			return ApplyResult{}, err
		}
	}
	return ApplyResult{
		Actions: out.actions, Entries: out.entries, IDs: out.ids, Versions: out.versions,
		EntryCount: len(working.Entries), UsedChars: contentChars(working.Entries), LimitChars: limit,
		Staged: out.mutations > 0, Mutated: out.mutations > 0,
	}, nil
}

// HasPending reports whether taskID has staged memory mutations.
func HasPending(taskID string) bool {
	if strings.TrimSpace(taskID) == "" {
		return false
	}
	_, err := os.Stat(pendingPath(taskID, config.C()))
	return err == nil
}

// CommitPending applies all staged mutations for taskID atomically across namespaces: every
// batch is validated against its live namespace first (version checks, corruption, budget) and
// nothing is written unless all batches succeed.
func CommitPending(taskID string) (int, error) {
	cfg := config.C()
	if strings.TrimSpace(taskID) == "" {
		return 0, nil
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return 0, err
	}
	defer release()

	pf, exists, err := loadPending(taskID, cfg)
	if err != nil {
		return 0, err
	}
	if !exists {
		return 0, nil
	}

	type combinedBatch struct {
		ns  Namespace
		ops []StagedOp
	}
	var order []string
	byKey := map[string]*combinedBatch{}
	total := 0
	for _, batch := range pf.Batches {
		if len(batch.Ops) == 0 {
			continue
		}
		key := batch.Namespace.Key()
		if existing, ok := byKey[key]; ok {
			existing.ops = append(existing.ops, batch.Ops...)
		} else {
			byKey[key] = &combinedBatch{ns: batch.Namespace, ops: append([]StagedOp(nil), batch.Ops...)}
			order = append(order, key)
		}
		total += len(batch.Ops)
	}

	type prepared struct {
		path string
		doc  *doc
	}
	var preps []prepared
	for _, key := range order {
		batch := byKey[key]
		ns := batch.ns
		path := namespaceFile(ns, cfg)
		d, _, err := loadDocFile(path, ns)
		if err != nil {
			return 0, err
		}
		beforeUsed := contentChars(d.Entries)
		if err := replayStagedOps(d, ns, batch.ops, true); err != nil {
			return 0, err
		}
		used := contentChars(d.Entries)
		limit := scopeLimit(ns.Scope, cfg)
		if used > limit && used > beforeUsed {
			return 0, &BudgetError{Used: used, Limit: limit, Entries: append([]Entry(nil), d.Entries...)}
		}
		preps = append(preps, prepared{path: path, doc: d})
	}
	for _, p := range preps {
		if err := saveDocFile(p.path, p.doc); err != nil {
			return 0, err
		}
	}
	_ = os.Remove(pendingPath(taskID, cfg))
	return total, nil
}

// DiscardPending drops taskID's staged mutations. It returns true when a pending file existed.
func DiscardPending(taskID string) bool {
	if strings.TrimSpace(taskID) == "" {
		return false
	}
	cfg := config.C()
	path := pendingPath(taskID, cfg)
	if _, err := os.Stat(path); err != nil {
		return false
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return false
	}
	defer release()
	if _, err := os.Stat(path); err != nil {
		return false
	}
	_ = os.Remove(path)
	return true
}

// CleanupStalePending removes pending memory files left behind by crashed processes. A live
// process's pending file is kept; files without an owner pid are removed only when older than
// the stale grace window. Metadata only (no entry content is logged here).
func CleanupStalePending(cfg *config.Config) (int, error) {
	if cfg == nil {
		cfg = config.C()
	}
	dir := filepath.Join(memoryDir(cfg), "pending")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	if len(entries) == 0 {
		return 0, nil
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return 0, err
	}
	defer release()
	now := time.Now().UnixMilli()
	removed := 0
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		path := filepath.Join(dir, ent.Name())
		info, err := ent.Info()
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var pf pendingFile
		stale := false
		if err := json.Unmarshal(raw, &pf); err != nil {
			stale = now-info.ModTime().UnixMilli() > stalePendingGrace.Milliseconds()
		} else {
			updated := pf.UpdatedAt
			if updated == 0 {
				updated = info.ModTime().UnixMilli()
			}
			if now-updated > stalePendingMaxAge.Milliseconds() {
				stale = true
			} else if pf.OwnerPID > 0 {
				stale = !processAlive(pf.OwnerPID)
			} else {
				stale = now-updated > stalePendingGrace.Milliseconds()
			}
		}
		if stale {
			if err := os.Remove(path); err == nil {
				removed++
			}
		}
	}
	return removed, nil
}

func listDocs(cfg *config.Config) ([]*doc, error) {
	dir := filepath.Join(memoryDir(cfg), "store")
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var docs []*doc
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, &StoreReadError{Path: path, Err: err}
		}
		d, err := decodeDoc(raw, path)
		if err != nil {
			return nil, err
		}
		docs = append(docs, d)
	}
	return docs, nil
}

// ReadByID finds an entry by id in any namespace owned/readable by acc.
func ReadByID(acc Access, id string) (Entry, error) {
	cfg := config.C()
	docs, err := listDocs(cfg)
	if err != nil {
		return Entry{}, err
	}
	for _, d := range docs {
		if !Readable(acc, d.Namespace, cfg) {
			continue
		}
		for _, e := range d.Entries {
			if e.ID == id {
				return e, nil
			}
		}
	}
	return Entry{}, &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found", id)}
}

func deleteByIDLocked(acc Access, id string, cfg *config.Config) (Entry, error) {
	docs, err := listDocs(cfg)
	if err != nil {
		return Entry{}, err
	}
	for _, d := range docs {
		if !Readable(acc, d.Namespace, cfg) {
			continue
		}
		found := false
		for _, e := range d.Entries {
			if e.ID == id {
				found = true
				break
			}
		}
		if !found {
			continue
		}
		ns := d.Namespace
		if err := CheckWrite(acc, ns, cfg); err != nil {
			return Entry{}, err
		}
		path := namespaceFile(ns, cfg)
		cur, _, err := loadDocFile(path, ns)
		if err != nil {
			return Entry{}, err
		}
		now := time.Now().UnixMilli()
		for i, e := range cur.Entries {
			if e.ID != id {
				continue
			}
			addTombstone(&cur.Tombstones, fingerprint(e.Content), e.ID, now)
			cur.Entries = append(cur.Entries[:i], cur.Entries[i+1:]...)
			if err := saveDocFile(path, cur); err != nil {
				return Entry{}, err
			}
			purgePendingProposalsLocked(cfg, ns.Key(), e.ID, "")
			return e, nil
		}
		return Entry{}, &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found", id)}
	}
	return Entry{}, &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found", id)}
}

// DeleteByID removes an entry from an accessible writable namespace and writes a tombstone.
func DeleteByID(acc Access, id string) (Entry, error) {
	cfg := config.C()
	release, err := lockMemory(cfg)
	if err != nil {
		return Entry{}, err
	}
	defer release()
	return deleteByIDLocked(acc, id, cfg)
}

type forgetResult struct {
	entry          Entry
	removed        int
	archiveWarning string
}

func forgetByIDDetailed(acc Access, id string) (forgetResult, error) {
	cfg := config.C()
	release, err := lockMemory(cfg)
	if err != nil {
		return forgetResult{}, err
	}
	defer release()
	e, err := deleteByIDLocked(acc, id, cfg)
	if err != nil {
		return forgetResult{}, err
	}
	purgePendingLocked(cfg, id, "")
	purgeAllProposalsLocked(cfg, e.Namespace, id, e.Content)
	res := forgetResult{entry: e, removed: 1}
	if sessionKey := acc.Identity.SessionKey(); sessionKey == "" {
		res.archiveWarning = "conversation archive cleanup skipped: no active IM session"
	} else {
		if _, err := conversation.ForgetArchives(sessionKey, e.Content); err != nil {
			res.archiveWarning = err.Error()
		}
	}
	return res, nil
}

// ForgetByID deletes an entry, tombstones it and purges staged references to it.
func ForgetByID(acc Access, id string) (Entry, error) {
	res, err := forgetByIDDetailed(acc, id)
	return res.entry, err
}

// forgetMatchSaveDoc is indirected so tests can simulate a disk failure on a later namespace.
var forgetMatchSaveDoc = saveDocFile

// forgetMatchDetailed deletes all matching entries and reports archive cleanup as a non-fatal
// warning because the M2 deletion has already committed.
func forgetMatchDetailed(acc Access, query string) (forgetResult, error) {
	cfg := config.C()
	if strings.TrimSpace(query) == "" {
		return forgetResult{}, errf("forget --match requires non-empty text")
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return forgetResult{}, err
	}
	defer release()
	docs, err := listDocs(cfg)
	if err != nil {
		return forgetResult{}, err
	}
	now := time.Now().UnixMilli()
	type matchDoc struct {
		path string
		doc  *doc
	}
	var matched []matchDoc
	total := 0
	for _, d := range docs {
		if !Readable(acc, d.Namespace, cfg) {
			continue
		}
		has := false
		for _, e := range d.Entries {
			if findNormalized(e.Content, query) {
				has = true
				break
			}
		}
		if !has {
			continue
		}
		if err := CheckWrite(acc, d.Namespace, cfg); err != nil {
			return forgetResult{}, err
		}
		matched = append(matched, matchDoc{path: namespaceFile(d.Namespace, cfg), doc: d})
	}
	var removedIDs []string
	removedByNS := map[string][]string{}
	savedNamespaces := 0
	for _, m := range matched {
		kept := m.doc.Entries[:0]
		docRemovedIDs := make([]string, 0, 1)
		for _, e := range m.doc.Entries {
			if findNormalized(e.Content, query) {
				addTombstone(&m.doc.Tombstones, fingerprint(e.Content), e.ID, now)
				docRemovedIDs = append(docRemovedIDs, e.ID)
				continue
			}
			kept = append(kept, e)
		}
		m.doc.Entries = kept
		if err := forgetMatchSaveDoc(m.path, m.doc); err != nil {
			// Earlier namespaces are already persisted; report the partial progress so the user can
			// check with /memory list. Only purge proposals for namespaces that actually lost
			// entries (the failing namespace's deletions were not saved).
			purgePendingLocked(cfg, "", query)
			purgeForgottenProposalsLocked(cfg, removedByNS, query)
			return forgetResult{removed: total}, fmt.Errorf("forget --match partially failed after removing %d entries from %d namespace(s): %w", total, savedNamespaces, err)
		}
		savedNamespaces++
		total += len(docRemovedIDs)
		removedIDs = append(removedIDs, docRemovedIDs...)
		removedByNS[m.doc.Namespace.Key()] = append(removedByNS[m.doc.Namespace.Key()], docRemovedIDs...)
	}
	purgePendingLocked(cfg, "", query)
	for _, id := range removedIDs {
		purgePendingLocked(cfg, id, "")
	}
	purgeForgottenProposalsLocked(cfg, removedByNS, query)
	res := forgetResult{removed: total}
	if total > 0 {
		if sessionKey := acc.Identity.SessionKey(); sessionKey == "" {
			res.archiveWarning = "conversation archive cleanup skipped: no active IM session"
		} else {
			if _, err := conversation.ForgetArchives(sessionKey, query); err != nil {
				res.archiveWarning = err.Error()
			}
		}
	}
	return res, nil
}

// ForgetMatch deletes all entries in owned/readable+writable namespaces whose content contains
// query after normalization and tombstones them. Every matching namespace is permission-checked
// before any entry is removed, so a permission error cannot leave a partial deletion.
func ForgetMatch(acc Access, query string) (int, error) {
	res, err := forgetMatchDetailed(acc, query)
	return res.removed, err
}

// purgeForgottenProposalsLocked removes pending and ended proposals for entries that were
// actually removed by forget. Callers must hold the memory lock.
func purgeForgottenProposalsLocked(cfg *config.Config, removedByNS map[string][]string, query string) {
	for nsKey, ids := range removedByNS {
		for _, id := range ids {
			purgeAllProposalsLocked(cfg, nsKey, id, "")
		}
		if query != "" {
			purgeAllProposalsLocked(cfg, nsKey, "", query)
		}
	}
}

// ClearNamespace removes every entry in the resolved namespace and tombstones each content.
func ClearNamespace(acc Access, scope Scope, project *string) (int, error) {
	cfg := config.C()
	ns, err := Resolve(acc, scope, project, cfg)
	if err != nil {
		return 0, err
	}
	if err := CheckWrite(acc, ns, cfg); err != nil {
		return 0, err
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return 0, err
	}
	defer release()
	path := namespaceFile(ns, cfg)
	cur, _, err := loadDocFile(path, ns)
	if err != nil {
		return 0, err
	}
	if len(cur.Entries) == 0 {
		return 0, nil
	}
	now := time.Now().UnixMilli()
	count := 0
	for _, e := range cur.Entries {
		addTombstone(&cur.Tombstones, fingerprint(e.Content), e.ID, now)
		count++
	}
	cur.Entries = []Entry{}
	if err := saveDocFile(path, cur); err != nil {
		return 0, err
	}
	purgePendingProposalsLocked(cfg, ns.Key(), "", "")
	return count, nil
}

// purgePendingLocked removes staged ops that reference the given id or match the given text.
// Callers must hold the memory lock. It ensures a still-staged task cannot resurrect a deleted
// entry.
func purgePendingLocked(cfg *config.Config, id, match string) {
	dir := filepath.Join(memoryDir(cfg), "pending")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		path := filepath.Join(dir, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var pf pendingFile
		if err := json.Unmarshal(raw, &pf); err != nil {
			continue
		}
		changed := false
		for bi := range pf.Batches {
			ops := pf.Batches[bi].Ops[:0]
			for _, op := range pf.Batches[bi].Ops {
				drop := false
				if id != "" && op.ID == id {
					drop = true
				}
				if match != "" && op.Content != "" && findNormalized(op.Content, match) {
					drop = true
				}
				if drop {
					changed = true
					continue
				}
				ops = append(ops, op)
			}
			pf.Batches[bi].Ops = ops
		}
		if !changed || pf.TaskID == "" {
			continue
		}
		empty := true
		for _, b := range pf.Batches {
			if len(b.Ops) > 0 {
				empty = false
				break
			}
		}
		if empty {
			_ = os.Remove(path)
		} else {
			_ = savePending(&pf, cfg)
		}
	}
}
