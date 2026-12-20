package wsconfig

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrHarnessTierEdit reports an invalid harness-tier transaction request:
// an unsupported scope, a non-built-in harness, a missing/unknown slot, an
// unknown action, fields on a reset, a backend that does not match the
// harness, or a provider ValidateTierProvider rejects. Load and save
// failures are returned unwrapped, so callers can classify
// ErrHarnessTierEdit as a client error (HTTP 400) and any other error as a
// load/save failure (HTTP 500).
var ErrHarnessTierEdit = errors.New("invalid harness tier edit")

// harnessTierSizes are the four slots every harness-tier transaction must
// name exactly once, in canonical order.
var harnessTierSizes = []string{"small", "medium", "large", "xlarge"}

// preparedHarnessTierEdit is a validated HarnessTierEdit with the legacy
// leaf-writer normalizations already applied. Field presence survives in
// the has* flags: an absent Werk provider preserves the slot's provider,
// while a present-but-empty one stores the empty/default representation.
type preparedHarnessTierEdit struct {
	reset       bool
	backend     string // resolveSlotBackend result, canonicalized; "" for none
	hasBackend  bool   // a non-empty backend value was supplied
	model       string
	hasModel    bool // a non-empty model value was supplied
	effort      string
	hasEffort   bool // an effort field was supplied ("" / "none" clear it)
	provider    string
	hasProvider bool // a provider field was supplied, even when empty
}

