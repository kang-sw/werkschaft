package wsagent

import (
	"fmt"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wscompact"
)

type compactionState = wscompact.CompactionState

type compactionExecLister interface {
	List(owner string) ([]execjob.HostedView, int)
}

// compactionState snapshots live operational state for compaction checkpoints
// (wsagent rotation and Werk): only in-flight children and running exec jobs.
// Finished children and terminal jobs stay recoverable through transcript and
// exec tools. The since argument is kept for the Werk config signature but is
// no longer used by this producer.
func (r *Runner) compactionState(owner string) func(since time.Time) compactionState {
	return func(time.Time) compactionState {
		var out compactionState
		children := r.Children(ParentRef{Kind: ParentConversation, ReplyID: owner})
		for _, child := range slices.Backward(children) {
			rec, ok := r.memoryRecordOf(child.ID)
			if !ok {
				continue
			}
			state := AgentStatus(child)
			running := state == AgentRunning || state == AgentBackground || state == AgentStarting
			summary, closed := r.closedActivity(child.ID)
			pending := len(rec.PendingReports) > 0 || closed && summary.hasPendingReports
			if running || child.Holding || rec.TurnOpen || pending {
				out.ChildrenInFlight = append(out.ChildrenInFlight, fmt.Sprintf("%s · %s · %s", AgentAddress(child.ID), rec.Label, state))
			}
		}
		if jobs, ok := r.execJobs().(compactionExecLister); ok {
			views, _ := jobs.List(owner)
			for _, job := range views {
				if job.State != execjob.HostedRunning {
					continue
				}
				out.ExecJobs = append(out.ExecJobs, fmt.Sprintf("%s · %s · %s", job.ID, job.Tool, job.State))
			}
		}
		return out
	}
}
