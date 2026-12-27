package wsconfig

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// StructuredValue is one resolved structured (JSON-object) item: the winning
// value for Key, the scope it came from, and the file it was read from (empty
// for the builtin floor). Source lets a caller name the offending file and key
// when the value fails its own validation.
type StructuredValue struct {
	Key    string
	Value  json.RawMessage
	Scope  Scope
	Source string
}

// ListStructured resolves every structured item whose key starts with prefix,
// walking project > repo > global > builtin per key; the first scope holding a
// key supplies its whole value (no field-level merge). Session scope never
// holds structured values. builtin supplies the code-default floor. The result
// is sorted by key. A malformed file fails the whole listing, naming the file.
func (r *Resolver) ListStructured(prefix string, builtin map[string]json.RawMessage) ([]StructuredValue, error) {
	layers, err := r.structuredLayers()
	if err != nil {
		return nil, err
	}
	winners := map[string]StructuredValue{}
	for _, layer := range layers {
		for key, value := range layer.values {
			if !strings.HasPrefix(key, prefix) || (strings.HasPrefix(key, HarnessInstructionsPrefix) && layer.scope != ScopeGlobal) {
				continue
			}
			if _, taken := winners[key]; taken {
				continue
			}
			winners[key] = StructuredValue{Key: key, Value: value, Scope: layer.scope, Source: layer.source}
		}
	}
	for key, value := range builtin {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		if _, taken := winners[key]; taken {
			continue
		}
		winners[key] = StructuredValue{Key: key, Value: value, Scope: ScopeBuiltin}
	}
	out := make([]StructuredValue, 0, len(winners))
	for _, v := range winners {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

type structuredLayer struct {
	scope  Scope
	source string
	values map[string]json.RawMessage
}

// structuredLayers loads the file scopes in precedence order. A scope whose
// path cannot be resolved (no repo root) contributes nothing.
func (r *Resolver) structuredLayers() ([]structuredLayer, error) {
	var layers []structuredLayer
	projectPath, err := projectDisplayPath(r.opts)
	if err != nil {
		return nil, fmt.Errorf("resolver: resolve project config path: %w", err)
	}
	projectCfg, err := loadProjectConfig(r.opts)
	if err != nil {
		return nil, fmt.Errorf("resolver: load project config %s: %w", projectPath, err)
	}
	if projectPath != "" {
		layers = append(layers, structuredLayer{ScopeProject, projectPath, projectCfg.StructuredOverrides})
	}

	if repoPath, ok := RepoPath(r.opts); ok {
		repoCfg, err := loadRepoConfig(r.opts)
		if err != nil {
			return nil, fmt.Errorf("resolver: load repo config: %w", err)
		}
		layers = append(layers, structuredLayer{ScopeRepo, repoPath, repoCfg.StructuredOverrides})
	}

	globalPath, err := GlobalPath(r.opts)
	if err != nil {
		return nil, err
	}
	globalCfg, err := loadGlobalConfig(r.opts)
	if err != nil {
		return nil, fmt.Errorf("resolver: load global config %s: %w", globalPath, err)
	}
	layers = append(layers, structuredLayer{ScopeGlobal, globalPath, globalCfg.StructuredOverrides})
	return layers, nil
}

// StructuredScopePath reports the file a structured write to scope lands in.
// Session and builtin hold no structured values.
func (r *Resolver) StructuredScopePath(scope Scope) (string, error) {
	switch scope {
	case ScopeProject:
		return projectConfigFile(r.opts)
	case ScopeRepo:
		return r.repoWritePath()
	case ScopeGlobal:
		return GlobalPath(r.opts)
	default:
		return "", fmt.Errorf("resolver: structured values have no %q scope; use project, repo, or global", scope)
	}
}

// SetStructured writes value (already validated by the caller) as the whole
// structured value of itemKey in scope.
func (r *Resolver) SetStructured(itemKey string, value json.RawMessage, scope Scope) error {
	return r.SetStructuredIf(itemKey, value, scope, nil)
}

// StructuredPrecondition checks the scope's file as read under its config
// file lock, before a structured write changes it; an error refuses the
// write, writes nothing, and is returned unchanged. A missing file reads as
// Config{}.
type StructuredPrecondition func(current Config) error

// SetStructuredIf is SetStructured that first runs check (nil: none) inside
// the writer's locked read-modify-write, so a compare against the stored
// value cannot be overtaken by another writer of the same file between the
// compare and the write. The repo scope takes no check.
func (r *Resolver) SetStructuredIf(itemKey string, value json.RawMessage, scope Scope, check StructuredPrecondition) error {
	if itemKey == ItemCompanionWorkBinding || itemKey == ItemCompanionWorkTier {
		return fmt.Errorf("%s must be written through the Companion selection writer", itemKey)
	}
	if strings.HasPrefix(itemKey, HarnessInstructionsPrefix) {
		return fmt.Errorf("use Settings to edit harness instructions one level at a time")
	}
	if (itemKey == ItemAgentTierRoutingBadges || itemKey == ItemAgentTierRoutingTierBadges) && scope != ScopeGlobal {
		return fmt.Errorf("%s is stored in global scope only", itemKey)
	}
	if itemKey == ItemAgentTierRouting && scope == ScopeGlobal {
		return r.SetGlobalTierRoutingIf(value, nil, nil, check)
	}
	var tierRouting TierRouting
	if itemKey == ItemAgentTierRouting && scope != ScopeGlobal {
		if !TierRoutingScope(scope) {
			return fmt.Errorf("%s is stored in project or global scope only", itemKey)
		}
		var err error
		tierRouting, err = ParseTierRouting(value)
		if err != nil {
			return err
		}
		if err := ValidateTierRoutingScope(tierRouting, scope); err != nil {
			return err
		}
	}
	path, err := r.StructuredScopePath(scope)
	if err != nil {
		return err
	}
	if scope == ScopeRepo {
		if check != nil {
			return errRepoPrecondition
		}
		return updateRepoConfigFile(path, func(_ map[string]string, structured map[string]json.RawMessage) error {
			structured[itemKey] = value
			return nil
		})
	}
	var globalPath string
	if itemKey == ItemAgentTierRouting && scope == ScopeProject {
		var err error
		globalPath, err = GlobalPath(r.opts)
		if err != nil {
			return err
		}
		// Take the Global lock first. Project target validation and Global
		// reference validation must each see the other's published value.
		unlockGlobal, err := acquireConfigLock(globalPath + ".lock")
		if err != nil {
			return err
		}
		defer unlockGlobal()
	}
	// One uncached Global read per write, made only when a check needs it.
	var globalCfg Config
	var globalErr error
	globalRead := false
	readGlobal := func() (Config, error) {
		if !globalRead {
			globalCfg, globalErr = readConfigFresh(globalPath)
			globalRead = true
		}
		return globalCfg, globalErr
	}
	_, err = updateConfigFile(path, func(cfg *Config) error {
		if check != nil {
			if err := check(*cfg); err != nil {
				return err
			}
		}
		if itemKey == ItemAgentTierRouting && scope == ScopeProject && len(tierRouting.Bundles) != 0 {
			// Unchanged stored bundles are retained whatever their shape or
			// name. A new or changed one must be a concrete model pin whose
			// name Global does not use, so it cannot shadow a Global bundle.
			prior, _ := ParseTierRouting(cfg.StructuredOverrides[itemKey])
			for _, name := range sortedKeys(tierRouting.Bundles) {
				bundle := tierRouting.Bundles[name]
				if old, ok := prior.Bundles[name]; ok && reflect.DeepEqual(old, bundle) {
					continue
				}
				if !IsTierPin(name, bundle) {
					return fmt.Errorf("%w: %s: bundle %q can only be added or changed in Global scope", ErrTierRoutingWrite, itemKey, name)
				}
				var global TierRouting
				fresh, err := readGlobal()
				if err == nil {
					global, err = ParseTierRouting(fresh.StructuredOverrides[itemKey])
				}
				if err == nil {
					err = ValidateTierRoutingScope(global, ScopeGlobal)
				}
				if err != nil {
					return fmt.Errorf("%w: %s: bundle %q cannot be added or changed while Global routing is unreadable: %w", ErrTierRoutingWrite, itemKey, name, err)
				}
				if _, taken := global.Bundles[name]; taken {
					return fmt.Errorf("%w: %s: bundle %q already exists in Global scope; use another pin name", ErrTierRoutingWrite, itemKey, name)
				}
			}
		}
		if itemKey == ItemAgentTierRouting && scope == ScopeProject {
			// Under both locks: single-slot roles author only "*", retaining
			// unchanged legacy selectors. Read the Global prior only when a
			// candidate size selector makes the outcome depend on it (a
			// first Project edit inherits Global); validation runs either way.
			prior, _ := ParseTierRouting(cfg.StructuredOverrides[itemKey])
			if _, stored := cfg.StructuredOverrides[itemKey]; !stored && singleSlotPriorRelevant(tierRouting) {
				if fresh, err := readGlobal(); err == nil {
					prior, _ = ParseTierRouting(fresh.StructuredOverrides[itemKey])
				}
			}
			if err := ValidateSingleSlotPointers(tierRouting, prior); err != nil {
				return err
			}
		}
		if cfg.StructuredOverrides == nil {
			cfg.StructuredOverrides = map[string]json.RawMessage{}
		}
		if itemKey == ItemAgentTierRoutingBadges {
			badges, err := ValidateTierRoutingBadgesForRouting(value, cfg.StructuredOverrides[ItemAgentTierRouting])
			if err != nil {
				return err
			}
			storeTierRoutingBadges(cfg.StructuredOverrides, value, badges)
			return nil
		}
		if itemKey == ItemAgentTierRoutingTierBadges {
			return StoreTierRoutingTierBadges(cfg.StructuredOverrides, value)
		}
		cfg.StructuredOverrides[itemKey] = value
		return nil
	})
	return err
}

var errRepoPrecondition = errors.New("resolver: a checked structured write has no repo scope")

// UnsetStructured removes itemKey's structured value from scope, so the key
// resolves from the next broader scope again. Removing an absent key, or from
// an absent file, is a no-op that writes nothing.
func (r *Resolver) UnsetStructured(itemKey string, scope Scope) error {
	return r.UnsetStructuredIf(itemKey, scope, nil)
}

// UnsetStructuredIf is UnsetStructured that first runs check (nil: none)
// inside the writer's locked read-modify-write, as SetStructuredIf does. The
// check runs even when there is nothing to remove, so a refused reset is
// reported the same way whatever is stored.
func (r *Resolver) UnsetStructuredIf(itemKey string, scope Scope, check StructuredPrecondition) error {
	if itemKey == ItemCompanionWorkBinding {
		return fmt.Errorf("%s is private to the Companion selection writer", itemKey)
	}
	if strings.HasPrefix(itemKey, HarnessInstructionsPrefix) {
		return fmt.Errorf("use Settings to reset harness instructions one level at a time")
	}
	if (itemKey == ItemAgentTierRoutingBadges || itemKey == ItemAgentTierRoutingTierBadges) && scope != ScopeGlobal {
		return fmt.Errorf("%s is stored in global scope only", itemKey)
	}
	path, err := r.StructuredScopePath(scope)
	if err != nil {
		return err
	}
	if scope == ScopeRepo && check != nil {
		return errRepoPrecondition
	}
	if !configFileExists(path) {
		if check != nil {
			return check(Config{})
		}
		return nil
	}
	if scope == ScopeRepo {
		err = updateRepoConfigFile(path, func(_ map[string]string, structured map[string]json.RawMessage) error {
			if _, exists := structured[itemKey]; !exists {
				return errConfigUnchanged
			}
			delete(structured, itemKey)
			return nil
		})
	} else {
		_, err = updateConfigFile(path, func(cfg *Config) error {
			if check != nil {
				if err := check(*cfg); err != nil {
					return err
				}
			}
			syncBadges := itemKey == ItemAgentTierRouting && scope == ScopeGlobal
			_, hasBadges := cfg.StructuredOverrides[ItemAgentTierRoutingBadges]
			_, hasTierBadges := cfg.StructuredOverrides[ItemAgentTierRoutingTierBadges]
			if _, exists := cfg.StructuredOverrides[itemKey]; !exists && !(syncBadges && (hasBadges || hasTierBadges)) {
				return errConfigUnchanged
			}
			prior := cfg.StructuredOverrides[itemKey]
			delete(cfg.StructuredOverrides, itemKey)
			if syncBadges {
				if err := GuardCompanionWorkRouting(cfg, prior, nil); err != nil {
					return err
				}
				SyncTierRoutingBadges(cfg.StructuredOverrides, prior, nil)
			}
			return nil
		})
	}
	if errors.Is(err, errConfigUnchanged) {
		return nil
	}
	return err
}
