package memory

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

const (
	maxLessonInputBytes   = 32 * 1024
	maxLessonManagedBytes = 256 * 1024
	lessonMetaSuffix      = ".meta.json"
	lessonBackupSuffix    = ".bak"
	lessonManagedDirName  = "projects"
)

var lessonFenceRe = regexp.MustCompile(`(?i)</?(memory-context|project-lessons)>`)

// LessonContentError reports a persistent problem with an existing managed lesson file or a
// candidate document (symlink, wrong file type, size limit, invalid UTF-8, control characters).
// Plain OS errors from reads stay retryable.
type LessonContentError struct{ Msg string }

func (e *LessonContentError) Error() string { return e.Msg }

// ProjectLessonVersion is the managed version record for one project lessons file. It records
// the proposal that produced the current managed content so crash recovery can recognize an
// already-written update.
type ProjectLessonVersion struct {
	Project    string `json:"project"`
	ProposalID string `json:"proposal_id,omitempty"`
	SHA256     string `json:"sha256"`
	OldSHA256  string `json:"old_sha256,omitempty"`
	OldExists  bool   `json:"old_exists,omitempty"`
	AppliedAt  int64  `json:"applied_at,omitempty"`
	Version    int    `json:"version,omitempty"`
}

func projectsDir(cfg *config.Config) string {
	return filepath.Join(memoryDir(cfg), lessonManagedDirName)
}

func lessonPath(project string, cfg *config.Config) string {
	return filepath.Join(projectsDir(cfg), project+".md")
}

func lessonMetaPath(project string, cfg *config.Config) string {
	return filepath.Join(projectsDir(cfg), project+lessonMetaSuffix)
}

func lessonMaxChars(cfg *config.Config) int {
	if cfg != nil && cfg.ProjectLessonsMaxChars > 0 {
		return cfg.ProjectLessonsMaxChars
	}
	return 800
}

// normalizeLessonMarkdown is the deterministic normalization shared by CLI input, merged
// documents and approval: LF only, strip trailing spaces/tabs per line, preserve leading
// indentation and interior blank lines, trim trailing blank lines, keep one final LF.
func normalizeLessonMarkdown(s string) (string, error) {
	if !utf8.ValidString(s) {
		return "", errf("project lesson content is not valid UTF-8")
	}
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	for _, r := range s {
		if r == '\n' || r == '\t' {
			continue
		}
		if r == 0 || r < 0x20 || r == 0x7f {
			return "", errf("project lesson content contains a disallowed control character")
		}
	}
	lines := strings.Split(s, "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	out := strings.Join(lines, "\n")
	out = strings.TrimRight(out, "\n")
	if strings.TrimSpace(out) == "" {
		return "", nil
	}
	return out + "\n", nil
}

func composeLesson(current, addition string) (string, error) {
	cur, err := normalizeLessonMarkdown(current)
	if err != nil {
		return "", err
	}
	add, err := normalizeLessonMarkdown(addition)
	if err != nil {
		return "", err
	}
	if add == "" {
		return cur, nil
	}
	return normalizeLessonMarkdown(cur + add)
}

func scanLessonContent(content string) error {
	if lessonFenceRe.MatchString(content) {
		return errf("project lesson content rejected: contains a forged memory-context/project-lessons fence")
	}
	return scanContent(content)
}

// readManagedLesson reads the current managed document. It refuses symlinks and non-regular
// files and returns an error when an existing file cannot be read (so submit does not mistake an
// unreadable file for an empty base).
func readManagedLesson(project string, cfg *config.Config) (string, bool, error) {
	if !validProjectName(project) {
		return "", false, &LessonContentError{Msg: fmt.Sprintf("invalid project name %q", project)}
	}
	dir := projectsDir(cfg)
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return "", false, &LessonContentError{Msg: "project lessons directory is a symlink; refusing to read"}
		}
		if !info.IsDir() {
			return "", false, &LessonContentError{Msg: "project lessons path is not a directory"}
		}
	} else if !os.IsNotExist(err) {
		return "", false, err
	}
	path := lessonPath(project, cfg)
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return "", false, nil
		}
		return "", false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return "", false, &LessonContentError{Msg: "project lesson file is a symlink; refusing to read"}
	}
	if !info.Mode().IsRegular() {
		return "", false, &LessonContentError{Msg: "project lesson path is not a regular file"}
	}
	if info.Size() > maxLessonManagedBytes {
		return "", false, &LessonContentError{Msg: "project lesson file exceeds the size limit"}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", false, err
	}
	normalized, err := normalizeLessonMarkdown(string(raw))
	if err != nil {
		return "", false, &LessonContentError{Msg: err.Error()}
	}
	return normalized, true, nil
}

