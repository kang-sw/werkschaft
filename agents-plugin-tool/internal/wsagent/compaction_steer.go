package wsagent

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/kang-sw/devenv/internal/wsaudit"
)

// Mid-turn compaction steering: hard-cap and pre-hard milestone guidance
// delivered to a running turn, and the replies that confirm or refuse it.

// compactQueuedForIdle reports a compaction request that is only waiting for
// the idle boundary (a mid-turn ws/compact, or one restored after a restart):
// nothing is dispatched or rotating yet, so the open turn is what delays it.
// Hard-cap enforcement must keep working for such a turn; otherwise a long
// tool loop that never ends its turn outgrows the cap unchecked.
func (c *conv) compactQueuedForIdle() bool {
	req := c.compactPending
	return req != nil && !c.compacting && !c.compactCommand
}

// compactionSteerer is an optional narrow interface implemented by a steerer
// that delivers mid-turn compaction guidance directly (including fire-and-forget
// worker nudges on harnesses whose user/mail ItemSteer stays GradeUnsupported).
type compactionSteerer interface {
	steerCompaction(text string) (string, error)
}

func (c *conv) allowsCompactionSteer() bool {
	if c.proc == nil {
		return false
	}
	if !c.leadLikeCompaction() && c.r.lifecycle(c.rec.Backend).NoWorkerCompactionSteer {
		return false
	}
	st := controlsFor(c.proc).steer
	if st == nil {
		return false
	}
	if c.caps == nil || c.caps.Allows(ItemSteer) {
		return true
	}
	// A worker backend that keeps ItemSteer=GradeUnsupported (no recoverable
	// user/mail steer) can still deliver fire-and-forget compaction nudges by
	// implementing compactionSteerer while leaving NoWorkerCompactionSteer false.
	_, ok := st.(compactionSteerer)
	return !c.rec.Lead && ok
}

func (c *conv) canSteerCompaction() bool {
	return c.turn && c.proc != nil && !c.quitting && !c.replaying && !c.wrapHold && !c.closedMirror.Load() && !c.hiddenMirror.Load() &&
		!c.compacting && !c.compactCommand && (c.compactPending == nil || c.compactQueuedForIdle()) && !c.compactHardHandled && !c.compactHardIssued && !c.compactInterruptOwned() &&
		c.compactCut.issued == nil && c.allowsCompactionSteer() &&
		// A turn that outlived its checkout's release gets no guidance.
		c.released() == ""
}

