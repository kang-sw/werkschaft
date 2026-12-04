package wsconfig

import (
	"slices"
	"strconv"
	"strings"
)

const (
	ItemWerkWebResearch                     = "agent.werk_web_research"
	ItemWerkWebResearchMaxUses              = "agent.werk_web_research_max_uses"
	ItemWerkWebResearchSyncWindowSeconds    = "agent.werk_web_research_sync_window_seconds"
	DefaultWerkWebResearchMode              = "auto"
	DefaultWerkWebResearchMaxUses           = 2
	DefaultWerkWebResearchSyncWindowSeconds = 90
)

var WerkWebResearchModes = []string{"auto", "off", "always"}

type WerkWebResearchConfig struct {
	Mode              string
	MaxUses           int
	SyncWindowSeconds int
}

func DefaultWerkWebResearchConfig() WerkWebResearchConfig {
	return WerkWebResearchConfig{DefaultWerkWebResearchMode, DefaultWerkWebResearchMaxUses, DefaultWerkWebResearchSyncWindowSeconds}
}

func WerkWebResearchDefaults() map[string]string {
	return map[string]string{
		ItemWerkWebResearch:                  DefaultWerkWebResearchMode,
		ItemWerkWebResearchMaxUses:           strconv.Itoa(DefaultWerkWebResearchMaxUses),
		ItemWerkWebResearchSyncWindowSeconds: strconv.Itoa(DefaultWerkWebResearchSyncWindowSeconds),
	}
}

// ResolveWerkWebResearch falls back to builtin defaults for invalid hand-edited values.
func ResolveWerkWebResearch(resolver *Resolver, sessionKey string) WerkWebResearchConfig {
	cfg := DefaultWerkWebResearchConfig()
	if resolver == nil {
		return cfg
	}
	if rv, err := resolver.Get(sessionKey, ItemWerkWebResearch); err == nil {
		mode := strings.ToLower(strings.TrimSpace(rv.Value))
		if slices.Contains(WerkWebResearchModes, mode) {
			cfg.Mode = mode
		}
	}
	for key, dst := range map[string]*int{ItemWerkWebResearchMaxUses: &cfg.MaxUses, ItemWerkWebResearchSyncWindowSeconds: &cfg.SyncWindowSeconds} {
		if rv, err := resolver.Get(sessionKey, key); err == nil {
			if n, err := strconv.Atoi(strings.TrimSpace(rv.Value)); err == nil && n >= 1 {
				*dst = n
			}
		}
	}
	return cfg
}