func readLessonMeta(project string, cfg *config.Config) (*ProjectLessonVersion, error) {
	path := lessonMetaPath(project, cfg)
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return &ProjectLessonVersion{Project: project}, nil
		}
		return nil, err
	}
	var v ProjectLessonVersion
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, fmt.Errorf("%w: project lesson meta %s is corrupt (%v)", ErrCorrupt, path, err)
	}
	return &v, nil
}

func writeLessonMeta(project string, meta *ProjectLessonVersion, cfg *config.Config) error {
	body, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeAtomic(lessonMetaPath(project, cfg), body, 0o600)
}

func lessonBaseHash(exists bool, content string) string {
	if !exists {
		return sha256Hex("")
	}
	return sha256Hex(content)
}

func lessonAppliedMarker(p *Proposal, cfg *config.Config) bool {
	if p.Payload.ContentSHA256 == "" {
		return false
	}
	project := p.Target.Project
	meta, err := readLessonMeta(project, cfg)
	if err == nil && meta.ProposalID == p.ID && meta.SHA256 == p.Payload.ContentSHA256 {
		return true
	}
	cur, exists, err := readManagedLesson(project, cfg)
	if err != nil {
		return false
	}
	curHash := lessonBaseHash(exists, cur)
	if curHash != p.Payload.ContentSHA256 {
		return false
	}
	baseHash := p.Payload.BaseSHA256
	if baseHash == "" {
		baseHash = sha256Hex("")
	}
	// If the candidate equals the base, only trust the meta marker (already checked above).
	return curHash != baseHash
}

// validateLessonTargetLocked re-checks the target file, base hash, budget and scan rules before
// an apply.
func validateLessonTargetLocked(p *Proposal, cfg *config.Config) error {
	project := p.Target.Project
	if !validProjectName(project) {
		return &ProposalStaleError{Reason: "invalid project name"}
	}
	if !knownProjects()[project] {
		return &ProposalStaleError{Reason: "project no longer exists under DATA_ROOT"}
	}
	cur, exists, err := readManagedLesson(project, cfg)
	if err != nil {
		return err
	}
	baseHash := p.Payload.BaseSHA256
	if baseHash == "" {
		baseHash = sha256Hex("")
	}
	if exists != p.Payload.BaseExists || lessonBaseHash(exists, cur) != baseHash {
		return &ProposalStaleError{Reason: "项目经验文件已变化"}
	}
	content, err := normalizeLessonMarkdown(p.Payload.Content)
	if err != nil {
		return &LessonContentError{Msg: err.Error()}
	}
	if content == "" {
		return &LessonContentError{Msg: "project lesson candidate is empty"}
	}
	if runeLen(content) > lessonMaxChars(cfg) {
		return &BudgetError{Used: runeLen(content), Limit: lessonMaxChars(cfg)}
	}
	if err := scanLessonContent(content); err != nil {
		return &LessonContentError{Msg: err.Error()}
	}
	return nil
}

