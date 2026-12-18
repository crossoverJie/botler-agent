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
	"github.com/crossoverJie/botler-agent/internal/identity"
)

// ProposalKind distinguishes the two kinds of pending change in the approval queue.
type ProposalKind string

const (
	ProposalKindMemoryChange  ProposalKind = "memory_change"
	ProposalKindProjectLesson ProposalKind = "project_lesson"
)

// ProposalSource records where a proposal came from.
type ProposalSource string

const (
	ProposalSourceOperatorCommand ProposalSource = "operator_command"
	ProposalSourceReflection      ProposalSource = "reflection"
)

// ProposalState is the lifecycle state of a proposal.
type ProposalState string

const (
	ProposalPending  ProposalState = "pending"
	ProposalApplying ProposalState = "applying"
	ProposalApplied  ProposalState = "applied"
	ProposalRejected ProposalState = "rejected"
	ProposalStale    ProposalState = "stale"
	ProposalExpired  ProposalState = "expired"
)

const proposalSchemaVersion = 1

// ProposalProvenance describes who/what originated a proposal. It is written by the framework,
// never trusted from model output.
type ProposalProvenance struct {
	Trust          string `json:"trust"`
	Source         string `json:"source"`
	SourceTaskID   string `json:"source_task_id,omitempty"`
	PrincipalID    string `json:"principal_id,omitempty"`
	ConversationID string `json:"conversation_id,omitempty"`
	IsGroup        bool   `json:"is_group,omitempty"`
	OwnerKey       string `json:"owner_key,omitempty"`
}

// ProposalAudience lists the namespaces that may see and decide this proposal.
type ProposalAudience struct {
	Namespaces []string `json:"namespaces"`
	OwnerKey   string   `json:"owner_key,omitempty"`
}

// ProposalTarget identifies the object a proposal would change.
type ProposalTarget struct {
	Type      string     `json:"type"` // memory | project_lesson
	Namespace *Namespace `json:"namespace,omitempty"`
	Project   string     `json:"project,omitempty"`
}

// Ref is a stable reference to the target used in apply intents and logs.
func (t ProposalTarget) Ref() string {
	switch t.Type {
	case string(ProposalKindProjectLesson):
		return "project_lesson|" + t.Project
	case "memory":
		if t.Namespace != nil {
			return "memory|" + t.Namespace.Key()
		}
	}
	return t.Type
}

func (t ProposalTarget) ProjectName() string {
	if t.Type == string(ProposalKindProjectLesson) {
		return t.Project
	}
	if t.Namespace != nil {
		return t.Namespace.Project
	}
	return ""
}

// ProposalPayload carries either a resolved memory operation or a full managed project lesson
// document. It never contains a second copy of the prose for a memory change beyond the operation.
type ProposalPayload struct {
	Operation      *Operation `json:"operation,omitempty"`
	OldFingerprint string     `json:"old_fingerprint,omitempty"`
	Content        string     `json:"content,omitempty"`
	ContentSHA256  string     `json:"content_sha256,omitempty"`
	BaseExists     bool       `json:"base_exists,omitempty"`
	BaseSHA256     string     `json:"base_sha256,omitempty"`
	ContentChars   int        `json:"content_chars,omitempty"`
	ContentBytes   int        `json:"content_bytes,omitempty"`
}

// ApplyIntent is persisted on the proposal file before the target is touched so recovery knows
// exactly which apply to continue.
type ApplyIntent struct {
	ProposalID      string `json:"proposal_id"`
	Kind            string `json:"kind"`
	TargetRef       string `json:"target_ref"`
	ExpectedVersion int    `json:"expected_version,omitempty"`
	ExpectedOldHash string `json:"expected_old_hash,omitempty"`
	CandidateHash   string `json:"candidate_hash"`
	Actor           string `json:"actor"`
	StartedAt       int64  `json:"started_at"`
	PlanVersion     int    `json:"plan_version"`
}

// ProposalDecision records the terminal decision for a proposal.
type ProposalDecision struct {
	Actor          string `json:"actor"`
	At             int64  `json:"at"`
	Reason         string `json:"reason,omitempty"`
	AppliedVersion int    `json:"applied_version,omitempty"`
	EntryID        string `json:"entry_id,omitempty"`
	OldHash        string `json:"old_hash,omitempty"`
	NewHash        string `json:"new_hash,omitempty"`
}

// Proposal is one durable pending change with a stable ID.
type Proposal struct {
	SchemaVersion int                `json:"schema_version"`
	ID            string             `json:"id"`
	CreatedAt     int64              `json:"created_at"`
	ExpiresAt     int64              `json:"expires_at"`
	Kind          ProposalKind       `json:"kind"`
	Source        ProposalSource     `json:"source"`
	Provenance    ProposalProvenance `json:"provenance"`
	Audience      ProposalAudience   `json:"audience"`
	Reason        string             `json:"reason,omitempty"`
	DedupeKey     string             `json:"dedupe_key"`
	Target        ProposalTarget     `json:"target"`
	Payload       ProposalPayload    `json:"payload"`
	State         ProposalState      `json:"state"`
	ApplyIntent   *ApplyIntent       `json:"apply_intent,omitempty"`
	Decision      *ProposalDecision  `json:"decision,omitempty"`
}

// ProposalNotFoundError is returned for unknown, invisible or non-actionable proposals.
type ProposalNotFoundError struct{ Msg string }

func (e *ProposalNotFoundError) Error() string {
	if e.Msg != "" {
		return e.Msg
	}
	return "找不到该提案"
}

// ProposalStaleError reports that a proposal can no longer be applied as-is.
type ProposalStaleError struct{ Reason string }

func (e *ProposalStaleError) Error() string {
	if e.Reason != "" {
		return e.Reason
	}
	return "目标已经变化，提案已过期（stale）"
}

// ProposalSummary is the metadata-only listing entry (never candidate content or reason text in
// logs; reason is shown in chat only).
type ProposalSummary struct {
	ID        string
	Kind      ProposalKind
	Project   string
	CreatedAt int64
	State     ProposalState
	Reason    string
	Corrupt   bool
}

// ProposalPage is one page of pending proposals.
type ProposalPage struct {
	Items      []ProposalSummary
	NextCursor string
}

// ApproveResult describes the outcome of an approval attempt.
type ApproveResult struct {
	Proposal Proposal
	Applied  bool
	Stale    bool
	Message  string
}

type appliedInfo struct {
	EntryID string
	Version int
	OldHash string
	NewHash string
}

func proposalPendingDir(cfg *config.Config) string {
	return filepath.Join(memoryDir(cfg), "proposals", "pending")
}

func proposalEndedDir(cfg *config.Config) string {
	return filepath.Join(memoryDir(cfg), "proposals", "ended")
}

func isEndedState(s ProposalState) bool {
	switch s {
	case ProposalApplied, ProposalRejected, ProposalStale, ProposalExpired:
		return true
	}
	return false
}

