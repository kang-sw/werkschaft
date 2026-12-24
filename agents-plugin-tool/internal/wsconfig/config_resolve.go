package wsconfig

import (
	"errors"
	"fmt"
	"strings"
)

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