// executeLessonApplyLocked writes the managed file and the version record. It is idempotent: a
// file already holding the candidate hash is recognized as applied.
func executeLessonApplyLocked(p *Proposal, cfg *config.Config, now int64) (int, error) {
	project := p.Target.Project
	if !validProjectName(project) {
		return 0, &ProposalStaleError{Reason: "invalid project name"}
	}
	content, err := normalizeLessonMarkdown(p.Payload.Content)
	if err != nil {
		return 0, &LessonContentError{Msg: err.Error()}
	}
	if content == "" {
		return 0, &LessonContentError{Msg: "project lesson candidate is empty"}
	}
	if runeLen(content) > lessonMaxChars(cfg) {
		return 0, &BudgetError{Used: runeLen(content), Limit: lessonMaxChars(cfg)}
	}
	if err := scanLessonContent(content); err != nil {
		return 0, &LessonContentError{Msg: err.Error()}
	}
	candidateHash := sha256Hex(content)
	if candidateHash != p.Payload.ContentSHA256 {
		return 0, &LessonContentError{Msg: "project lesson candidate hash mismatch"}
	}
	cur, exists, err := readManagedLesson(project, cfg)
	if err != nil {
		return 0, err
	}
	curHash := lessonBaseHash(exists, cur)
	baseHash := p.Payload.BaseSHA256
	if baseHash == "" {
		baseHash = sha256Hex("")
	}

	// Already-written target (crash after file write, before mark-applied).
	applied := curHash == candidateHash && candidateHash != baseHash
	if meta, err := readLessonMeta(project, cfg); err == nil && meta.ProposalID == p.ID && meta.SHA256 == candidateHash {
		applied = true
	}
	if !applied {
		if exists != p.Payload.BaseExists || curHash != baseHash {
			return 0, &ProposalStaleError{Reason: "项目经验文件已变化"}
		}
		dir := projectsDir(cfg)
		if err := ensureLessonDirSafe(dir); err != nil {
			return 0, err
		}
		target := lessonPath(project, cfg)
		if info, err := os.Lstat(target); err == nil {
			if info.Mode()&os.ModeSymlink != 0 {
				return 0, &LessonContentError{Msg: "project lesson file is a symlink; refusing to write"}
			}
			if !info.Mode().IsRegular() {
				return 0, &LessonContentError{Msg: "project lesson path is not a regular file"}
			}
			if old, rerr := os.ReadFile(target); rerr == nil {
				_ = writeAtomic(target+lessonBackupSuffix, old, 0o600)
			}
		} else if !os.IsNotExist(err) {
			return 0, err
		}
		if err := writeAtomic(target, []byte(content), 0o600); err != nil {
			return 0, err
		}
	}

	meta := &ProjectLessonVersion{
		Project:    project,
		ProposalID: p.ID,
		SHA256:     candidateHash,
		OldSHA256:  baseHash,
		OldExists:  p.Payload.BaseExists,
		AppliedAt:  now,
		Version:    1,
	}
	if prev, err := readLessonMeta(project, cfg); err == nil && prev.Version > 0 {
		if prev.ProposalID == p.ID {
			meta.Version = prev.Version
			meta.AppliedAt = prev.AppliedAt
		} else {
			meta.Version = prev.Version + 1
		}
	}
	if err := writeLessonMeta(project, meta, cfg); err != nil {
		return 0, err
	}
	return meta.Version, nil
}

func ensureLessonDirSafe(dir string) error {
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return &LessonContentError{Msg: "project lessons directory is a symlink; refusing to write"}
		}
		if !info.IsDir() {
			return &LessonContentError{Msg: "project lessons path is not a directory"}
		}
		return nil
	} else if !os.IsNotExist(err) {
		return err
	}
	parent := filepath.Dir(dir)
	if info, err := os.Lstat(parent); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return &LessonContentError{Msg: "memory directory is a symlink; refusing to write"}
	}
	return os.MkdirAll(dir, 0o700)
}

