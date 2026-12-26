package wsagent

import (
	"net/http"
	"strings"

	"github.com/kang-sw/devenv/internal/wsflowmode"
)

// workflow_mode_apply.go admits a dashboard forced-rotation apply: it
// captures the currently effective workflow mode as the accepted target,
// persists that target (with its forced-rotation intent) before
// acknowledging, and queues the rotation that installs it. A later
// configuration edit never mutates an accepted target; once the accepted
// rotation lands, the newer edit simply reads as a fresh mismatch.

const workflowModeApplyTriggerPath = "workflow_mode_apply"

var (
	errWorkflowModeMismatch  = &requestError{status: http.StatusConflict, msg: "expected_mode_mismatch"}
	errWorkflowModeApplyBusy = &requestError{status: http.StatusConflict, msg: "conversation_busy"}
)

// workflowModeApplyResult is the apply action's success body. A queued
// admission answers from/to; an admission that finds the accepted mode
// already installed answers already_applied with the mode.
type workflowModeApplyResult struct {
	OK       bool   `json:"ok"`
	Status   string `json:"status"`
	FromMode string `json:"from_mode,omitempty"`
	ToMode   string `json:"to_mode,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

// workflowModeIntentOf reads a record's pending apply intent, trusting
// only a registered target that carries the forced-rotation marker.
// Anything else reads as no intent.
func workflowModeIntentOf(rec Record) *workflowModeIntent {
	intent := rec.PendingWorkflowMode
	if intent == nil {
		return nil
	}
	if _, ok := wsflowmode.Get(intent.Target); !ok || !intent.ForceRotate {
		return nil
	}
	return intent
}

// workflowModeReusableNote reports whether rec carries a completed,
// unconsumed compaction note that a rotation can reuse as its checkpoint
// instead of summarizing again. A note whose send count a newer daemon
// has overtaken (without the bound journal that would consume it) is
// stale and never reused.
func (c *conv) workflowModeReusableNote(rec Record) (string, bool) {
	pc := rec.PendingCompaction
	if pc == nil || pc.Stage != compactStageCompleted {
		return "", false
	}
	note := strings.TrimSpace(strings.TrimPrefix(pc.Note, compactionRestoreMarker))
	if note == "" {
		return "", false
	}
	if pc.RotatedAfterSends != nil && rec.Sends > *pc.RotatedAfterSends && !rec.matchesUnanswered() {
		return "", false
	}
	return note, true
}

// workflowModeReusableNoteBody strips the stale instructions that rode a
// completed checkpoint note (the static span appended at its compaction)
// from the body a workflow rotation reuses, so the delivered note carries
// the checkpoint prose without re-installing the previous mode's manual.
func (c *conv) workflowModeReusableNoteBody(rec Record, body string) string {
	body = strings.TrimSpace(strings.TrimPrefix(body, compactionRestoreMarker))
	for _, static := range []string{c.compactNoteStatic, c.restoreInstructionsText()} {
		if span := strings.TrimSpace(static); span != "" && strings.Contains(body, span) {
			body = strings.Replace(body, span, "", 1)
		}
	}
	return strings.TrimSpace(body)
}

// commitRecordPublishAfterPersist stages a record change on a private copy,
// persists it, and only then publishes it to c.rec. Unlike c.update (which
// mutates c.rec before the write), a failed write leaves no transient state
// for concurrent readers — the property the workflow-mode stamp settlement
// needs. A deferred persist keeps c.update semantics (dirty marking).
func (c *conv) commitRecordPublishAfterPersist(stage func(*Record)) error {
	if c.deferRecordPersist {
		return c.update(stage)
	}
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	next := c.rec
	c.mu.Unlock()
	stage(&next)
	if err := c.writeRecord(next); err != nil {
		return err
	}
	c.mu.Lock()
	c.rec = next
	c.recordDirty = false
	c.syncStateLocked()
	c.mu.Unlock()
	return nil
}

// restoreWorkflowModeStampIdentity puts a captured pre-rotation stamp
// back after a failed settlement retired the replacement process.
// Only the raw mode, its binding and the backend session identity are
// restored: the holder fields stay cleared by the retire, because that
// process is ending and resurrecting its holder ID/PID/seq into the
// live record would let a later start try to reattach a stale
// registration. The logical applied mode then validates through the
// still-valid backend session (matching session id/file in the
// binding); with no such positive evidence it reads as the logical
// wsflow baseline per decision (5573) instead of a synthesized stamp.
func (c *conv) restoreWorkflowModeStampIdentity(old Record) {
	_ = c.update(func(rec *Record) {
		rec.WorkflowModeApplied = old.WorkflowModeApplied
		rec.WorkflowModeBinding = old.WorkflowModeBinding
		rec.SessionID, rec.SessionFile = old.SessionID, old.SessionFile
	})
}

// ApplyWorkflowMode admits (or coalesces) a forced-rotation apply of the
// currently effective workflow mode for a hosted lead. expected, when
// the caller supplied one, must still name that effective mode.
func (r *Runner) ApplyWorkflowMode(id, expected string, hasExpected bool) (workflowModeApplyResult, error) {
	c, err := r.open(id)
	if err != nil {
		return workflowModeApplyResult{}, err
	}
	var (
		out    workflowModeApplyResult
		retErr error
	)
	ran := c.do(func() {
		if c.closedMirror.Load() {
			retErr = endedError(c.record())
			return
		}
		if c.boardRoute.Load() != nil || c.boardReplace.Load() != nil {
			retErr = ErrConversationBusy
			return
		}
		out, retErr = c.applyWorkflowMode(expected, hasExpected)
	})
	if !ran {
		if c.isParkedOut() {
			return r.ApplyWorkflowMode(id, expected, hasExpected)
		}
		return workflowModeApplyResult{}, endedError(c.record())
	}
	if retErr != nil {
		return workflowModeApplyResult{}, retErr
	}
	return out, nil
}

// workflowWriteAdmission is the lifecycle refusal every workflow write on a
// lead shares, naming the refused action as what. rotates adds the check that
// the session composes a workflow manual a rotation could reinstall. Runs on
// the conversation loop.
func (c *conv) workflowWriteAdmission(rec Record, what string, rotates bool) error {
	if !rec.Lead {
		return badRequest("%s applies to a lead session only", what)
	}
	if rec.ClosedAt != "" || rec.handedOff() || c.closedMirror.Load() || c.quitting {
		return endedError(rec)
	}
	if rec.cloneStaged {
		// An unpublished clone destination is a read-only snapshot, not
		// a session whose live process an apply may rotate.
		return errWorkflowModeApplyBusy
	}
	if rotates && !harnessInstructionsEligible(rec) {
		return badRequest("%s is unavailable for this session", what)
	}
	if c.deferRecordPersist {
		// A deferred record transition owns the write path; an intent
		// admitted into it could not be flushed atomically before the
		// acknowledgement, so the caller retries once it settles.
		return errWorkflowModeApplyBusy
	}
	return nil
}

// applyWorkflowMode runs on the conversation loop, so every busy check
// below serializes against dispatch, turns and summaries.
func (c *conv) applyWorkflowMode(expected string, hasExpected bool) (workflowModeApplyResult, error) {
	rec := c.record()
	if err := c.workflowWriteAdmission(rec, "workflow mode apply", true); err != nil {
		return workflowModeApplyResult{}, err
	}
	effective := c.r.resolveWorkflowMode(rec).EffectiveID
	if hasExpected && wsflowmode.ModeID(strings.TrimSpace(expected)) != effective {
		return workflowModeApplyResult{}, errWorkflowModeMismatch
	}
	applied := appliedWorkflowMode(rec)
	intent := workflowModeIntentOf(rec)
	if intent != nil && c.workflowModeDispatchable(intent) {
		if intent.Target == effective {
			return workflowModeApplyResult{OK: true, Status: "queued", FromMode: string(applied), ToMode: string(effective)}, nil
		}
		// An accepted rotation for an older target is still in flight;
		// never overwrite or lose it for a newer edit (including an
		// edit back to the applied mode).
		return workflowModeApplyResult{}, errWorkflowModeApplyBusy
	}
	if intent != nil && (c.compactPending != nil || c.compactCommand || c.compacting || c.summaryPending != nil || c.frozenCut()) {
		// A compaction is in flight but carries no dispatchable workflow
		// request (a pooled rotation between cancel and re-dispatch, an
		// ordinary checkpoint ahead of the queued restart). The accepted
		// intent must survive it: never clear it as already applied on a
		// config revert, and never queue over the running compaction.
		return workflowModeApplyResult{}, errWorkflowModeApplyBusy
	}
	if applied == effective {
		if intent != nil {
			// The accepted rotation already landed (or its intent was
			// orphaned after landing) without a live dispatch behind
			// it; drop the stale intent rather than coalescing onto a
			// rotation that will never run.
			c.clearWorkflowModeIntent(intent.Target)
		}
		return workflowModeApplyResult{OK: true, Status: "already_applied", Mode: string(effective)}, nil
	}
	if c.compactPending != nil || c.compacting || c.compactCommand || c.summaryPending != nil || c.frozenCut() {
		return workflowModeApplyResult{}, errWorkflowModeApplyBusy
	}
	// Capture the accepted target now. The durable intent and the queued
	// compaction mirror it in one record write, so a restart between
	// acknowledgement and dispatch replays exactly this apply.
	accepted := effective
	intent = &workflowModeIntent{Target: accepted, ForceRotate: true, TriggerPath: workflowModeApplyTriggerPath}
	pending := &PendingCompaction{
		Resume:   false,
		Origin:   "manual",
		Stage:    compactStageQueued,
		AfterSeq: c.seq,
	}
	if !c.r.durableProcess(rec.Backend) {
		sends := rec.Sends
		pending.RotatedAfterSends = &sends
	}
	if _, reusable := c.workflowModeReusableNote(rec); reusable {
		// A completed, unconsumed checkpoint is the rotation's
		// checkpoint: preserve its mirror instead of overwriting it
		// with a queued one, so dispatch (and a restart before
		// dispatch) reuses the note without summarizing again. The
		// in-memory request below still drives this dispatch.
		pending = clonePendingCompaction(rec.PendingCompaction)
	}
	if err := c.persistWorkflowModeApply(intent, pending); err != nil {
		return workflowModeApplyResult{}, err
	}
	req := &compactRequest{
		resume:             false,
		rotate:             true,
		forceRotate:        true,
		triggerPath:        workflowModeApplyTriggerPath,
		workflowModeTarget: accepted,
	}
	c.compactPending = req
	c.compactCutResume = false
	c.publishCompaction(false)
	c.kick()
	if req.err != nil {
		return workflowModeApplyResult{}, req.err
	}
	return workflowModeApplyResult{OK: true, Status: "queued", FromMode: string(applied), ToMode: string(accepted)}, nil
}

// workflowModeDispatchable reports whether a live mechanism will carry
// the intent to a rotation: a queued or running workflow request, an
// in-flight pooled summary for it, a durable checkpoint already dispatched
// (dispatch clears c.compactPending and runs the checkpoint async under
// compactCommand/compacting with the mirror still queued — its CompactEnd
// queues the restart for any live intent), or a persisted retired handoff
// the next kick reconstructs. An intent with none of these behind it is an
// orphan (its pending mirror was dropped, consumed, or inherited by a
// clone snapshot) and a fresh admission re-dispatches it.
func (c *conv) workflowModeDispatchable(intent *workflowModeIntent) bool {
	if intent == nil {
		return false
	}
	if req := c.compactPending; req != nil && req.workflowModeTarget == intent.Target {
		return true
	}
	if p := c.summaryPending; p != nil && p.workflowModeTarget == intent.Target {
		return true
	}
	pc := c.rec.PendingCompaction
	if pc != nil && pc.Stage == compactStageRetired {
		return true
	}
	if (c.compactCommand || c.compacting) && pc != nil && c.r != nil && c.r.durableProcess(c.rec.Backend) {
		switch pc.Stage {
		case compactStageQueued, compactStageRunning, compactStageCompleted:
			return true
		}
	}
	return false
}

// persistWorkflowModeApply writes the intent and its queued mirror in
// one record write and reports whether that write landed. For a durable
// backend the write goes through the durable commit seam (its staged
// copy publishes only after the write succeeds); for other backends a
// failed ordinary write rolls the in-memory record back so nothing is
// acknowledged that was not persisted.
func (c *conv) persistWorkflowModeApply(intent *workflowModeIntent, pending *PendingCompaction) error {
	if c.r.durableProcess(c.rec.Backend) {
		saved := clonePendingCompaction(pending)
		return c.commitDurableRecord(func(rec *Record) {
			rec.PendingWorkflowMode = intent
			rec.PendingCompaction = saved
		}, nil)
	}
	// Publish-after-persist: a failed write leaves the in-memory record
	// (intent and mirror) exactly as it was, so nothing is acknowledged
	// that was not persisted and no transient intent is ever visible.
	return c.commitRecordPublishAfterPersist(func(rec *Record) {
		rec.PendingWorkflowMode = intent
		rec.PendingCompaction = pending
	})
}

// clearWorkflowModeIntent drops the pending apply intent for target
// (every target when empty) once its rotation has landed or terminally
// failed. The write is best effort: a failed clear leaves the intent
// durable, and the next admission reconciles it against the applied
// stamp instead of losing the user's accepted target silently.
func (c *conv) clearWorkflowModeIntent(target wsflowmode.ModeID) {
	if c.rec.PendingWorkflowMode == nil {
		return
	}
	if target != "" && c.rec.PendingWorkflowMode.Target != target {
		return
	}
	if c.r != nil && c.r.durableProcess(c.rec.Backend) {
		_ = c.commitDurableRecord(func(rec *Record) {
			if rec.PendingWorkflowMode != nil && (target == "" || rec.PendingWorkflowMode.Target == target) {
				rec.PendingWorkflowMode = nil
			}
		}, nil)
		return
	}
	_ = c.update(func(rec *Record) {
		if rec.PendingWorkflowMode != nil && (target == "" || rec.PendingWorkflowMode.Target == target) {
			rec.PendingWorkflowMode = nil
		}
	})
}

// failWorkflowModeApply terminates an accepted apply whose rotation
// failed: the staged stamp is rolled back (the previous applied stamp
// was never replaced) and the intent is cleared so no later start or
// admission coalesces onto a dead rotation. A quit-kept retired handoff
// is not terminal: the next daemon finishes that rotation, so its
// intent survives.
func (c *conv) failWorkflowModeApply(req *compactRequest) {
	if req == nil || req.workflowModeTarget == "" {
		return
	}
	c.rollbackWorkflowModeStamp()
	if c.quitKeepsRetiredHandoff() {
		return
	}
	c.clearWorkflowModeIntent(req.workflowModeTarget)
}

// restartForWorkflowMode rotates a durable session onto the accepted
// mode by restarting its process on the same backend session. The
// restart runs before any durable transition admission is taken by the
// caller, so the start's own admission cannot reenter. The stamp the
// start stages publishes only when the restart succeeded; a failure
// retains the previous applied stamp.
func (c *conv) restartForWorkflowMode(req *compactRequest) error {
	// Captured before the restart so a failed stamp publish can restore
	// the logical old mode whole — the restart replaces the holder and
	// session identity the old binding validates against. The pending
	// note is captured too: a failed restart or publication must not
	// leave the failed rotation's note (or a start-prepended marker)
	// behind for the next genuine input.
	oldRec := c.record()
	noteBefore := c.compactNote
	staticBefore := c.compactNoteStatic
	c.beginWorkflowModeStart(req.workflowModeTarget, true)
	err := c.restartProcess()
	c.endWorkflowModeStart()
	if err != nil {
		c.compactNote = noteBefore
		c.compactNoteStatic = staticBefore
		c.failWorkflowModeApply(req)
		return err
	}
	// restartProcess held its post-restart kick/notify while the
	// deferred stamp was unpublished; this owner owes that kick once
	// the checked publication below succeeds (and never on failure:
	// the replacement is retired and held input stays held).
	deferredRestart := c.workflowModeStagedStamp != nil
	if c.workflowModeStagedStamp != nil {
		publish := func(rec *Record) {
			if c.applyStagedWorkflowModeStamp(rec) {
				rec.PendingWorkflowMode = nil
			}
		}
		var pubErr error
		if c.r.durableProcess(c.rec.Backend) {
			pubErr = c.commitDurableRecord(publish, nil)
		} else {
			pubErr = c.commitRecordPublishAfterPersist(publish)
		}
		if pubErr != nil {
			// The replacement already runs the new mode's instructions:
			// retire it so no process lives under an unstamped mode,
			// restore the captured stamp identity, and only then fail
			// the apply (which clears the intent).
			_ = c.retireCompactionProcess()
			c.rollbackWorkflowModeStamp()
			c.restoreWorkflowModeStampIdentity(oldRec)
			c.compactNote = noteBefore
			c.compactNoteStatic = staticBefore
			c.failWorkflowModeApply(req)
			return pubErr
		}
		c.rollbackWorkflowModeStamp()
	}
	c.clearWorkflowModeIntent(req.workflowModeTarget)
	// Rotation settlement (durable restart path): re-settle against
	// live config now the accepted target is stamped.
	c.refreshWorkflowModeState()
	c.publishCompaction(false)
	if deferredRestart {
		// The stamp is published: release the held post-restart kick
		// (and its notification/idle arming) that restartProcess
		// deferred, so queued input delivers to the replacement
		// only now that it runs under the stamped mode.
		c.kick()
		if !c.turn {
			c.armIdle()
		}
		c.r.notify(c.rec.ReplyID, c.rec.Root)
	}
	return nil
}
