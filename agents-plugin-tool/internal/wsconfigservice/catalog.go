package wsconfigservice

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

var (
	ErrInvalid = errors.New("invalid configuration request")
	ErrScope   = errors.New("unsupported configuration scope")
)

// InvalidValue is ErrInvalid for a structured value its rule refused, with
// the rule's reason (a graph validation message, for example) for a surface
// that shows it.
type InvalidValue struct{ Reason error }

func (e InvalidValue) Error() string        { return ErrInvalid.Error() + ": " + e.Reason.Error() }
func (e InvalidValue) Is(target error) bool { return target == ErrInvalid }

type Rule struct {
	Key, Type        string
	Default          string
	Seed             *string
	Enum             []string
	Minimum, Maximum *int64
	Harnesses        []string
	GlobalOnly       bool
	NoSession        bool
	NoRepo           bool
	ReadOnly         bool
	// Editable marks a structured key the settings page edits with its own
	// control (the agent.tier_routing graph editor) instead of inspecting it
	// read-only like a profile.
	Editable bool
	// ProjectStored marks an Editable structured key that is global-only for the
	// flat overlay chain yet may also be stored, replaced whole, in the project
	// file (agent.tier_routing), so the project scope may write and reset it.
	ProjectStored        bool
	Structured           bool
	Compaction           bool
	Normalize            func(string) (string, error)
	ValidateHarnessValue func(harness, value string) error
	// FixedHarnessValue supplies the only supported value for a selector.
	FixedHarnessValue func(harness string) string
	Decode            func(string) (any, error)
	ValidateName      func(string) error
	CheckObject       func(wsconfig.Options, wsconfig.Scope, json.RawMessage, wsconfig.Config) error
	NormalizeObject   func(any, wsconfig.Scope) (json.RawMessage, error)
	LegacyKey         func(harness string) string
}

// HarnessInstructionsRule registers one admitted backend. Its name is part of
// the exact key, so there are no harness selectors or fallback buckets.
func HarnessInstructionsRule(name string) Rule {
	return Rule{
		Key: wsconfig.HarnessInstructionsPrefix + name, Type: "object",
		Structured: true, Editable: true, GlobalOnly: true,
		NormalizeObject: func(value any, _ wsconfig.Scope) (json.RawMessage, error) {
			raw, err := json.Marshal(value)
			if err != nil {
				return nil, ErrInvalid
			}
			if _, err := wsconfig.ParseHarnessInstructions(raw); err != nil {
				return nil, err
			}
			return raw, nil
		},
	}
}

func isHarnessInstructions(key string) bool {
	return strings.HasPrefix(key, wsconfig.HarnessInstructionsPrefix)
}

type Catalog struct {
	rules map[string]Rule
	keys  []string
}

func NewCatalog(rules []Rule) (*Catalog, error) {
	c := &Catalog{rules: make(map[string]Rule, len(rules))}
	for _, rule := range rules {
		if rule.Key == "" {
			return nil, errors.New("configuration key is empty")
		}
		if name, ok := strings.CutPrefix(rule.Key, wsconfig.HarnessInstructionsPrefix); ok && (name == "" || strings.Contains(name, "*")) {
			return nil, errors.New("expected an exact instruction harness name")
		}
		if _, exists := c.rules[rule.Key]; exists {
			return nil, fmt.Errorf("duplicate configuration key %q", rule.Key)
		}
		c.rules[rule.Key] = rule
	}
	c.keys = slices.Sorted(maps.Keys(c.rules))
	return c, nil
}

func (c *Catalog) Keys() []string {
	return slices.Clone(c.keys)
}

func (c *Catalog) rule(key string) (Rule, bool) {
	if rule, ok := c.rules[key]; ok {
		return rule, true
	}
	switch {
	case wsconfig.ValidPreferenceKey(key):
		rule, ok := c.rules["preference.*"]
		rule.Key = key
		return rule, ok
	case strings.HasPrefix(key, "worktree.profile."), strings.HasPrefix(key, "agent.profile."):
		family := FamilyKey(key)
		rule, ok := c.rules[family]
		rule.Key = key
		return rule, ok
	default:
		return Rule{}, false
	}
}

func FamilyKey(key string) string {
	for _, prefix := range []string{"preference.", "prompt.", "worktree.profile.", "agent.profile.", wsconfig.HarnessInstructionsPrefix} {
		if strings.HasPrefix(key, prefix) {
			return prefix + "*"
		}
	}
	return key
}

// Compare checks the two directions independently so extra UI rows are caught
// even when all the live settings have a row.
func (c *Catalog) Compare(uiKeys []string) error {
	want := make(map[string]bool)
	for _, key := range c.keys {
		want[FamilyKey(key)] = true
	}
	seen := make(map[string]bool)
	for _, key := range uiKeys {
		if seen[key] {
			return fmt.Errorf("duplicate settings UI key %q", key)
		}
		seen[key] = true
		if !want[key] {
			return fmt.Errorf("extra settings UI key %q", key)
		}
	}
	for _, key := range slices.Sorted(maps.Keys(want)) {
		if !seen[key] {
			return fmt.Errorf("missing settings UI key %q", key)
		}
	}
	return nil
}

func (r Rule) scopeReason(scope wsconfig.Scope) string {
	switch {
	case scope == wsconfig.ScopeBuiltin:
		return "builtin_read_only"
	case r.Structured && r.GlobalOnly && scope != wsconfig.ScopeGlobal && !r.projectStored(scope):
		return "global_only"
	case r.Structured && !r.Editable:
		return "profile_read_only"
	case r.ReadOnly:
		return "setting_read_only"
	case r.GlobalOnly && scope != wsconfig.ScopeGlobal && !r.projectStored(scope):
		return "global_only"
	case r.Key == "agents.tier" && scope != wsconfig.ScopeGlobal && scope != wsconfig.ScopeProject:
		return "tier_scope"
	case !r.scopeMayResolve(scope):
		return "scope_unsupported"
	default:
		return ""
	}
}

func (r Rule) scopeMayResolve(scope wsconfig.Scope) bool {
	switch scope {
	case wsconfig.ScopeSession:
		return !r.GlobalOnly && !r.NoSession && !r.Structured && r.Key != "agents.tier"
	case wsconfig.ScopeRepo:
		return !r.GlobalOnly && !r.NoRepo && r.Key != "agents.tier"
	case wsconfig.ScopeProject:
		return !r.GlobalOnly || r.projectStored(scope)
	default:
		return true
	}
}

func (r Rule) projectStored(scope wsconfig.Scope) bool {
	return r.ProjectStored && r.Structured && r.Editable && scope == wsconfig.ScopeProject
}
