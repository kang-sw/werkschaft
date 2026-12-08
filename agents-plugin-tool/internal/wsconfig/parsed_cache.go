package wsconfig

import (
	"encoding/json"
	"maps"
	"sync"
)

// The byte slices come from wsstate's immutable read cache. Their identity is
// the generation: a re-read or invalidation supplies a different allocation.
// Keep decoded snapshots private because normalization and callers edit maps.
var parsedConfigCache struct {
	sync.Mutex
	entries map[string]parsedConfigEntry
}

type parsedConfigEntry struct {
	raw []byte
	cfg Config
	err error
}

func parseConfigCached(path string, raw []byte) (Config, error) {
	parsedConfigCache.Lock()
	defer parsedConfigCache.Unlock()
	entry, ok := parsedConfigCache.entries[path]
	if !ok || len(raw) == 0 || len(raw) != len(entry.raw) || &raw[0] != &entry.raw[0] {
		entry = parsedConfigEntry{raw: raw}
		entry.err = json.Unmarshal(raw, &entry.cfg)
		if parsedConfigCache.entries == nil {
			parsedConfigCache.entries = make(map[string]parsedConfigEntry)
		}
		parsedConfigCache.entries[path] = entry
	}
	if entry.err != nil {
		return Config{}, entry.err
	}
	return cloneConfig(entry.cfg), nil
}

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
