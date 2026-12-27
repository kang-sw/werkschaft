package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// addApproval records a waiting tool permission prompt; the session shows
// as awaiting approval while any waits.
func (c *conv) addApproval(a ApprovalRequest, quiet bool) {
	if !c.rec.Lead && (c.replaying || quiet) && (c.launchedNativeAuto || c.activeMode == "auto" || a.DecisionReasonType == "classifier") {
		if c.replaying {
			c.setStatus(func() {
				if c.reattachPendingDeny == nil {
					c.reattachPendingDeny = map[string]ApprovalRequest{}
				}
				c.reattachPendingDeny[a.ID] = a
			})
			return
		}
		// A replayed line can still arrive after ReplayDone: the holder
		// advances its last-seen record before feeding that record
		// (holderChild.event), so a concurrent replayUntil may end the replay
		// first. Such a prompt skipped the live fold below; deny it as
		// denyReattachedApprovals would rather than publish it on the worker.
		if c.proc != nil {
			c.denyChildApproval(a, "Approval denied automatically after daemon restart.")
		}
		return
	}

	for _, have := range c.approvals {
		if have.ID == a.ID {
			return
		}
	}
	if slices.Contains(c.rec.Answered, a.ID) {
		// A replay of a prompt an earlier daemon already answered. A refused
		// cutover request still owes its turn the instruction, which
		// admission keeps from being sent twice.
		if c.cutoverRejects(a.Tool) {
			c.oweCutoverInstruction(a.ID)
			if c.replaying {
				// The answer is recorded before it is written, so a crash
				// between the two leaves the process waiting on it. A second
				// reject_once is harmless (the process drops an answer to a
				// request it no longer waits on): the rejoin's end sends it
				// again (rejectCutoverPending).
				c.setStatus(func() { c.approvals = append(c.approvals, a) })
			}
		}
		return
	}
	if !quiet && !c.replaying && c.record().CompanionRole != "" {
		// A hidden companion session has no page to answer a prompt: the
		// daemon allows or refuses it now, and it is never parked (see
		// companion_permission.go). A replay or a quiet event parks it for
		// the rejoin's end (settleCompanionPending).
		if err := c.settleCompanionApproval(a); err != nil {
			// The process still waits on a request nobody can answer and
			// nothing is parked for the watchdogs: stop it so the companion
			// restarts instead of waiting forever, preserving any transport
			// write error sendApproval already recorded in c.lastErr.
			if errors.Is(err, errNoApprovalAnswer) || c.lastErr == "" {
				c.approvalFailed(errNoApprovalAnswer)
			} else if c.proc != nil {
				c.stopProcess("")
			}
		}
		return
	}
	if !quiet && !c.replaying && c.rejectCutoverRequest(a) {
		// Refused before it is published, ahead of bypass and worker
		// auto-approval: nobody decides it.
		return
	}
	// Workers isolate setting sources: every live can_use_tool under native
	// auto must reach the root, before either bypass or worker auto-approval.
	if !quiet && !c.replaying && !c.rec.Lead {
		if c.isLaunchedNativeAuto() {
			if c.heldNativeAutoNeedsRelaunch() {
				c.dirtyPermission = true
				c.denyChildApproval(a, "Approval denied: the held auto process requires a permission relaunch.")
				return
			}
			c.foldChildApproval(a)
			return
		}
		if a.DecisionReasonType == "classifier" {
			c.denyChildApproval(a, "Approval denied automatically after daemon restart.")
			return
		}
	}
	if rec := c.record(); !quiet && !c.replaying && !c.cutoverRejects(a.Tool) && (rec.agyBypass() || c.cutoverAutoApproves(rec, a)) {
		// Bypass answers before the prompt is published: the page must not
		// see a modal, a pending row or a wake for a request nobody decides.
		// Without an answerer, or with no answer the process could build
		// (nothing written), the prompt falls through to the user.
		if answerer := controlsFor(c.proc).approval; answerer != nil {
			err := c.sendApproval(answerer, a, true, "")
			if err == nil {
				return
			}
			fmt.Fprintf(c.r.opts.Log, "agent %s: auto-allow permission: %v\n", c.rec.ReplyID, err)
			if !errors.Is(err, errNoApprovalAnswer) {
				return
			}
		}
	}
	c.setStatus(func() { c.approvals = append(c.approvals, a) })
	if !quiet && c.modelWaitArmed {
		c.stopModelWaitTimer()
		c.stopModelFailureDrain()
		if c.modelWaitFailure != "" {
			c.modelWaitFailureExcluded = true
		}
		c.modelWaitFailure = ""
	}
	c.checkAction(quiet)
	c.showApprovals(quiet)
	if !quiet && !c.rec.Lead && c.r.opts.Backends[c.rec.Backend].WorkerAutoApprove && !c.cutoverRejects(a.Tool) {
		// Use the same answer path as a user, including at-most-once
		// tracking and a fatal write failure. The request remains traced.
		if err := c.answerApproval(a.ID, true, ""); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: auto-allow permission: %v\n", c.rec.ReplyID, err)
		}
	}
}

