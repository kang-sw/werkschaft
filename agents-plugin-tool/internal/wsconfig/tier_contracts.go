package wsconfig

// DecisionTierRole routes lightweight daemon decisions without a playbook.
const DecisionTierRole = "decision"

// PrepareTierRole routes the daemon's prepare step without a playbook. It is
// multi-slot on purpose: its small and medium sizes are the first two
// candidates of the prepare fallback chain, so it stays out of
// SingleSlotNominalTier.
const PrepareTierRole = "prepare"

// SingleSlotNominalTier returns the invocation tier for a single-slot role,
// or "" for a multi-slot role. This is runtime metadata only. In particular,
// the strict on-disk routing decoder must never see a single_slot field.
func SingleSlotNominalTier(role string) string {
	switch role {
	case DecisionTierRole, "compaction-summary", "worker-supervisor-triage", "whiteboard-explore":
		return "small"
	case "worker-supervisor-alert":
		return "medium"
	case executorTierRole:
		return "@lead.medium"
	}
	return ""
}

// HarnessTierEdit describes one of the four required edits. Pointers preserve
// presence for reset validation and distinguish an omitted Werk provider
// (keep the slot's provider) from an explicit empty provider (use default).
type HarnessTierEdit struct {
	Action   string  `json:"action"`
	Backend  *string `json:"backend,omitempty"`
	Model    *string `json:"model,omitempty"`
	Effort   *string `json:"effort,omitempty"`
	Provider *string `json:"provider,omitempty"`
}

// HarnessTierSlot reports the selected layer and its effective binding from
// the same transaction. A reset leaves Stored nil even with a default binding.
type HarnessTierSlot struct {
	Stored   *AgentTier `json:"stored"`
	Resolved AgentTier  `json:"resolved"`
}
