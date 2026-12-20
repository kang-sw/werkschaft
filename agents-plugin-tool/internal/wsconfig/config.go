package wsconfig

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const schemaVersion = 1

type Options struct {
	// Env is the process environment for clone-identity Git resolution.
	// Nil uses the current process environment, as wsstate.Options.Env does.
	Env       []string
	CacheHome string
	// ConfigHome overrides the global config directory. Resolution order:
	// ConfigHome → $WS_CONFIG_HOME → ~/.ws/config.json (note: ~/.ws, not ~/.cache).
	// Mirrors the CacheHome test-seam shape so tests can use Options{ConfigHome: t.TempDir()}.
	ConfigHome string
	// RepoRoot anchors the committed repo scope: when non-empty the resolver
	// reads <RepoRoot>/.ws-workflow/config.json (see RepoPath). It is the caller's
	// canonical Git worktree root — the same root the session key resolves to, so
	// each worktree reads its own checked-out copy of the committed file. Empty
	// means "no repo scope for this resolver"; an absent repo layer is never
	// an error. ProjectRoot can still anchor the project layer independently.
	RepoRoot string
	// ProjectRoot anchors the per-clone, machine-local project scope
	// (<CacheRoot>/proj/<rootID>/config.json), independently of the repo layer.
	// Empty uses RepoRoot; with neither anchor, the project layer is absent.
	ProjectRoot string
}

type Config struct {
	SchemaVersion int          `json:"schema_version"`
	Agents        AgentsConfig `json:"agents"`
	// Overrides is a generic key→value overlay for scope-aware config items.
	// Keys are item identifiers; values are string-encoded config values.
	// The field is additive: existing configs without it parse with a nil map.
	Overrides map[string]string `json:"overrides,omitempty"`
	// StructuredOverrides holds JSON-object values (a worktree profile) keyed by
	// the full item key, mirroring Overrides. It is a separate top-level member,
	// never an object inside Overrides: an older ws decodes Overrides as
	// map[string]string and fails the whole resolution on an object there, while
	// its json.Unmarshal ignores this unknown member. The member name is a
	// committed on-disk format downstream repositories carry; do not rename it.
	StructuredOverrides map[string]json.RawMessage `json:"structured_overrides,omitempty"`
	// LegacyCopy marks a clone file copied from <CacheRoot>/config.json.
	// Only new binaries read clone files (T0).
	LegacyCopy *LegacyCopy `json:"legacy_copy,omitempty"`
}

// LegacyCopy records provenance of a copy from the former shared project file.
type LegacyCopy struct {
	Source   string `json:"source"`
	CopiedAt string `json:"copied_at"`
}

type AgentsConfig struct {
	Tiers        map[string]AgentTier            `json:"tiers,omitempty"`
	ModelAliases map[string]map[string]AgentTier `json:"model_aliases,omitempty"`
}

type ScopePaths struct {
	Project string `json:"project"`
	Repo    string `json:"repo,omitempty"`
	Global  string `json:"global"`
}

type View struct {
	Paths  *ScopePaths `json:"paths,omitempty"`
	Path   string      `json:"path"`
	Config Config      `json:"config"`
	// ResolvedOverrides carries each scoped config item's value and the scope it
	// resolved from. Populated by ScopedShow; nil when populated by plain Show.
	ResolvedOverrides []ScopedItem `json:"resolved_overrides,omitempty"`
	// RepoScope describes the committed repo-scope file the view resolved
	// against. Populated by ScopedShow; nil when populated by plain Show.
	RepoScope *RepoScopeInfo `json:"repo_scope,omitempty"`
}

// ScopedItem pairs an item key with its resolved value and source scope for
// human-readable and JSON show output.
type ScopedItem struct {
	StructuredValue json.RawMessage `json:"structured_value,omitempty"`
	Key             string          `json:"key"`
	Value           string          `json:"value"`
	Scope           Scope           `json:"scope"`
	// RepoScope reports whether the committed repo scope can supply this key
	// (see RepoScoped).
	RepoScope bool `json:"repo_scope"`
}

// WerkDefaultProvider is used when a saved werk tier omits its provider.
const WerkDefaultProvider = "openrouter"

// WerkOpenAIProvider identifies the OpenAI backend provider for werk tiers.
const WerkOpenAIProvider = "openai"

type AgentTier struct {
	Provider string `json:"provider,omitempty"`
	Backend  string `json:"backend,omitempty"`
	Model    string `json:"model,omitempty"`
	Effort   string `json:"effort,omitempty"`
}

// Load returns a shared immutable project snapshot. Callers must not edit its maps.
func Load(opts Options) (Config, error) {
	path, err := projectConfigFile(opts)
	if errors.Is(err, ErrNoProjectAnchor) {
		return builtinSnapshot(), nil
	}
	if err != nil {
		return Config{}, err
	}
	snap, err := configSnapshot(path)
	if err != nil {
		return Config{}, fmt.Errorf("read project ws config %s: %w", path, err)
	}
	snap.effectiveOnce.Do(func() {
		snap.effective = effectiveAgentConfig(snap.cfg)
		snap.effective.Overrides = snap.cfg.Overrides
		snap.effective.StructuredOverrides = snap.cfg.StructuredOverrides
		snap.effective.LegacyCopy = snap.cfg.LegacyCopy
	})
	return snap.effective, nil
}

// loadProjectConfig reads only the persisted project layer. Unlike Load, it
// does not add builtin aliases: callers that combine project and global layers
// must distinguish an absent leaf from a builtin fallback.
func loadProjectConfig(opts Options) (Config, error) {
	path, err := projectConfigFile(opts)
	if errors.Is(err, ErrNoProjectAnchor) {
		return Config{}, nil
	}
	if err != nil {
		return Config{}, err
	}
	return loadConfigView(path, "project")
}

