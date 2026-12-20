package wsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ValidateTierRoutingBadgesForRouting checks a replacement badge object against
// the Global graph it will accompany. It never consults a merged Project graph.
func ValidateTierRoutingBadgesForRouting(raw, routingRaw json.RawMessage) (TierRoutingBadges, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: %s must be an object", ErrTierRoutingWrite, ItemAgentTierRoutingBadges)
	}
	badges, err := ParseTierRoutingBadges(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTierRoutingWrite, err)
	}
	if len(badges) == 0 {
		return badges, nil
	}
	routing, err := ParseTierRouting(routingRaw)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrTierRoutingWrite, err)
	}
	for _, slug := range sortedKeys(badges) {
		if _, ok := routing.Bundles[slug]; !ok {
			return nil, fmt.Errorf("%w: %s: bundle %q is not stored in Global routing", ErrTierRoutingWrite, ItemAgentTierRoutingBadges, slug)
		}
	}
	return badges, nil
}

func storeTierRoutingBadges(structured map[string]json.RawMessage, raw json.RawMessage, badges TierRoutingBadges) {
	if len(badges) == 0 {
		delete(structured, ItemAgentTierRoutingBadges)
	} else {
		structured[ItemAgentTierRoutingBadges] = raw
	}
}

// SetGlobalTierRoutingIf commits a routing replacement, rename synchronization,
// and optional complete badge replacement in one Global file transaction.
// Nil badges retains the synchronized badges; an empty object removes the key.
// check runs first under the same lock, and any error publishes neither value.
func (r *Resolver) SetGlobalTierRoutingIf(value, badges json.RawMessage, rename *TierBundleRename, check StructuredPrecondition) error {
	return r.SetGlobalTierRoutingWithBadgesIf(value, badges, nil, rename, check)
}

// SetGlobalTierRoutingWithBadgesIf commits a routing replacement, rename
// synchronization, and optional complete bundle and per-tier badge replacements
// in one Global file transaction. Nil badges or tierBadges retains the
// synchronized key; an empty object removes it. check runs first under the
// same lock, and any error publishes no change.
func (r *Resolver) SetGlobalTierRoutingWithBadgesIf(value, badges, tierBadges json.RawMessage, rename *TierBundleRename, check StructuredPrecondition) error {
	path, err := r.StructuredScopePath(ScopeGlobal)
	if err != nil {
		return err
	}
	_, err = updateConfigFile(path, func(cfg *Config) error {
		if check != nil {
			if err := check(*cfg); err != nil {
				return err
			}
		}
		var parsed TierRoutingBadges
		if badges != nil {
			var err error
			parsed, err = ValidateTierRoutingBadgesForRouting(badges, value)
			if err != nil {
				return err
			}
		}
		if cfg.StructuredOverrides == nil {
			cfg.StructuredOverrides = map[string]json.RawMessage{}
		}
		prior := cfg.StructuredOverrides[ItemAgentTierRouting]
		// Single-slot roles author only "*" under this lock; unchanged legacy
		// per-size selectors in the stored value are retained verbatim.
		candidate, err := ParseTierRouting(value)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrTierRoutingWrite, err)
		}
		priorRouting, _ := ParseTierRouting(prior)
		if err := ValidateSingleSlotPointers(candidate, priorRouting); err != nil {
			return err
		}
		cfg.StructuredOverrides[ItemAgentTierRouting] = value
		if err := GuardCompanionWorkRouting(cfg, prior, rename); err != nil {
			return err
		}
		SyncTierRoutingBadges(cfg.StructuredOverrides, prior, rename)
		if badges != nil {
			storeTierRoutingBadges(cfg.StructuredOverrides, badges, parsed)
		}
		if tierBadges != nil {
			if err := StoreTierRoutingTierBadges(cfg.StructuredOverrides, tierBadges); err != nil {
				return err
			}
		}
		return nil
	})
	return err
}
