package wsagent

import (
	"encoding/json"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
)

// replayCompaction reconstructs only an unfinished lifecycle. Finished
// historical compactions must not queue another restore on every rejoin.
func (c *conv) replayCompaction(ev wslive.Event) {
	c.replayCompactionSeq(ev, 0)
}

func (c *conv) replayCompactionSeq(ev wslive.Event, seq uint64) {
	// Only a dispatched command can complete a frozen cut. A holder
	// may replay compact events even after its checkpoint was saved.
	if c.frozenCut() && c.rec.PendingCompaction.Stage != compactStageRunning {
		return
	}
	// A previous command's result cannot complete or invalidate a later
	// request, even when the later one is still queued for dispatch.
	if pc := c.rec.PendingCompaction; pc != nil && seq > 0 && seq <= pc.AfterSeq &&
		(pc.Stage == compactStageRunning || pc.Stage == compactStageQueued) {
		return
	}
	if c.replayAbort != nil {
		c.replayAbort.compaction = true
	}
	switch ev.Phase {
	case wslive.CompactStart:
		c.compacting = true
		c.replayOpenedCompaction = true
		c.replayCompactEnded, c.replayCompactFailed = false, false
	case wslive.CompactEnd:
		c.compacting = false
		c.replayOpenedCompaction = false
		c.replayCompactEnded, c.replayCompactFailed = c.tracksNativeHandoff(), false
	case wslive.CompactFailed:
		c.compacting = false
		c.replayOpenedCompaction = false
		c.replayCompactFailed, c.replayCompactEnded = c.tracksNativeHandoff(), false
	}
}

func (c *conv) compactCommandConfirmed(turnErr string, compactCommand bool) bool {
	if turnErr != "" || c.summaryReason == wslive.TurnAborted || (!compactCommand && !c.turn) {
		return false
	}
	return c.r.opts.Backends[c.rec.Backend].CompactionProtocol().CommandEndConfirms
}

// settleQuietReplayedCompaction closes a compaction lifecycle opened during
// quiet holder replay without emitting live ring entries or inferred-compaction
// restores. It returns true when it cleared c.compactCommand or c.compacting.
func (c *conv) settleQuietReplayedCompaction(confirmed bool) bool {
	if !c.replayOpenedCompaction {
		return false
	}
	c.replayOpenedCompaction = false
	settled := false
	if c.compactCommand && c.summaryPending == nil {
		c.compactCommand = false
		settled = true
	}
	if c.compacting {
		c.compacting = false
		c.live.clearReplayedCompaction()
		if c.tracksNativeHandoff() {
			c.replayCompactEnded, c.replayCompactFailed = confirmed, !confirmed
		}
		settled = true
	}
	return settled
}

// Both normal rejoin and dead-session recovery end replay here. Workers
// first reconcile the persisted command with the replayed outcome.
func (c *conv) reconcileCompactionReplay() {
	c.replayOpenedCompaction = false
	if c.r.durableProcess(c.rec.Backend) {
		return
	}
	defer c.publishCompaction(false)
	if c.tracksNativeHandoff() {
		c.reconcileWorkerCompactionReplay()
	}
	if !c.compacting {
		return
	}
	if c.turn || c.compactCommand {
		c.armCompactWatchdog()
		return
	}
	// No command or turn remains to produce a completion boundary.
	failed := wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: "compaction ended before daemon reattached"}
	c.compactEvent(failed)
	c.apply(failed)
}

func (c *conv) reconcileWorkerCompactionReplay() {
	if c.replayCompactFailed {
		if c.frozenCut() {
			c.abandonStandaloneCut("replayed compaction failed")
			c.compactCutResume = false
		}
		c.replayCompactFailed, c.replayCompactEnded = false, false
		c.compacting, c.compactResume, c.compactResumeInternal, c.compactCommand = false, false, false, false
		c.compactOrigin = ""
		if c.rec.PendingCompaction != nil {
			c.update((*Record).cancelPendingCompaction)
		}
		return
	}
	if c.replayCompactEnded {
		c.replayCompactEnded = false
		c.compacting, c.compactCommand = false, false
		if c.compactResume {
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		}
		return
	}
	if pc := c.rec.PendingCompaction; pc != nil && pc.Stage == compactStageRunning && !c.compacting {
		// Non-quiet replay processed CompactEnd or CompactFailed while c.replaying
		// was true; reconcile disk PendingCompaction with the resulting memory state.
		c.compactCommand = false
		if c.compactResume {
			c.persistWorkerPendingCompaction(compactStageCompleted, 0)
		} else {
			c.update((*Record).cancelPendingCompaction)
		}
	}
}

// drainCompaction retains an already dispatched request's volatile resume
// intent for a bounded portion of graceful shutdown. It starts no pending
// requests and leaves a slow harness running under its holder.
func (c *conv) drainCompaction() {
	if !c.compactCommand || c.events == nil {
		return
	}
	// Leave room in the daemon's five-second successor lock budget for its
	// proxy drain and the existing one-second partial-line flush.
	timer := time.NewTimer(500 * time.Millisecond)
	defer timer.Stop()
	for c.compactCommand || c.compacting {
		select {
		case ev, ok := <-c.events:
			if !ok {
				return
			}
			c.handle(ev)
		case <-timer.C:
			return
		}
	}
	if !c.turn && c.compactResume && c.compactNote != "" {
		c.compactIdle()
	}
}

const claudeRecoveryContextAsk = "ws-recovery-context"

// Query only harnesses with a documented usage request. The answer, not
// replayed usage, becomes the first live observation after reattachment.
// A Claude worker asks too: its process runs the same control channel, and
// a worker resumed or rejoined at idle above its hard point compacts before
// its next input instead of after one more turn.
func (c *conv) queryRecoveryUsage() {
	var p *claudeProcess
	switch proc := c.proc.(type) {
	case claudeProcess:
		p = &proc
	case *claudeProcess:
		p = proc
	}
	if p == nil {
		return
	}
	c.compactUsageFresh = false
	p.send(claudeProtocol{}.requestLine(claudeRecoveryContextAsk, map[string]any{"subtype": "get_context_usage"}))
}

func (m *claudeMapper) recoveryContextUsage(l claudeLine) []Event {
	var d struct {
		TotalTokens  *int64 `json:"totalTokens"`
		RawMaxTokens int64  `json:"rawMaxTokens"`
	}
	if l.Response.Subtype != "success" || json.Unmarshal(l.Response.Response, &d) != nil || d.TotalTokens == nil || *d.TotalTokens < 0 || d.RawMaxTokens <= 0 {
		return nil
	}
	m.compactWindow, m.compactModel = d.RawMaxTokens, m.model
	m.context = &wslive.UsageContext{Tokens: d.TotalTokens}
	return []Event{m.status()}
}