// loadConfigFile provides a private mutable copy for editing/inspection callers.
func loadConfigFile(path, scope string) (Config, error) {
	cfg, err := loadConfigView(path, scope)
	return cloneConfig(cfg), err
}

func loadConfigView(path, scope string) (Config, error) {
	snap, err := configSnapshot(path)
	if err != nil {
		return Config{}, fmt.Errorf("read %s ws config %s: %w", scope, path, err)
	}
	return snap.cfg, nil
}

// effectiveAgentConfig overlays sparse config layers onto builtin tier aliases.
// Later layers win per tier/harness leaf, rather than replacing a whole tier map.
func effectiveAgentConfig(layers ...Config) Config {
	cfg := Config{
		SchemaVersion: schemaVersion,
		Agents: AgentsConfig{
			Tiers:        map[string]AgentTier{},
			ModelAliases: map[string]map[string]AgentTier{},
		},
	}
	for _, layer := range layers {
		layer = cloneConfig(layer) // normalization belongs to the new revision only
		normalizeLegacyTierKeys(layer.Agents.Tiers, layer.Agents.ModelAliases)
		mergeAgentConfig(&cfg, layer)
	}
	explicitTiers := make(map[string]bool, len(cfg.Agents.Tiers))
	for tier := range cfg.Agents.Tiers {
		explicitTiers[tier] = true
	}
	applyDefaultTiers(cfg.Agents.Tiers)

	// Legacy configurations that define a tier but no aliases expect that tier
	// to seed every alias. Once a layer defines any alias leaf, however, missing
	// siblings are builtin leaves, not implicit copies of that layer's default
	// tier: this preserves sparse project/global leaf overlays.
	aliasTiers := defaultConfig().Agents.Tiers
	for tier, mapping := range cfg.Agents.Tiers {
		if explicitTiers[tier] || len(cfg.Agents.ModelAliases[tier]) == 0 {
			aliasTiers[tier] = mapping
		}
	}
	storedAliases := cfg.Agents.ModelAliases
	// Stored own-bucket leaves that predate the write-time slot-backend rule
	// read back healed. Leaves seeded from the legacy tiers map are not stored
	// own-bucket values and keep their backend (see normalizeOwnSlot).
	for _, byHarness := range storedAliases {
		for key, mapping := range byHarness {
			byHarness[key] = normalizeOwnSlot(key, mapping)
		}
	}
	cfg.Agents.ModelAliases = defaultModelAliases(aliasTiers)
	mergeAgentConfig(&cfg, Config{Agents: AgentsConfig{ModelAliases: storedAliases}})
	for _, aliases := range cfg.Agents.ModelAliases {
		if mapping, ok := aliases["werk"]; ok && mapping.Provider == "" {
			mapping.Provider = WerkDefaultProvider
			aliases["werk"] = mapping
		}
	}
	return cfg
}

func mergeAgentConfig(dst *Config, src Config) {
	for tier, mapping := range src.Agents.Tiers {
		dst.Agents.Tiers[tier] = mapping
	}
	for tier, byHarness := range src.Agents.ModelAliases {
		if dst.Agents.ModelAliases[tier] == nil {
			dst.Agents.ModelAliases[tier] = map[string]AgentTier{}
		}
		for harness, mapping := range byHarness {
			dst.Agents.ModelAliases[tier][harness] = mapping
		}
	}
}

// LoadAgentTierConfig returns effective AgentTier values after applying the
// builtin < global < project leaf overlay. It intentionally leaves Overrides
// alone: scalar overrides remain the Resolver's responsibility.
// The returned maps belong to an immutable revision and must not be edited.
func LoadAgentTierConfig(opts Options) (Config, error) {
	return mergedAgentSnapshot(opts)
}

// normalizeLegacyTierKeys migrates persisted light/core/deep map keys to their
// capability equivalents (small/medium/large) in-memory. Capability key wins on
// collision; legacy key is dropped. Operates on both Tiers and ModelAliases.
func normalizeLegacyTierKeys(tiers map[string]AgentTier, aliases map[string]map[string]AgentTier) {
	// Normalize Tiers map.
	for legacyKey, val := range tiers {
		capKey := normalizedTier(legacyKey)
		if capKey == "" || capKey == legacyKey {
			// Already a capability key or unrecognized — skip.
			continue
		}
		if _, exists := tiers[capKey]; !exists {
			tiers[capKey] = val
		}
		// Capability key wins; drop the legacy duplicate.
		delete(tiers, legacyKey)
	}
	if aliases == nil {
		return
	}
	// Normalize ModelAliases outer (alias) key.
	for legacyKey, byHarness := range aliases {
		capKey := normalizedTier(legacyKey)
		if capKey == "" || capKey == legacyKey {
			continue
		}
		if _, exists := aliases[capKey]; !exists {
			aliases[capKey] = byHarness
		}
		delete(aliases, legacyKey)
	}
}

// presentationAgentConfig keeps the legacy Tiers view aligned with an explicit
// default alias without making that compatibility view part of read precedence.
func presentationAgentConfig(cfg Config) Config {
	cfg = cloneConfig(cfg)
	for tier, aliases := range cfg.Agents.ModelAliases {
		if mapping, ok := aliases["default"]; ok {
			cfg.Agents.Tiers[tier] = mapping
		}
	}
	return cfg
}

func SetAgentsTier(opts Options, tier, backend, model string, effortValues ...string) (Config, error) {
	return SetAgentsTierForHarness(opts, tier, backend, model, "", effortValues...)
}

