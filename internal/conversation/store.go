// Package conversation stores isolated, user-visible IM conversation context. The default keeps
// a bounded recent-turn window; enabling the archive adds append-only segmented history and
// derived rolling summaries without copying hidden thinking, tool calls or tool results.
package conversation

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/filelock"
)

// IMSessionKey is the legacy conversation key shared by Telegram / Feishu / WeChat. New channel
// code must use identity.Identity.SessionKey() so separate private conversations never share
// history; the constant stays for the migration/compatibility tests only.
const IMSessionKey = "im"

// LegacyFileName is the old shared IM conversation file, quarantined on startup.
const LegacyFileName = "legacy-im.json"

// Turn is one user-visible exchange.
type Turn struct {
	TS       int64    `json:"ts"`
	Project  *string  `json:"project"`
	Projects []string `json:"projects"`
	User     string   `json:"user"`
	// UserImages are the DATA_ROOT-relative paths of images the user sent with this turn.
	UserImages []string `json:"user_images,omitempty"`
	Assistant  string   `json:"assistant"`
	// AssistantImages are the images the assistant's reply referenced (DATA_ROOT paths or https URLs).
	AssistantImages []string `json:"assistant_images,omitempty"`
	TaskID          string   `json:"task_id,omitempty"`
	Source          string   `json:"source,omitempty"`
	Status          string   `json:"status,omitempty"`
	// DurationMs is the backend task execution time of this turn, when known.
	DurationMs    int64  `json:"duration_ms,omitempty"`
	ID            string `json:"id,omitempty"`
	Seq           uint64 `json:"seq,omitempty"`
	Epoch         uint64 `json:"epoch,omitempty"`
	UserOriginal  int    `json:"user_original_chars,omitempty"`
	ReplyOriginal int    `json:"assistant_original_chars,omitempty"`
}

var sessionKeyRe = regexp.MustCompile(`^[a-zA-Z0-9_:-]+$`)

var mu sync.Mutex

func sessionFile(sessionKey string) (string, error) {
	if !sessionKeyRe.MatchString(sessionKey) {
		return "", errors.New("invalid conversation session key: " + sessionKey)
	}
	// Colons are valid in the key but not a portable filename character; map them to '_' for the
	// on-disk file name (only the internal key format uses ':', so there is no collision with a
	// user-supplied key).
	name := strings.ReplaceAll(sessionKey, ":", "_")
	return filepath.Join(config.C().ConversationDir, name+".json"), nil
}

func lockConversation() (func(), error) {
	dir := config.C().ConversationDir
	if dir == "" {
		return func() {}, nil
	}
	return filelock.Lock(filepath.Join(dir, ".lock"), 2*time.Second)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}

func normalizeTurn(t Turn) (Turn, bool) {
	userOriginal := t.UserOriginal
	if userOriginal <= 0 {
		userOriginal = len([]rune(t.User))
	}
	assistantOriginal := t.ReplyOriginal
	if assistantOriginal <= 0 {
		assistantOriginal = len([]rune(t.Assistant))
	}
	user := truncate(t.User, config.C().ConversationTurnMaxChars)
	assistant := truncate(t.Assistant, config.C().ConversationTurnMaxChars)
	images := normalizeTurnImages(t.UserImages)
	assistantImages := normalizeTurnImages(t.AssistantImages)
	if user == "" && assistant == "" && len(images) == 0 && len(assistantImages) == 0 {
		return Turn{}, false
	}
	projects := t.Projects
	if len(projects) == 0 && t.Project != nil && *t.Project != "" {
		projects = []string{*t.Project}
	}
	if projects == nil {
		projects = []string{}
	}
	return Turn{
		TS: t.TS, Project: t.Project, Projects: projects, User: user, UserImages: images,
		Assistant: assistant, AssistantImages: assistantImages, TaskID: t.TaskID, Source: t.Source, Status: t.Status,
		DurationMs: t.DurationMs, ID: t.ID, Seq: t.Seq, Epoch: t.Epoch,
		UserOriginal: userOriginal, ReplyOriginal: assistantOriginal,
	}, true
}

const maxTurnImages = 8

// normalizeTurnImages trims, de-duplicates and bounds the image paths a turn carries.
func normalizeTurnImages(images []string) []string {
	if len(images) == 0 {
		return nil
	}
	var out []string
	for _, value := range images {
		value = strings.TrimSpace(value)
		if value == "" || len([]rune(value)) > 1024 {
			continue
		}
		out = appendUniqueString(out, value)
		if len(out) >= maxTurnImages {
			break
		}
	}
	return out
}

type fileShape struct {
	Turns []json.RawMessage `json:"turns"`
}

func readTurns(sessionKey string) []Turn {
	file, err := sessionFile(sessionKey)
	if err != nil {
		return nil
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil
	}
	var doc fileShape
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil
	}
	out := make([]Turn, 0, len(doc.Turns))
	for _, r := range doc.Turns {
		var t Turn
		if err := json.Unmarshal(r, &t); err != nil {
			continue
		}
		if t.TS == 0 {
			continue
		}
		if n, ok := normalizeTurn(t); ok {
			out = append(out, n)
		}
	}
	return out
}

