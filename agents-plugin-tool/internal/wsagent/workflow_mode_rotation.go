package wsagent

import "github.com/kang-sw/devenv/internal/wsflowmode"

// workflow_mode_rotation.go carries the forced-rotation mechanics that
// connect an accepted workflow-mode apply to the compaction machinery:
// the request shape every dispatch path reconstructs, and the durable
// restart queued once a durable checkpoint has landed.

// newWorkflowModeApplyRequest builds the forced-rotation request for an
// accepted target. resume stays false: installing the new mode never
// opens a continuation turn of its own, and any completed checkpoint
// note rides the next genuine input instead.
func newWorkflowModeApplyRequest(target wsflowmode.ModeID, triggerPath string) *compactRequest {
	return &compactRequest{
		resume:             false,
		rotate:             true,
		forceRotate:        true,
		triggerPath:        triggerPath,
		workflowModeTarget: target,
	}
}

// queueWorkflowModeDurableRestart stages the post-checkpoint restart of
// a durable apply. The checkpoint (a fresh summary or a reused completed
// note) has committed by the time this runs; the dispatch arm consumes
// the request by restarting the process on its existing session.
func (c *conv) queueWorkflowModeDurableRestart(intent *workflowModeIntent) {
	if intent == nil {
		return
	}
	req := newWorkflowModeApplyRequest(intent.Target, workflowModeApplyTriggerPath)
	req.workflowDurableRestart = true
	c.compactPending = req
	c.publishCompaction(false)
}