// SetAgentsTierForHarness writes one tier/harness leaf to project scope.
func SetAgentsTierForHarness(opts Options, tier, backend, model, harness string, effortValues ...string) (Config, error) {
	cfg, err := setAgentsTierForHarness(opts, false, tier, backend, model, harness, "", effortValues...)
	if err != nil {
		return Config{}, err
	}
	return presentationAgentConfig(effectiveAgentConfig(cfg)), nil
}

// SetGlobalAgentsTierForHarness writes one tier/harness leaf to the cross-project
// global config. It stays separate from the resolver because AgentTier is a
// structured value, not a resolver override string.
func SetGlobalAgentsTierForHarness(opts Options, tier, backend, model, harness string, effortValues ...string) (Config, error) {
	cfg, err := setAgentsTierForHarness(opts, true, tier, backend, model, harness, "", effortValues...)
	if err != nil {
		return Config{}, err
	}
	return presentationAgentConfig(effectiveAgentConfig(cfg)), nil
}

// UnsetAgentsTierForHarness removes one persisted project-scope tier/harness leaf.
func UnsetAgentsTierForHarness(opts Options, tier, harness string) (Config, bool, error) {
	return unsetAgentsTierForHarness(opts, false, tier, harness)
}

// UnsetGlobalAgentsTierForHarness removes one persisted global tier/harness leaf.
func UnsetGlobalAgentsTierForHarness(opts Options, tier, harness string) (Config, bool, error) {
	return unsetAgentsTierForHarness(opts, true, tier, harness)
}

func unsetAgentsTierForHarness(opts Options, global bool, tier, harness string) (Config, bool, error) {
	tier = normalizedTier(tier)
	if tier == "" {
		return Config{}, false, fmt.Errorf("tier must be small, medium, large, or xlarge")
	}
	key, err := aliasTargetKey(harness)
	if err != nil {
		return Config{}, false, err
	}

	path, err := agentsConfigPath(opts, global)
	if err != nil {
		return Config{}, false, err
	}
	// An absent file has no leaf to remove; return before locking so the no-op
	// creates no directory or lock file.
	if !configFileExists(path) {
		return presentationAgentConfig(effectiveAgentConfig(Config{})), false, nil
	}
	removed := false
	stored, err := updateConfigFile(path, func(cfg *Config) error {
		normalizeLegacyTierKeys(cfg.Agents.Tiers, cfg.Agents.ModelAliases)
		byHarness := cfg.Agents.ModelAliases[tier]
		if _, removed = byHarness[key]; !removed {
			return errConfigUnchanged
		}
		delete(byHarness, key)
		if len(byHarness) == 0 {
			delete(cfg.Agents.ModelAliases, tier)
		}
		return nil
	})
	if err != nil {
		return Config{}, false, err
	}
	return presentationAgentConfig(effectiveAgentConfig(stored)), removed, nil
}

// HasProjectAgentsTierLeaf reports whether the exact tier/harness leaf is
// persisted in the project config, without counting resolver fallbacks.
func HasProjectAgentsTierLeaf(opts Options, tier, harness string) (bool, error) {
	tier = normalizedTier(tier)
	if tier == "" {
		return false, fmt.Errorf("tier must be small, medium, large, or xlarge")
	}
	key, err := aliasTargetKey(harness)
	if err != nil {
		return false, err
	}
	stored, err := loadProjectConfig(opts)
	if err != nil {
		return false, err
	}
	stored = cloneConfig(stored)
	normalizeLegacyTierKeys(stored.Agents.Tiers, stored.Agents.ModelAliases)
	_, exists := stored.Agents.ModelAliases[tier][key]
	return exists, nil
}

// SetAgentTierValue is the shared structured tier writer for MCP and the dashboard.
func SetAgentTierValue(opts Options, global bool, tier, harness string, value AgentTier) (Config, error) {
	cfg, err := setAgentsTierForHarness(opts, global, tier, value.Backend, value.Model, harness, value.Provider, value.Effort)
	if err != nil {
		return Config{}, err
	}
	return presentationAgentConfig(effectiveAgentConfig(cfg)), nil
}

// seededLeafForTier returns the leaf a tier write seeds a new mapping from:
// the effective alias leaf for key, falling back to the legacy tiers seed
// when that leaf names no backend or model (pi-rpc never takes the fallback,
// matching the historic writer). The second result reports a tiers fallback.
func seededLeafForTier(effective Config, tier, key string) (AgentTier, bool) {
	existing := effective.Agents.ModelAliases[tier][key]
	if key != "pi-rpc" && strings.TrimSpace(existing.Backend) == "" && strings.TrimSpace(existing.Model) == "" {
		if fallback, ok := effective.Agents.Tiers[tier]; ok {
			return fallback, true
		}
	}
	return existing, false
}

// leafEdit is a normalized agents.tier leaf input shared by the single-leaf
// writer and the atomic harness-tier writer. backend is the already-resolved
// slot backend (see resolveSlotBackend). Field presence survives in the has*
// flags and applyProvider: an absent provider preserves the slot's provider,
// while present-but-empty stores the empty/default representation.
type leafEdit struct {
	backend       string
	hasBackend    bool // a non-empty backend input was supplied
	model         string
	hasModel      bool // a non-empty model input was supplied
	effort        string
	hasEffort     bool // an effort field was supplied ("" / "none" clear it)
	provider      string
	applyProvider bool
}

