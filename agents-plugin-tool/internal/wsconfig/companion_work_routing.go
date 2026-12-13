package wsconfig

import (
	"encoding/json"
	"fmt"
	"strings"
)

// GuardCompanionWorkRouting protects the effective bare user-bundle preset
// during a global routing replacement or reset. cfg must hold the final merged
// routing, scalar and aliases; prior is the routing before the edit. Call under
// the global writer lock. An explicit rename rewrites the scalar in cfg.
func GuardCompanionWorkRouting(cfg *Config, prior json.RawMessage, rename *TierBundleRename) error {
	name := strings.ToLower(strings.TrimSpace(cfg.Overrides[ItemCompanionWorkTier]))
	if name == "" || name == "auto" || NormalizedTier(name) != "" || !tierSlugPattern.MatchString(name) {
		return nil
	}
	before, err := ParseTierRouting(prior)
	if err != nil {
		// A malformed old graph establishes no effective bundle reference.
		return nil
	}
	if _, existed := before.Bundles[name]; !existed {
		return nil
	}
	aliases, err := ParseTierAliases(cfg.Overrides[ItemAgentTierAliases])
	if err != nil {
		// Malformed aliases make the runtime fall back before bundle resolution.
		return nil
	}
	if _, shadowed := aliases[name]; shadowed {
		return nil
	}
	next, err := ParseTierRouting(cfg.StructuredOverrides[ItemAgentTierRouting])
	if err != nil {
		return fmt.Errorf("%w: %v", ErrTierRoutingWrite, err)
	}
	if rename != nil && rename.From == name {
		if _, exists := next.Bundles[rename.To]; !exists || !tierSlugPattern.MatchString(rename.To) ||
			rename.To == "auto" || NormalizedTier(rename.To) != "" {
			return fmt.Errorf("%w: Companion preset bundle %q cannot be renamed to %q", ErrTierRoutingWrite, name, rename.To)
		}
		if _, shadowed := aliases[rename.To]; shadowed {
			return fmt.Errorf("%w: alias %q would shadow the renamed Companion preset", ErrTierRoutingWrite, rename.To)
		}
		cfg.Overrides[ItemCompanionWorkTier] = rename.To
		return nil
	}
	if _, exists := next.Bundles[name]; !exists {
		return fmt.Errorf("%w: bundle %q is selected by %s; choose another preset before removing it", ErrTierRoutingWrite, name, ItemCompanionWorkTier)
	}
	return nil
}
