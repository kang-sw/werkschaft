package wsagent

import (
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

func workerHolderMatches(rec Record, meta holderSession, child *wsholder.ChildStatus) bool {
	kind := meta.Kind == holderKindAgentWorker && meta.Backend == rec.Backend
	return kind && meta.ReplyID == rec.ReplyID && meta.Cwd == rec.workDir() &&
		meta.Capability == capabilityHash(rec.Capability) &&
		child != nil && rec.HostPID > 0 && child.PID == rec.HostPID
}

// clearWorkerRejoin resets loop-owned per-process worker rejoin state whenever
// c.proc is cleared or ends.
func (c *conv) clearWorkerRejoin() {
	c.workerRejoined = false
	c.workerMCPEnv = nil
	c.rejoinIncompleteLogged = false
	c.rejoinIncompleteTimeoutLogged = false
	c.rejoinIncompleteSince = time.Time{}
}

// Restore only after the holder identity, including its harness PID, matches.
// An absent or stale HTTP route waits for a safe idle restart, just as leads do.
// token and endpoint are restoreToken's: they replace the recorded association
// in a copy of the saved environment. A worker whose record shows it held a
// token but that got none is stale too, never attached with the recorded value.
func (c *conv) restoreWorkerMCP(token, endpoint string) {
	rec := c.record()
	unissued := token == "" && (rec.Capability != "" || rec.MCPEnv[EnvPiToken] != "")
	if !unissued && (rec.WebResearchOnly || !c.r.opts.Backends[rec.Backend].WorkerHTTPMCP) {
		return
	}
	logOutcome := func(outcome string) {
		fmt.Fprintf(c.r.opts.Log, "agent %s: worker MCP rejoin: %s\n", rec.ReplyID, outcome)
	}
	switch {
	case rec.MCPToken == "":
		logOutcome("no saved token")
	case rec.MCPHolder != rec.HolderID:
		logOutcome("token holder mismatch")
	case !c.r.servesMCPURL(rec.MCPURL):
		logOutcome("URL mismatch")
	case rec.MCPEnv == nil:
		logOutcome("no saved environment")
	case c.workerMCPEnv == nil:
		logOutcome("no captured harness environment")
	case unissued:
		logOutcome("no capability token issued")
	default:
		env := maps.Clone(rec.MCPEnv)
		if token != "" {
			env[EnvPiToken], env[EnvPiEndpoint] = token, endpoint
		}
		session := c.r.attachMCP(rec.ReplyID, rec.MCPToken, env, rec.workDir(), rec.HostPID, rec.Backend)
		if session != nil {
			level := PermissionLevel(rec.MCPEnv[EnvPermissionLevel])
			c.bindMCPFileWrites(session, rec, level)
			spec := StartSpec{MCPSession: session}
			c.decideScratchWrites(rec, Profile{WSTools: c.workerAllowedTools}, &spec, level)
			c.rejoinExecCutover(rec)
			c.r.markMCPNativeReadsRemoved(rec.ReplyID, nativeReadsRemovedForRecord(rec))
			session.Started(c.workerMCPEnv, rec.HostPID)
			c.noteMCPNamespaceAttach(rec, rec.MCPToken, c.isShardHolder(), true)
			logOutcome("restored")
			if c.r.takeMCPWaitMiss(rec.MCPToken) {
				logOutcome("missed wait before restoration")
				// The missed request may have cost the process its ws
				// tools: replayDone checks them once.
				c.rejoinMCPCheck = true
			}
		}
		return
	}
	c.r.clearPendingMCPRecovery(rec.ReplyID)
	c.mcpStale = true
}

// retireCrossHarnessWorker ends the held process of a cross-harness worker
// record (admitWorkerRecord refuses it). checkReattach calls it only after
// the holder passed the ownership match and the rejected-holder guard; a
// mismatched holder is never stopped. Replay, events, and the MCP bearer were
// never opened.
//   - The closed record stays listable with the cross-harness refusal as
//     its error.
//   - An open turn settles failed with that reason, as a process gone at
//     rejoin does (processGone).
//   - A failed stop keeps the holder in the record and the detached
//     association, publishes nothing, and says so. The conversation stays
//     replaying (it submits nothing), and each heartbeat's checkReattach
//     tries the stop again (crossHarnessRetiring), as a downgrade retirement
//     does. Any stopProcess (a user's Stop) retries it too (retryRetirement),
//     never through the detached stream's Close, and a close is refused
//     while it fails (errHolderNotEnded).
func (c *conv) retireCrossHarnessWorker(hp holderProcess) {
	refusal := c.r.admitWorkerRecord(c.record())
	if refusal == nil {
		return
	}
	reason := refusal.Error()
	id := c.rec.HolderID
	if !c.crossHarnessRetiring {
		hp.Detach()
		c.events = nil
	}
	if err := c.r.opts.Holders.Stop(id); err != nil && !exitAckPending(err) &&
		(!errors.Is(err, wsholder.ErrUnknownHolder) || errors.Is(err, wsholder.ErrUnknownHolderIncomplete)) {
		c.crossHarnessRetiring = true
		// The next beat asks again; replaying keeps checkReattach running.
		c.replayAsked = false
		msg := fmt.Sprintf("%s; the session's previous process could not be ended (holder %s): %v", reason, id, err)
		if msg != c.lastErr {
			c.setStatus(func() { c.lastErr = msg })
			fmt.Fprintf(c.r.opts.Log, "agent %s: end cross-harness worker holder %s: %v\n", c.rec.ReplyID, id, err)
			c.writeRegistration()
		}
		return
	}
	// The orphan sweep may already have taken its inventory for this scan.
	c.r.holders.reject(id)
	c.crossHarnessRetiring = false
	c.replaying, c.replayAsked = false, false
	// A failed attempt's stop error no longer applies.
	c.setStatus(func() { c.proc, c.lastErr = nil, reason })
	c.clearWorkerRejoin()
	c.r.revokeToken(c.rec.ReplyID)
	// The holder and the credentials it carried go in one write. A daemon
	// that dies right after it leaves an open turn the next load settles
	// with this reason (interrupted).
	c.update(func(rec *Record) {
		rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
		rec.HandedOffAt = ""
		rec.Capability = ""
		rec.forgetMCP()
	})
	// processEnded settles an open turn failed with the reason the rejoin
	// set; crossHarnessRetired then makes this matching-holder stop's only
	// registration write (the mismatch and gone paths keep their own).
	c.processEnded()
	c.crossHarnessRetired()
}

// retiringHolder reports a retirement whose holder stop failed: a downgrade
// (workerRetiring) or a cross-harness one (crossHarnessRetiring). Its c.proc is a
// stream it already detached, kept until the holder's own stop succeeds.
func (c *conv) retiringHolder() bool {
	return c.workerRetiring || c.crossHarnessRetiring
}

// retryRetirement tries a retiringHolder's holder stop again, from the
// heartbeat (checkReattach, wake) or from any stopProcess or close. A
// failure keeps the holder in the record and the retry armed. Only the
// heartbeat's success wakes retained input: a deliberate Stop leaves it held
// for the next send (Runner.Stop), and a close drops it.
func (c *conv) retryRetirement(hp holderProcess, wake bool) {
	if c.workerRetiring {
		c.retireDowngradedWorker(hp, wake)
		c.crossHarnessRetired()
		return
	}
	c.retireCrossHarnessWorker(hp)
}

// crossHarnessRetired closes a cross-harness rejoin on whichever path ended it:
//   - the holder was ended (retireCrossHarnessWorker);
//   - it was gone (processGone);
//   - it failed the ownership match;
//   - a downgrade retired it.
//
// Preserve the refusal and retirement timestamp on the historical record.
// Retirement must finish before the conversation can close.
func (c *conv) crossHarnessRetired() {
	if !c.crossHarnessRejoin || c.retiringHolder() || c.rec.HolderID != "" {
		return
	}
	refusal := c.r.deadBindingRefusal(c.record(), "")
	if refusal == nil {
		return
	}
	c.crossHarnessRejoin = false
	c.setStatus(func() { c.lastErr, c.wakeRefused = refusal.Error(), true })
	c.update(func(rec *Record) { rec.LastActiveAt = c.r.opts.Now().UTC().Format(time.RFC3339) })
	c.closeDeadAfterRefusal(refusal)
	if !c.closedMirror.Load() {
		c.writeRegistration()
	}
}

// A parent's activity stamp denotes settlement only without any later input.
// Strict ordering deliberately adopts equal and same-second timestamps.
func downgradeSettledChild(child, parent Record) bool {
	if !child.heldWorker() || !child.TurnOpen || child.TurnStartedAt == 0 ||
		child.Parent == nil || child.Parent.Kind != ParentConversation ||
		parent.TurnOpen || parent.LastTurn == nil ||
		parent.Sends > parent.LastTurn.Mark || len(parent.Mail) != 0 || len(parent.Queued) != 0 {
		return false
	}
	switch parent.LastTurn.Result.Status {
	case TurnDone, TurnFailed, TurnInterrupted:
	default:
		return false
	}
	settled, err := time.Parse(time.RFC3339, parent.LastActiveAt)
	return err == nil && time.UnixMilli(child.TurnStartedAt).Before(settled)
}

// errHolderNotEnded marks a close refused because a retiringHolder's holder
// stop failed again: the conversation stays open, with its heartbeat retry,
// so the live holder is never left without one; a later close retries.
var errHolderNotEnded = errors.New("retiring holder not ended")

// closeRetired retries a retiringHolder's stop before a close marks the
// conversation closed, and refuses the close while it still fails.
func (c *conv) closeRetired() error {
	if !c.retiringHolder() {
		return nil
	}
	if hp, ok := c.proc.(holderProcess); ok {
		c.retryRetirement(hp, false)
	}
	if !c.retiringHolder() {
		return nil
	}
	return categorized(errHolderNotEnded, conflict("the conversation stays open: its retiring process could not be ended (%s); close it again to retry", c.lastErr))
}

// This runs after ownership validation and before requesting replay. Retiring
// the downgrade-fenced turn must not publish a second report to its parent.
// wake (the heartbeat's attempts) signals the inbox once it succeeds.
func (c *conv) retireDowngradedWorker(hp holderProcess, wake bool) bool {
	rec := c.record()
	if !c.workerRetiring {
		if rec.Parent == nil || rec.Parent.Kind != ParentConversation {
			return false
		}
		parent := c.r.resident(rec.Parent.ReplyID)
		if parent == nil || !downgradeSettledChild(rec, parent.record()) {
			return false
		}
		c.workerRetiring = true
		hp.Detach()
		c.events = nil
	}
	// Keep the detached association until Stop succeeds. A failed Stop may
	// already have removed the holder, so retry before the ordinary list/gone
	// path, which would publish a second terminal result for this turn.
	if err := stopHolder(c.r.opts.Holders, rec.HolderID); err != nil && !exitAckPending(err) {
		c.setStatus(func() { c.lastErr = fmt.Sprintf("retire downgraded worker: %v", err) })
		return true
	}
	c.setStatus(func() { c.proc, c.lastErr = nil, "" })
	c.clearWorkerRejoin()
	c.r.revokeToken(rec.ReplyID)
	// Worker rejoin retirement is nonterminal (the held worker may run
	// again): sample waits first; the refreshHolding below reconciles any
	// source that changes after this write.
	waitsInactive := c.waitsInactive()
	waitsNow := c.r.opts.Now().UnixMilli()
	c.update(func(rec *Record) {
		clearActiveTurn(rec)
		rec.TurnOpen = false
		settleActivityIfWaitsInactive(rec, waitsNow, waitsInactive)
		rec.HandedOffAt = ""
		rec.HolderID, rec.HostPID, rec.HolderSeq = "", 0, 0
		rec.Capability = ""
		rec.forgetMCP()
		// Reconcile only sends covered by the retired turn so voidCancelled/Close
		// emit no spurious abnormal-exit notice while later queued/held sends stay live.
		covered := min(rec.TurnMark, rec.Sends)
		if covered == 0 && len(rec.Queued) == 0 && len(rec.Steered) == 0 && rec.Drained > 0 {
			covered = min(rec.Drained, rec.Sends)
		}
		if covered > rec.Voided {
			rec.Voided = covered
		}
		if c.voided < rec.Voided {
			c.voided = rec.Voided
		}
		for send := range c.deliverySenders {
			if send <= c.voided {
				delete(c.deliverySenders, send)
			}
		}
	})
	c.setStatus(func() { c.turn = false })
	c.replaying, c.replayAsked = false, false
	if c.live.diskHold {
		// The retired process's replay never folds the recovery file; the
		// fold lifts the hold, so it writes the file.
		c.finishAgyNativeReplay(false)
	}
	c.workerRetiring = false
	c.seqDirty, c.live.ringDirty = false, false
	c.refreshHolding()
	c.writeRegistration()
	if parent := c.r.resident(rec.Parent.ReplyID); parent != nil {
		parent.signalSpawn()
	}
	// Inbox signals consumed while retirement was retrying could not kick.
	// Recheck the retained input now that this child may launch a new turn,
	// unless a deliberate Stop or close ended it.
	if wake {
		c.signalInbox()
	}
	return true
}
