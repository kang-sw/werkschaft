package wsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// ItemAgentTierRoutingTierBadges keeps slot overrides separate from both
// strict legacy objects so old readers can still edit routing and badges.
const ItemAgentTierRoutingTierBadges = "agent.tier_routing_tier_badges"

func init() {
	RegisterGlobalOnly(ItemAgentTierRoutingTierBadges)
}

// TierRoutingTierBadge selects the badge for one concrete multi-tier slot.
// Only custom entries carry text and color. Inherit is omitted on write.
type TierRoutingTierBadge struct {
	Mode  string `json:"mode"`
	Text  string `json:"text,omitempty"`
	Color string `json:"color,omitempty"`
}

// TierRoutingTierBadges is keyed first by bare bundle slug and then by size.
type TierRoutingTierBadges map[string]map[string]TierRoutingTierBadge

// ParseTierRoutingTierBadges strictly decodes an agent.tier_routing_tier_badges
// value for a write, enforcing exact lower-case sizes, modes, and field names,
// and returning a normalized map excluding inherit entries and empty slugs.
func ParseTierRoutingTierBadges(raw json.RawMessage) (TierRoutingTierBadges, error) {
	out := TierRoutingTierBadges{}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return out, nil
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("%s: must be an object keyed by bundle name: %w", ItemAgentTierRoutingTierBadges, err)
	}
	for _, slug := range sortedKeys(entries) {
		if !tierSlugPattern.MatchString(slug) {
			return nil, fmt.Errorf("%s: bundle %q must be a lowercase slug of letters, digits, and hyphens", ItemAgentTierRoutingTierBadges, slug)
		}
		var slots map[string]json.RawMessage
		if err := json.Unmarshal(entries[slug], &slots); err != nil || slots == nil {
			if err != nil {
				return nil, fmt.Errorf("%s: bundle %q must be an object: %w", ItemAgentTierRoutingTierBadges, slug, err)
			}
			return nil, fmt.Errorf("%s: bundle %q must be an object", ItemAgentTierRoutingTierBadges, slug)
		}
		parsedSlots := map[string]TierRoutingTierBadge{}
		for _, size := range sortedKeys(slots) {
			if !isTierSize(size) {
				return nil, fmt.Errorf("%s: bundle %q has unknown slot size %q", ItemAgentTierRoutingTierBadges, slug, size)
			}
			badge, err := parseTierRoutingTierBadgeSlot(slug, size, slots[size])
			if err != nil {
				return nil, err
			}
			if badge.Mode != "inherit" {
				parsedSlots[size] = badge
			}
		}
		if len(parsedSlots) > 0 {
			out[slug] = parsedSlots
		}
	}
	return out, nil
}

func parseTierRoutingTierBadgeSlot(slug, size string, raw json.RawMessage) (TierRoutingTierBadge, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		if err != nil {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: must be an object: %w", ItemAgentTierRoutingTierBadges, slug, size, err)
		}
		return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: must be an object", ItemAgentTierRoutingTierBadges, slug, size)
	}
	for _, key := range sortedKeys(fields) {
		if key != "mode" && key != "text" && key != "color" {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: unknown field %q", ItemAgentTierRoutingTierBadges, slug, size, key)
		}
	}
	modeRaw, ok := fields["mode"]
	if !ok {
		return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: missing mode", ItemAgentTierRoutingTierBadges, slug, size)
	}
	var mode string
	if err := json.Unmarshal(modeRaw, &mode); err != nil {
		return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: mode must be a string: %w", ItemAgentTierRoutingTierBadges, slug, size, err)
	}
	switch mode {
	case "inherit", "harness":
		if len(fields) != 1 {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: %s mode does not allow text or color", ItemAgentTierRoutingTierBadges, slug, size, mode)
		}
		return TierRoutingTierBadge{Mode: mode}, nil
	case "custom":
		textRaw, hasText := fields["text"]
		colorRaw, hasColor := fields["color"]
		if !hasText || !hasColor {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: custom mode requires text and color", ItemAgentTierRoutingTierBadges, slug, size)
		}
		var text, color string
		if err := json.Unmarshal(textRaw, &text); err != nil {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: text must be a string: %w", ItemAgentTierRoutingTierBadges, slug, size, err)
		}
		if err := json.Unmarshal(colorRaw, &color); err != nil {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: color must be a string: %w", ItemAgentTierRoutingTierBadges, slug, size, err)
		}
		if !(TierRoutingBadge{Text: text, Color: color}).Valid() {
			return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: custom text must be two letters or digits and color must be #RRGGBB", ItemAgentTierRoutingTierBadges, slug, size)
		}
		return TierRoutingTierBadge{Mode: "custom", Text: text, Color: color}, nil
	default:
		return TierRoutingTierBadge{}, fmt.Errorf("%s: bundle %q slot %s: mode must be inherit, harness, or custom", ItemAgentTierRoutingTierBadges, slug, size)
	}
}

