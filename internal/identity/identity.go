// Package identity describes who sent a message and which conversation it belongs to. It is the
// single input for conversation isolation and memory tier ownership.
package identity

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
)

// Identity is the sender / conversation identity propagated from channels to dispatch, runner,
// tools and the memory subsystem.
type Identity struct {
	// Channel is telegram / wechat / desktop / cli / scheduler.
	Channel string
	// ConversationID is the chat id (Telegram chat id / WeChat peer id).
	ConversationID string
	// PrincipalID is the sender id (Telegram from.ID / WeChat fromUserID / "local" for CLI).
	PrincipalID string
}

var safeComponentRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

func safeComponent(s string) string {
	if s == "" {
		return ""
	}
	if safeComponentRe.MatchString(s) {
		return s
	}
	sum := sha256.Sum256([]byte(s))
	return "h" + hex.EncodeToString(sum[:8])
}

// SessionKey returns the per-conversation key used for recent turns / summaries / archives.
// Only IM channels have a session key; CLI and scheduler never read or write IM conversation
// history. A missing conversation id returns "" (fail closed rather than sharing a key).
func (i Identity) SessionKey() string {
	ch := strings.ToLower(strings.TrimSpace(i.Channel))
	switch ch {
	case "telegram", "wechat", "desktop":
		if strings.TrimSpace(i.ConversationID) == "" {
			return ""
		}
		return ch + ":dm:" + safeComponent(strings.TrimSpace(i.ConversationID))
	default:
		return ""
	}
}

// IsComplete reports whether enough identity is present to make ownership decisions.
func (i Identity) IsComplete() bool {
	ch := strings.ToLower(strings.TrimSpace(i.Channel))
	switch ch {
	case "cli":
		return strings.TrimSpace(i.PrincipalID) != ""
	case "scheduler":
		return true
	case "telegram", "wechat", "desktop":
		return strings.TrimSpace(i.PrincipalID) != "" && strings.TrimSpace(i.ConversationID) != ""
	}
	return false
}
