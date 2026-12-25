package wsagent

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// compactBoundaryClock advances before mapped events enter the process queue.
// The conversation can be behind that queue while the adapter has already
// seen the next tool start, model output, or the natural end of the turn.
type compactBoundaryClock struct{ atomic.Uint64 }

type compactBoundaryStamp struct {
	clock *compactBoundaryClock
	step  uint64
}

func (clock *compactBoundaryClock) observe(events []Event, replay bool) {
	for i := range events {
		ev := &events[i]
		switch {
		case ev.toolStarted, ev.TurnStart, ev.TurnEnd, ev.turnEnding, ev.Fatal != nil,
			ev.ModelContent, ev.ReasoningSummary != nil, ev.Live != nil && ev.Live.Kind == wslive.KindReply:
			clock.Add(1)
		case ev.ToolBoundary && !replay:
			ev.boundary = compactBoundaryStamp{clock, clock.Add(1)}
		}
	}
}

func (b compactBoundaryStamp) claim() bool {
	return b.clock != nil && b.clock.CompareAndSwap(b.step, b.step+1)
}

// A process that owns its model loop can make the decision at application
// time. The producer waits only for batches with a pending self request.
type compactBoundaryGate struct {
	done chan struct{}
	cut  bool
}

func (c *conv) armCompactBoundary(armed bool) {
	if proc, ok := c.proc.(interface{ armCompactBoundary(bool) }); ok {
		proc.armCompactBoundary(armed)
	}
}

func (p *werkLoop) armCompactBoundary(armed bool) { p.cutRequested.Store(armed) }

func (p *werkLoop) afterToolBatch(ctx context.Context) bool {
	ev := p.mapper.batches.finish(time.Now().UnixMilli(), false)
	if ev == nil {
		return false
	}
	ev.ToolBoundary = true
	if !p.cutRequested.Load() {
		p.deliver(*ev)
		return false
	}
	ev.boundary = compactBoundaryStamp{&p.boundaries, p.boundaries.Add(1)}
	gate := &compactBoundaryGate{done: make(chan struct{})}
	ev.boundaryGate = gate
	p.deliver(*ev)
	select {
	case <-gate.done:
		return gate.cut
	case <-ctx.Done():
		return false
	}
}

type compactTurnCut struct {
	attempted bool
	issued    *compactRequest
	// A rejoined queued request may still be awaiting the old daemon's
	// cut acknowledgement. It does not confer interrupt authority.
	recovered *compactRequest
}

func (c *conv) allowsCompactCut() bool {
	c.mu.Lock()
	caps := c.caps
	c.mu.Unlock()
	return caps != nil && caps.Allows(ItemInterrupt)
}

// stopsAtToolBoundary reports whether a self request on a harness without
// turn interrupt ends the turn at the completed tool batch: ws-managed
// rotation retires the holder before its separate summarizer starts, so the
// harness's own turn need not settle first. Only an explicit ws/compact stops:
// native auto-compaction reconciliation keeps the turn and its lean note.
// Daemon-hosted loops gate their boundary themselves.
func (c *conv) stopsAtToolBoundary(req *compactRequest) bool {
	return req != nil && req.selfQueued && req.target == nil && req.triggerPath == "manual" && !c.allowsCompactCut() &&
		c.r != nil && !c.r.durableProcess(c.rec.Backend) && c.wsManagedCompaction()
}

func (c *conv) compactQueuedGuidance(self bool) string {
	selfCut := self && c.compactPending != nil && c.compactPending.selfQueued
	if selfCut && c.wsManagedCompaction() && (c.allowsCompactCut() || c.stopsAtToolBoundary(c.compactPending)) {
		return ". This session stops once the current tool batch finishes; a separate summarizer writes the handoff and a fresh session continues the work. Make no further tool calls"
	}
	if selfCut && c.allowsCompactCut() {
		return ". Compaction waits for the current tool batch to finish, then requests an end to this turn. Make no further tool calls"
	}
	if self {
		return ". Stop calling tools and end your turn now: compaction runs after the turn ends"
	}
	return ". It runs once the target's current turn ends"
}

func (c *conv) compactInterruptOwned() bool {
	return c.compactCut.issued != nil || c.interruptAsked || c.modelWaitCancelling ||
		c.modelWaitFailErr != "" || c.compactHardInterrupt || c.compactHardAbort
}

// cutAtToolBoundary reports whether the boundary was handled by the self-cut
// path, including a previously issued cut still waiting for its turn end.
func (c *conv) cutAtToolBoundary(ev Event) bool {
	if c.compactCut.issued != nil {
		return true
	}
	req := c.compactPending
	if req == nil || !req.selfQueued || c.compactCut.attempted || c.compactInterruptOwned() ||
		!c.turn || c.proc == nil || c.replaying || c.wrapHold || c.closedMirror.Load() || c.hiddenMirror.Load() || c.quitting ||
		c.compacting || c.compactCommand || c.released() != "" {
		return false
	}
	stop := c.stopsAtToolBoundary(req)
	if !stop && !c.allowsCompactCut() || !ev.boundary.claim() {
		return false
	}
	c.compactCut.attempted = true
	c.disarmModelWait()
	if stop {
		// No interrupt is available: the turn ends here as an owned cut and
		// the rotation that follows retires the still-running holder.
		c.compactCut.issued = req
		fmt.Fprintf(c.r.opts.Log, "agent %s: compaction turn stop issued at completed tool batch\n", c.rec.ReplyID)
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
		return true
	}
	if ev.boundaryGate != nil {
		ev.boundaryGate.cut = true
	} else if err := c.proc.Interrupt(); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: compaction turn cut failed: %v\n", c.rec.ReplyID, err)
		return true
	}
	c.compactCut.issued = req
	c.recordLeadCut(req)
	fmt.Fprintf(c.r.opts.Log, "agent %s: compaction turn cut issued at completed tool batch\n", c.rec.ReplyID)
	return true
}