func newProposalID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("prop_%d", time.Now().UnixNano())
	}
	return "prop_" + hex.EncodeToString(b[:])
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func proposalTTL(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.MemoryProposalTTL > 0 {
		return cfg.MemoryProposalTTL
	}
	return 336 * time.Hour
}

func proposalRetention(cfg *config.Config) time.Duration {
	if cfg != nil && cfg.MemoryProposalRetention > 0 {
		return cfg.MemoryProposalRetention
	}
	return 720 * time.Hour
}

func proposalMaxPending(cfg *config.Config) int {
	if cfg != nil && cfg.MemoryProposalMaxPending > 0 {
		return cfg.MemoryProposalMaxPending
	}
	return 100
}

func actorKey(id identity.Identity) string {
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	if (ch == "telegram" || ch == "wechat") && id.IsGroup {
		return ch + ":group:" + strings.TrimSpace(id.ConversationID)
	}
	return ch + ":" + strings.TrimSpace(id.PrincipalID)
}

func provenanceForProposal(acc Access, source ProposalSource, cfg *config.Config) ProposalProvenance {
	id := acc.Identity
	trust := trustFor(acc)
	if source == ProposalSourceReflection {
		trust = "model"
	}
	return ProposalProvenance{
		Trust:          trust,
		Source:         strings.ToLower(strings.TrimSpace(id.Channel)),
		PrincipalID:    strings.TrimSpace(id.PrincipalID),
		ConversationID: strings.TrimSpace(id.ConversationID),
		IsGroup:        id.IsGroup,
		OwnerKey:       canonicalOwner(id, cfg),
	}
}

// canManage reports whether acc may see, approve or reject p. It is computed from the current
// identity and the existing namespace/write rules; proposal content never grants permission.
func canManage(acc Access, p *Proposal, cfg *config.Config) bool {
	if cfg == nil {
		cfg = config.C()
	}
	id := acc.Identity
	if !id.IsComplete() {
		return false
	}
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	if ch == "scheduler" {
		return false
	}
	if ch != "telegram" && ch != "wechat" && ch != "cli" {
		return false
	}
	if p == nil {
		return false
	}
	switch p.Kind {
	case ProposalKindMemoryChange:
		if p.Target.Namespace == nil {
			return false
		}
		ns := *p.Target.Namespace
		if !Readable(acc, ns, cfg) {
			return false
		}
		if id.IsGroup {
			// Groups may only decide their own personal proposals, and only when explicit group
			// personal writes are enabled.
			if ns.Scope != ScopePersonal || ns.Channel != ch || ns.Subject != strings.TrimSpace(id.ConversationID) {
				return false
			}
			return cfg.MemoryGroupWrite
		}
		tmp := acc
		tmp.WriteAllowed = true
		if err := CheckWrite(tmp, ns, cfg); err != nil {
			return false
		}
		if p.Source == ProposalSourceReflection && ns.Scope != ScopePersonal {
			if p.Provenance.OwnerKey == "" || p.Provenance.OwnerKey != canonicalOwner(id, cfg) {
				return false
			}
		}
		return true

	case ProposalKindProjectLesson:
		if id.IsGroup {
			return false
		}
		if !validProjectName(p.Target.Project) {
			return false
		}
		tmp := acc
		tmp.WriteAllowed = true
		ns := Namespace{Scope: ScopeProject, Project: p.Target.Project}
		if err := CheckWrite(tmp, ns, cfg); err != nil {
			return false
		}
		if p.Source == ProposalSourceReflection {
			if p.Provenance.OwnerKey == "" || p.Provenance.OwnerKey != canonicalOwner(id, cfg) {
				return false
			}
		}
		return true
	}
	return false
}

func validProjectName(name string) bool {
	n := strings.TrimSpace(name)
	if n == "" || n == "." || n == ".." {
		return false
	}
	if n == "__memory__" || n == "__scheduler__" {
		return false
	}
	return safeProjectNameRe.MatchString(n)
}

func memoryChangeID(op Operation) string {
	switch op.Action {
	case "add":
		return ""
	default:
		return op.ID
	}
}

func proposalDedupeKey(p *Proposal) string {
	parts := []string{string(p.Kind), p.Target.Ref()}
	if p.Payload.Operation != nil {
		op := p.Payload.Operation
		parts = append(parts, op.Action, strings.TrimSpace(op.ID))
		if op.Action == "add" {
			parts = append(parts, fingerprint(op.Content))
		} else if op.Action == "patch" {
			parts = append(parts, fingerprint(op.Content))
		}
	} else {
		parts = append(parts, p.Payload.ContentSHA256)
	}
	return sha256Hex(strings.Join(parts, "|"))
}

func saveProposalLocked(p *Proposal, cfg *config.Config) error {
	if strings.TrimSpace(p.ID) == "" {
		return errf("proposal id is required")
	}
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	pendingPath := filepath.Join(proposalPendingDir(cfg), p.ID+".json")
	endedPath := filepath.Join(proposalEndedDir(cfg), p.ID+".json")
	dst, src := pendingPath, endedPath
	if isEndedState(p.State) {
		dst, src = endedPath, pendingPath
	}
	if err := writeAtomic(dst, body, 0o600); err != nil {
		return err
	}
	if _, err := os.Stat(src); err == nil {
		_ = os.Remove(src)
	}
	return nil
}

func decodeProposal(raw []byte, path string) (*Proposal, error) {
	var p Proposal
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, fmt.Errorf("%w: proposal %s is corrupt (%v)", ErrCorrupt, path, err)
	}
	if p.ID == "" || p.SchemaVersion != proposalSchemaVersion || p.Kind == "" || p.State == "" || p.Target.Type == "" {
		return nil, fmt.Errorf("%w: proposal %s has an invalid header", ErrCorrupt, path)
	}
	return &p, nil
}

func loadProposalFile(path string) (*Proposal, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return decodeProposal(raw, path)
}

// loadProposalByID looks in pending first and then ended. Corrupt files return ErrCorrupt so the
// caller can fail closed for that ID.
func loadProposalByID(id string, cfg *config.Config) (*Proposal, error) {
	if strings.TrimSpace(id) == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return nil, &ProposalNotFoundError{}
	}
	for _, dir := range []string{proposalPendingDir(cfg), proposalEndedDir(cfg)} {
		path := filepath.Join(dir, id+".json")
		p, err := loadProposalFile(path)
		if err == nil {
			return p, nil
		}
		if os.IsNotExist(err) {
			continue
		}
		return nil, err
	}
	return nil, &ProposalNotFoundError{}
}

func listProposalFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		names = append(names, filepath.Join(dir, ent.Name()))
	}
	return names, nil
}

func pendingProposalsLocked(cfg *config.Config) ([]*Proposal, error) {
	paths, err := listProposalFiles(proposalPendingDir(cfg))
	if err != nil {
		return nil, err
	}
	out := make([]*Proposal, 0, len(paths))
	for _, path := range paths {
		p, err := loadProposalFile(path)
		if err != nil {
			continue
		}
		out = append(out, p)
	}
	return out, nil
}

