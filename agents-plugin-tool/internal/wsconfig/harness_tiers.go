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
// leaf-writer normalizations already applied (see leafEdit).
type preparedHarnessTierEdit struct {
	reset bool
	leafEdit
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
	p := preparedHarnessTierEdit{leafEdit: leafEdit{
		backend:    resolvedBackend,
		hasBackend: backendInput != "",
		model:      model,
		hasModel:   model != "",
	}}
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
		p.applyProvider = true
	}
	return p, nil
}

// WriteHarnessTiers atomically applies exactly four slot edits (set or
// reset for each of small, medium, large, xlarge) to one built-in harness
// bucket in the global or project layer. Scope, harness identity, and the
// target path are resolved before the lock; every edit is then validated
// and the complete mutation derived inside the single file-lock callback
// from the locked pre-mutation snapshot, committed in one temp+rename
// write, so a failure publishes no partial update and unrelated config
// members are retained. On success it reports, per slot, the leaf stored
// in the selected layer (nil after a reset) and the leaf resolved from
// that layer plus its inherited defaults, both from the same transaction.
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
	path, err := agentsConfigPath(opts, global)
	if err != nil {
		return nil, err
	}
	var result map[string]HarnessTierSlot
	_, err = updateConfigFile(path, func(stored *Config) error {
		prepared, err := prepareHarnessTierEdits(key, slots)
		if err != nil {
			return err
		}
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
	// effectiveAgentConfig clones its layers, so derivation reads the locked
	// snapshot without mutating stored; mappings below are all derived before
	// any slot of stored is mutated.
	selectedEffective := effectiveAgentConfig(*stored)

	// A project write resolves against the global layer beneath it; read
	// that layer fresh here, under the selected layer's lock, so the
	// reported resolution and any preserved provider come from the same
	// snapshot the mutation is derived from.
	var inheritedCfg Config
	var inheritedEffective *Config
	if !global {
		globalPath, err := GlobalPath(opts)
		if err != nil {
			return nil, err
		}
		inheritedCfg, err = readConfigFresh(globalPath)
		if err != nil {
			return nil, fmt.Errorf("read inherited global ws config %s: %w", globalPath, err)
		}
		effective := effectiveAgentConfig(inheritedCfg)
		inheritedEffective = &effective
	}

	mappings := make(map[string]AgentTier, len(harnessTierSizes))
	for _, tier := range harnessTierSizes {
		p := prepared[tier]
		if p.reset {
			continue
		}
		existing, fromFallback := seededLeafForTier(selectedEffective, tier, key)
		edit := p.leafEdit
		if key == "werk" && !edit.applyProvider {
			// An absent Werk provider preserves this slot's provider
			// (never another slot's), even across a model change.
			edit.provider = preservedWerkProvider(stored, tier, existing, fromFallback, inheritedEffective)
			edit.applyProvider = true
		}
		mappings[tier] = edit.mapping(existing, key)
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

	// Resolved leaves come from InspectTier over the post-mutation layers
	// (the canonical bucket-fallback resolution, including Werk's default
	// provider and pi-rpc's backend heal); effectiveAgentConfig clones its
	// layers, so no post-mutation clone is needed here.
	files := map[Scope]Config{ScopeGlobal: inheritedCfg}
	var effectivePost Config
	if global {
		files[ScopeGlobal] = *stored
		effectivePost = effectiveAgentConfig(*stored)
	} else {
		files[ScopeProject] = *stored
		effectivePost = effectiveAgentConfig(inheritedCfg, *stored)
	}
	result := make(map[string]HarnessTierSlot, len(harnessTierSizes))
	for _, tier := range harnessTierSizes {
		resolved := InspectTier(files, tier, key, effectivePost).Value
		resolved.Provider = strings.TrimSpace(resolved.Provider)
		resolved.Backend = strings.TrimSpace(resolved.Backend)
		resolved.Model = strings.TrimSpace(resolved.Model)
		resolved.Effort = strings.TrimSpace(resolved.Effort)
		slot := HarnessTierSlot{Resolved: resolved}
		if !prepared[tier].reset {
			mapping := mappings[tier]
			slot.Stored = &mapping
		}
		result[tier] = slot
	}
	return result, nil
}

// preservedWerkProvider is the provider an absent-provider Werk set keeps:
// this slot's provider in the selected layer (stored, read before mutation)
// when that layer has a value, else the legacy tiers seed's, else the
// inherited layer's effective provider (nil for a global write), else ""
// (the empty/default representation).
func preservedWerkProvider(stored *Config, tier string, seed AgentTier, seedFromFallback bool, inheritedEffective *Config) string {
	if leaf, ok := stored.Agents.ModelAliases[tier]["werk"]; ok {
		if provider := strings.ToLower(strings.TrimSpace(leaf.Provider)); provider != "" {
			return provider
		}
	}
	if seedFromFallback {
		if provider := strings.ToLower(strings.TrimSpace(seed.Provider)); provider != "" {
			return provider
		}
	}
	if inheritedEffective != nil {
		if leaf, ok := inheritedEffective.Agents.ModelAliases[tier]["werk"]; ok {
			return strings.ToLower(strings.TrimSpace(leaf.Provider))
		}
	}
	return ""
}