// mapping applies the shared agents.tier leaf-writer field rules for key:
// the mapping is seeded from existing only when neither backend nor model
// input is present, present backend/model replace the seed, a mismatched
// seeded backend heals to the slot's own harness, effort is cleared unless
// an effort value was supplied, and the provider is stored only when
// applyProvider says the caller supplied (or must preserve) one.
func (e leafEdit) mapping(existing AgentTier, key string) AgentTier {
	mapping := AgentTier{}
	if !e.hasBackend && !e.hasModel {
		mapping = existing
	}
	if e.backend != "" {
		mapping.Backend = e.backend
	}
	if e.model != "" {
		mapping.Model = e.model
	}
	if mapping.Backend != "" && !slotBackendMatches(key, mapping.Backend) {
		// An effort-only edit copied a legacy seed that names another
		// harness; the slot runs on its own harness, so store that.
		mapping.Backend, _ = resolveSlotBackend(key, "", mapping.Model)
	}
	if e.hasEffort {
		mapping.Effort = e.effort
	} else {
		mapping.Effort = ""
	}
	if e.applyProvider {
		mapping.Provider = e.provider
	}
	return mapping
}

func setAgentsTierForHarness(opts Options, global bool, tier, backend, model, harness, provider string, effortValues ...string) (Config, error) {
	tier = normalizedTier(tier)
	if tier == "" {
		return Config{}, fmt.Errorf("tier must be small, medium, large, or xlarge")
	}
	backend = strings.TrimSpace(backend)
	model = strings.TrimSpace(model)
	hasBackendInput := backend != ""
	hasModelInput := model != ""
	effort, hasEffort, err := normalizeOptionalEffort(effortValues...)
	if err != nil {
		return Config{}, err
	}
	key, err := aliasTargetKey(harness)
	if err != nil {
		return Config{}, err
	}
	backend, err = resolveSlotBackend(key, backend, model)
	if err != nil {
		return Config{}, err
	}
	provider = strings.ToLower(strings.TrimSpace(provider))
	if err := ValidateTierProvider(key, provider); err != nil {
		return Config{}, err
	}
	path, err := agentsConfigPath(opts, global)
	if err != nil {
		return Config{}, err
	}
	return updateConfigFile(path, func(stored *Config) error {
		normalizeLegacyTierKeys(stored.Agents.Tiers, stored.Agents.ModelAliases)
		effective := effectiveAgentConfig(*stored)
		if stored.Agents.Tiers == nil {
			stored.Agents.Tiers = map[string]AgentTier{}
		}
		if stored.Agents.ModelAliases == nil {
			stored.Agents.ModelAliases = map[string]map[string]AgentTier{}
		}
		if stored.Agents.ModelAliases[tier] == nil {
			stored.Agents.ModelAliases[tier] = map[string]AgentTier{}
		}
		existing, _ := seededLeafForTier(effective, tier, key)
		mapping := leafEdit{
			backend: backend, hasBackend: hasBackendInput,
			model: model, hasModel: hasModelInput,
			effort: effort, hasEffort: hasEffort,
			provider: provider, applyProvider: provider != "",
		}.mapping(existing, key)
		stored.Agents.ModelAliases[tier][key] = mapping
		return nil
	})
}

func ResolveAgent(opts Options, tier, backend, model string) (string, string, error) {
	return ResolveAgentForHarness(opts, tier, backend, model, "")
}

func ResolveAgentForHarness(opts Options, tier, backend, model, harness string) (string, string, error) {
	backend, model, _, err := ResolveAgentForHarnessConfig(opts, tier, backend, model, harness)
	return backend, model, err
}

func ResolveAgentForHarnessConfig(opts Options, tier, backend, model, harness string) (string, string, string, error) {
	tier = normalizedTier(tier)
	// Only backend is an explicit argument. The caller harness can come from stored context.
	backend = DirectTierHarness(strings.TrimSpace(backend))
	model = strings.TrimSpace(model)
	policy := LoadHarnessPolicy(opts)
	if err := checkConfigHarnessPolicy(policy, backend, true); err != nil {
		return "", "", "", err
	}
	if err := checkConfigHarnessPolicy(policy, harness, false); err != nil {
		return "", "", "", err
	}
	if alias := ModelAlias(model); alias != "" {
		tier = alias
		model = ""
	}
	if tier == "" {
		tier = "medium"
	}
	if model != "" {
		if backend == "" {
			backend = InferBackend(model)
		}
		if backend == "" {
			backend = "codex"
		}
		if err := checkConfigHarnessPolicy(policy, backend, true); err != nil {
			return "", "", "", err
		}
		return backend, model, "", nil
	}
	cfg, err := LoadAgentTierConfig(opts)
	if err != nil {
		return "", "", "", err
	}
	effort := ""
	mapping, source, ok, merr := resolveAliasMappingPolicy(cfg, tier, backend, harness, policy)
	if merr != nil {
		return "", "", "", merr
	}
	if ok {
		if useAliasMappingForBackend(backend, mapping) {
			if model == "" {
				model = strings.TrimSpace(mapping.Model)
			}
			if backend == "" {
				if own, ok := ownSlotBackend(harness, source); ok {
					backend = own
				} else {
					backend = strings.TrimSpace(mapping.Backend)
				}
			}
			if backend == "" {
				if source == "pi-rpc" {
					backend = "pi-rpc"
				} else {
					backend = InferBackend(model)
				}
			}
			effort = strings.TrimSpace(mapping.Effort)
		}
	}
	if backend == "" {
		backend = "codex"
	}
	if err := checkConfigHarnessPolicy(policy, backend, false); err != nil {
		return "", "", "", err
	}
	return backend, model, effort, nil
}