func countPendingFor(acc Access, cfg *config.Config) int {
	ps, _ := pendingProposalsLocked(cfg)
	n := 0
	for _, p := range ps {
		if (p.State == ProposalPending || p.State == ProposalApplying) && canManage(acc, p, cfg) {
			n++
		}
	}
	return n
}

func findDuplicatePendingLocked(acc Access, dedupe string, cfg *config.Config) (*Proposal, error) {
	ps, err := pendingProposalsLocked(cfg)
	if err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	for _, p := range ps {
		if p.State != ProposalPending || p.DedupeKey != dedupe || p.ExpiresAt <= now {
			continue
		}
		if canManage(acc, p, cfg) {
			return p, nil
		}
	}
	return nil, nil
}

func reflectionAddSuppressedLocked(ns Namespace, fp string, cfg *config.Config) bool {
	for _, dir := range []string{proposalPendingDir(cfg), proposalEndedDir(cfg)} {
		paths, err := listProposalFiles(dir)
		if err != nil {
			continue
		}
		for _, path := range paths {
			p, err := loadProposalFile(path)
			if err != nil || p.Kind != ProposalKindMemoryChange || p.Target.Namespace == nil ||
				p.Target.Namespace.Key() != ns.Key() || p.Payload.Operation == nil ||
				p.Payload.Operation.Action != "add" {
				continue
			}
			if fingerprint(p.Payload.Operation.Content) != fp {
				continue
			}
			// Active pending duplicates suppress another identical candidate across owners. Rejected
			// and expired records suppress automatic resubmission until retention removes them.
			if p.State == ProposalPending || p.State == ProposalApplying ||
				p.State == ProposalRejected || p.State == ProposalExpired {
				return true
			}
		}
	}
	return false
}

func validateReason(reason string) (string, error) {
	r := strings.TrimSpace(reason)
	if r == "" {
		return "", nil
	}
	r = strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ", "\t", " ").Replace(r)
	r = strings.Join(strings.Fields(r), " ")
	if runeLen(r) > 200 {
		return "", errf("reason must be at most 200 characters")
	}
	return r, nil
}

func buildProposal(acc Access, source ProposalSource, kind ProposalKind, target ProposalTarget, payload ProposalPayload, reason string, cfg *config.Config) *Proposal {
	now := time.Now().UnixMilli()
	p := &Proposal{
		SchemaVersion: proposalSchemaVersion,
		ID:            newProposalID(),
		CreatedAt:     now,
		ExpiresAt:     now + proposalTTL(cfg).Milliseconds(),
		Kind:          kind,
		Source:        source,
		Provenance:    provenanceForProposal(acc, source, cfg),
		Audience:      ProposalAudience{Namespaces: []string{target.Ref()}, OwnerKey: canonicalOwner(acc.Identity, cfg)},
		Reason:        reason,
		Target:        target,
		Payload:       payload,
		State:         ProposalPending,
	}
	p.DedupeKey = proposalDedupeKey(p)
	return p
}

// SubmitMemoryChangeProposal validates a memory change and stores it as a pending proposal. It is
// an internal API shared by explicit commands/tools and the post-delivery reflection pipeline.
func SubmitMemoryChangeProposal(acc Access, source ProposalSource, scope Scope, project *string, op Operation, reason string) (*Proposal, error) {
	p, _, err := submitMemoryChangeProposal(acc, source, scope, project, op, reason, "")
	return p, err
}

// SubmitReflectionMemoryProposal is the reflection-only add entry. It returns created=false when
// the candidate was already present, matched a tombstone, or duplicated a pending proposal.
func SubmitReflectionMemoryProposal(acc Access, scope Scope, project *string, content, reason, sourceTaskID string) (*Proposal, bool, error) {
	content = normalizeTypography(content)
	return submitMemoryChangeProposal(acc, ProposalSourceReflection, scope, project, Operation{Action: "add", Content: content}, reason, sourceTaskID)
}

func submitMemoryChangeProposal(acc Access, source ProposalSource, scope Scope, project *string, op Operation, reason, sourceTaskID string) (*Proposal, bool, error) {
	cfg := config.C()
	if !acc.Identity.IsComplete() {
		return nil, false, errf("identity is incomplete; proposals are denied")
	}
	if source == ProposalSourceReflection {
		ch := strings.ToLower(strings.TrimSpace(acc.Identity.Channel))
		if acc.Identity.IsGroup || (ch != "telegram" && ch != "wechat") {
			return nil, false, errf("reflection proposals require a private IM identity")
		}
	}
	ns, err := Resolve(acc, scope, project, cfg)
	if err != nil {
		return nil, false, err
	}
	tmp := acc
	tmp.WriteAllowed = true
	if err := CheckWrite(tmp, ns, cfg); err != nil {
		return nil, false, err
	}
	reason, err = validateReason(reason)
	if err != nil {
		return nil, false, err
	}
	resolved, oldFp, err := resolveMemoryOperation(acc, ns, op)
	if err != nil {
		return nil, false, err
	}

	release, err := lockMemory(cfg)
	if err != nil {
		return nil, false, err
	}
	defer release()

	if oldFp != "" {
		if _, err := verifyMemoryOperation(ns, resolved, oldFp, cfg); err != nil {
			return nil, false, err
		}
	}
	if resolved.Action == "add" {
		if source == ProposalSourceReflection {
			doc, _, err := loadDocFile(namespaceFile(ns, cfg), ns)
			if err != nil {
				return nil, false, err
			}
			fp := fingerprint(resolved.Content)
			if hasTombstone(doc.Tombstones, fp) {
				return nil, false, nil
			}
			for _, e := range doc.Entries {
				if fingerprint(e.Content) == fp {
					return nil, false, nil
				}
			}
			if reflectionAddSuppressedLocked(ns, fp, cfg) {
				return nil, false, nil
			}
		}
		if err := checkAddAllowed(ns, resolved.Content, cfg); err != nil {
			return nil, false, err
		}
	}

	target := ProposalTarget{Type: "memory", Namespace: &ns}
	payload := ProposalPayload{Operation: &resolved, OldFingerprint: oldFp}
	probe := buildProposal(acc, source, ProposalKindMemoryChange, target, payload, reason, cfg)
	if source == ProposalSourceReflection {
		probe.Provenance.SourceTaskID = strings.TrimSpace(sourceTaskID)
	}
	if dup, err := findDuplicatePendingLocked(acc, probe.DedupeKey, cfg); err != nil {
		return nil, false, err
	} else if dup != nil {
		return dup, false, nil
	}
	if countPendingFor(acc, cfg) >= proposalMaxPending(cfg) {
		return nil, false, errf("too many pending proposals (%d); process or reject old proposals first", proposalMaxPending(cfg))
	}
	probe.ID = uniqueProposalID(cfg)
	if err := saveProposalLocked(probe, cfg); err != nil {
		return nil, false, err
	}
	return probe, true, nil
}

func uniqueProposalID(cfg *config.Config) string {
	id := newProposalID()
	for _, dir := range []string{proposalPendingDir(cfg), proposalEndedDir(cfg)} {
		if _, err := os.Stat(filepath.Join(dir, id+".json")); err == nil {
			id = newProposalID()
		}
	}
	return id
}