// actionGrace is how long the harness may report that it waits on the user
// with no prompt for the runner to show before the session says so. The
// state line arrives just before its prompt's own line, and stays for a
// moment after a prompt's answer.
var actionGrace = 2 * time.Second

// actionNeededText is State.ActionNeeded for a wait nobody can answer here.
const actionNeededText = "The harness waits on an answer this page has no prompt for. Interrupt the turn or stop the session to go on."

// actionNeededTool names that wait in the live state's permission wait.
const actionNeededTool = "prompt"

// checkAction follows the harness's wait on the user: while it waits with
// no prompt of the runner's to answer (one this process inherited, or a
// request the runner has no form for), the session must not look like it
// works. The wait shows after actionGrace, and ends with the state, with a
// prompt's arrival, or with the process.
func (c *conv) checkAction(quiet bool) {
	if c.harnessState == HarnessWaiting && len(c.approvals) == 0 && len(c.foldedApprovals) == 0 && c.proc != nil {
		if c.actionNeeded == "" && c.actionTimer == nil && !quiet {
			c.actionTimer = time.NewTimer(actionGrace)
		}
		return
	}
	if c.actionTimer != nil {
		c.actionTimer.Stop()
		c.actionTimer = nil
	}
	if c.actionNeeded != "" {
		c.setStatus(func() { c.actionNeeded = "" })
		c.showApprovals(quiet)
	}
}

