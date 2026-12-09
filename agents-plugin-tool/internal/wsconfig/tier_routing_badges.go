package wsconfig

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
)

// ItemAgentTierRoutingBadges stores the custom two-character harness badge a
// Global tier-routing bundle shows on dashboard .hb badges, keyed by bundle
// slug: {"<slug>": {"text": "AB", "color": "#RRGGBB"}}. It is a sibling key,
// never a field inside agent.tier_routing, because ParseTierRouting decodes
// with DisallowUnknownFields and an older binary would refuse the whole graph
// (T3); an older binary ignores this unknown structured member (T0).
// Global-only: Project-scope bundles carry no badge, and a Project bundle that
// shares a Global slug inherits that slug's Global badge.
const ItemAgentTierRoutingBadges = "agent.tier_routing_badges"

func init() {
	RegisterGlobalOnly(ItemAgentTierRoutingBadges)
}

var (
	tierBadgeTextPattern  = regexp.MustCompile(`^[A-Za-z0-9]{2}$`)
	tierBadgeColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
)

// TierRoutingBadge is one bundle's custom badge label and background color.
type TierRoutingBadge struct {
	Text  string `json:"text"`
	Color string `json:"color"`
}

// TierRoutingBadges maps a Global bundle slug to its badge.
type TierRoutingBadges map[string]TierRoutingBadge

// Valid reports whether b matches the stored schema.
func (b TierRoutingBadge) Valid() bool {
	return tierBadgeTextPattern.MatchString(b.Text) && tierBadgeColorPattern.MatchString(b.Color)
}

// ParseTierRoutingBadges strictly decodes a proposed agent.tier_routing_badges
// value for a write: an object keyed by bundle slug whose entries hold exactly
// a two-character [A-Za-z0-9] text and a #RRGGBB color. An empty value is an
// empty map. Readers that only display badges use ReadTierRoutingBadges.
func ParseTierRoutingBadges(raw json.RawMessage) (TierRoutingBadges, error) {
	out := TierRoutingBadges{}
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return out, nil
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal(raw, &entries); err != nil {
		return nil, fmt.Errorf("%s: must be an object keyed by bundle name: %w", ItemAgentTierRoutingBadges, err)
	}
	for _, slug := range sortedKeys(entries) {
		if !tierSlugPattern.MatchString(slug) {
			return nil, fmt.Errorf("%s: bundle %q must be a lowercase slug of letters, digits, and hyphens", ItemAgentTierRoutingBadges, slug)
		}
		var badge TierRoutingBadge
		dec := json.NewDecoder(bytes.NewReader(entries[slug]))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&badge); err != nil {
			return nil, fmt.Errorf("%s: bundle %q: %w", ItemAgentTierRoutingBadges, slug, err)
		}
		if !tierBadgeTextPattern.MatchString(badge.Text) {
			return nil, fmt.Errorf("%s: bundle %q text must be exactly two letters or digits", ItemAgentTierRoutingBadges, slug)
		}
		if !tierBadgeColorPattern.MatchString(badge.Color) {
			return nil, fmt.Errorf("%s: bundle %q color must be #RRGGBB", ItemAgentTierRoutingBadges, slug)
		}
		out[slug] = badge
	}
	return out, nil
}

// ReadTierRoutingBadges is the forgiving display reader: it keeps every valid
// entry, drops malformed ones, and ignores fields a newer binary may add, so a
// bad or newer stored value never fails a page render.
func ReadTierRoutingBadges(raw json.RawMessage) TierRoutingBadges {
	out := TierRoutingBadges{}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return out
	}
	for slug, entry := range entries {
		var badge TierRoutingBadge
		if !tierSlugPattern.MatchString(slug) || json.Unmarshal(entry, &badge) != nil || !badge.Valid() {
			continue
		}
		out[slug] = badge
	}
	return out
}

// TierBundleRename names a Global bundle rename a tier-routing write applies.
type TierBundleRename struct {
	From string
	To   string
}