func (c *conv) consumeCompactCut(turnErr string, quiet bool) bool {
	req := c.compactCut.issued
	issued := req != nil
	if !issued {
		req = c.compactCut.recovered
	}
	if c.compactCut.attempted || c.compactPending != nil && c.compactPending.selfQueued {
		c.armCompactBoundary(false)
	}
	c.compactCut = compactTurnCut{}
	if quiet || req == nil || req != c.compactPending || c.summaryReason != wslive.TurnAborted {
		return false
	}
	if a := c.compactCutAttributor(); a != nil {
		if c.interruptAsked || turnErr != "" && !a.ownsCompactAbort(turnErr, issued, !issued) {
			return false
		}
	} else if !compactCutCancellation(turnErr) || !issued && turnErr != "" {
		return false
	}
	c.compactCutResume, c.compactCutRetried = req.resume, false
	return true
}

// Only a validated retired handoff can bridge a holderless daemon restart.
// The restored request owns a rotation, never another boundary interrupt.
func (c *conv) canResumeRetiredPiCut() bool {
	pc, req := c.rec.PendingCompaction, c.compactPending
	return c.compactCutAttributor() != nil && !c.rec.Lead && c.rec.TurnOpen && c.rec.TurnStartedAt != 0 &&
		pc != nil && pc.Stage == compactStageRetired && pc.Resume && !pc.ResumeInternal &&
		req != nil && (req.triggerPath == retiredSummaryTriggerPath || req.retiredSummary) && req.resume &&
		!c.closedMirror.Load() && !c.hiddenMirror.Load() && c.released() == "" && c.r.admitWorkerRecord(c.record()) == nil
}

// The durable record carries an existing queued/completed handoff from the
// held cut result until the successor prompt commits. A reopened handoff can
// resume work without reacquiring the original turn's interrupt authority.
func (c *conv) recordDurableCutCheckpoint() {
	if !c.r.durableProcess(c.rec.Backend) {
		return
	}
	if intent := workflowModeIntentOf(c.record()); intent != nil && !c.compactRotated && !c.replaying {
		// A workflow apply's fresh CompactEnd checkpoint landed (the
		// queued restart is already staged): persist the completed
		// mirror now so the queued stage is cleared durably, instead
		// of leaving a queued mirror behind a consumed intent for a
		// later restore to resurrect. Resume stays false: the note
		// rides the next genuine input.
		pc := pendingCompactionFromState(c.compactNote, false, false, c.compactOrigin)
		pc.Stage = compactStageCompleted
		if err := c.commitDurableRecord(func(rec *Record) {
			rec.PendingCompaction = pc
			rec.rebindUnanswered()
		}, nil); err != nil {
			c.durableTurnError("save workflow mode checkpoint handoff", err)
		}
		return
	}
	if !c.compactCutResume || !c.compactResume {
		return
	}
	pc := pendingCompactionFromState(c.compactNote, true, false, c.compactOrigin)
	pc.Stage = compactStageCompleted
	if err := c.update(func(rec *Record) {
		rec.PendingCompaction = pc
		rec.rebindUnanswered()
	}); err != nil {
		c.durableTurnError("save compacted context handoff", err)
	}
}

func (c *conv) retryCutContinuation() bool {
	if !c.compactCutResume && !c.frozenCut() {
		return false
	}
	c.compactResume = true
	c.retryCut()
	return true
}

func (c *conv) retryCut() {
	if !c.compactCutRetried && !c.closedMirror.Load() && !c.quitting {
		c.compactCutRetried = true
		c.signalInbox()
	}
}

// leverHoldCap bounds how long queued input waits, after a turn that
// carried a successful compaction lever call, for that compaction to start.
const leverHoldCap = 5 * time.Second

// holdForLever lifts the lever hold, ending its cap timer, and with arm
// starts it anew. Lifting submits nothing itself: the caller's own kick
// (a turn end's) or the compaction turn's end does.
func (c *conv) holdForLever(arm bool) {
	if c.leverStop != nil {
		c.leverStop()
	}
	c.leverC, c.leverStop = nil, nil
	if arm {
		c.leverC, c.leverStop = c.r.opts.Timer(leverHoldCap)
	}
}

// Only known cancellation diagnostics may acknowledge an owned interrupt.
// Provider failures remain failures even when the harness also marks abort.
func compactCutCancellation(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "", "aborted", "interrupted", "canceled", "cancelled", "context canceled", "request canceled", "request cancelled", "operation canceled", "operation cancelled", "operation aborted":
		return true
	}
	return false
}
