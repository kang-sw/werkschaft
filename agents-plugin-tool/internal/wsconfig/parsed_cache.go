package wsconfig

import (
	"encoding/json"
	"maps"
)

// cloneConfig is reserved for mutable editing and presentation boundaries.
func cloneConfig(cfg Config) Config {
	cfg.Overrides = maps.Clone(cfg.Overrides)
	cfg.Agents.Tiers = maps.Clone(cfg.Agents.Tiers)
	if cfg.Agents.ModelAliases != nil {
		aliases := make(map[string]map[string]AgentTier, len(cfg.Agents.ModelAliases))
		for name, tiers := range cfg.Agents.ModelAliases {
			aliases[name] = maps.Clone(tiers)
		}
		cfg.Agents.ModelAliases = aliases
	}
	if cfg.StructuredOverrides != nil {
		structured := make(map[string]json.RawMessage, len(cfg.StructuredOverrides))
		for key, raw := range cfg.StructuredOverrides {
			structured[key] = append(json.RawMessage(nil), raw...)
		}
		cfg.StructuredOverrides = structured
	}
	if cfg.LegacyCopy != nil {
		copy := *cfg.LegacyCopy
		cfg.LegacyCopy = &copy
	}
	return cfg
}
