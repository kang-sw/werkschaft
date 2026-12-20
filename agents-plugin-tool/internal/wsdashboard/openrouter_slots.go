package wsdashboard

// openRouterKeySlot is a selectable account on /rail/usage. ID is an opaque
// UI handle. The ledger fingerprint stays server-side. ActivePiSlot follows
// the global active account independently of running sessions' bound slots.
type openRouterKeySlot struct {
	ID           string              `json:"id"`
	Shared       bool                `json:"shared,omitempty"`
	PiSlots      []string            `json:"piSlots,omitempty"`
	ActivePiSlot string              `json:"activePiSlot,omitempty"`
	Entry        planUsageEntry      `json:"entry"`
	History      *werkHistoryPayload `json:"history,omitempty"`
	// QuotaHistory carries weekly percentages for ID only, separate from USD history.
	QuotaHistory *planUsageHistoryProjection `json:"quotaHistory,omitempty"`
}

// openRouterUnattributed is one key-scoped cost projection: map keys are
// canonical credential fingerprints with "" holding unattributed legacy rows.
// It has no balance or probe state.
type openRouterUnattributed struct {
	Usage   openRouterUsageView `json:"usage"`
	History *werkHistoryPayload `json:"history,omitempty"`
}
