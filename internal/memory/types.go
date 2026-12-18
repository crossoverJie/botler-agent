// Package memory implements the explicit long-term memory store (Phase 1 of the memory plan):
// tiered namespaces, a single batch CRUD tool, character budgets, staging/commit, the /memory
// command layer, and prompt injection helpers.
package memory

import (
	"strings"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
)

// Scope is the memory tier requested by a caller.
type Scope string

// Memory tiers.
const (
	ScopePersonal Scope = "personal" // tier 1: per-conversation / per-principal
	ScopeProject  Scope = "project"  // tier 2: shared project memory
	ScopeGlobal   Scope = "global"   // tier 3: owner-wide memory
)

// ParseScope validates a scope string.
func ParseScope(s string) (Scope, error) {
	switch Scope(strings.ToLower(strings.TrimSpace(s))) {
	case ScopePersonal:
		return ScopePersonal, nil
	case ScopeProject:
		return ScopeProject, nil
	case ScopeGlobal:
		return ScopeGlobal, nil
	}
	return "", errf("invalid scope %q (expected personal, project or global)", s)
}

// Entry is one independent memory fact.
type Entry struct {
	ID                string `json:"id"`
	Version           int    `json:"version"`
	Scope             Scope  `json:"scope"`
	Namespace         string `json:"namespace"`
	Project           string `json:"project,omitempty"`
	Content           string `json:"content"`
	Provenance        string `json:"provenance"`
	Trust             string `json:"trust"`
	CreatedAt         int64  `json:"createdAt"`
	UpdatedAt         int64  `json:"updatedAt"`
	AppliedProposalID string `json:"applied_proposal_id,omitempty"`
}

// Tombstone records a deleted fact fingerprint so automatic extraction cannot resurrect it.
type Tombstone struct {
	Fingerprint string `json:"fingerprint"`
	ID          string `json:"id,omitempty"`
	DeletedAt   int64  `json:"deletedAt"`
	ProposalID  string `json:"proposal_id,omitempty"`
}

// Operation is one action inside a memory tool batch.
type Operation struct {
	Action  string `json:"action"`
	ID      string `json:"id,omitempty"`
	Version *int   `json:"version,omitempty"`
	Content string `json:"content,omitempty"`
	OldText string `json:"oldText,omitempty"`
	NewText string `json:"newText,omitempty"`
	Cursor  string `json:"cursor,omitempty"`
	Limit   int    `json:"limit,omitempty"`
}

// ToolArgs is the single memory tool's argument object.
type ToolArgs struct {
	Scope      string      `json:"scope"`
	Project    *string     `json:"project,omitempty"`
	Operations []Operation `json:"operations"`
}

// Access describes who is asking and what the framework allows in this task.
type Access struct {
	Identity         identity.Identity
	SelectedProjects []string
	// WriteAllowed is the framework gate: true only for /memory commands, the __memory__ route,
	// or requests classified as explicit memory intent.
	WriteAllowed bool
}

// Namespace is the resolved storage namespace of one tier.
type Namespace struct {
	Scope   Scope  `json:"scope"`
	Channel string `json:"channel,omitempty"`
	Subject string `json:"subject,omitempty"` // tier 1: private principal / group conversation id
	Project string `json:"project,omitempty"`
	Owner   string `json:"owner,omitempty"` // tier 3 canonical owner
}

// Key is the stable, opaque-input namespace identifier.
func (n Namespace) Key() string {
	switch n.Scope {
	case ScopeProject:
		return "project|" + n.Project
	case ScopeGlobal:
		return "global|" + n.Owner
	default:
		return "personal|" + n.Channel + "|" + n.Subject + "|" + n.Project
	}
}

// Readable reports whether the access identity owns (or may read) this namespace. It is an
// ownership check, not just a scope check: private user B must never see user A's personal/global
// entries, and a group must never touch another group's or a private chat's personal entries.
func Readable(acc Access, ns Namespace, cfg *config.Config) bool {
	if !acc.Identity.IsComplete() {
		return false
	}
	if cfg == nil {
		cfg = config.C()
	}
	ch := strings.ToLower(strings.TrimSpace(acc.Identity.Channel))
	switch ns.Scope {
	case ScopeProject:
		// Project memory (tier 2) is shared by any complete identity (write policy is enforced by
		// CheckWrite separately).
		return ns.Project != "" && ch != ""
	case ScopeGlobal:
		if ch == "scheduler" {
			return false
		}
		if (ch == "telegram" || ch == "wechat") && acc.Identity.IsGroup {
			return false
		}
		if ch != "telegram" && ch != "wechat" && ch != "cli" {
			return false
		}
		expected, err := Resolve(acc, ScopeGlobal, nil, cfg)
		return err == nil && ns.Owner != "" && ns.Owner == expected.Owner
	case ScopePersonal:
		if ch != "telegram" && ch != "wechat" && ch != "cli" {
			return false
		}
		subject := strings.TrimSpace(acc.Identity.PrincipalID)
		if (ch == "telegram" || ch == "wechat") && acc.Identity.IsGroup {
			subject = strings.TrimSpace(acc.Identity.ConversationID)
		}
		return subject != "" && ns.Channel == ch && ns.Subject == subject
	default:
		return false
	}
}