// resolveMemoryOperation turns an intended add/patch/remove into a self-contained operation with
// resolved entry id, expected version and final content. For patch it also returns the old
// content fingerprint so approval can detect an undetected edit.
func resolveMemoryOperation(acc Access, ns Namespace, op Operation) (Operation, string, error) {
	cfg := config.C()
	action := strings.ToLower(strings.TrimSpace(op.Action))
	doc, _, err := loadDocFile(namespaceFile(ns, cfg), ns)
	if err != nil {
		return Operation{}, "", err
	}
	switch action {
	case "add":
		content := strings.TrimSpace(op.Content)
		if content == "" {
			return Operation{}, "", errf("add requires non-empty content")
		}
		if err := scanContent(content); err != nil {
			return Operation{}, "", err
		}
		return Operation{Action: "add", Content: content}, "", nil
	case "patch":
		idx := -1
		for i := range doc.Entries {
			if doc.Entries[i].ID == strings.TrimSpace(op.ID) {
				idx = i
				break
			}
		}
		if idx == -1 {
			return Operation{}, "", &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found", op.ID)}
		}
		e := doc.Entries[idx]
		if op.Version == nil {
			v := e.Version
			op.Version = &v
		}
		if *op.Version != e.Version {
			return Operation{}, "", &VersionConflictError{Msg: fmt.Sprintf("version conflict for %s: expected %d, current %d", e.ID, *op.Version, e.Version)}
		}
		var next string
		switch {
		case strings.TrimSpace(op.OldText) != "":
			replaced, ok := replaceNormalizedSpan(e.Content, op.OldText, op.NewText)
			if !ok {
				return Operation{}, "", errf("oldText not found in entry %s", e.ID)
			}
			next = strings.TrimSpace(replaced)
		case strings.TrimSpace(op.Content) != "":
			next = strings.TrimSpace(op.Content)
		default:
			return Operation{}, "", errf("patch requires content, or old_text with new_text")
		}
		if next == "" {
			return Operation{}, "", errf("patch would make entry %s empty", e.ID)
		}
		if err := scanContent(next); err != nil {
			return Operation{}, "", err
		}
		return Operation{Action: "patch", ID: e.ID, Version: op.Version, Content: next}, fingerprint(e.Content), nil
	case "remove":
		idx := -1
		for i := range doc.Entries {
			if doc.Entries[i].ID == strings.TrimSpace(op.ID) {
				idx = i
				break
			}
		}
		if idx == -1 {
			return Operation{}, "", &EntryNotFoundError{Msg: fmt.Sprintf("memory entry %q not found", op.ID)}
		}
		e := doc.Entries[idx]
		if op.Version == nil {
			v := e.Version
			op.Version = &v
		}
		if *op.Version != e.Version {
			return Operation{}, "", &VersionConflictError{Msg: fmt.Sprintf("version conflict for %s: expected %d, current %d", e.ID, *op.Version, e.Version)}
		}
		return Operation{Action: "remove", ID: e.ID, Version: op.Version}, fingerprint(e.Content), nil
	default:
		return Operation{}, "", errf("proposal only supports add, patch or remove operations")
	}
}

func checkAddAllowed(ns Namespace, content string, cfg *config.Config) error {
	doc, _, err := loadDocFile(namespaceFile(ns, cfg), ns)
	if err != nil {
		return err
	}
	if hasTombstone(doc.Tombstones, fingerprint(content)) {
		return &TombstoneError{Msg: "content matches a deleted memory tombstone; re-add explicitly with /memory add"}
	}
	used := contentChars(doc.Entries) + runeLen(strings.TrimSpace(content))
	if used > scopeLimit(ns.Scope, cfg) && used > contentChars(doc.Entries) {
		return &BudgetError{Used: used, Limit: scopeLimit(ns.Scope, cfg), Entries: append([]Entry(nil), doc.Entries...)}
	}
	return nil
}