// ResolveAgentTierForHarness resolves a fixed tier's {backend, model, effort}
// under a given harness, applying the same alias-resolution fallback chain
// ResolveAgentForHarnessConfig uses, and reports which aliasResolutionKeys
// bucket answered (resolvedFrom) so a caller can distinguish a harness-local
// hit from a cross-harness fallback without re-deriving the chain itself.
// Unlike ResolveAgentForHarnessConfig (which silently coerces an
// empty/unrecognized tier to "medium" for its existing callers), this
// function rejects an unknown tier outright.
func ResolveAgentTierForHarness(opts Options, tier, harness string) (backend, model, effort, resolvedFrom string, err error) {
	normalized := normalizedTier(tier)
	if normalized == "" {
		return "", "", "", "", fmt.Errorf("tier must be small, medium, large, or xlarge; got %q", tier)
	}
	policy := LoadHarnessPolicy(opts)
	if err := checkConfigHarnessPolicy(policy, harness, false); err != nil {
		return "", "", "", "", err
	}
	cfg, err := LoadAgentTierConfig(opts)
	if err != nil {
		return "", "", "", "", err
	}
	mapping, source, ok, merr := resolveAliasMappingPolicy(cfg, normalized, "", harness, policy)
	if merr != nil {
		return "", "", "", "", merr
	}
	if !ok {
		return "", "", "", "", fmt.Errorf("no configuration found for tier %q", normalized)
	}
	backend = strings.TrimSpace(mapping.Backend)
	model = strings.TrimSpace(mapping.Model)
	effort = strings.TrimSpace(mapping.Effort)
	if own, ok := ownSlotBackend(harness, source); ok {
		backend = own
	}
	if backend == "" {
		if source == "pi-rpc" {
			backend = "pi-rpc"
		} else {
			backend = InferBackend(model)
		}
	}
	if err := checkConfigHarnessPolicy(policy, backend, false); err != nil {
		return "", "", "", "", err
	}
	return backend, model, effort, source, nil
}

// ValidateTierProvider checks the explicitly configured provider against the
// providers this version can launch for that harness.
func ValidateTierProvider(harness, provider string) error {
	if provider == "" {
		return nil
	}
	if normalizedHarness(harness) != "werk" {
		return fmt.Errorf("provider is available only for werk tiers")
	}
	if provider != WerkDefaultProvider && provider != "openai" && !IsLocalWerkProvider(provider) {
		return fmt.Errorf("unsupported werk provider %q; use %s, openai or a configured local/<name>", provider, WerkDefaultProvider)
	}
	return nil
}

// HarnessTiers is the tiers harness's own bucket sets (a model given), by
// tier, after the builtin < global < project overlay, with no fallback to
// another harness's bucket: a tier the bucket leaves unset is absent.
func HarnessTiers(opts Options, harness string) (map[string]AgentTier, error) {
	cfg, err := LoadAgentTierConfig(opts)
	if err != nil {
		return nil, err
	}
	key := normalizedHarness(harness)
	tiers := map[string]AgentTier{}
	for tier, byHarness := range cfg.Agents.ModelAliases {
		mapping, ok := byHarness[key]
		if !ok || strings.TrimSpace(mapping.Model) == "" {
			continue
		}
		mapping.Backend = strings.TrimSpace(mapping.Backend)
		mapping.Model = strings.TrimSpace(mapping.Model)
		mapping.Effort = strings.TrimSpace(mapping.Effort)
		if key == "werk" {
			if err := ValidateTierProvider(key, mapping.Provider); err != nil {
				return nil, fmt.Errorf("tier %s.%s: %w", key, tier, err)
			}
		}
		tiers[tier] = mapping
	}
	return tiers, nil
}

// ParseTierAliases reads an agent.tier_aliases value: whitespace-separated
// name=<harness>.<tier> pairs. The result maps each lower-cased name to its
// "<harness>.<tier>" target with the harness lower-cased and the tier folded
// through NormalizedTier. A pair without "=", without a "." in its target,
// naming an unknown tier, a name that itself contains ".", or a name that
// is a tier spelling (a bare tier would shadow it) is an error.
func ParseTierAliases(raw string) (map[string]string, error) {
	aliases := map[string]string{}
	for _, pair := range strings.Fields(raw) {
		name, target, ok := strings.Cut(pair, "=")
		name = strings.ToLower(strings.TrimSpace(name))
		harness, tier, dotted := strings.Cut(strings.TrimSpace(target), ".")
		harness = strings.ToLower(strings.TrimSpace(harness))
		tier = NormalizedTier(tier)
		switch {
		case !ok || name == "" || strings.Contains(name, "."):
			return nil, fmt.Errorf("%s: %q is not name=<harness>.<tier>", ItemAgentTierAliases, pair)
		case NormalizedTier(name) != "":
			return nil, fmt.Errorf("%s: alias %q is a tier name, which a bare tier would shadow; pick another name", ItemAgentTierAliases, name)
		case !dotted || harness == "" || tier == "":
			return nil, fmt.Errorf("%s: %q target must be <harness>.<tier> with tier small, medium, large or xlarge", ItemAgentTierAliases, pair)
		}
		aliases[name] = harness + "." + tier
	}
	return aliases, nil
}

func ModelAlias(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "small", "light":
		return "small"
	case "medium", "core":
		return "medium"
	case "large", "deep":
		return "large"
	case "xlarge":
		return "xlarge"
	default:
		return ""
	}
}

func InferBackend(model string) string {
	value := strings.ToLower(strings.TrimSpace(model))
	switch {
	case value == "":
		return ""
	case strings.HasPrefix(value, "gpt-") || strings.Contains(value, "codex"):
		return "codex"
	case strings.Contains(value, "haiku") || strings.Contains(value, "sonnet") ||
		strings.Contains(value, "opus") || strings.Contains(value, "claude"):
		return "claude"
	default:
		return ""
	}
}