// steerCompaction delivers mid-turn compaction guidance. For leads it fires
// only at or above hard (live usage for the first warning and one completed
// tool batch for each subsequent warning). For steer-capable workers it also
// delivers one non-destructive escalating steer per granular pre-hard
// milestone band at tool-call boundaries, without cancelling the running turn.
func (c *conv) steerCompaction(boundary bool) {
	if !c.canSteerCompaction() {
		return
	}
	c.refreshCompaction()
	ctl := controlsFor(c.proc)
	st := ctl.steer
	if st == nil {
		return
	}
	if !c.aboveCompactHard() {
		if boundary {
			if c.holdsNotices(ctl) {
				// The in-flight ws MCP call's end re-runs only the milestone
				// branch (steerDeferredMilestone from inboxChanged).
				c.compactMilestoneDeferred = !c.leadLikeCompaction()
			} else {
				c.compactMilestoneDeferred = false
				c.steerWorkerMilestone(st)
			}
		}
		return
	}
	// Past hard the hard-steer path owns guidance; a deferred milestone is moot.
	c.compactMilestoneDeferred = false
	if c.compactHardSteerID != "" ||
		(c.compactHardSteered && (c.r.lifecycle(c.rec.Backend).SingleHardCompactionSteer ||
			!boundary && !c.canResendZeroToolHardSteer())) {
		return
	}
	hard := c.compactHard.Point(c.compactWindow)
	var text string
	if c.rec.CompanionRole == companionRoleBody {
		// A companion-body session cannot call ws/compact: only ask it to end
		// the turn so the daemon-managed rotation can run.
		text = fmt.Sprintf("Context usage is %s and has passed the hard point of %s. Wrap up and end your turn now so the session can be refreshed.", compactTokenCount(c.compactTokens), compactTokenCount(hard))
	} else if c.compactPending != nil && !c.compactHardSteered {
		// ws/compact is already queued: calling it again changes nothing, only
		// ending the turn lets it run.
		text = fmt.Sprintf("Context usage is %s and has passed the hard point of %s. Your ws/compact request is queued and cannot run while your turn is open: stop calling tools and end your turn now so compaction can run and work can continue.", compactTokenCount(c.compactTokens), compactTokenCount(hard))
	} else if c.compactHardSteered {
		text = fmt.Sprintf("Hard %s, +%.0f%% (%s). STOP starting any new reads, edits, or other tool calls: call ws/compact or end your turn immediately for auto-compaction and continuation (abrupt forced cut at 120%% or after two more model steps).", compactTokenCount(hard), (c.compactTokens/hard-1)*100, compactTokenCount(c.compactTokens))
	} else if !c.leadLikeCompaction() {
		text = c.workerHardSteerText(hard)
	} else {
		text = fmt.Sprintf("Context usage is %s and has reached the hard point of %s. STOP starting any new reads, edits, or other tool calls. %s End your turn immediately so compaction can run and work can continue (abrupt forced cut triggers at 120%% or after two more model steps).", compactTokenCount(c.compactTokens), compactTokenCount(hard), c.compactionStateInstruction())
	}
	id, err, refused := c.deliverCompactionSteer(st, text)
	if refused || err != nil {
		return
	}
	if c.compactHardSteered && !boundary {
		c.compactHardSteerAt = c.r.opts.Now()
		c.compactZeroToolSteers++
		c.compactZeroToolStepPending = false
	}
	if id == "" {
		if !c.compactHardSteered {
			c.compactHardStepPending = false
			c.compactZeroToolStepPending = false
			c.compactHardSteerAt = c.r.opts.Now()
		}
		c.compactHardSteered = true
	} else if !c.compactHardSteered {
		c.compactHardSteerID = id
	}
}

// steerDeferredMilestone re-evaluates a pre-hard milestone that a tool
// boundary skipped only because holdsNotices held it (a replacesTurn harness
// with a ws MCP call in flight). The call's end signals the inbox, so
// inboxChanged runs this once mcpCalls returns to zero. It re-runs only the
// milestone branch, never steerCompaction(true): an MCP call's end is not a
// tool boundary, and past hard a boundary hard steer would bypass the
// zero-tool resend bookkeeping. Turn start/end and compaction reset the flag.
func (c *conv) steerDeferredMilestone() {
	if !c.compactMilestoneDeferred {
		return
	}
	if !c.turn {
		c.compactMilestoneDeferred = false
		return
	}
	if !c.canSteerCompaction() {
		return
	}
	c.refreshCompaction()
	ctl := controlsFor(c.proc)
	if ctl.steer == nil || c.aboveCompactHard() {
		c.compactMilestoneDeferred = false
		return
	}
	if c.holdsNotices(ctl) {
		return
	}
	c.compactMilestoneDeferred = false
	c.steerWorkerMilestone(ctl.steer)
}