// SyncTierRoutingBadges keeps structured[ItemAgentTierRoutingBadges] in step
// with structured[ItemAgentTierRouting] inside the locked read-modify-write
// of the Global config file that just set or removed the routing value. prior
// is the routing value stored before this write (nil: the key was absent, an
// empty graph). In order:
// entries whose slug was not a bundle of prior are dropped as orphans (left by
// an older binary's edit, so a recreated slug never inherits one); a rename
// moves the From entry onto To; every entry whose slug is not a bundle of the
// new value is dropped. A caller that also replaces the badges in the same
// write stores its validated value after this call. Entries are moved as raw
// JSON, preserving fields a newer binary wrote. A new routing value that does
// not parse leaves the badges untouched; an unparseable prior skips only the
// orphan pass. The key is removed when no entry is left.
func SyncTierRoutingBadges(structured map[string]json.RawMessage, prior json.RawMessage, rename *TierBundleRename) {
	raw, ok := structured[ItemAgentTierRoutingBadges]
	if !ok {
		return
	}
	routing, err := ParseTierRouting(structured[ItemAgentTierRouting])
	if err != nil {
		return
	}
	var entries map[string]json.RawMessage
	if json.Unmarshal(raw, &entries) != nil {
		return
	}
	changed := false
	// An absent prior (nil) is a known empty graph: every caller reads it from
	// the loaded file, so badges stored without routing are all orphans.
	if before, perr := ParseTierRouting(prior); perr == nil {
		for slug := range entries {
			if _, existed := before.Bundles[slug]; !existed {
				delete(entries, slug)
				changed = true
			}
		}
	}
	if rename != nil {
		if entry, has := entries[rename.From]; has {
			entries[rename.To] = entry
			delete(entries, rename.From)
			changed = true
		}
	}
	for slug := range entries {
		if _, exists := routing.Bundles[slug]; !exists {
			delete(entries, slug)
			changed = true
		}
	}
	if len(entries) == 0 {
		delete(structured, ItemAgentTierRoutingBadges)
		return
	}
	if !changed {
		return
	}
	encoded, err := json.Marshal(entries)
	if err != nil {
		return
	}
	structured[ItemAgentTierRoutingBadges] = encoded
}

// Foreground is the badge text color for b.Color: white when white text meets
// the WCAG AA 4.5:1 contrast ratio on it, else black, which then always does
// (pure black beats 4.5:1 on any background white fails on). The frontend's
// badge editor uses the same rule.
func (b TierRoutingBadge) Foreground() string {
	if !tierBadgeColorPattern.MatchString(b.Color) {
		return "#ffffff"
	}
	if 1.05/(tierBadgeLuminance(b.Color)+0.05) >= 4.5 {
		return "#ffffff"
	}
	return "#000000"
}

// tierBadgeLuminance is the WCAG 2.x relative luminance of a #RRGGBB color.
func tierBadgeLuminance(color string) float64 {
	channel := func(hex string) float64 {
		v, _ := strconv.ParseUint(hex, 16, 8)
		c := float64(v) / 255
		if c <= 0.04045 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*channel(color[1:3]) + 0.7152*channel(color[3:5]) + 0.0722*channel(color[5:7])
}

// GlobalTierRoutingBadges returns display badges for live Global bundles from
// one watched config snapshot. The returned map is owned by the caller.
func GlobalTierRoutingBadges(opts Options) TierRoutingBadges {
	cfg, err := loadGlobalConfig(opts)
	if err != nil {
		return nil
	}
	// Display filtering only needs bundle names. Strict routing validation would
	// hide valid badges when a newer writer adds unrelated routing fields.
	var routing struct {
		Bundles map[string]json.RawMessage `json:"bundles"`
	}
	if json.Unmarshal(cfg.StructuredOverrides[ItemAgentTierRouting], &routing) != nil {
		return nil
	}
	badges := ReadTierRoutingBadges(cfg.StructuredOverrides[ItemAgentTierRoutingBadges])
	for slug := range badges {
		if _, live := routing.Bundles[slug]; !live {
			delete(badges, slug)
		}
	}
	return badges
}