func defaultConfig() Config {
	tiers := map[string]AgentTier{}
	applyDefaultTiers(tiers)
	return Config{
		SchemaVersion: schemaVersion,
		Agents: AgentsConfig{
			Tiers:        tiers,
			ModelAliases: defaultModelAliases(tiers),
		},
	}
}

func applyDefaultTiers(tiers map[string]AgentTier) {
	defaults := map[string]AgentTier{
		"small":  {Backend: "codex", Model: "gpt-5.6-luna", Effort: "high"},
		"medium": {Backend: "codex", Model: "gpt-6.1-terra", Effort: "high"},
		"large":  {Backend: "codex", Model: "gpt-6.2-sol", Effort: "high"},
		"xlarge": {Backend: "codex", Model: "gpt-6.2-sol", Effort: "xhigh"},
	}
	for tier, mapping := range defaults {
		if _, ok := tiers[tier]; !ok {
			tiers[tier] = mapping
		}
	}
}

func applyDefaultModelAliases(tiers map[string]AgentTier, aliases map[string]map[string]AgentTier) {
	defaults := defaultModelAliases(tiers)
	for alias, byHarness := range defaults {
		if aliases[alias] == nil {
			aliases[alias] = map[string]AgentTier{}
		}
		for harness, mapping := range byHarness {
			if _, ok := aliases[alias][harness]; !ok {
				aliases[alias][harness] = mapping
			}
		}
	}
}

func defaultModelAliases(tiers map[string]AgentTier) map[string]map[string]AgentTier {
	return map[string]map[string]AgentTier{
		"small": {
			"default": tierOrDefault(tiers, "small", AgentTier{Backend: "codex", Model: "gpt-5.6-luna", Effort: "high"}),
			"codex":   tierOrDefault(tiers, "small", AgentTier{Backend: "codex", Model: "gpt-5.6-luna", Effort: "high"}),
			"claude":  {Backend: "claude", Model: "haiku", Effort: "high"},
			"agy":     {Backend: "agy", Model: "gemini-4-hydrogen", Effort: "medium"},
		},
		"medium": {
			"default": tierOrDefault(tiers, "medium", AgentTier{Backend: "codex", Model: "gpt-6.1-terra", Effort: "high"}),
			"codex":   tierOrDefault(tiers, "medium", AgentTier{Backend: "codex", Model: "gpt-6.1-terra", Effort: "high"}),
			"claude":  {Backend: "claude", Model: "sonnet", Effort: "medium"},
			"agy":     {Backend: "agy", Model: "gemini-4-hydrogen", Effort: "high"},
		},
		"large": {
			"default": tierOrDefault(tiers, "large", AgentTier{Backend: "codex", Model: "gpt-6.2-sol", Effort: "high"}),
			"codex":   tierOrDefault(tiers, "large", AgentTier{Backend: "codex", Model: "gpt-6.2-sol", Effort: "high"}),
			"claude":  {Backend: "claude", Model: "sonnet", Effort: "high"},
			"agy":     {Backend: "agy", Model: "gemini-4-neon", Effort: "high"},
		},
		"xlarge": {
			"default": tierOrDefault(tiers, "xlarge", AgentTier{Backend: "codex", Model: "gpt-6.2-sol", Effort: "xhigh"}),
			"codex":   tierOrDefault(tiers, "xlarge", AgentTier{Backend: "codex", Model: "gpt-6.2-sol", Effort: "xhigh"}),
			"claude":  {Backend: "claude", Model: "opus", Effort: "high"},
			"agy":     {Backend: "agy", Model: "gemini-4-neon", Effort: "xhigh"},
		},
	}
}

func tierOrDefault(tiers map[string]AgentTier, tier string, fallback AgentTier) AgentTier {
	if mapping, ok := tiers[tier]; ok {
		return mapping
	}
	return fallback
}

func resolveAliasMapping(cfg Config, alias, backend, harness string) (AgentTier, string, bool) {
	mapping, source, ok, _ := resolveAliasMappingPolicy(cfg, alias, backend, harness, HarnessPolicy{})
	return mapping, source, ok
}

// policyConcreteHarness names the runtime harness a disable check applies to.
// Fresh explicit pi arguments expand to pi-rpc at their call boundary;
// stored legacy pi redirects run on werk.
func policyConcreteHarness(harness string, explicit bool) string {
	name := strings.ToLower(strings.TrimSpace(harness))
	if name == "" {
		return ""
	}
	if key := normalizedHarness(name); key != "" {
		if key == "pi" {
			if explicit {
				return "pi-rpc"
			}
			return "werk"
		}
		return key
	}
	return name
}

func checkConfigHarnessPolicy(policy HarnessPolicy, harness string, explicit bool) error {
	concrete := policyConcreteHarness(harness, explicit)
	if concrete == "" {
		return nil
	}
	return policy.Check(concrete)
}

func aliasMappingTarget(harness, source string, mapping AgentTier) string {
	if own, ok := ownSlotBackend(harness, source); ok {
		return policyConcreteHarness(own, true)
	}
	if backend := strings.TrimSpace(mapping.Backend); backend != "" {
		return policyConcreteHarness(backend, false)
	}
	if source == "pi-rpc" {
		return "pi-rpc"
	}
	return policyConcreteHarness(InferBackend(mapping.Model), false)
}

