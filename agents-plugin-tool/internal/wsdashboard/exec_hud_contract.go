package wsdashboard

import "github.com/kang-sw/devenv/internal/execjob"

// ExecChangesService extends the full-list service on daemons supporting
// incremental reads. A missing extension leaves the legacy routes available.
type ExecChangesService interface {
	HUDChanges(scope execjob.HUDScope, cursor string) (execjob.HUDDelta, error)
}

// ExecTreeGeneration supplies the live generation for a lead or a worker.
// The tree route also requires ExecTreeService and ExecChangesService.
type ExecTreeGeneration interface {
	OpenTreeGeneration(replyID string) (uint64, error)
}

// execChangesView uses the existing job view in both scopes. Aggregate
// counts describe the entire current scope even when the delta is empty.
type execChangesView struct {
	Cursor            string        `json:"cursor"`
	Reset             bool          `json:"reset"`
	Upserts           []execJobView `json:"upserts"`
	Removed           []string      `json:"removed"`
	CanControl        bool          `json:"can_control"`
	SelfRunning       int           `json:"self_running"`
	DescendantRunning int           `json:"descendant_running"`
	TotalRunning      int           `json:"total_running"`
	TotalFinished     int           `json:"total_finished"`
}
