package history

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/deletion"
	"github.com/crossoverJie/botler-agent/internal/filelock"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

const (
	scopePrivate   = "private"
	scopeGroup     = "group"
	scopeAnonymous = "imported_anonymous"
)

type scopeFilter struct {
	unrestricted []string
	anonymous    bool
}

func historyDir(cfg *config.Config) string {
	return deletion.MemoryDir(cfg)
}

// DBPath returns the derived database path.
func DBPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history.sqlite")
}

func keyPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history-scope.key")
}

func lockPath(cfg *config.Config) string {
	return filepath.Join(historyDir(cfg), "history.lock")
}

func ensureKey(cfg *config.Config) ([]byte, error) {
	dir := historyDir(cfg)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0o700)
	release, err := filelock.Lock(lockPath(cfg), 2_000_000_000)
	if err != nil {
		return nil, err
	}
	defer release()
	if raw, readErr := os.ReadFile(keyPath(cfg)); readErr == nil {
		key, decodeErr := base64.RawStdEncoding.DecodeString(strings.TrimSpace(string(raw)))
		if decodeErr != nil || len(key) != 32 {
			return nil, errors.New("history scope key is invalid")
		}
		_ = os.Chmod(keyPath(cfg), 0o600)
		return key, nil
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, err
	}
	body := base64.RawStdEncoding.EncodeToString(key) + "\n"
	tmp, err := os.CreateTemp(dir, ".history-key-*")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if _, err := tmp.WriteString(body); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return nil, err
	}
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(name, keyPath(cfg)); err != nil {
		return nil, err
	}
	return key, nil
}

// SessionRef returns the opaque archive directory identifier for a conversation session.
func SessionRef(sessionKey string) string {
	sum := sha256.Sum256([]byte(sessionKey))
	return hex.EncodeToString(sum[:])
}

func opaqueScopeID(key []byte, kind, ref string) string {
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write([]byte("botler-history-scope-v1\x00"))
	_, _ = mac.Write([]byte(kind))
	_, _ = mac.Write([]byte{0})
	_, _ = mac.Write([]byte(ref))
	return "sc_" + hex.EncodeToString(mac.Sum(nil)[:16])
}

// ConversationScope computes the private or group scope for one archive session and project.
func ConversationScope(key []byte, sessionRef string, isGroup bool, project string) string {
	kind := scopePrivate
	if isGroup {
		kind = scopeGroup
	}
	return opaqueScopeID(key, kind, sessionRef+"\x00"+strings.TrimSpace(project))
}

// AnonymousScope is the fixed scope for imported records without a trustworthy identity.
func AnonymousScope(key []byte) string {
	return opaqueScopeID(key, scopeAnonymous, "imported")
}

func accessScopeFilter(acc Access, cfg *config.Config) (scopeFilter, error) {
	key, err := ensureKey(cfg)
	if err != nil {
		return scopeFilter{}, err
	}
	id := identity.Identity{
		Channel:        acc.Identity.Channel,
		ConversationID: acc.Identity.ConversationID,
		PrincipalID:    acc.Identity.PrincipalID,
		IsGroup:        acc.Identity.IsGroup,
	}
	if !id.IsComplete() {
		return scopeFilter{}, errors.New("history access requires a complete identity")
	}
	channel := strings.ToLower(strings.TrimSpace(id.Channel))
	projects := uniqueProjects(acc.SelectedProjects)
	var out scopeFilter
	switch channel {
	case "cli":
		out.anonymous = acc.AnonymousImport
	case "telegram", "wechat":
		sessionKey := id.SessionKey()
		if sessionKey == "" {
			return scopeFilter{}, errors.New("history access requires a conversation identity")
		}
		ref := SessionRef(sessionKey)
		conversationProjects := projects
		if len(conversationProjects) == 0 {
			conversationProjects = []string{""}
		}
		if id.IsGroup {
			for _, project := range conversationProjects {
				out.unrestricted = append(out.unrestricted, ConversationScope(key, ref, true, project))
			}
		} else {
			for _, project := range conversationProjects {
				out.unrestricted = append(out.unrestricted, ConversationScope(key, ref, false, project))
			}
		}
	default:
		return scopeFilter{}, fmt.Errorf("history access is unsupported for channel %q", channel)
	}
	if len(out.unrestricted) == 0 && !out.anonymous {
		return scopeFilter{}, errors.New("no history scope is available for this task")
	}
	return out, nil
}

func uniqueProjects(values []string) []string {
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