func resolveAliasMappingPolicy(cfg Config, alias, backend, harness string, policy HarnessPolicy) (AgentTier, string, bool, error) {
	value := alias
	alias = ModelAlias(value)
	if alias == "" {
		alias = normalizedTier(value)
	}
	if alias == "" {
		return AgentTier{}, "", false, nil
	}
	var disabledErr error
	byHarness := cfg.Agents.ModelAliases[alias]
	for _, key := range aliasResolutionKeys(backend, harness) {
		if key != "default" && key != "tiers" {
			if err := checkConfigHarnessPolicy(policy, key, false); err != nil {
				if errors.Is(err, ErrDisabledHarness) {
					if disabledErr == nil {
						disabledErr = err
					}
					continue
				}
				return AgentTier{}, "", false, err
			}
		}
		mapping, ok := byHarness[key]
		if !ok {
			continue
		}
		if err := checkConfigHarnessPolicy(policy, aliasMappingTarget(harness, key, mapping), true); err != nil {
			if errors.Is(err, ErrDisabledHarness) {
				if disabledErr == nil {
					disabledErr = err
				}
				continue
			}
			return AgentTier{}, "", false, err
		}
		return mapping, key, true, nil
	}
	if mapping, ok := cfg.Agents.Tiers[alias]; ok {
		if err := checkConfigHarnessPolicy(policy, aliasMappingTarget(harness, "tiers", mapping), true); err != nil {
			if errors.Is(err, ErrDisabledHarness) {
				if disabledErr == nil {
					disabledErr = err
				}
			} else {
				return AgentTier{}, "", false, err
			}
		} else {
			return mapping, "tiers", true, nil
		}
	}
	if disabledErr != nil {
		return AgentTier{}, "", false, disabledErr
	}
	return AgentTier{}, "", false, nil
}

func aliasResolutionKeys(backend, harness string) []string {
	keys := []string{}
	if key := normalizedHarness(backend); key != "" {
		keys = append(keys, key)
	}
	if key := normalizedHarness(harness); key != "" {
		keys = append(keys, key)
	}
	keys = append(keys, "default", "codex")
	seen := map[string]bool{}
	result := []string{}
	for _, key := range keys {
		if !seen[key] {
			seen[key] = true
			result = append(result, key)
		}
	}
	return result
}

func normalizedHarness(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "codex":
		return "codex"
	case "claude":
		return "claude"
	case "pi":
		return "pi"
	case "pi-rpc":
		return "pi-rpc"
	case "agy":
		return "agy"
	case "werk":
		return "werk"
	default:
		return ""
	}
}

// NormalizeBuiltinHarness returns the canonical identity of exactly the
// five current built-in harnesses (claude, codex, agy, werk, pi-rpc),
// applying the same casing/whitespace normalization as normalizedHarness.
// Extensions, the retired pi alias, "default", and empty identity are not
// built-ins and report false. Disabled or unavailable built-ins still
// normalize: identity is about editability here, not launchability.
func NormalizeBuiltinHarness(harness string) (string, bool) {
	switch key := normalizedHarness(harness); key {
	case "claude", "codex", "agy", "werk", "pi-rpc":
		return key, true
	default:
		return "", false
	}
}

func aliasTargetKey(harness string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(harness))
	if value == "" || value == "default" {
		return "default", nil
	}
	if key := normalizedHarness(value); key != "" {
		return key, nil
	}
	return "", fmt.Errorf("harness must be codex, claude, pi, pi-rpc, agy, werk, or default")
}

func normalizeOptionalEffort(values ...string) (string, bool, error) {
	if len(values) == 0 {
		return "", false, nil
	}
	value := strings.ToLower(strings.TrimSpace(values[0]))
	if value == "" || value == "none" {
		return "", true, nil
	}
	return value, true, nil
}

func useAliasMappingForBackend(explicitBackend string, mapping AgentTier) bool {
	explicitKey := normalizedHarness(explicitBackend)
	if explicitKey == "" {
		return true
	}
	mappingKey := normalizedHarness(mapping.Backend)
	if mappingKey != "" {
		return mappingKey == explicitKey
	}
	inferredKey := normalizedHarness(InferBackend(mapping.Model))
	if inferredKey == "" {
		return true
	}
	return inferredKey == explicitKey
}

// errConfigUnchanged is returned by an updateConfigFile mutate func to report
// that it changed nothing: the helper then skips the write and returns the
// config as read, with a nil error.
var errConfigUnchanged = errors.New("ws config unchanged")

// updateConfigFile is the single writer for project and global config files.
// It holds the sibling <path>.lock flock across read, mutate, and write, so
// every writer of one file (agents.tier and resolver overrides, in this process
// or another ws-mcp process) serializes against every other; readers stay
// unlocked and see the old or the new file via the temp-write + rename, never a
// torn one. It stamps schema_version on every write and returns the committed
// Config. A missing file reads as Config{}; callers whose no-op must not create
// the directory or lock file check for the file before calling.
func updateConfigFile(path string, mutate func(*Config) error) (Config, error) {
	return updateConfigFileBeforeReplace(path, mutate, nil)
}

func updateConfigFileBeforeReplace(path string, mutate func(*Config) error, beforeReplace func() error) (Config, error) {
	var cfg Config
	// The lock is a sibling file so it survives the atomic rename of the config.
	err := rewriteLocked(path, path+".lock", func(raw []byte, exists bool) ([]byte, error) {
		if exists {
			if jerr := json.Unmarshal(raw, &cfg); jerr != nil {
				return nil, fmt.Errorf("parse config for update: %w", jerr)
			}
		}
		if err := mutate(&cfg); err != nil {
			return nil, err
		}
		cfg.SchemaVersion = schemaVersion
		payload, err := preserveConfigMembers(raw, cfg)
		if err != nil {
			return nil, fmt.Errorf("encode config: %w", err)
		}
		return append(payload, '\n'), nil
	}, beforeReplace)
	if errors.Is(err, errConfigUnchanged) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func acquireConfigLock(lockPath string) (func(), error) {
	wsstate.CountFileIO("mkdir_all")
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		return nil, fmt.Errorf("create config lock dir: %w", err)
	}
	fl := flock.New(lockPath)
	ctx, cancel := context.WithTimeout(context.Background(), lockTimeout)
	defer cancel()
	wsstate.CountFileIO("config_lock")
	locked, err := fl.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("acquire config lock: %w", err)
	}
	if !locked {
		return nil, fmt.Errorf("timed out waiting for config file lock: %s", lockPath)
	}
	return func() { wsstate.CountFileIO("config_unlock"); _ = fl.Unlock() }, nil

}

