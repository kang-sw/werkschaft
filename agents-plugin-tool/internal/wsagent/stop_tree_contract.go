package wsagent

// StopTreeFailure identifies the part of a reversible stop that failed.
type StopTreeFailure struct {
	ID    string `json:"id"`
	Stage string `json:"stage"`
	Error string `json:"error"`
}

// StopTreeResult reports process and agent job retirement, deepest first.
type StopTreeResult struct {
	Stopped []string          `json:"stopped,omitempty"`
	Skipped []string          `json:"skipped,omitempty"`
	Failed  []StopTreeFailure `json:"failed,omitempty"`
}

type stopTreeResponse struct {
	State
	// TreeStopped acknowledges tree handling even on partial failure.
	TreeStopped bool `json:"tree_stopped,omitempty"`
	StopTreeResult
}

// treeExecJobs extends ExecJobs separately from the all-origin close path.
type treeExecJobs interface {
	// FenceAgentOwners atomically blocks new agent jobs and snapshots
	// admitted work by owner. Release lifts only this operation's fences.
	FenceAgentOwners(owners []string) (live map[string]int, release func())
	// StopAgentOwner settles running jobs and pending completion notices
	// while fenced. Already delivered inbox mail stays with the session.
	StopAgentOwner(owner string) error
}
