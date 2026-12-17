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
}

// Unattributed history has no selectable identity or probe state.
type openRouterUnattributed struct {
	Usage   openRouterUsageView `json:"usage"`
	History *werkHistoryPayload `json:"history,omitempty"`
}