// verifyMemoryOperation re-checks the target against the resolved operation before an apply.
func verifyMemoryOperation(ns Namespace, op Operation, oldFp string, cfg *config.Config) (Entry, error) {
	doc, _, err := loadDocFile(namespaceFile(ns, cfg), ns)
	if err != nil {
		return Entry{}, err
	}
	switch op.Action {
	case "add":
		if err := checkAddAllowed(ns, op.Content, cfg); err != nil {
			return Entry{}, err
		}
		return Entry{}, nil
	case "patch":
		for _, e := range doc.Entries {
			if e.ID != op.ID {
				continue
			}
			if op.Version == nil || e.Version != *op.Version {
				return Entry{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 版本已变化", e.ID)}
			}
			if oldFp != "" && fingerprint(e.Content) != oldFp {
				return Entry{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 内容已变化", e.ID)}
			}
			if runeLen(op.Content) > 0 {
				next := contentChars(doc.Entries) - runeLen(e.Content) + runeLen(op.Content)
				if next > scopeLimit(ns.Scope, cfg) && next > contentChars(doc.Entries) {
					return Entry{}, &BudgetError{Used: next, Limit: scopeLimit(ns.Scope, cfg), Entries: append([]Entry(nil), doc.Entries...)}
				}
			}
			return e, nil
		}
		return Entry{}, &ProposalStaleError{Reason: "目标条目已不存在"}
	case "remove":
		for _, e := range doc.Entries {
			if e.ID != op.ID {
				continue
			}
			if op.Version == nil || e.Version != *op.Version {
				return Entry{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 版本已变化", e.ID)}
			}
			return e, nil
		}
		return Entry{}, &ProposalStaleError{Reason: "目标条目已不存在"}
	}
	return Entry{}, errf("unsupported operation %q", op.Action)
}

// ListPendingProposals lists pending/applying proposals visible to acc, earliest first.
func ListPendingProposals(acc Access, cursor string, pageSize int) (ProposalPage, error) {
	cfg := config.C()
	if !acc.Identity.IsComplete() || strings.ToLower(strings.TrimSpace(acc.Identity.Channel)) == "scheduler" {
		return ProposalPage{}, nil
	}
	if pageSize <= 0 {
		pageSize = 20
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return ProposalPage{}, err
	}
	defer release()
	if err := sweepProposalsLocked(acc, cfg); err != nil {
		return ProposalPage{}, err
	}
	paths, err := listProposalFiles(proposalPendingDir(cfg))
	if err != nil {
		return ProposalPage{}, err
	}
	var items []ProposalSummary
	for _, path := range paths {
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		p, err := decodeProposal(raw, path)
		if err != nil {
			id := strings.TrimSuffix(filepath.Base(path), ".json")
			if corruptProposalVisible(acc, raw, cfg) {
				items = append(items, ProposalSummary{ID: id, Corrupt: true, State: ProposalPending})
			}
			continue
		}
		if !canManage(acc, p, cfg) {
			continue
		}
		if p.State != ProposalPending && p.State != ProposalApplying {
			continue
		}
		items = append(items, ProposalSummary{
			ID: p.ID, Kind: p.Kind, Project: p.Target.ProjectName(),
			CreatedAt: p.CreatedAt, State: p.State, Reason: p.Reason,
		})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt != items[j].CreatedAt {
			return items[i].CreatedAt < items[j].CreatedAt
		}
		return items[i].ID < items[j].ID
	})
	// Cursor encodes (created_at, id) so the page stays stable when new proposals arrive or
	// earlier ones are removed between pages.
	start := 0
	if strings.TrimSpace(cursor) != "" {
		parts := strings.SplitN(strings.TrimSpace(cursor), "|", 2)
		if len(parts) != 2 {
			return ProposalPage{}, errf("invalid proposal cursor %q", cursor)
		}
		curAt, err := strconv.ParseInt(parts[0], 10, 64)
		if err != nil {
			return ProposalPage{}, errf("invalid proposal cursor %q", cursor)
		}
		curID := parts[1]
		for start < len(items) {
			it := items[start]
			if it.CreatedAt > curAt || (it.CreatedAt == curAt && it.ID > curID) {
				break
			}
			start++
		}
	}
	end := start + pageSize
	next := ""
	if end < len(items) {
		last := items[end-1]
		next = strconv.FormatInt(last.CreatedAt, 10) + "|" + last.ID
	}
	if end > len(items) {
		end = len(items)
	}
	return ProposalPage{Items: items[start:end], NextCursor: next}, nil
}

// corruptProposalVisible gates metadata-damage markers through the same authorization as normal
// proposals. When the raw file still parses far enough to describe a target, use the normal
// visibility check; a completely unparseable file has no target to authorize against, so only
// non-group operators (the identities that can manage at least some proposals) see the marker.
func corruptProposalVisible(acc Access, raw []byte, cfg *config.Config) bool {
	var partial Proposal
	if err := json.Unmarshal(raw, &partial); err == nil {
		partial.State = ProposalPending
		return canManage(acc, &partial, cfg)
	}
	ch := strings.ToLower(strings.TrimSpace(acc.Identity.Channel))
	if ch != "cli" && ch != "telegram" && ch != "wechat" {
		return false
	}
	return !acc.Identity.IsGroup
}

// ShowProposal returns a manageable proposal including its candidate content.
func ShowProposal(acc Access, id string) (*Proposal, error) {
	cfg := config.C()
	release, err := lockMemory(cfg)
	if err != nil {
		return nil, err
	}
	defer release()
	p, err := loadProposalByID(strings.TrimSpace(id), cfg)
	if err != nil {
		if errors.Is(err, ErrCorrupt) {
			return nil, err
		}
		return nil, &ProposalNotFoundError{}
	}
	if !canManage(acc, p, cfg) {
		return nil, &ProposalNotFoundError{}
	}
	if p.State == ProposalPending && time.Now().UnixMilli() > p.ExpiresAt {
		if err := markEndedLocked(p, ProposalExpired, &ProposalDecision{Actor: actorKey(acc.Identity), At: time.Now().UnixMilli(), Reason: "expired"}, cfg); err == nil {
			// Reload so the caller sees the expired state.
			if refreshed, err := loadProposalByID(p.ID, cfg); err == nil {
				p = refreshed
			}
		}
	}
	return p, nil
}

func markEndedLocked(p *Proposal, state ProposalState, decision *ProposalDecision, cfg *config.Config) error {
	p.State = state
	p.Decision = decision
	p.ApplyIntent = nil
	return saveProposalLocked(p, cfg)
}

// RejectProposal ends a pending proposal without touching its target.
func RejectProposal(acc Access, id, reason string) (*Proposal, error) {
	cfg := config.C()
	r, err := validateReason(reason)
	if err != nil {
		return nil, err
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return nil, err
	}
	defer release()
	p, err := loadProposalByID(strings.TrimSpace(id), cfg)
	if err != nil {
		if errors.Is(err, ErrCorrupt) {
			return nil, err
		}
		return nil, &ProposalNotFoundError{}
	}
	if !canManage(acc, p, cfg) {
		return nil, &ProposalNotFoundError{}
	}
	if p.State == ProposalApplying {
		return nil, errf("提案正在应用中，不能拒绝")
	}
	if p.State != ProposalPending {
		return nil, &ProposalNotFoundError{}
	}
	now := time.Now().UnixMilli()
	if now > p.ExpiresAt {
		_ = markEndedLocked(p, ProposalExpired, &ProposalDecision{Actor: actorKey(acc.Identity), At: now, Reason: "expired"}, cfg)
		return nil, &ProposalNotFoundError{}
	}
	if err := markEndedLocked(p, ProposalRejected, &ProposalDecision{Actor: actorKey(acc.Identity), At: now, Reason: r}, cfg); err != nil {
		return nil, err
	}
	return p, nil
}

// ApproveProposal re-validates and applies a pending proposal atomically under the memory lock.
func ApproveProposal(acc Access, id string) (ApproveResult, error) {
	cfg := config.C()
	release, err := lockMemory(cfg)
	if err != nil {
		return ApproveResult{}, err
	}
	defer release()
	p, err := loadProposalByID(strings.TrimSpace(id), cfg)
	if err != nil {
		if errors.Is(err, ErrCorrupt) {
			return ApproveResult{}, err
		}
		return ApproveResult{}, &ProposalNotFoundError{}
	}
	if !canManage(acc, p, cfg) {
		return ApproveResult{}, &ProposalNotFoundError{}
	}
	now := time.Now().UnixMilli()
	switch p.State {
	case ProposalApplied:
		return ApproveResult{Proposal: *p, Applied: true, Message: "该提案已应用"}, nil
	case ProposalStale:
		return ApproveResult{}, &ProposalNotFoundError{}
	case ProposalPending:
		if now > p.ExpiresAt {
			_ = markEndedLocked(p, ProposalExpired, &ProposalDecision{Actor: actorKey(acc.Identity), At: now, Reason: "expired"}, cfg)
			return ApproveResult{}, errf("提案已过期，请重新提交")
		}
	case ProposalApplying:
		if p.ApplyIntent != nil {
			if err := recoverApplyingLocked(p, cfg); err != nil {
				return ApproveResult{}, err
			}
			if p.State == ProposalApplied {
				return ApproveResult{Proposal: *p, Applied: true, Message: "该提案已应用"}, nil
			}
			if p.State == ProposalStale {
				return ApproveResult{Proposal: *p, Stale: true, Message: "提案已过期（stale），请读取当前内容后重新提交"}, nil
			}
		}
		return ApproveResult{}, errf("提案正在应用中，请稍后重试")
	default:
		return ApproveResult{}, &ProposalNotFoundError{}
	}

	// Pre-validate the target before writing the apply intent so a clearly stale/blocked proposal
	// never enters the applying state.
	intent, err := buildApplyIntent(p, acc, now)
	if err == nil {
		err = preValidateProposalLocked(p, cfg)
	}
	if err != nil {
		var stale *ProposalStaleError
		if errors.As(err, &stale) {
			dec := &ProposalDecision{Actor: actorKey(acc.Identity), At: now, Reason: stale.Reason}
			if mergeErr := markEndedLocked(p, ProposalStale, dec, cfg); mergeErr != nil {
				return ApproveResult{}, mergeErr
			}
			return ApproveResult{Proposal: *p, Stale: true, Message: "提案已过期（stale）：" + stale.Reason}, nil
		}
		return ApproveResult{}, err
	}

	// Step 3: persist state=applying and the full apply intent before touching the target.
	p.State = ProposalApplying
	p.ApplyIntent = &intent
	if err := saveProposalLocked(p, cfg); err != nil {
		p.State = ProposalPending
		p.ApplyIntent = nil
		return ApproveResult{}, err
	}
	return finishApplyLocked(p, cfg, now)
}

func buildApplyIntent(p *Proposal, acc Access, now int64) (ApplyIntent, error) {
	intent := ApplyIntent{
		ProposalID:  p.ID,
		Kind:        string(p.Kind),
		TargetRef:   p.Target.Ref(),
		Actor:       actorKey(acc.Identity),
		StartedAt:   now,
		PlanVersion: 1,
	}
	switch p.Kind {
	case ProposalKindMemoryChange:
		if p.Payload.Operation == nil {
			return ApplyIntent{}, errf("proposal has no memory operation")
		}
		op := p.Payload.Operation
		intent.ExpectedOldHash = p.Payload.OldFingerprint
		if op.Action == "add" {
			intent.CandidateHash = fingerprint(op.Content)
		} else {
			if op.Version != nil {
				intent.ExpectedVersion = *op.Version
			}
			if op.Action == "patch" {
				intent.CandidateHash = fingerprint(op.Content)
			} else {
				intent.CandidateHash = p.Payload.OldFingerprint
			}
		}
	case ProposalKindProjectLesson:
		intent.ExpectedOldHash = p.Payload.BaseSHA256
		intent.CandidateHash = p.Payload.ContentSHA256
	default:
		return ApplyIntent{}, errf("unsupported proposal kind %q", p.Kind)
	}
	return intent, nil
}

func preValidateProposalLocked(p *Proposal, cfg *config.Config) error {
	switch p.Kind {
	case ProposalKindMemoryChange:
		if p.Target.Namespace == nil || p.Payload.Operation == nil {
			return errf("proposal is missing its memory target")
		}
		op := *p.Payload.Operation
		if op.Action != "add" {
			if _, err := verifyMemoryOperation(*p.Target.Namespace, op, p.Payload.OldFingerprint, cfg); err != nil {
				return err
			}
			return nil
		}
		return checkAddAllowed(*p.Target.Namespace, op.Content, cfg)
	case ProposalKindProjectLesson:
		return validateLessonTargetLocked(p, cfg)
	default:
		return errf("unsupported proposal kind %q", p.Kind)
	}
}

// finishApplyLocked executes (or resumes) an apply that already has an intent on disk, then marks
// the proposal applied or stale.
func finishApplyLocked(p *Proposal, cfg *config.Config, now int64) (ApproveResult, error) {
	info, err := applyProposalLocked(p, cfg, now)
	if err != nil {
		if isPersistentApplyError(err) {
			if mergeErr := markStaleLocked(p, cfg, now, applyFailureReason(err)); mergeErr != nil {
				return ApproveResult{}, mergeErr
			}
			return ApproveResult{Proposal: *p, Stale: true, Message: "提案已过期（stale）：" + applyFailureReason(err)}, nil
		}
		return ApproveResult{}, err
	}
	if err := finalizeAppliedLocked(p, cfg, now, info); err != nil {
		return ApproveResult{}, err
	}
	return ApproveResult{Proposal: *p, Applied: true, Message: "提案已应用"}, nil
}

// applyProposalLocked runs the target-side apply for an applying proposal.
func applyProposalLocked(p *Proposal, cfg *config.Config, now int64) (appliedInfo, error) {
	switch p.Kind {
	case ProposalKindMemoryChange:
		return executeMemoryApplyLocked(p, cfg, now)
	case ProposalKindProjectLesson:
		version, err := executeLessonApplyLocked(p, cfg, now)
		if err != nil {
			return appliedInfo{}, err
		}
		return appliedInfo{
			Version: version,
			OldHash: p.Payload.BaseSHA256,
			NewHash: p.Payload.ContentSHA256,
		}, nil
	}
	return appliedInfo{}, errf("unsupported proposal kind %q", p.Kind)
}

func intentActor(p *Proposal) string {
	if p.ApplyIntent != nil && p.ApplyIntent.Actor != "" {
		return p.ApplyIntent.Actor
	}
	return "system"
}

// executeMemoryApplyLocked applies the memory operation. It is idempotent: if the target already
// carries this proposal's applied ID it reports the existing entry instead of applying again.
func executeMemoryApplyLocked(p *Proposal, cfg *config.Config, now int64) (appliedInfo, error) {
	ns := *p.Target.Namespace
	op := *p.Payload.Operation
	doc, _, err := loadDocFile(namespaceFile(ns, cfg), ns)
	if err != nil {
		return appliedInfo{}, err
	}
	if e, ok := entryWithProposal(doc, p.ID); ok {
		return appliedInfo{EntryID: e.ID, Version: e.Version, OldHash: p.Payload.OldFingerprint, NewHash: fingerprint(e.Content)}, nil
	}
	if t, ok := tombstoneWithProposal(doc, p.ID); ok {
		return appliedInfo{EntryID: t.ID, OldHash: t.Fingerprint}, nil
	}
	switch op.Action {
	case "add":
		if err := checkAddAllowed(ns, op.Content, cfg); err != nil {
			return appliedInfo{}, err
		}
		id := newEntryID()
		for hasEntryID(doc, id) {
			id = newEntryID()
		}
		doc.Entries = append(doc.Entries, Entry{
			ID: id, Version: 1, Scope: ns.Scope, Namespace: ns.Key(), Project: ns.Project,
			Content: strings.TrimSpace(op.Content), Provenance: p.Provenance.Trust, Trust: p.Provenance.Trust,
			CreatedAt: now, UpdatedAt: now, AppliedProposalID: p.ID,
		})
		removeTombstone(&doc.Tombstones, fingerprint(op.Content))
		if err := saveDocFile(namespaceFile(ns, cfg), doc); err != nil {
			return appliedInfo{}, err
		}
		return appliedInfo{EntryID: id, Version: 1, NewHash: fingerprint(op.Content)}, nil
	case "patch":
		idx := findEntryIndex(doc, op.ID)
		if idx == -1 {
			return appliedInfo{}, &ProposalStaleError{Reason: "目标条目已不存在"}
		}
		e := &doc.Entries[idx]
		if op.Version == nil || e.Version != *op.Version {
			return appliedInfo{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 版本已变化", e.ID)}
		}
		if p.Payload.OldFingerprint != "" && fingerprint(e.Content) != p.Payload.OldFingerprint {
			return appliedInfo{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 内容已变化", e.ID)}
		}
		oldFp, newFp := fingerprint(e.Content), fingerprint(op.Content)
		if oldFp != newFp {
			addTombstone(&doc.Tombstones, oldFp, e.ID, now)
			setTombstoneProposal(&doc.Tombstones, oldFp, p.ID)
		}
		removeTombstone(&doc.Tombstones, newFp)
		e.Content = strings.TrimSpace(op.Content)
		e.Version++
		e.UpdatedAt = now
		e.AppliedProposalID = p.ID
		if err := saveDocFile(namespaceFile(ns, cfg), doc); err != nil {
			return appliedInfo{}, err
		}
		return appliedInfo{EntryID: e.ID, Version: e.Version, OldHash: oldFp, NewHash: newFp}, nil
	case "remove":
		idx := findEntryIndex(doc, op.ID)
		if idx == -1 {
			return appliedInfo{}, &ProposalStaleError{Reason: "目标条目已不存在"}
		}
		e := doc.Entries[idx]
		if op.Version == nil || e.Version != *op.Version {
			return appliedInfo{}, &ProposalStaleError{Reason: fmt.Sprintf("目标条目 %s 版本已变化", e.ID)}
		}
		fp := fingerprint(e.Content)
		addTombstone(&doc.Tombstones, fp, e.ID, now)
		setTombstoneProposal(&doc.Tombstones, fp, p.ID)
		doc.Entries = append(doc.Entries[:idx], doc.Entries[idx+1:]...)
		if err := saveDocFile(namespaceFile(ns, cfg), doc); err != nil {
			return appliedInfo{}, err
		}
		return appliedInfo{EntryID: e.ID, Version: e.Version, OldHash: fp}, nil
	}
	return appliedInfo{}, errf("unsupported memory operation %q", op.Action)
}

func hasEntryID(d *doc, id string) bool {
	return findEntryIndex(d, id) != -1
}

func findEntryIndex(d *doc, id string) int {
	for i := range d.Entries {
		if d.Entries[i].ID == id {
			return i
		}
	}
	return -1
}

func entryHasProposal(d *doc, id string) bool {
	_, ok := entryWithProposal(d, id)
	return ok
}

func tombstoneHasProposal(d *doc, id string) bool {
	_, ok := tombstoneWithProposal(d, id)
	return ok
}

func entryWithProposal(d *doc, id string) (Entry, bool) {
	for _, e := range d.Entries {
		if e.AppliedProposalID == id {
			return e, true
		}
	}
	return Entry{}, false
}

func tombstoneWithProposal(d *doc, id string) (Tombstone, bool) {
	for _, t := range d.Tombstones {
		if t.ProposalID == id {
			return t, true
		}
	}
	return Tombstone{}, false
}

func setTombstoneProposal(tombs *[]Tombstone, fp, proposalID string) {
	for i := range *tombs {
		if (*tombs)[i].Fingerprint == fp {
			(*tombs)[i].ProposalID = proposalID
		}
	}
}

// recoverApplyingLocked resolves one applying proposal to applied or stale. It is safe to call
// repeatedly: an already-applied marker wins, otherwise the target is compared to the intent.
func recoverApplyingLocked(p *Proposal, cfg *config.Config) error {
	if p.State != ProposalApplying {
		return nil
	}
	now := time.Now().UnixMilli()
	if p.ApplyIntent == nil {
		return markEndedLocked(p, ProposalStale, &ProposalDecision{Actor: "system", At: now, Reason: "missing apply intent"}, cfg)
	}
	// "Already applied" marker check.
	switch p.Kind {
	case ProposalKindMemoryChange:
		if p.Target.Namespace != nil && p.Payload.Operation != nil {
			doc, _, err := loadDocFile(namespaceFile(*p.Target.Namespace, cfg), *p.Target.Namespace)
			if err != nil {
				if isPersistentApplyError(err) {
					return markStaleLocked(p, cfg, now, applyFailureReason(err))
				}
				return err
			}
			if e, ok := entryWithProposal(doc, p.ID); ok {
				return finalizeAppliedLocked(p, cfg, now, appliedInfo{EntryID: e.ID, Version: e.Version, NewHash: fingerprint(e.Content)})
			}
			if t, ok := tombstoneWithProposal(doc, p.ID); ok {
				return finalizeAppliedLocked(p, cfg, now, appliedInfo{EntryID: t.ID, OldHash: t.Fingerprint})
			}
		}
	case ProposalKindProjectLesson:
		if lessonAppliedMarker(p, cfg) {
			version, err := executeLessonApplyLocked(p, cfg, now)
			if err != nil {
				if isPersistentApplyError(err) {
					return markStaleLocked(p, cfg, now, applyFailureReason(err))
				}
				return err
			}
			return finalizeAppliedLocked(p, cfg, now, appliedInfo{
				Version: version, OldHash: p.Payload.BaseSHA256, NewHash: p.Payload.ContentSHA256,
			})
		}
	}
	// Not applied yet: if the target still matches the intent, continue. Recognizable persistent
	// failures (version/hash change, budget, tombstone, corrupt store, invalid lesson content)
	// resolve the in-flight apply as stale; transient I/O errors leave it applying so a later
	// retry can finish it.
	if err := preValidateProposalLocked(p, cfg); err != nil {
		if isPersistentApplyError(err) {
			return markStaleLocked(p, cfg, now, applyFailureReason(err))
		}
		return err
	}
	if _, err := finishApplyNoLock(p, cfg, now); err != nil {
		if isPersistentApplyError(err) {
			return markStaleLocked(p, cfg, now, applyFailureReason(err))
		}
		return err
	}
	return nil
}

// isPersistentApplyError reports failures that will not resolve by retrying the same apply.
func isPersistentApplyError(err error) bool {
	if err == nil {
		return false
	}
	var stale *ProposalStaleError
	var tomb *TombstoneError
	var lesson *LessonContentError
	return errors.As(err, &stale) || errors.As(err, &tomb) || errors.As(err, &lesson) ||
		IsBudgetError(err) || errors.Is(err, ErrCorrupt)
}

// applyFailureReason produces a metadata-only reason for a stale decision (never entry content).
func applyFailureReason(err error) string {
	var stale *ProposalStaleError
	if errors.As(err, &stale) && stale.Reason != "" {
		return stale.Reason
	}
	var tomb *TombstoneError
	if errors.As(err, &tomb) && tomb.Msg != "" {
		return tomb.Msg
	}
	var lesson *LessonContentError
	if errors.As(err, &lesson) && lesson.Msg != "" {
		return lesson.Msg
	}
	switch {
	case IsBudgetError(err):
		return "target exceeds the configured budget"
	case errors.Is(err, ErrCorrupt):
		return "memory store is corrupt or unreadable"
	}
	return "target is no longer valid for this apply"
}

func markStaleLocked(p *Proposal, cfg *config.Config, now int64, reason string) error {
	dec := &ProposalDecision{Actor: intentActor(p), At: now, Reason: reason}
	return markEndedLocked(p, ProposalStale, dec, cfg)
}

// finishApplyNoLock executes the apply for an applying proposal and marks it applied.
func finishApplyNoLock(p *Proposal, cfg *config.Config, now int64) (ApproveResult, error) {
	info, err := applyProposalLocked(p, cfg, now)
	if err != nil {
		return ApproveResult{}, err
	}
	return ApproveResult{Proposal: *p, Applied: true}, finalizeAppliedLocked(p, cfg, now, info)
}

func finalizeAppliedLocked(p *Proposal, cfg *config.Config, now int64, info appliedInfo) error {
	dec := &ProposalDecision{Actor: intentActor(p), At: now}
	dec.EntryID = info.EntryID
	dec.AppliedVersion = info.Version
	dec.OldHash = p.Payload.BaseSHA256
	if p.Payload.OldFingerprint != "" {
		dec.OldHash = p.Payload.OldFingerprint
	}
	dec.NewHash = p.Payload.ContentSHA256
	if p.Payload.Operation != nil {
		dec.NewHash = fingerprint(p.Payload.Operation.Content)
	}
	if info.OldHash != "" {
		dec.OldHash = info.OldHash
	}
	if info.NewHash != "" {
		dec.NewHash = info.NewHash
	}
	return markEndedLocked(p, ProposalApplied, dec, cfg)
}

// recoverAllApplyingLocked resolves every applying proposal found in the pending directory.
func recoverAllApplyingLocked(cfg *config.Config) {
	paths, err := listProposalFiles(proposalPendingDir(cfg))
	if err != nil {
		return
	}
	for _, path := range paths {
		p, err := loadProposalFile(path)
		if err != nil || p.State != ProposalApplying {
			continue
		}
		if err := recoverApplyingLocked(p, cfg); err != nil {
			// Metadata only: proposal ID, kind and error class. Never log proposal content.
			fmt.Fprintf(os.Stderr, "[memory] proposal %s (%s) recovery deferred: %s\n",
				p.ID, p.Kind, recoveryErrorClass(err))
		}
	}
}

func recoveryErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrCorrupt):
		return "corrupt store"
	case errors.As(err, new(*StoreReadError)):
		return "store read failed"
	case errors.Is(err, os.ErrPermission):
		return "permission denied"
	case errors.Is(err, os.ErrNotExist):
		return "target missing"
	default:
		return "io error"
	}
}

// sweepProposalsLocked converts expired pending proposals to expired and removes ended proposals
// older than the retention window. It never deletes pending content.
func sweepProposalsLocked(_ Access, cfg *config.Config) error {
	now := time.Now().UnixMilli()
	pendingPaths, err := listProposalFiles(proposalPendingDir(cfg))
	if err != nil {
		return err
	}
	for _, path := range pendingPaths {
		p, err := loadProposalFile(path)
		if err != nil || p.State != ProposalPending {
			continue
		}
		if now > p.ExpiresAt {
			if err := markEndedLocked(p, ProposalExpired, &ProposalDecision{Actor: "system", At: now, Reason: "expired"}, cfg); err != nil {
				return err
			}
		}
	}
	endedPaths, err := listProposalFiles(proposalEndedDir(cfg))
	if err != nil {
		return err
	}
	cutoff := now - proposalRetention(cfg).Milliseconds()
	for _, path := range endedPaths {
		p, err := loadProposalFile(path)
		if err != nil {
			continue
		}
		at := p.CreatedAt
		if p.Decision != nil && p.Decision.At > 0 {
			at = p.Decision.At
		}
		if at > 0 && at < cutoff {
			_ = os.Remove(path)
		}
	}
	return nil
}

// CleanupProposals sweeps expired/old proposals at startup. Metadata only.
func CleanupProposals(cfg *config.Config) (int, error) {
	if cfg == nil {
		cfg = config.C()
	}
	if _, err := os.Stat(filepath.Join(memoryDir(cfg), "proposals")); err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	release, err := lockMemory(cfg)
	if err != nil {
		return 0, err
	}
	defer release()
	before, _ := listProposalFiles(proposalPendingDir(cfg))
	endedBefore, _ := listProposalFiles(proposalEndedDir(cfg))
	if err := sweepProposalsLocked(Access{}, cfg); err != nil {
		return 0, err
	}
	after, _ := listProposalFiles(proposalPendingDir(cfg))
	endedAfter, _ := listProposalFiles(proposalEndedDir(cfg))
	return len(before) + len(endedBefore) - len(after) - len(endedAfter), nil
}

// purgePendingProposalsLocked removes pending proposals affected by a delete/forget. Callers must
// hold the memory lock. Applying proposals have already been recovered by lockMemory.
func purgePendingProposalsLocked(cfg *config.Config, nsKey, entryID, match string) {
	paths, err := listProposalFiles(proposalPendingDir(cfg))
	if err != nil {
		return
	}
	for _, path := range paths {
		p, err := loadProposalFile(path)
		if err != nil {
			continue
		}
		if p.State != ProposalPending {
			continue
		}
		drop := false
		if p.Kind == ProposalKindMemoryChange && p.Target.Namespace != nil {
			if nsKey == "" || p.Target.Namespace.Key() == nsKey {
				if entryID != "" && p.Payload.Operation != nil && p.Payload.Operation.ID == entryID {
					drop = true
				}
				if match != "" && p.Payload.Operation != nil && p.Payload.Operation.Content != "" && findNormalized(p.Payload.Operation.Content, match) {
					drop = true
				}
				if entryID == "" && match == "" {
					drop = true
				}
				if p.Payload.Operation != nil && p.Payload.Operation.Action == "add" && match != "" {
					if findNormalized(p.Payload.Operation.Content, match) {
						drop = true
					}
				}
			}
		}
		if drop {
			_ = os.Remove(path)
		}
	}
}

// purgeAllProposalsLocked removes pending and ended proposals referencing a forgotten entry,
// overriding the normal audit retention policy. Callers must hold the memory lock.
func purgeAllProposalsLocked(cfg *config.Config, nsKey, entryID, match string) {
	for _, dir := range []string{proposalPendingDir(cfg), proposalEndedDir(cfg)} {
		paths, err := listProposalFiles(dir)
		if err != nil {
			continue
		}
		for _, path := range paths {
			p, err := loadProposalFile(path)
			if err != nil {
				continue
			}
			if p.Kind != ProposalKindMemoryChange || p.Target.Namespace == nil || p.Payload.Operation == nil {
				continue
			}
			if nsKey != "" && p.Target.Namespace.Key() != nsKey {
				continue
			}
			op := p.Payload.Operation
			drop := false
			if entryID != "" && op.ID == entryID {
				drop = true
			}
			if entryID != "" && p.Decision != nil && p.Decision.EntryID == entryID {
				drop = true
			}
			if match != "" && op.Content != "" {
				if entryID != "" {
					if normalizeTypography(op.Content) == normalizeTypography(match) {
						drop = true
					}
				} else if findNormalized(op.Content, match) {
					drop = true
				}
			}
			if drop {
				_ = os.Remove(path)
			}
		}
	}
}