// SubmitProjectLessonProposal normalizes and validates candidate Markdown against the current
// managed document and stores a pending proposal. It is the only local submission entry for
// project lessons in Phase 2a.
func SubmitProjectLessonProposal(project, raw, reason string) (*Proposal, error) {
	cfg := config.C()
	project = strings.TrimSpace(project)
	if !validProjectName(project) {
		return nil, errf("invalid project name %q", project)
	}
	if !knownProjects()[project] {
		return nil, errf("unknown project %q (not a first-level directory under DATA_ROOT)", project)
	}
	if len(raw) > maxLessonInputBytes {
		return nil, errf("project lesson input exceeds 32 KiB")
	}
	reason, err := validateReason(reason)
	if err != nil {
		return nil, err
	}
	addition, err := normalizeLessonMarkdown(raw)
	if err != nil {
		return nil, err
	}
	if addition == "" {
		return nil, errf("project lesson input is empty")
	}
	if err := scanLessonContent(addition); err != nil {
		return nil, err
	}

	acc := Access{Identity: identity.Identity{Channel: "cli", PrincipalID: "local"}, WriteAllowed: true}
	release, err := lockMemory(cfg)
	if err != nil {
		return nil, err
	}
	defer release()

	cur, exists, err := readManagedLesson(project, cfg)
	if err != nil {
		return nil, err
	}
	candidate, err := composeLesson(cur, addition)
	if err != nil {
		return nil, err
	}
	if candidate == "" {
		return nil, errf("project lesson candidate is empty")
	}
	if runeLen(candidate) > lessonMaxChars(cfg) {
		return nil, &BudgetError{Used: runeLen(candidate), Limit: lessonMaxChars(cfg)}
	}
	if err := scanLessonContent(candidate); err != nil {
		return nil, err
	}
	baseHash := lessonBaseHash(exists, cur)
	target := ProposalTarget{Type: string(ProposalKindProjectLesson), Project: project}
	payload := ProposalPayload{
		Content:       candidate,
		ContentSHA256: sha256Hex(candidate),
		BaseExists:    exists,
		BaseSHA256:    baseHash,
		ContentChars:  runeLen(candidate),
		ContentBytes:  len(candidate),
	}
	probe := buildProposal(acc, ProposalSourceOperatorCommand, ProposalKindProjectLesson, target, payload, reason, cfg)
	if dup, err := findDuplicatePendingLocked(acc, probe.DedupeKey, cfg); err != nil {
		return nil, err
	} else if dup != nil {
		return dup, nil
	}
	if countPendingFor(acc, cfg) >= proposalMaxPending(cfg) {
		return nil, errf("too many pending proposals (%d); process or reject old proposals first", proposalMaxPending(cfg))
	}
	probe.ID = uniqueProposalID(cfg)
	if err := saveProposalLocked(probe, cfg); err != nil {
		return nil, err
	}
	return probe, nil
}

func lessonContainsRule(content, rule string) bool {
	rule = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(rule), "- "))
	for _, line := range strings.Split(content, "\n") {
		line = strings.TrimSpace(line)
		line = strings.TrimSpace(strings.TrimPrefix(line, "- "))
		if line != "" && line == rule {
			return true
		}
	}
	return false
}

func pendingLessonRuleLocked(project, rule string, cfg *config.Config) (*Proposal, error) {
	ps, err := pendingProposalsLocked(cfg)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.State != ProposalPending || p.Kind != ProposalKindProjectLesson || p.Target.Project != project {
			continue
		}
		if lessonContainsRule(p.Payload.Content, rule) {
			return p, nil
		}
	}
	return nil, nil
}

func lessonLastRule(content string) string {
	lines := strings.Split(content, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		return strings.TrimSpace(strings.TrimPrefix(line, "- "))
	}
	return ""
}

func reflectionLessonRuleSuppressedLocked(project, rule string, cfg *config.Config) bool {
	now := time.Now().UnixMilli()
	for _, dir := range []string{proposalPendingDir(cfg), proposalEndedDir(cfg)} {
		paths, err := listProposalFiles(dir)
		if err != nil {
			continue
		}
		for _, path := range paths {
			p, err := loadProposalFile(path)
			if err != nil || p.Kind != ProposalKindProjectLesson || p.Target.Project != project {
				continue
			}
			if lessonLastRule(p.Payload.Content) != rule {
				continue
			}
			if p.State == ProposalApplying || p.State == ProposalRejected || p.State == ProposalExpired ||
				(p.State == ProposalPending && p.ExpiresAt <= now) {
				return true
			}
		}
	}
	return false
}