// rewriteLocked holds lockPath's flock across reading path, transform, and an
// atomic temp-write + rename of transform's payload, so every writer of one
// file serializes against every other while unlocked readers see the old or
// the new file, never a torn one. A missing file reaches transform with
// exists=false. A transform error (errConfigUnchanged included) skips the write
// and is returned unchanged. beforeReplace runs after staging and before publication.
func rewriteLocked(path, lockPath string, transform func(raw []byte, exists bool) ([]byte, error), beforeReplace func() error) error {
	wsstate.CountFileIO("mkdir_all")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create config dir: %w", err)
	}
	unlock, err := acquireConfigLock(lockPath)
	if err != nil {
		return err
	}
	defer unlock()

	raw, err := wsstate.ReadFileOnce(path)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("read config for update: %w", err)
	}
	payload, err := transform(raw, err == nil)
	if err != nil {
		InvalidatePath(path) // A no-op still observed authoritative bytes under the lock.
		return err
	}
	tmp, err := wsstate.CreateTemp(filepath.Dir(path), filepath.Base(path)+"-*.tmp")
	if err != nil {
		return fmt.Errorf("create temp config: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(format string, err error) error {
		tmp.Close()
		os.Remove(tmpName)
		return fmt.Errorf(format, err)
	}
	// CreateTemp opens 0600: keep an existing file's mode, and give a new file
	// the 0644 the config file has always been created with.
	mode := os.FileMode(0o644)
	if info, err := wsstate.Stat(path); err == nil {
		mode = info.Mode().Perm()
	}
	wsstate.CountFileIO("chmod")
	if err := tmp.Chmod(mode); err != nil {
		return fail("chmod temp config: %w", err)
	}
	wsstate.CountFileIO("write")
	if _, err := tmp.Write(payload); err != nil {
		return fail("write temp config: %w", err)
	}
	wsstate.CountFileIO("close")
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("close temp config: %w", err)
	}
	if beforeReplace != nil {
		if err := beforeReplace(); err != nil {
			os.Remove(tmpName)
			return err
		}
	}
	publication := captureConfigPublication(path)
	wsstate.CountFileIO("atomic_replace")
	if err := replaceConfigFile(tmpName, path); err != nil {
		os.Remove(tmpName)
		return fmt.Errorf("atomic rename config: %w", err)
	}
	publishConfigPath(path, payload, publication)
	NotifyChanged(path)
	return nil
}

// configFileExists reports whether path exists, for no-op callers that must not
// create the config directory or lock file.
func configFileExists(path string) bool {
	_, err := os.Stat(path)
	return !os.IsNotExist(err)
}

// agentsConfigPath returns the project or global config file path.
func agentsConfigPath(opts Options, global bool) (string, error) {
	if global {
		return GlobalPath(opts)
	}
	return projectConfigFile(opts)
}

func normalizedTier(tier string) string {
	switch strings.ToLower(strings.TrimSpace(tier)) {
	case "small", "light", "haiku":
		return "small"
	case "medium", "core", "sonnet":
		return "medium"
	case "large", "deep", "opus":
		return "large"
	case "xlarge":
		return "xlarge"
	default:
		return ""
	}
}

// NormalizedTier exposes normalizedTier's alias-folding to callers outside this
// package: any accepted spelling ("Large", "opus", "deep", ...) collapses to
// its first-class taxonomy value ("small"/"medium"/"large"/"xlarge"); an
// unknown/unrecognized tier returns "". Callers that already validated the
// tier via ResolveAgentTierForHarness use this to recover the canonical form
// for a return channel (e.g. a recommended-tier line) that must stay in
// first-class vocabulary regardless of which accepted alias the caller typed.
func NormalizedTier(tier string) string {
	return normalizedTier(tier)
}

// DirectTierHarness expands the active Pi alias only for an explicit call
// argument. Stored harnesses and inferred caller context keep their identity.
func DirectTierHarness(harness string) string {
	if strings.EqualFold(strings.TrimSpace(harness), "pi") {
		return "pi-rpc"
	}
	return harness
}

// DirectTierToken expands a fresh explicit tier before lookup or selector
// persistence. Never apply it to stored selectors, aliases or graph targets.
func DirectTierToken(token string) string {
	h, t, dotted := strings.Cut(strings.TrimSpace(token), ".")
	if !dotted {
		return token
	}
	canonical := DirectTierHarness(h)
	if canonical == h {
		return token
	}
	size := NormalizedTier(t)
	if size == "" {
		return token
	}
	return canonical + "." + size
}

// DirectTierSelectorValue canonicalizes a fresh explicit user/API selector
// write for the three tier selector keys. Raw stored and imported bytes are
// never rewritten through it.
func DirectTierSelectorValue(key, value string) string {
	switch key {
	case ItemAgentTierRoutingDynamicClassifier, ItemCompanionWorkTier, ItemCompanionBodyTier:
		return DirectTierToken(value)
	}
	return value
}