func (c *conv) deliverCompactionSteer(st steerer, text string) (id string, err error, refused bool) {
	// canSteerCompaction's release check is a snapshot; the steer is
	// admitted against it once more, and a refused one is dropped quietly.
	if checkout := c.admitInput(func() {
		if p, ok := c.proc.(durableSteerProcess); ok && c.rec.DurableTurn != nil {
			err = p.submitSteer(c.rec.DurableTurn.ID, durableSteer{ID: newReportID(), Text: text})
		} else if advisory, ok := st.(interface{ steerCompaction(string) (string, error) }); ok {
			id, err = advisory.steerCompaction(text)
		} else {
			err = st.Steer(text)
		}
	}); checkout != "" {
		c.dropReleasedInput("compaction guidance", checkout)
		return "", nil, true
	}
	if errors.Is(err, errCompactionSteerTurnSettled) {
		return "", nil, true
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: steer compaction guidance: %v\n", c.rec.ReplyID, err)
		return id, err, false
	}
	c.noteCodexGuidance(text)
	line, meta := fmt.Sprintf("agent %s: compaction guidance steer sent", c.rec.ReplyID), map[string]any{}
	if id != "" {
		line += " " + id
		meta["id"] = id
	}
	fmt.Fprintln(c.r.opts.Log, line)
	c.recordSystemAudit("compaction_steer_sent", meta)
	return id, nil, false
}

// steerWorkerMilestone injects one non-destructive mid-turn steer per granular
// pre-hard milestone band at a tool-call boundary for steer-capable workers.
// Backends with SingleHardCompactionSteer still receive each distinct milestone
// band once (never repeated on every tool step) without interrupting the turn.
func (c *conv) steerWorkerMilestone(st steerer) {
	if c.leadLikeCompaction() || c.rec.CompanionRole == companionRoleBody || c.compactInternalTurn ||
		c.compactPending != nil || c.compactHardSteered || c.compactHardSteerID != "" || c.compactWorkerSteerID != "" ||
		!c.compactUsageFresh || !c.compactAdvisoryEnabled {
		return
	}
	bandIdx, bands := c.workerCompactionBandIndex(c.compactTokens, c.compactWindow)
	if bandIdx == 0 || bandIdx <= c.compactWorkerBand {
		return
	}
	soft := c.compactAdvisory.Point(c.compactWindow)
	hard := c.compactHard.Point(c.compactWindow)
	text := c.workerMilestoneSteerText(soft, hard, bandIdx, bands)
	id, err, refused := c.deliverCompactionSteer(st, text)
	if refused || err != nil {
		return
	}
	if id == "" {
		c.compactWorkerBand = bandIdx
	} else {
		c.compactWorkerSteerID = id
		c.compactWorkerSteerBand = bandIdx
	}
}

func (c *conv) workerCompactCallHint() string {
	if c.workerPermissionLevel == PermissionReadOnly {
		return "call ws/compact, then end your turn (or put resume state in your report)"
	}
	return "call ws/compact, then end your turn"
}

func (c *conv) workerMilestoneSteerText(soft, hard float64, bandIdx int, bands []float64) string {
	cur := compactTokenCount(c.compactTokens)
	softLabel := compactTokenCount(soft)
	hardLabel := "none"
	progress := 0.0
	if !math.IsInf(hard, 0) && !math.IsNaN(hard) && hard > 0 {
		hardLabel = compactTokenCount(hard)
		if hard > soft {
			progress = (bands[bandIdx-1] - soft) / (hard - soft)
		}
	}
	callHint := c.workerCompactCallHint()
	switch {
	case bandIdx == 1:
		return fmt.Sprintf("Context is at ~%s (soft %s, hard %s; checkpoint %d/%d). Continue if you are close to finishing; otherwise, at your judgment, wrap up the current step and %s so the next segment starts clean.", cur, softLabel, hardLabel, bandIdx, len(bands), callHint)
	case progress >= 2.0/3.0-1e-9 || (len(bands) >= 3 && bandIdx == len(bands)):
		if c.workerPermissionLevel == PermissionReadOnly {
			return fmt.Sprintf("Context is getting close to the hard cap (~%s / %s; checkpoint %d/%d). Finish only the current atomic step — do not start another batch of reads or tool calls. Only finish your report if all gathering is already complete and only the final answer remains; otherwise call ws/compact now and end your turn.", cur, hardLabel, bandIdx, len(bands))
		}
		return fmt.Sprintf("Context is getting close to the hard cap (~%s / %s; checkpoint %d/%d). Finish only the current atomic step — do not start another batch of reads, edits, or other tool calls; call ws/compact now and end your turn.", cur, hardLabel, bandIdx, len(bands))
	default:
		return fmt.Sprintf("Context has reached ~%s (soft %s, hard %s; checkpoint %d/%d). If you have more than a quick step left, wrap up at the next clean boundary and %s so the next segment starts clean.", cur, softLabel, hardLabel, bandIdx, len(bands), callHint)
	}
}