// SubmitReflectionProjectLessonProposal turns one model-supplied rule into a complete managed
// Markdown proposal under the memory lock. The model never sees the current file. It only appends
// "- <rule>" to a normalized snapshot and records the base hash required by Phase 2a approval.
func SubmitReflectionProjectLessonProposal(acc Access, project, rawRule, reason, sourceTaskID string) (*Proposal, bool, error) {
	cfg := config.C()
	project = strings.TrimSpace(project)
	if !validProjectName(project) {
		return nil, false, errf("invalid project name %q", project)
	}
	if !knownProjects()[project] {
		return nil, false, errf("unknown project %q (not a first-level directory under DATA_ROOT)", project)
	}
	if len(acc.SelectedProjects) > 0 && !containsProject(acc.SelectedProjects, project) {
		return nil, false, errf("project %q is not among the selected projects for this task", project)
	}
	id := acc.Identity
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	if !id.IsComplete() || id.IsGroup || (ch != "telegram" && ch != "wechat") {
		return nil, false, errf("reflection project lessons require a private IM identity")
	}

	rule := strings.TrimSpace(rawRule)
	rule = strings.TrimSpace(strings.TrimPrefix(rule, "- "))
	if rule == "" {
		return nil, false, errf("project lesson rule is empty")
	}
	normalizedRule, err := normalizeLessonMarkdown(rule)
	if err != nil {
		return nil, false, err
	}
	rule = strings.TrimSuffix(normalizedRule, "\n")
	if strings.Contains(rule, "\n") {
		return nil, false, errf("a reflected project lesson must be one line")
	}
	if err := scanLessonContent(rule); err != nil {
		return nil, false, err
	}
	reason, err = validateReason(reason)
	if err != nil {
		return nil, false, err
	}
	tmp := acc
	tmp.WriteAllowed = true
	if err := CheckWrite(tmp, Namespace{Scope: ScopeProject, Project: project}, cfg); err != nil {
		return nil, false, err
	}

	release, err := lockMemory(cfg)
	if err != nil {
		return nil, false, err
	}
	defer release()

	cur, exists, err := readManagedLesson(project, cfg)
	if err != nil {
		return nil, false, err
	}
	if lessonContainsRule(cur, rule) {
		return nil, false, nil
	}
	if reflectionLessonRuleSuppressedLocked(project, rule, cfg) {
		return nil, false, nil
	}
	candidate, err := composeLesson(cur, "- "+rule+"\n")
	if err != nil {
		return nil, false, err
	}
	if runeLen(candidate) > lessonMaxChars(cfg) {
		return nil, false, &BudgetError{Used: runeLen(candidate), Limit: lessonMaxChars(cfg)}
	}
	if err := scanLessonContent(candidate); err != nil {
		return nil, false, err
	}

	baseHash := lessonBaseHash(exists, cur)
	target := ProposalTarget{Type: string(ProposalKindProjectLesson), Project: project}
	payload := ProposalPayload{
		Content:       candidate,
		ContentSHA256: sha256Hex(candidate),
		BaseExists:    exists,
		BaseSHA256:    baseHash,
		ContentChars:  runeLen(candidate),
		ContentBytes:  len(candidate),
	}
	probe := buildProposal(acc, ProposalSourceReflection, ProposalKindProjectLesson, target, payload, reason, cfg)
	probe.Provenance.SourceTaskID = strings.TrimSpace(sourceTaskID)
	if dup, err := pendingLessonRuleLocked(project, rule, cfg); err != nil {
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

// ProposeLessonCLI implements `botler memory propose-lesson <project> [--reason <text>]` reading
// candidate Markdown from stdin (no path argument).
func ProposeLessonCLI(args []string, stdin io.Reader) (*Proposal, error) {
	var project, reason string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--reason":
			if i+1 >= len(args) {
				return nil, errf("--reason requires a value")
			}
			i++
			reason = args[i]
		case strings.HasPrefix(a, "--reason="):
			reason = strings.TrimPrefix(a, "--reason=")
		case strings.HasPrefix(a, "-"):
			return nil, errf("unknown option %q", a)
		default:
			if project != "" {
				return nil, errf("unexpected argument %q", a)
			}
			project = a
		}
	}
	if strings.TrimSpace(project) == "" {
		return nil, errf("usage: botler memory propose-lesson <project> [--reason <text>] < candidate.md")
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, maxLessonInputBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxLessonInputBytes {
		return nil, errf("project lesson input exceeds 32 KiB")
	}
	return SubmitProjectLessonProposal(project, string(raw), reason)
}
