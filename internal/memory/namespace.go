package memory

import (
	"fmt"
	"strings"

	"github.com/crossoverJie/botler-agent/internal/config"
	"github.com/crossoverJie/botler-agent/internal/identity"
	"github.com/crossoverJie/botler-agent/internal/paths"
)

func errf(format string, args ...any) error {
	return fmt.Errorf(format, args...)
}

func knownProjects() map[string]bool {
	out := map[string]bool{}
	for _, p := range paths.ListProjects() {
		out[p] = true
	}
	return out
}

func containsProject(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func validateProject(name string, selected []string) error {
	if name == "" {
		return errf("project is required for the project scope")
	}
	if !knownProjects()[name] {
		return errf("unknown project %q", name)
	}
	if len(selected) > 0 && !containsProject(selected, name) {
		return errf("project %q is not among the selected projects for this task", name)
	}
	return nil
}

func canonicalOwner(id identity.Identity, cfg *config.Config) string {
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	principal := strings.TrimSpace(id.PrincipalID)
	key := ch + ":" + principal
	if cfg != nil && cfg.MemoryPrincipalAliases != nil {
		if owner, ok := cfg.MemoryPrincipalAliases[key]; ok && owner != "" {
			return owner
		}
	}
	return key
}

// IdentityReference returns an opaque reference derived from the existing private namespace
// rules. It lets a reflection snapshot identify ownership without exposing channel addresses or
// principal IDs to the reviewer model.
func IdentityReference(id identity.Identity, cfg *config.Config) string {
	empty := ""
	ns, err := Resolve(Access{Identity: id}, ScopePersonal, &empty, cfg)
	if err != nil {
		return ""
	}
	return "idref_" + sha256Hex(ns.Key())[:16]
}

// Resolve maps a requested scope + optional project (nil = omitted, &"" = explicitly no project)
// onto a Namespace under the access identity, enforcing the tier ownership table.
func Resolve(acc Access, scope Scope, project *string, cfg *config.Config) (Namespace, error) {
	id := acc.Identity
	if !id.IsComplete() {
		return Namespace{}, errf("identity is incomplete; memory access is denied (fail closed)")
	}
	if cfg == nil {
		cfg = config.C()
	}
	ch := strings.ToLower(strings.TrimSpace(id.Channel))

	switch ch {
	case "scheduler":
		if scope != ScopeProject {
			return Namespace{}, errf("scheduler tasks may only access project memory (tier 2)")
		}
		if project == nil || strings.TrimSpace(*project) == "" {
			return Namespace{}, errf("scheduler tasks must pass an explicit project for project memory")
		}
		name := strings.TrimSpace(*project)
		if err := validateProject(name, nil); err != nil {
			return Namespace{}, err
		}
		return Namespace{Scope: ScopeProject, Project: name}, nil

	case "cli":
		return resolvePrincipalScope(acc, scope, project, cfg, "cli", strings.TrimSpace(id.PrincipalID))

	case "telegram", "wechat", "desktop":
		return resolvePrincipalScope(acc, scope, project, cfg, ch, strings.TrimSpace(id.PrincipalID))

	default:
		return Namespace{}, errf("unsupported channel %q for memory access", ch)
	}
}

func resolvePrincipalScope(acc Access, scope Scope, project *string, cfg *config.Config, ch, principal string) (Namespace, error) {
	sel := acc.SelectedProjects
	switch scope {
	case ScopePersonal:
		p := ""
		switch {
		case project == nil:
			if len(sel) == 1 {
				p = sel[0]
			} else if len(sel) > 1 {
				return Namespace{}, errf("project is required when multiple projects are selected (pass an explicit project, or \"\" for no project)")
			}
		default:
			p = strings.TrimSpace(*project)
		}
		if p != "" {
			if err := validateProject(p, sel); err != nil {
				return Namespace{}, err
			}
		}
		return Namespace{Scope: ScopePersonal, Channel: ch, Subject: principal, Project: p}, nil
	case ScopeProject:
		if project == nil || strings.TrimSpace(*project) == "" {
			return Namespace{}, errf("project is required for the project scope")
		}
		name := strings.TrimSpace(*project)
		if err := validateProject(name, sel); err != nil {
			return Namespace{}, err
		}
		return Namespace{Scope: ScopeProject, Project: name}, nil
	case ScopeGlobal:
		return Namespace{Scope: ScopeGlobal, Owner: canonicalOwner(acc.Identity, cfg)}, nil
	}
	return Namespace{}, errf("invalid scope %q", scope)
}

// CheckWrite enforces the framework gate and the per-tier write red lines.
func CheckWrite(acc Access, ns Namespace, cfg *config.Config) error {
	if !acc.WriteAllowed {
		return errf("memory writes are only allowed for explicit memory requests")
	}
	if cfg == nil {
		cfg = config.C()
	}
	id := acc.Identity
	if !id.IsComplete() {
		return errf("identity is incomplete; memory writes are denied")
	}
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	switch ch {
	case "scheduler":
		if ns.Scope != ScopeProject {
			return errf("scheduler tasks may only write project memory")
		}
		return nil
	case "telegram", "wechat", "desktop":
		return nil
	case "cli":
		return nil
	}
	return errf("unsupported channel for memory write")
}

// DefaultScope is the default write scope for an explicit "remember ..." request.
func DefaultScope(id identity.Identity) Scope {
	ch := strings.ToLower(strings.TrimSpace(id.Channel))
	switch ch {
	case "scheduler":
		return ScopeProject
	case "telegram", "wechat", "desktop":
		return ScopeGlobal
	default:
		return ScopeGlobal
	}
}
