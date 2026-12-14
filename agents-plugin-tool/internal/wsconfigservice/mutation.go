package wsconfigservice

import (
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

type Operation struct {
	Key       string            `json:"key"`
	Selectors map[string]string `json:"selectors"`
	Action    string            `json:"action"`
	Value     any               `json:"value,omitempty"`
}

type Mutation struct {
	Operation
	StoredKey  string
	Scalar     string
	Structured json.RawMessage
	// IsStructured marks a write to a structured (JSON object) key, a
	// profile family member or an exact key such as agent.tier_routing, so
	// Apply and AfterWrite address structured_overrides for a reset too.
	IsStructured bool
	// Global tier-routing saves may rename an existing badge and/or replace
	// the complete map. Nil badges means sync only; {} clears the key.
	TierBundleRename      *wsconfig.TierBundleRename
	TierRoutingBadges     json.RawMessage
	TierRoutingTierBadges json.RawMessage
	// Precondition (nil: none) runs on the stored file inside a structured
	// write's locked read-modify-write; its error refuses the write and is
	// returned by Apply unchanged.
	Precondition wsconfig.StructuredPrecondition
	checkObject  func(wsconfig.Options, wsconfig.Scope, json.RawMessage, wsconfig.Config) error
}

func (c *Catalog) Validate(scope wsconfig.Scope, op Operation) (Mutation, error) {
	if strings.HasPrefix(op.Key, wsconfig.HarnessInstructionsPrefix) {
		return Mutation{}, InvalidValue{Reason: errors.New("use Settings to edit harness instructions one level at a time")}
	}
	rule, ok := c.rule(op.Key)
	if !ok || strings.HasSuffix(op.Key, ".*") || (op.Action != "set" && op.Action != "reset") ||
		(op.Action == "set" && op.Value == nil) || (op.Action == "reset" && op.Value != nil) {
		return Mutation{}, ErrInvalid
	}
	if scope == wsconfig.ScopeBuiltin || rule.ReadOnly || !rule.scopeMayResolve(scope) ||
		(rule.Structured && scope != wsconfig.ScopeGlobal && scope != wsconfig.ScopeProject) ||
		(rule.Key == "agents.tier" && scope != wsconfig.ScopeGlobal && scope != wsconfig.ScopeProject) {
		return Mutation{}, ErrScope
	}
	harness := op.Selectors["harness"]
	// The preference migration can remove the common value stored before
	// prompt overrides had harness buckets. A bare reset names that old key.
	barePreferenceReset := op.Key == "prompt.UserPreferenceSection" && op.Action == "reset" && len(op.Selectors) == 0
	if len(rule.Harnesses) > 0 && !slices.Contains(rule.Harnesses, harness) && !barePreferenceReset {
		return Mutation{}, ErrInvalid
	}
	for field := range op.Selectors {
		if (field != "harness" || len(rule.Harnesses) == 0) && (field != "tier" || op.Key != "agents.tier") {
			return Mutation{}, ErrInvalid
		}
	}
	m := Mutation{Operation: op, StoredKey: rule.StoreKey(harness)}
	if rule.Structured {
		m.IsStructured = true
		// An exact structured key has no name part to validate.
		if rule.ValidateName != nil && rule.ValidateName(strings.TrimPrefix(op.Key, strings.TrimSuffix(FamilyKey(op.Key), "*"))) != nil {
			return Mutation{}, ErrInvalid
		}
		if op.Action == "set" {
			value, err := rule.NormalizeObject(op.Value, scope)
			if err != nil {
				return Mutation{}, InvalidValue{Reason: err}
			}
			m.Structured = value
			m.checkObject = rule.CheckObject
		}
		return m, nil
	}
	if op.Key == "agents.tier" {
		tier := op.Selectors["tier"]
		if tier == "" || wsconfig.NormalizedTier(tier) != tier {
			return Mutation{}, ErrInvalid
		}
		if op.Action == "set" && !validTierObject(op.Value, tier, harness) {
			return Mutation{}, ErrInvalid
		}
		return m, nil
	}
	if op.Action == "reset" {
		return m, nil
	}
	value, ok := op.Value.(string)
	if !ok {
		switch v := op.Value.(type) {
		case bool:
			if rule.Type == "boolean" {
				value = "false"
				if v {
					value = "true"
				}
				ok = true
			}
		case json.Number:
			if rule.Type == "integer" {
				value, ok = v.String(), true
			}
		}
	}
	if !ok {
		return Mutation{}, ErrInvalid
	}
	if op.Key == wsconfig.ItemCompanionWorkTier && wsconfig.IsCompanionWorkMarker(value) {
		return Mutation{}, ErrInvalid
	}
	if rule.Normalize != nil {
		var err error
		value, err = rule.Normalize(value)
		if err != nil {
			return Mutation{}, ErrInvalid
		}
	}
	if rule.ValidateHarnessValue != nil {
		if err := rule.ValidateHarnessValue(harness, value); err != nil {
			return Mutation{}, InvalidValue{Reason: err}
		}
	}
	m.Scalar = value
	return m, nil
}

func validTierObject(value any, tier, harness string) bool {
	fields, ok := value.(map[string]any)
	if !ok || len(fields) == 0 {
		return false
	}
	for k, v := range fields {
		s, ok := v.(string)
		if !ok {
			return false
		}
		switch k {
		case "tier":
			if wsconfig.NormalizedTier(s) != tier {
				return false
			}
		case "backend", "model", "effort":
		case "provider":
			if wsconfig.ValidateTierProvider(harness, strings.ToLower(strings.TrimSpace(s))) != nil {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func (m Mutation) Apply(scope wsconfig.Scope, opts wsconfig.Options, sessionKey string, writer wsconfig.SessionWriter) error {
	if strings.HasPrefix(m.Key, wsconfig.HarnessInstructionsPrefix) || strings.HasPrefix(m.StoredKey, wsconfig.HarnessInstructionsPrefix) {
		return ErrInvalid
	}
	if scope == wsconfig.ScopeRepo || scope == wsconfig.ScopeBuiltin {
		return ErrScope
	}
	if m.Key == "agents.tier" {
		return m.writeTier(scope, opts)
	}
	if (m.TierBundleRename != nil || m.TierRoutingBadges != nil || m.TierRoutingTierBadges != nil) &&
		(m.StoredKey != wsconfig.ItemAgentTierRouting || scope != wsconfig.ScopeGlobal || m.Action != "set") {
		return ErrInvalid
	}
	r := wsconfig.NewResolver(opts, nil, nil, writer)
	if m.Action == "reset" && m.IsStructured {
		return r.UnsetStructuredIf(m.StoredKey, scope, m.Precondition)
	}
	if m.Structured != nil {
		check := m.Precondition
		if m.checkObject != nil {
			check = func(current wsconfig.Config) error {
				if m.Precondition != nil {
					if err := m.Precondition(current); err != nil {
						return err
					}
				}
				if err := m.checkObject(opts, scope, m.Structured, current); err != nil {
					return InvalidValue{Reason: err}
				}
				return nil
			}
		}
		if m.StoredKey == wsconfig.ItemAgentTierRouting && scope == wsconfig.ScopeGlobal {
			return r.SetGlobalTierRoutingWithBadgesIf(m.Structured, m.TierRoutingBadges, m.TierRoutingTierBadges, m.TierBundleRename, check)
		}
		return r.SetStructuredIf(m.StoredKey, m.Structured, scope, check)
	}
	target := wsconfig.SetOptions{ExplicitScope: scope, SessionKey: sessionKey}
	if m.Action == "reset" {
		return r.Unset(m.StoredKey, target)
	}
	return r.Set(m.StoredKey, m.Scalar, target)
}

func (m Mutation) writeTier(scope wsconfig.Scope, opts wsconfig.Options) error {
	fields := map[string]any{"tier": m.Selectors["tier"]}
	reset := m.Action == "reset"
	if !reset {
		maps.Copy(fields, m.Value.(map[string]any))
	}
	_, _, err := WriteTier(opts, fields, m.Selectors["harness"], scope, reset)
	return err
}

// AfterWrite records the committed scalar when refreshing a layer fails
// after a successful save. The response marks the resolution stale.
func (m Mutation) AfterWrite(scope wsconfig.Scope, layers Layers) Layers {
	if m.Key == "agents.tier" {
		return layers
	}
	files := maps.Clone(layers.Files)
	if files == nil {
		files = make(map[wsconfig.Scope]wsconfig.Config)
	}
	layers.Files = files
	file := layers.Files[scope]
	if m.Structured != nil || m.IsStructured {
		structured := make(map[string]json.RawMessage, len(file.StructuredOverrides))
		for k, v := range file.StructuredOverrides {
			structured[k] = slices.Clone(v)
		}
		prior := structured[m.StoredKey]
		if m.Action == "reset" {
			delete(structured, m.StoredKey)
		} else {
			structured[m.StoredKey] = slices.Clone(m.Structured)
		}
		if m.StoredKey == wsconfig.ItemAgentTierRouting && scope == wsconfig.ScopeGlobal {
			// The snapshot is shared; the routing guard can rewrite the selector.
			file.Overrides = maps.Clone(file.Overrides)
			file.StructuredOverrides = structured
			_ = wsconfig.GuardCompanionWorkRouting(&file, prior, m.TierBundleRename)
			wsconfig.SyncTierRoutingBadges(structured, prior, m.TierBundleRename)
			if m.TierRoutingBadges != nil {
				structured[wsconfig.ItemAgentTierRoutingBadges] = slices.Clone(m.TierRoutingBadges)
			}
			if m.TierRoutingTierBadges != nil {
				structured[wsconfig.ItemAgentTierRoutingTierBadges] = slices.Clone(m.TierRoutingTierBadges)
			}
		}
		if m.StoredKey == wsconfig.ItemAgentTierRoutingBadges || m.TierRoutingBadges != nil {
			if badges, err := wsconfig.ParseTierRoutingBadges(structured[wsconfig.ItemAgentTierRoutingBadges]); err == nil && len(badges) == 0 {
				delete(structured, wsconfig.ItemAgentTierRoutingBadges)
			}
		}
		if (m.StoredKey == wsconfig.ItemAgentTierRoutingTierBadges || m.TierRoutingTierBadges != nil) && m.Action != "reset" {
			if tierBadges, err := wsconfig.ParseTierRoutingTierBadges(structured[wsconfig.ItemAgentTierRoutingTierBadges]); err == nil {
				if len(tierBadges) == 0 {
					delete(structured, wsconfig.ItemAgentTierRoutingTierBadges)
				} else if encoded, err := json.Marshal(tierBadges); err == nil {
					structured[wsconfig.ItemAgentTierRoutingTierBadges] = encoded
				}
			}
		}
		file.StructuredOverrides = structured
	} else if scope == wsconfig.ScopeSession {
		own := maps.Clone(layers.Session.Own)
		if own == nil {
			own = make(map[string]string)
		}
		if m.Action == "reset" {
			delete(own, m.StoredKey)
		} else {
			own[m.StoredKey] = m.Scalar
		}
		layers.Session.Own = own
		if m.Action == "set" {
			effective := maps.Clone(layers.Session.Effective)
			if effective == nil {
				effective = make(map[string]string)
			}
			effective[m.StoredKey] = m.Scalar
			layers.Session.Effective = effective
		}
	} else {
		overrides := maps.Clone(file.Overrides)
		if overrides == nil {
			overrides = make(map[string]string)
		}
		if m.Action == "reset" {
			delete(overrides, m.StoredKey)
		} else {
			overrides[m.StoredKey] = m.Scalar
		}
		file.Overrides = overrides
	}
	layers.Files[scope] = file
	return layers
}
