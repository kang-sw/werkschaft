package wsconfig

const (
	ItemCompanionWorkTier    = "dashboard.companion_work_tier"
	ItemCompanionWorkBinding = "dashboard.companion_work_binding"
)

// CompanionModelChoice is the portable part of a direct Brain selection.
// Provider is an identifier only. Harnesses without effort omit it.
type CompanionModelChoice struct {
	Harness  string `json:"harness"`
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model"`
	Effort   string `json:"effort,omitempty"`
}

// companionWorkBinding is local to one global config. Only a matching
// selector activates this record. Export the choice alone across machines.
type companionWorkBinding struct {
	PairID string `json:"pair_id"`
	CompanionModelChoice
}
