package wsagent

// Only callers presenting this header opt into a one-shot plan. The close
// response remains the legacy State or plain-text error in both modes.
const railClosePlanHeader = "X-WS-Close-Plan"

type railCloseNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	State string `json:"state"`
}

// Affected is in execution order, followed by Target. Excluded contains
// attached sessions outside the cascade, including already closed sessions.
type railClosePreview struct {
	Complete bool            `json:"complete"`
	Token    string          `json:"token"`
	Target   railCloseNode   `json:"target"`
	Affected []railCloseNode `json:"affected"`
	Excluded []railCloseNode `json:"excluded"`
}

// These ID lists partition the preview's affected nodes and target. A
// pre-cascade error need not implicate any particular session.
type railCloseOutcome struct {
	Closed            []string `json:"closed"`
	Failed            []string `json:"failed"`
	Unattempted       []string `json:"unattempted"`
	PreCascadeFailure bool     `json:"pre_cascade_failure"`
	Stale             bool     `json:"stale"`
}