// actionDue shows the wait once its grace has passed.
func (c *conv) actionDue() {
	if c.harnessState != HarnessWaiting || len(c.approvals) > 0 || len(c.foldedApprovals) > 0 || c.proc == nil || c.actionNeeded != "" {
		return
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: the harness waits on the user (requires_action) with no permission prompt to answer\n", c.rec.ReplyID)
	c.setStatus(func() { c.actionNeeded = actionNeededText })
	c.showApprovals(false)
}

// dropApproval forgets a prompt that needs no answer any more, and reports
// whether it was waiting.
func (c *conv) dropApproval(id string, quiet bool) bool {
	for i, have := range c.approvals {
		if have.ID == id {
			c.setStatus(func() { c.approvals = append(c.approvals[:i:i], c.approvals[i+1:]...) })
			if !quiet && c.modelWaitArmed && len(c.approvals) == 0 && c.modelWaitPending == 0 {
				c.resetModelWaitTimer()
			}
			c.checkAction(quiet)
			c.showApprovals(quiet)
			if !quiet && !c.replaying && c.turn && len(c.approvals) == 0 && c.actionNeeded == "" && c.harnessState != HarnessWaiting {
				// Steers held while this permission prompt waited (holdsSteer) can go now.
				c.signalInbox()
			}
			return true
		}
	}
	return false
}

// forgetAnswered drops a settled prompt from the record's answered list
// ("" drops them all: their process is gone). One settled prompt changes
// memory only, and the next record write carries it: an id left on disk
// only keeps a replay of its own, already answered request from waiting.
func (c *conv) forgetAnswered(id string) {
	if len(c.rec.Answered) == 0 || (id != "" && !slices.Contains(c.rec.Answered, id)) {
		return
	}
	if id != "" {
		c.setStatus(func() {
			c.rec.Answered = slices.DeleteFunc(slices.Clone(c.rec.Answered), func(have string) bool { return have == id })
		})
		return
	}
	c.update(func(rec *Record) { rec.Answered = nil })
}

// clearApprovals settles every waiting prompt with no answer: the process
// they came from is gone. Daemon-owned approvals stay until their waiting
// calls end or receive an answer.
func (c *conv) clearApprovals() {
	c.forgetAnswered("")
	kept := c.daemonApprovalsOnly()
	if len(c.approvals) == len(kept) {
		return
	}
	c.setStatus(func() { c.approvals = kept })
	c.showApprovals(false)
}

// showApprovals carries the oldest waiting prompt to the live state as its
// permission wait, or a wait with no prompt to answer (actionNeeded), or
// ends the wait when neither is left.
func (c *conv) showApprovals(quiet bool) {
	ev := wslive.Event{Kind: wslive.KindPermission, Clear: true}
	if c.actionNeeded != "" {
		ev = wslive.Event{Kind: wslive.KindPermission, Tool: actionNeededTool}
	}
	if len(c.approvals) > 0 {
		a := c.approvals[0]
		var args any
		if json.Unmarshal(a.Input, &args) != nil {
			args = nil
		}
		ev = wslive.Event{Kind: wslive.KindPermission, Tool: a.Tool, Args: args}
	}
	c.apply(ev, quiet)
	c.changed(quiet)
}

// answerApproval writes the answer to the waiting prompt id. The prompt is
// forgotten before the write, so it is answered at most once.
func (c *conv) answerApproval(id string, allow bool, message string) error {
	conflict := func(msg string) error { return &requestError{status: http.StatusConflict, msg: msg} }
	// Daemon-owned approvals go to their waiting calls, whatever the process
	// is doing; they never use its answerer or Record.Answered.
	if c.answerExecApproval(id, allow, message) || c.answerOutsideWriteApproval(id, allow, message) || c.answerOwnerGrantApproval(id, allow, message) {
		return nil
	}
	if c.replaying {
		return conflict("the session is rejoining its process; answer again in a moment")
	}
	var req *ApprovalRequest
	for i := range c.approvals {
		if c.approvals[i].ID == id {
			a := c.approvals[i]
			req = &a
		}
	}
	answerer := controlsFor(c.proc).approval
	if req == nil || answerer == nil {
		return conflict("that permission prompt is not waiting: it was answered, withdrawn, or its process ended")
	}
	c.dropApproval(id, false)
	if c.cutoverRejects(req.Tool) {
		// A request the cutover refuses stays refused whoever answers it.
		allow = false
		c.oweCutoverInstruction(req.ID)
	}
	err := c.sendApproval(answerer, *req, allow, message)
	if errors.Is(err, errNoApprovalAnswer) {
		// The prompt is gone from the page and the process still waits on
		// it: the process stops, as on a failed write.
		c.approvalFailed(err)
	}
	return err
}

// sendApproval tracks req as answered before writing the answer, so it is
// answered at most once, and stops the process when the write fails. An
// answer the process could not build wrote nothing: the id is untracked and
// the error (errNoApprovalAnswer) left to the caller. Under agy bypass,
// which answers every tool call, the id is tracked in memory only: the next
// record write carries it, at the latest the one of the holder sequence a
// replay skips to (persistSeq, also on shutdown). Otherwise an answer is
// one write per user decision and is durable at once.
func (c *conv) sendApproval(answerer approvalAnswerer, req ApprovalRequest, allow bool, message string) error {
	track := func(rec *Record) {
		if !slices.Contains(rec.Answered, req.ID) {
			rec.Answered = append(rec.Answered, req.ID)
		}
	}
	if rec := c.record(); rec.agyBypass() || rec.CompanionRole != "" || c.cutoverAutoApproves(rec, req) {
		c.setStatus(func() { track(&c.rec) })
	} else {
		c.update(track)
	}
	if err := answerer.AnswerApproval(req, allow, message); err != nil {
		err = fmt.Errorf("answer the permission prompt: %w", err)
		if errors.Is(err, errNoApprovalAnswer) {
			c.forgetAnswered(req.ID)
			return err
		}
		c.approvalFailed(err)
		return err
	}
	return nil
}

// approvalFailed stops the process an answer could not reach.
func (c *conv) approvalFailed(err error) {
	c.setStatus(func() { c.lastErr = err.Error() })
	c.stopProcess("")
}