func (c *conv) workerHardSteerText(hard float64) string {
	cur := compactTokenCount(c.compactTokens)
	hardLabel := compactTokenCount(hard)
	if c.workerPermissionLevel == PermissionReadOnly {
		return fmt.Sprintf("Hard compaction threshold reached (~%s / %s). STOP starting any new reads or other tool calls: call ws/compact now (or finish emitting an already-ready report) and end your turn immediately; abrupt forced cut triggers at 120%% or after two more model steps.", cur, hardLabel)
	}
	return fmt.Sprintf("Hard compaction threshold reached (~%s / %s). STOP starting any new reads, edits, or other tool calls: call ws/compact now and end your turn immediately; abrupt forced cut triggers at 120%% or after two more model steps.", cur, hardLabel)
}

func (c *conv) compactSteerAnswered(reply compactSteerReply) {
	if reply.id == c.compactHardSteerID {
		c.compactHardSteerID = ""
		if reply.refusal == "" {
			if !c.compactHardSteered {
				c.compactHardStepPending = false
				c.compactZeroToolStepPending = false
				c.compactHardSteerAt = c.r.opts.Now()
			}
			c.compactHardSteered = true
		} else {
			c.compactHardSteered = false
		}
	}
	if reply.id == c.compactWorkerSteerID {
		band := c.compactWorkerSteerBand
		c.compactWorkerSteerID, c.compactWorkerSteerBand = "", 0
		if reply.refusal == "" && band > c.compactWorkerBand {
			c.compactWorkerBand = band
		}
	}
	meta, suffix := map[string]any{}, ""
	if reply.id != "" {
		meta["id"], suffix = reply.id, " "+reply.id
	}
	if reply.refusal != "" {
		fmt.Fprintf(c.r.opts.Log, "agent %s: the harness refused compaction guidance: %s\n", c.rec.ReplyID, reply.refusal)
		meta["refusal"] = reply.refusal
		c.recordSystemAudit("compaction_steer_refused", meta)
		return
	}
	fmt.Fprintf(c.r.opts.Log, "agent %s: the harness accepted compaction guidance%s\n", c.rec.ReplyID, suffix)
	c.recordSystemAudit("compaction_steer_accepted", meta)
}

// recordSystemAudit records one daemon-derived wsaudit.KindSystem envelope
// when the process's capture takes synthetic events; otherwise it is a no-op.
func (c *conv) recordSystemAudit(subkind string, meta map[string]any) {
	recorder, ok := c.proc.(auditSyntheticRecorder)
	if !ok {
		return
	}
	ev, err := wsaudit.NewEnvelope(c.rec.ReplyID, c.rec.Backend, c.r.opts.Now(), wsaudit.KindSystem)
	if err != nil {
		return
	}
	ev.Subkind = subkind
	ev.Meta = meta
	recorder.recordAuditEvent("", ev)
}

func (c *conv) clearCompactionSteerReplies() {
	c.compactHardSteerID = ""
	c.compactWorkerSteerID, c.compactWorkerSteerBand = "", 0
}

func compactTokenCount(tokens float64) string {
	if tokens < 1000 {
		return fmt.Sprintf("%.0f", tokens)
	}
	return strings.TrimSuffix(fmt.Sprintf("%.1f", tokens/1000), ".0") + "k"
}
