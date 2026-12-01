package wsreview

import (
	"strconv"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
)

const (
	WatermarkOff     = "off"
	WatermarkNudge   = "nudge"
	WatermarkRequire = "require"
)

// PolicyLookup returns a config value and whether a non-builtin scope set it.
type PolicyLookup func(key string) (value string, configured bool)

// CheckpointPolicy combines layered settings with the file-only exclusions
// and legacy threshold. Resolve it once per inspection.
type CheckpointPolicy struct {
	Mode   string
	config checkpointConfig
}

// ResolveCheckpointPolicy reads the local fallback once. Each explicitly
// configured metric takes precedence independently and selects metric mode.
func ResolveCheckpointPolicy(root string, lookup PolicyLookup) CheckpointPolicy {
	p := CheckpointPolicy{Mode: ResolveWatermarkMode(lookup), config: readCheckpointConfig(root)}
	if lookup == nil {
		return p
	}
	for _, item := range []struct {
		key       string
		threshold *int
	}{
		{wsconfig.ItemReviewWatermarkMerges, &p.config.merges},
		{wsconfig.ItemReviewWatermarkLines, &p.config.lines},
	} {
		value, configured := lookup(item.key)
		if n, err := strconv.Atoi(strings.TrimSpace(value)); configured && err == nil && n > 0 {
			*item.threshold = n
			p.config.legacyOnly = false
		}
	}
	return p
}

// ResolveWatermarkMode reads only the mode, without reading the fallback file.
func ResolveWatermarkMode(lookup PolicyLookup) string {
	if lookup != nil {
		if value, _ := lookup(wsconfig.ItemReviewWatermarkMode); value == WatermarkOff || value == WatermarkNudge || value == WatermarkRequire {
			return value
		}
	}
	return WatermarkRequire
}

// ConfigPolicyLookup adapts the shared resolver for MCP and dashboard callers.
// A nil resolver uses builtin policy defaults.
func ConfigPolicyLookup(resolver *wsconfig.Resolver, sessionKey string) PolicyLookup {
	if resolver == nil {
		return nil
	}
	return func(key string) (string, bool) {
		rv, err := resolver.Get(sessionKey, key)
		if err != nil {
			return "", false
		}
		return rv.Value, rv.Scope != wsconfig.ScopeBuiltin
	}
}