func harnessTierStringValue(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func isHarnessTierSize(name string) bool {
	for _, tier := range harnessTierSizes {
		if name == tier {
			return true
		}
	}
	return false
}

// prepareHarnessTierEdits validates the complete slot set and every edit
// before any file is touched, so an invalid transaction publishes nothing.
func prepareHarnessTierEdits(key string, slots map[string]HarnessTierEdit) (map[string]preparedHarnessTierEdit, error) {
	names := make([]string, 0, len(slots))
	for name := range slots {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !isHarnessTierSize(name) {
			return nil, fmt.Errorf("%w: unknown slot %q", ErrHarnessTierEdit, name)
		}
	}
	prepared := make(map[string]preparedHarnessTierEdit, len(harnessTierSizes))
	for _, tier := range harnessTierSizes {
		edit, ok := slots[tier]
		if !ok {
			return nil, fmt.Errorf("%w: missing slot %q", ErrHarnessTierEdit, tier)
		}
		p, err := prepareHarnessTierEdit(key, tier, edit)
		if err != nil {
			return nil, err
		}
		prepared[tier] = p
	}
	return prepared, nil
}

func prepareHarnessTierEdit(key, tier string, edit HarnessTierEdit) (preparedHarnessTierEdit, error) {
	switch edit.Action {
	case "reset":
		switch {
		case edit.Backend != nil:
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: reset slot takes no backend field", ErrHarnessTierEdit, tier)
		case edit.Model != nil:
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: reset slot takes no model field", ErrHarnessTierEdit, tier)
		case edit.Effort != nil:
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: reset slot takes no effort field", ErrHarnessTierEdit, tier)
		case edit.Provider != nil:
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: reset slot takes no provider field", ErrHarnessTierEdit, tier)
		}
		return preparedHarnessTierEdit{reset: true}, nil
	case "set":
	default:
		return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: unknown action %q", ErrHarnessTierEdit, tier, edit.Action)
	}
	model := strings.TrimSpace(harnessTierStringValue(edit.Model))
	backendInput := strings.TrimSpace(harnessTierStringValue(edit.Backend))
	resolvedBackend, err := resolveSlotBackend(key, backendInput, model)
	if err != nil {
		return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: %v", ErrHarnessTierEdit, tier, err)
	}
	if resolvedBackend != "" {
		// resolveSlotBackend returns a matching input verbatim; store the
		// canonical harness identity instead of its casing.
		resolvedBackend = normalizedHarness(resolvedBackend)
	}
	p := preparedHarnessTierEdit{
		backend:    resolvedBackend,
		hasBackend: backendInput != "",
		model:      model,
		hasModel:   model != "",
	}
	if edit.Effort != nil {
		effort, _, err := normalizeOptionalEffort(*edit.Effort)
		if err != nil {
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: %v", ErrHarnessTierEdit, tier, err)
		}
		p.effort = effort
		p.hasEffort = true
	}
	if edit.Provider != nil {
		provider := strings.ToLower(strings.TrimSpace(*edit.Provider))
		if err := ValidateTierProvider(key, provider); err != nil {
			return preparedHarnessTierEdit{}, fmt.Errorf("%w: tier %s: %v", ErrHarnessTierEdit, tier, err)
		}
		p.provider = provider
		p.hasProvider = true
	}
	return p, nil
}

// WriteHarnessTiers atomically applies exactly four slot edits (set or
// reset for each of small, medium, large, xlarge) to one built-in harness
// bucket in the global or project layer. Every edit is validated before
// the file lock is taken, and the complete mutation is derived from the
// locked pre-mutation snapshot and committed in one temp+rename write, so
// a failure publishes no partial update and unrelated config members are
// retained. On success it reports, per slot, the leaf stored in the
// selected layer (nil after a reset) and the leaf resolved from that layer
// plus its inherited defaults, both from the same transaction.
func WriteHarnessTiers(opts Options, scope Scope, harness string, slots map[string]HarnessTierEdit) (map[string]HarnessTierSlot, error) {
	var global bool
	switch scope {
	case ScopeGlobal:
		global = true
	case ScopeProject:
	default:
		return nil, fmt.Errorf("%w: unsupported scope %q", ErrHarnessTierEdit, scope)
	}
	key, ok := NormalizeBuiltinHarness(harness)
	if !ok {
		return nil, fmt.Errorf("%w: harness %q is not a built-in harness (claude, codex, agy, werk, pi-rpc)", ErrHarnessTierEdit, harness)
	}
	prepared, err := prepareHarnessTierEdits(key, slots)
	if err != nil {
		return nil, err
	}
	path, err := agentsConfigPath(opts, global)
	if err != nil {
		return nil, err
	}
	var result map[string]HarnessTierSlot
	_, err = updateConfigFile(path, func(stored *Config) error {
		applied, err := applyHarnessTierEdits(opts, global, stored, key, prepared)
		if err != nil {
			return err
		}
		result = applied
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// applyHarnessTierEdits derives every slot mapping from the locked
// pre-mutation snapshot first, then mutates stored, so a derivation error
// leaves the in-memory config (and therefore the file) untouched.
func applyHarnessTierEdits(opts Options, global bool, stored *Config, key string, prepared map[string]preparedHarnessTierEdit) (map[string]HarnessTierSlot, error) {
	normalizeLegacyTierKeys(stored.Agents.Tiers, stored.Agents.ModelAliases)
	pre := cloneConfig(*stored)
	selectedEffective := effectiveAgentConfig(pre)

	// A project write resolves against the global layer beneath it; read
	// that layer fresh here, under the selected layer's lock, so the
	// reported resolution and any preserved provider come from the same
	// snapshot the mutation is derived from.
	var inheritedCfg Config
	var inheritedEffective Config
	if !global {
		globalPath, err := GlobalPath(opts)
		if err != nil {
			return nil, err
		}
		inheritedCfg, err = readConfigFresh(globalPath)
		if err != nil {
			return nil, fmt.Errorf("read inherited global ws config %s: %w", globalPath, err)
		}
		inheritedEffective = effectiveAgentConfig(inheritedCfg)
	}

	mappings := make(map[string]AgentTier, len(harnessTierSizes))
	for _, tier := range harnessTierSizes {
		p := prepared[tier]
		if p.reset {
			continue
		}
		existing, fromFallback := seededLeafForTier(selectedEffective, tier, key)
		provider := p.provider
		applyProvider := p.hasProvider
		if key == "werk" && !p.hasProvider {
			// An absent Werk provider preserves this slot's provider
			// (never another slot's), even across a model change.
			provider = preservedWerkProvider(pre, tier, existing, fromFallback, inheritedEffective, !global)
			applyProvider = true
		}
		mappings[tier] = leafMappingFromExisting(existing, key, p.backend, p.model, p.hasBackend, p.hasModel, p.hasEffort, p.effort, provider, applyProvider)
	}

	for _, tier := range harnessTierSizes {
		if prepared[tier].reset {
			byHarness := stored.Agents.ModelAliases[tier]
			if byHarness == nil {
				continue
			}
			delete(byHarness, key)
			if len(byHarness) == 0 {
				delete(stored.Agents.ModelAliases, tier)
			}
			continue
		}
		if stored.Agents.ModelAliases == nil {
			stored.Agents.ModelAliases = map[string]map[string]AgentTier{}
		}
		if stored.Agents.ModelAliases[tier] == nil {
			stored.Agents.ModelAliases[tier] = map[string]AgentTier{}
		}
		stored.Agents.ModelAliases[tier][key] = mappings[tier]
	}

	post := cloneConfig(*stored)
	var effectivePost Config
	if global {
		effectivePost = effectiveAgentConfig(post)
	} else {
		effectivePost = effectiveAgentConfig(inheritedCfg, post)
	}
	result := make(map[string]HarnessTierSlot, len(harnessTierSizes))
	for _, tier := range harnessTierSizes {
		slot := HarnessTierSlot{Resolved: resolvedHarnessTierLeaf(effectivePost, tier, key)}
		if !prepared[tier].reset {
			mapping := mappings[tier]
			slot.Stored = &mapping
		}
		result[tier] = slot
	}
	return result, nil
}

// preservedWerkProvider is the provider an absent-provider Werk set keeps:
// this slot's provider in the selected layer when that layer has a value,
// else the legacy tiers seed's, else the inherited layer's effective
// provider, else "" (the empty/default representation).
func preservedWerkProvider(pre Config, tier string, seed AgentTier, seedFromFallback bool, inheritedEffective Config, hasInherited bool) string {
	if leaf, ok := pre.Agents.ModelAliases[tier]["werk"]; ok {
		if provider := strings.ToLower(strings.TrimSpace(leaf.Provider)); provider != "" {
			return provider
		}
	}
	if seedFromFallback {
		if provider := strings.ToLower(strings.TrimSpace(seed.Provider)); provider != "" {
			return provider
		}
	}
	if hasInherited {
		if leaf, ok := inheritedEffective.Agents.ModelAliases[tier]["werk"]; ok {
			return strings.ToLower(strings.TrimSpace(leaf.Provider))
		}
	}
	return ""
}

// resolvedHarnessTierLeaf reads one slot's resolved leaf from a
// post-mutation effective config. Werk and pi-rpc have no builtin bucket,
// so an absent bucket resolves to the zero tier rather than another
// harness's default; the other built-ins always have their builtin bucket
// beneath any stored leaf.
func resolvedHarnessTierLeaf(effective Config, tier, key string) AgentTier {
	mapping, ok := effective.Agents.ModelAliases[tier][key]
	if !ok {
		return AgentTier{}
	}
	mapping = normalizeOwnSlot(key, mapping)
	mapping.Provider = strings.TrimSpace(mapping.Provider)
	mapping.Backend = strings.TrimSpace(mapping.Backend)
	mapping.Model = strings.TrimSpace(mapping.Model)
	mapping.Effort = strings.TrimSpace(mapping.Effort)
	if key == "pi-rpc" && mapping.Backend == "" && mapping.Model != "" {
		mapping.Backend = "pi-rpc"
	}
	return mapping
}
