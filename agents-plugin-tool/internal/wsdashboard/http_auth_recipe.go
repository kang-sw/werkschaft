package wsdashboard

// HTTPAuthRecipe is the entire agent-writable portion of a secret request.
// Keep this allowlist separate from the owner's save body and stored slot.
// The owner alone supplies credentials, client ID, plaintext consent and grants.
type HTTPAuthRecipe struct {
	TargetURL     string `json:"target_url"`
	Slot          string `json:"slot"`
	Alias         string `json:"alias,omitempty"`
	TargetSlotID  string `json:"target_slot_id,omitempty"`
	AuthMethod    string `json:"auth_method"`
	Field         string `json:"field,omitempty"`
	Prefix        string `json:"prefix,omitempty"`
	TokenEndpoint string `json:"token_endpoint,omitempty"`
	Visibility    string `json:"visibility,omitempty"`
	Reason        string `json:"reason"`
}

// HTTPAuthPending acknowledges submission only. The daemon sends the decision
// separately to the authenticated requester's mailbox.
type HTTPAuthPending struct {
	RequestID string `json:"request_id"`
	Status    string `json:"status"`
}