// LoadRecentTurns returns the newest maxTurns turns, oldest first.
func LoadRecentTurns(sessionKey string, maxTurns int) []Turn {
	return LoadSnapshot(sessionKey, maxTurns).Recent
}

// AppendTurn appends a normalized turn and keeps only the newest maxTurns entries.
// Failures never break the dispatch flow (they are logged only).
func AppendTurn(sessionKey string, turn Turn, maxTurns int) error {
	return AppendTurnAtEpoch(sessionKey, turn, maxTurns, 0)
}

func syncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	return f.Sync()
}

// ClearSession starts a new injectable epoch (or removes the legacy window when v2 is disabled).
func ClearSession(sessionKey string) {
	if _, err := ResetSession(sessionKey); err != nil {
		warnf("[conversation] resetSession failed: %v", err)
	}
}

// QuarantineLegacy renames the old shared im.json to legacy-im.json so it is preserved read-only
// but never injected into any conversation again. It is idempotent and never overwrites an
// existing quarantined copy.
func QuarantineLegacy() error {
	dir := config.C().ConversationDir
	if dir == "" {
		return nil
	}
	old := filepath.Join(dir, IMSessionKey+".json")
	legacy := filepath.Join(dir, LegacyFileName)
	if _, err := os.Stat(old); err != nil {
		return nil
	}
	if _, err := os.Stat(legacy); err == nil {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	return os.Rename(old, legacy)
}

// FormatOptions tunes FormatRecentTurns.
type FormatOptions struct {
	// IncludeProject renders the routed project(s) before each turn (routing phase only).
	IncludeProject bool
	// MaxChars overrides the whole-window cap (0 = config value).
	MaxChars int
}

// FormatRecentTurns renders recent turns for prompt injection. The newest turns are kept within
// the whole-window cap; when the newest turn alone exceeds it, that turn's head is kept instead
// of dropping everything.
func FormatRecentTurns(turns []Turn, opts FormatOptions) string {
	if len(turns) == 0 {
		return ""
	}
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = config.C().ConversationContextMax
	}
	if maxChars <= 0 {
		return ""
	}
	const separator = "\n\n---\n\n"
	rendered := make([]string, len(turns))
	for i, turn := range turns {
		label := strings.Join(turn.Projects, ", ")
		if label == "" && turn.Project != nil {
			label = *turn.Project
		}
		project := ""
		if opts.IncludeProject && label != "" {
			project = "（项目：" + label + "）"
		}
		user := turn.User
		if user == "" && len(turn.UserImages) > 0 {
			user = "[图片]"
		}
		assistant := turn.Assistant
		if assistant == "" && len(turn.AssistantImages) > 0 {
			assistant = "[图片]"
		}
		rendered[i] = project + "用户：" + user + "\nBot：" + assistant
	}
	var kept []string
	used := 0
	for i := len(rendered) - 1; i >= 0; i-- {
		piece := rendered[i]
		add := piece
		if len(kept) > 0 {
			add = separator + piece
		}
		if used+len([]rune(add)) > maxChars {
			if len(kept) == 0 {
				kept = append(kept, truncate(piece, maxChars))
			}
			break
		}
		kept = append([]string{piece}, kept...)
		used += len([]rune(add))
	}
	return strings.Join(kept, separator)
}

// RecordableStatuses are the statuses that qualify for being appended to IM history.
// AbnormalStatus reports whether a final task status is an abnormal outcome the timeline must
// mark: the task failed, its data validation failed, or it was cancelled. Such turns are still
// archived so the timeline can show what went wrong instead of hiding the exchange.
func AbnormalStatus(status string) bool {
	switch strings.ToLower(strings.TrimSpace(status)) {
	case "failed", "error", "validation-failed", "cancelled":
		return true
	}
	return false
}

// ShouldRecordTurn reports whether a completed execution should be appended to the session's
// history and timeline. Every final status is recorded (success, auto-fixed, unrouted, error,
// validation-failed, cancelled); the UI distinguishes abnormal outcomes from the turn's status.
func ShouldRecordTurn(phase, status, sessionKey string, recordableTurn bool) bool {
	if !recordableTurn || phase != "execute" || sessionKey == "" {
		return false
	}
	return true
}

// RecentTurnLoadContext mirrors v1's shouldLoadRecentTurns inputs.
type RecentTurnLoadContext struct {
	Enabled    bool
	Phase      string
	Source     string
	SessionKey string
}

// ShouldLoadRecentTurns reports whether the runner should load the shared IM conversation.
func ShouldLoadRecentTurns(ctx RecentTurnLoadContext) bool {
	return ctx.Enabled && ctx.Phase == "execute" && ctx.Source != "scheduler" && ctx.Source != "cli" && ctx.SessionKey != ""
}

var warnf = func(format string, args ...any) {}