// ReadTierRoutingTierBadges is the forgiving display reader: it keeps valid
// concrete slots, drops malformed ones, and ignores fields a newer binary may add.
func ReadTierRoutingTierBadges(raw json.RawMessage) TierRoutingTierBadges {
	out := TierRoutingTierBadges{}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return out
	}
	for slug, bundleRaw := range entries {
		if !tierSlugPattern.MatchString(slug) {
			continue
		}
		var slots map[string]json.RawMessage
		if json.Unmarshal(bundleRaw, &slots) != nil || slots == nil {
			continue
		}
		parsedSlots := map[string]TierRoutingTierBadge{}
		for size, slotRaw := range slots {
			if !isTierSize(size) {
				continue
			}
			var badge TierRoutingTierBadge
			if json.Unmarshal(slotRaw, &badge) != nil {
				continue
			}
			switch badge.Mode {
			case "harness":
				parsedSlots[size] = TierRoutingTierBadge{Mode: "harness"}
			case "custom":
				if (TierRoutingBadge{Text: badge.Text, Color: badge.Color}).Valid() {
					parsedSlots[size] = TierRoutingTierBadge{Mode: "custom", Text: badge.Text, Color: badge.Color}
				}
			}
		}
		if len(parsedSlots) > 0 {
			out[slug] = parsedSlots
		}
	}
	return out
}

// ValidateTierRoutingTierBadgesForRouting checks a replacement per-tier badge
// object against the Global graph it accompanies, wrapping errors with ErrTierRoutingWrite.
func ValidateTierRoutingTierBadgesForRouting(raw, routingRaw json.RawMessage) (TierRoutingTierBadges, error) {
	if trimmed := bytes.TrimSpace(raw); len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: %s must be an object", ErrTierRoutingWrite, ItemAgentTierRoutingTierBadges)
	}
	badges, err := ParseTierRoutingTierBadges(raw)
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
		bundle, ok := routing.Bundles[slug]
		if !ok {
			return nil, fmt.Errorf("%w: %s: bundle %q is not stored in Global routing", ErrTierRoutingWrite, ItemAgentTierRoutingTierBadges, slug)
		}
		if len(bundle.Slots) == 0 {
			return nil, fmt.Errorf("%w: %s: bundle %q is not a multi-tier bundle", ErrTierRoutingWrite, ItemAgentTierRoutingTierBadges, slug)
		}
		for _, size := range sortedKeys(badges[slug]) {
			if _, hasSlot := bundle.Slots[size]; !hasSlot {
				return nil, fmt.Errorf("%w: %s: bundle %q has no %s slot", ErrTierRoutingWrite, ItemAgentTierRoutingTierBadges, slug, size)
			}
		}
	}
	return badges, nil
}

// StoreTierRoutingTierBadges validates raw against the Global routing stored in
// structured and either writes the normalized JSON value or deletes the key when empty.
func StoreTierRoutingTierBadges(structured map[string]json.RawMessage, raw json.RawMessage) error {
	badges, err := ValidateTierRoutingTierBadgesForRouting(raw, structured[ItemAgentTierRouting])
	if err != nil {
		return err
	}
	if len(badges) == 0 {
		delete(structured, ItemAgentTierRoutingTierBadges)
		return nil
	}
	encoded, err := json.Marshal(badges)
	if err != nil {
		return fmt.Errorf("%w: %s: %v", ErrTierRoutingWrite, ItemAgentTierRoutingTierBadges, err)
	}
	structured[ItemAgentTierRoutingTierBadges] = encoded
	return nil
}

// Prune drops missing bundle slugs, legacy single-slot bundles, and missing slots from b.
func (b TierRoutingTierBadges) Prune(bundles map[string]TierBundle) {
	for slug, slots := range b {
		bundle, ok := bundles[slug]
		if !ok || len(bundle.Slots) == 0 {
			delete(b, slug)
			continue
		}
		for size := range slots {
			if _, hasSlot := bundle.Slots[size]; !hasSlot {
				delete(slots, size)
			}
		}
		if len(slots) == 0 {
			delete(b, slug)
		}
	}
}
