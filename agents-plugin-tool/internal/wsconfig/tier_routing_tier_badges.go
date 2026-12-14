package wsconfig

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
