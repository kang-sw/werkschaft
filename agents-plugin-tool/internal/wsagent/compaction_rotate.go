package wsagent

import (
	"context"
	"errors"
	"fmt"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
	"math"
	"strings"
	"time"
)

// rotateExternalSession executes ws-managed compaction for an external hosted
// lead or ws-mode worker: builds the checkpoint, replaces the holder, and
// records the explicit audit cut before sending any input to the replacement.
func (c *conv) rotateExternalSession(req *compactRequest, trigger string) (bool, error) {
	// Switch Now and pending restarts already checked this exact choice.
	// Admit any other pinned strict target before starting a rotation.
	if req.target == nil && req.targetSlotID != "" && req.admittedSlot.id == "" && c.r.strictSlotAdmission(c.rec.Backend) {
		if req.triggerPath == "account_slot_restart_2b" {
			return false, errors.New("account slot rotation target: account_slot_not_found")
		}
		admitted, err := c.r.admitSlotTarget(c.record(), req.targetSlotID)
		if err != nil {
			return false, fmt.Errorf("account slot rotation target: %w", err)
		}
		req.admittedSlot = admitted
	}
	c.cancelSummaryRotation(errSummarySuperseded)
	rec := c.record()
	var (
		rp  ResolvedProfile
		err error
	)
	if req.target != nil {
		rp = req.target.resolved
	} else {
		rp, err = c.r.resolve(rec.Profile, rec.Root)
		if err != nil {
			return false, fmt.Errorf("resolve profile: %w", err)
		}
	}
	// The actor captures only the drain, the bounded tool evidence and the ring;
	// a pooled summary reads and flattens the full window off the actor.
	audit, drainTimedOut := c.captureRotationEvidence(rec.ReplyID)
	tools := audit.tools
	records := wscompact.MaskRing(c.readRingRecords(), c.r.LiveTokens)
	hasDelta := c.dir == "" || wscompact.HasPostCutDelta(records) || len(tools.Records) > 0
	priorSummary := c.r.loadPriorCompactionSummary(context.Background(), rec.ReplyID)
	dialogRes := wscompact.BuildRingDialog(records, "ring", rec.WSKey)
	postCutDialog := wscompact.BuildPostCutRingDialog(records, "ring")
	initialPrompt, latestInstruction := "", ""
	ticket := dialogRes.Ticket
	if !rec.Lead {
		initialPrompt, latestInstruction = rec.InitialPrompt, rec.LatestInstruction
		if initialPrompt == "" {
			ringInitial, ringLatest := workerTaskFromRing(records)
			initialPrompt = ringInitial
			if latestInstruction == "" {
				latestInstruction = ringLatest
			}
		}
		if ticket == "" {
			if t := wscompact.TicketRefRE.FindString(latestInstruction); t != "" {
				ticket = t
			} else if t := wscompact.TicketRefRE.FindString(initialPrompt); t != "" {
				ticket = t
			}
		}
	}
	priorCutID := ""
	if audit.window.Compaction != nil {
		priorCutID = audit.window.Compaction.ID
	}
	var summary *wscompact.LeadSummary
	var priorProseSummary *wscompact.LeadSummary
	// reusedNote is a completed checkpoint's actual note body, stripped of
	// the stale instructions that rode it. The rotation delivers it as-is
	// instead of rebuilding a note from the prior summary.
	var reusedNote string
	autoFallback := false
	if req.workflowModeTarget != "" {
		if body, reusable := c.workflowModeReusableNote(rec); reusable {
			// A completed, unconsumed checkpoint already summarizes
			// this exact ring state; reuse its prose instead of
			// invoking a summarizer for the rotation.
			hasDelta = false
			reusedNote = c.workflowModeReusableNoteBody(rec, body)
		}
	}
	switch {
	case req.lead != nil:
		var base *wscompact.LeadDraft
		if !hasDelta {
			base = wscompact.DraftFromSummary(priorSummary)
		} else {
			base = wscompact.ProseOnlyDraft(priorSummary)
		}
		summary = req.lead.Overlay(base).Summary()
		if !rec.Lead {
			priorProseSummary = summary
		}
	case !hasDelta:
		if priorSummary != nil {
			summary = priorSummary.Clone()
		} else {
			summary = emptyWorkerSummary()
		}
	default:
		priorProse := wscompact.ProseOnlyDraft(priorSummary)
		priorProseSummary = priorProse.Summary()
		fallbackIn := externalRotationInput{rec: rec, dialog: dialogRes, postCutDialog: postCutDialog}
		summary, autoFallback = rotationFallback(records, rec, rotationFallbackTranscript(fallbackIn, tools), priorProse)
	}
	if summary == nil {
		summary = emptyWorkerSummary()
	}
	in := externalRotationInput{
		rec: rec, rp: rp, dialog: dialogRes, postCutDialog: postCutDialog,
		priorCutID:   priorCutID,
		spanCapture:  &rotationSpanCapture{session: rec.ReplyID, secret: rec.WSKey, ring: records, drainTimedOut: drainTimedOut},
		priorSummary: priorProseSummary, hasDelta: hasDelta, hint: req.hint,
		initialPrompt: initialPrompt, latestInstruction: latestInstruction, ticket: ticket,
		summary: summary, autoFallback: autoFallback,
		state:                c.r.compactionState(rec.ReplyID)(dialogRes.LastCompactAt),
		carryoverUnavailable: wscompact.HasCarryoverUnavailableNote(priorSummary),
		reusedNote:           reusedNote,
	}
	if err := c.startPooledRotation(req, trigger, in); err != nil {
		return false, err
	}
	return c.finishExternalSessionRotation(req, trigger, in)
}

func (c *conv) finishExternalSessionRotation(req *compactRequest, trigger string, in externalRotationInput) (rotated bool, err error) {
	defer func() {
		if err != nil || !rotated {
			// A rotation that did not complete is terminal here: the
			// staged stamp rolls back for every external rotation (it must
			// never linger as a sticky kick gate), and a workflow apply's
			// intent clears, leaving the previous applied mode authoritative
			// and the mismatch visible for a fresh apply.
			c.rollbackWorkflowModeStamp()
			if req.workflowModeTarget != "" {
				c.failWorkflowModeApply(req)
			}
		}
	}()
	rec, rp := in.rec, in.rp
	initialPrompt, latestInstruction := in.initialPrompt, in.latestInstruction
	checkpoint, prose, effectivePaths := buildRotationCheckpoint(in, c.r.LiveTokens, req.lead == nil, c.compactTurnRotations+1, c.r.opts.RestoreBundle != nil)

	preTokens := int64(math.Round(c.compactTokens))
	at := time.Now()
	if c.r.opts.Now != nil {
		at = c.r.opts.Now()
	}
	cut, err := wsaudit.NewEnvelope(rec.ReplyID, rec.Backend, at, wsaudit.KindCompaction)
	if err != nil {
		err = fmt.Errorf("build compaction audit envelope: %w", err)
		c.failStartedRotation(in.earlyCompactStart, err)
		return false, err
	}
	cut.Subkind, cut.Out = trigger, checkpoint
	cutMeta := map[string]any{"mode": wsconfig.CompactionModeWS, "trigger": trigger}
	if preTokens > 0 {
		cutMeta["pre_tokens"] = preTokens
	}
	if req.triggerPath != "" {
		cutMeta["trigger_path"] = req.triggerPath
	}
	if req.target != nil {
		cutMeta["from_backend"] = rec.Backend
		cutMeta["to_backend"] = req.target.backend
	}
	if trigger == wslive.TriggerAuto {
		cutMeta["turn_rotations"] = c.compactTurnRotations + 1
	}
	if snapMeta, ok := wscompact.EncodeCompactionSummaryMeta(&wscompact.LeadSummary{Prose: prose, Paths: effectivePaths}); ok {
		cutMeta[wsaudit.MetaCompactionSummary] = snapMeta
	}
	prevCutID := in.priorCutID
	if prevCutID == "" {
		prevCutID = in.span.PriorCutID()
	}
	addCutLinkMeta(cutMeta, prevCutID, in.summaryPass, in.omitted)
	cut.Meta = cutMeta

	started := false
	var old Record
	err = c.sendStandalonePrompt(false, func() error {
		if req.target != nil && (c.r.durableProcess(rec.Backend) || c.r.durableProcess(req.target.backend)) {
			// This callback also runs after asynchronous pooled summaries. Hold
			// one admission across retirement, direct startLead and authority
			// transfer; nested durable admissions would deadlock Full Quit.
			release, err := c.r.admitDurableTransition()
			if err != nil {
				return err
			}
			defer release()
		}
		if req.target != nil && c.r.durableProcess(rec.Backend) {
			if err := c.ackInboxClaims(); err != nil {
				return fmt.Errorf("acknowledge switched session input: %w", err)
			}
		}
		started = true
		// A retire-first rotation published its start before retiring the
		// holder; one whose start was undone meanwhile starts again.
		if !in.earlyCompactStart || !c.compacting {
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart, Trigger: trigger})
		}

		// A pooled summary may outlive the old process's first SessionID event.
		old = c.record()
		if err := c.retireCompactionProcess(); err != nil {
			return fmt.Errorf("retire session holder: %w", err)
		}
		if recoveryRotation(req) {
			// Zero-delta recovery skips pooled inference, but retirement still
			// separates retained-holder failure from terminal replacement failure.
			if pc := c.record().PendingCompaction; pc != nil && pc.Recovery != nil && pc.Stage == compactStageQueued {
				if err := c.update(func(rec *Record) {
					next := clonePendingCompaction(rec.PendingCompaction)
					next.Stage = compactStageRetired
					rec.PendingCompaction = next
				}); err != nil {
					return fmt.Errorf("persist recovery retirement: %w", err)
				}
			}
		}

		if req.target != nil && req.target.sidecar != nil {
			// An unsolicited old-holder turn supersedes pooled inference,
			// but not this admitted board call. Retirement above ended it;
			// close its internal boundary before dispatching the owned input.
			if c.turn {
				c.setStatus(func() { c.turn = false })
				c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
			}
			if c.rec.TurnOpen {
				if err := c.commitTurnHolding(TurnResult{Status: TurnInterrupted, mark: c.turnMark}, nil, true); err != nil {
					return err
				}
			}
		}
		if req.target != nil {
			c.r.revokeToken(rec.ReplyID)
		}

		noteBefore := c.compactNote
		staticBefore := c.compactNoteStatic
		var switchState *harnessSwitchState
		if req.target != nil {
			switchState = c.beginHarnessSwitch(req.target)
		}

		// Durable targets use the staged journal ID; external targets launch
		// with an empty native binding. The source stays authoritative on disk
		// until launch and checkpoint commit both succeed.
		// Rotation may spend time retiring the holder. Refresh a global
		// pending choice immediately before consuming it; explicit SwitchNow
		// keeps its admission cursor and commits that choice only on success.
		if req.target == nil && req.targetSlotID == "" {
			c.reconcileAdoptedAccountSlot()
		}
		fresh := c.record()
		if req.target == nil || !c.r.durableProcess(req.target.backend) {
			fresh.SessionID = ""
		}
		fresh.SessionFile = ""
		pendingSlot := ""
		var admitted slotAdmission
		if req.target == nil {
			if req.targetSlotID != "" {
				pendingSlot = wscred.NormalizeAccountSlotID(req.targetSlotID)
				admitted = req.admittedSlot
			} else {
				admitted = c.admitPendingAccountSlot("rotate")
				pendingSlot = admitted.id
			}
			if pendingSlot != "" {
				if err := c.checkRotationSlot(fresh, req, pendingSlot); err != nil {
					return fmt.Errorf("account slot rotation target: %w", err)
				}
				fresh.AccountSlotID = storedAccountSlotID(pendingSlot)
				clearPendingAccountSlotIfApplied(&fresh, pendingSlot)
			}
		}
		// Every external rotation defers its start's workflow stamp until
		// the audit checkpoint and the settlement write below succeed:
		// the previous applied stamp (and its projection) stays
		// authoritative in between, so a checkpoint or transfer failure
		// cannot leave the new mode stamped on a retired replacement.
		// An empty target captures the effective mode fresh for the
		// cleared-session rotation record as before; only publication
		// waits. The workflow-apply path passes its accepted target.
		c.beginWorkflowModeStart(req.workflowModeTarget, true)
		var startErr error
		if req.target != nil && req.target.beforeLaunch != nil {
			startErr = req.target.beforeLaunch()
		}
		if startErr == nil {
			if recoveryRotation(req) {
				startErr = c.startRecoveryOnSlot(fresh, admitted)
			} else {
				startErr = c.startOnSlot(fresh, rp.Definition, admitted)
			}
		}
		c.endWorkflowModeStart()
		if startErr != nil {
			if req.target != nil {
				c.r.revokeToken(rec.ReplyID)
			}
			c.rollbackHarnessSwitch(switchState, noteBefore)
			return fmt.Errorf("start fresh session: %w", startErr)
		}

		if c.compactCutAttributor() != nil && c.compactCutResume && c.rec.Parent != nil && c.rec.TurnOpen {
			// A synchronous rotation can still be handling the old holder's
			// TurnEnd. Its sequence must not hide the fresh prompt on replay.
			c.eventSeq, c.lineOpen = 0, 0
		}

		// Re-stamp at completion: retire/respawn may take arbitrarily long, and
		// the dashboard pairs this checkpoint with the RingCompact divider that
		// CompactEnd stamps below.
		cut.At = time.Now().UTC()
		if c.r.opts.Now != nil {
			cut.At = c.r.opts.Now().UTC()
		}

		if committer, ok := c.proc.(auditCheckpointCommitter); ok {
			id := wsaudit.SourceID{Source: "ws-compact-" + newReportID(), Seq: 1}
			if err := committer.commitAuditCheckpoint(context.Background(), id, cut); err != nil {
				c.compactNote = noteBefore
				retireErr := c.retireCompactionProcess()
				if req.target != nil {
					c.r.revokeToken(rec.ReplyID)
				}
				c.rollbackHarnessSwitch(switchState, noteBefore)
				return errors.Join(fmt.Errorf("commit compaction audit checkpoint: %w", err), retireErr)
			}
		}

		c.compactRotated = true
		if in.reusedNote != "" {
			// A completed checkpoint is the rotation's checkpoint: deliver
			// its actual body (stale instructions already stripped) instead
			// of replacing it with a fresh restore marker plus a checkpoint
			// rebuilt from the prior summary. The audit cut above still
			// records the rebuilt checkpoint from in.summary.
			c.compactNoteStatic = ""
			c.pendingCompactionBytes, c.deliveredCompactionBytes = 0, 0
			// Install a fresh lazy restore marker (when a bundle
			// provider exists): without it the reused body would
			// bypass renderPendingNote's fresh-bundle resolution
			// entirely and PendingCompaction.RestoreBundle would
			// persist false. No provider keeps the bare-body
			// fallback.
			c.compactNote = c.compactionRestoreNote(in.reusedNote)
			if c.r.opts.RestoreBundle != nil {
				c.armRestoreID() // the replacement session starts empty
			}
		} else {
			c.queueRestore(RestoreCompaction)
			c.appendRestoreInstructions()
		}
		c.compactRotated = false
		if in.reusedNote == "" {
			if strings.TrimSpace(c.compactNote) != "" {
				c.compactNote += "\n\n" + checkpoint
			} else {
				c.compactNote = checkpoint
			}
		}
		pending := pendingCompactionFromState(c.compactNote, c.compactResume, c.compactResumeInternal, trigger)
		pending.Stage = compactStageCompleted
		if recoveryRotation(req) {
			if pc := c.record().PendingCompaction; pc != nil {
				pending.Recovery = cloneSessionRecovery(pc.Recovery)
				pending.Resume, pending.ResumeInternal = pc.Resume, pc.ResumeInternal
			}
		}
		publishedWorkflow := false
		if req.workflowModeTarget != "" && switchState == nil {
			// The checkpoint has committed, so the rotation may now
			// publish: the staged stamp, the completed pending mirror
			// and the consumed intent land in one checked record write
			// before CompactEnd. A failed write restores the pre-
			// rotation stamp, intent and pending note and retires the
			// replacement process below.
			// Publish-after-persist: c.update would expose the staged stamp
			// (and the cleared session identity) in c.rec before the write
			// lands, so a failed write would leave a transient applied stamp
			// for concurrent readers even though the rollback below runs.
			if err := c.commitRecordPublishAfterPersist(func(rec *Record) {
				sends := rec.Sends
				saved := clonePendingCompaction(pending)
				saved.RotatedAfterSends = &sends
				rec.SessionID, rec.SessionFile = "", ""
				if pendingSlot != "" {
					rec.AccountSlotID = storedAccountSlotID(pendingSlot)
					clearPendingAccountSlotIfApplied(rec, pendingSlot)
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				} else if req.slotOverrideRev > rec.validAccountSlotRev() {
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				}
				rec.PendingCompaction = saved
				rec.rebindUnanswered()
				c.applyStagedWorkflowModeStamp(rec)
				rec.PendingWorkflowMode = nil
			}); err != nil {
				c.rollbackWorkflowModeStamp()
				_ = c.update(func(rec *Record) {
					rec.WorkflowModeApplied = old.WorkflowModeApplied
					rec.WorkflowModeBinding = old.WorkflowModeBinding
					rec.SessionID, rec.SessionFile = old.SessionID, old.SessionFile
					rec.PendingWorkflowMode = old.PendingWorkflowMode
					rec.PendingCompaction = clonePendingCompaction(old.PendingCompaction)
					rec.PendingRestoreID = old.PendingRestoreID
					rec.rebindUnanswered()
				})
				retireErr := c.retireCompactionProcess()
				// Retiring ended the replacement holder; restore the
				// captured stamp (raw mode, binding, backend session)
				// so the logical old mode survives through that
				// still-valid session — never the retired holder
				// identity itself.
				c.restoreWorkflowModeStampIdentity(old)
				// The failed rotation's note must not survive settlement:
				// rollbackHarnessSwitch is a no-op without a harness
				// switch (the workflow case), so restore the
				// pre-rotation note (and its static span) explicitly.
				c.compactNote = noteBefore
				c.compactNoteStatic = staticBefore
				c.rollbackHarnessSwitch(switchState, noteBefore)
				return errors.Join(fmt.Errorf("persist workflow mode rotation: %w", err), retireErr)
			}
			c.rollbackWorkflowModeStamp()
			publishedWorkflow = true
		}
		if publishedWorkflow {
			// Rotation settlement: the staged stamp just published, so
			// re-settle the projection against live config — a concurrent
			// later edit stays a fresh mismatch.
			c.refreshWorkflowModeState()
		}
		if switchState != nil {
			// Commit the switched record before emitting CompactEnd so a WAL/disk
			// persistence failure rolls back and emits CompactFailed instead of
			// publishing a falsely completed compaction.
			if err := c.commitHarnessSwitch(switchState, req.target, pending); err != nil {
				retireErr := c.retireCompactionProcess()
				if req.target != nil {
					c.r.revokeToken(rec.ReplyID)
				}
				c.rollbackHarnessSwitch(switchState, noteBefore)
				return errors.Join(fmt.Errorf("persist switched record: %w", err), retireErr)
			}
			// The switch commit folds the start's staged workflow stamp
			// into the record it persists (harness_switch.go); drop any
			// staged remainder so it cannot linger and gate later kicks,
			// then settle the projection against the committed stamp.
			c.rollbackWorkflowModeStamp()
			c.refreshWorkflowModeState()
		}

		prevPostRotationNoShrink := max(c.compactPostRotationNoShrink, c.compactNoShrink)
		c.compactOrigin = trigger
		c.compactCommand = false
		c.compactRotated = true
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger})
		c.compactRotated = false
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: trigger, CompactionBytes: int64(len(checkpoint))})
		// The replacement session starts with a clean immediate hard-cap slate;
		// if its first fresh usage sample is still >= hard, observeCompaction
		// restores the no-shrink count from compactPostRotationNoShrink. A
		// cross-harness switch moves to a different harness/window, so it never
		// carries the source harness's hard-cap/no-shrink state forward.
		c.resetHardOverflow()
		// A harness switch clears the compaction-mode cache and starts on a new
		// window; it neither arms the floor check nor re-reads the mode here.
		if req.target == nil && c.wsManagedCompaction() {
			c.compactFloorCheck = compactionFloorAwaitDelivery
		}
		if req.target == nil {
			c.compactPostRotationCheck = true
			c.compactPostRotationNoShrink = prevPostRotationNoShrink + 1
		}
		if req.target == nil {
			c.compactTurnRotations++
		}
		c.accountSlotBoundaryPending = false
		c.slot2aVerifyPending = false
		if switchState == nil && !publishedWorkflow {
			c.update(func(rec *Record) {
				sends := rec.Sends
				saved := clonePendingCompaction(pending)
				saved.RotatedAfterSends = &sends
				rec.SessionID, rec.SessionFile = "", ""
				if pendingSlot != "" {
					rec.AccountSlotID = storedAccountSlotID(pendingSlot)
					clearPendingAccountSlotIfApplied(rec, pendingSlot)
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				} else if req.slotOverrideRev > rec.validAccountSlotRev() {
					rec.advanceAccountSlotStamp(req.slotOverrideRev)
				}
				rec.PendingCompaction = saved
				rec.rebindUnanswered()
				// Settlement: the audit checkpoint committed above, so the
				// rotation start's deferred stamp folds into this same
				// record write instead of having published at start.
				c.applyStagedWorkflowModeStamp(rec)
				if !rec.Lead && rec.InitialPrompt == "" && initialPrompt != "" {
					rec.InitialPrompt = initialPrompt
					if rec.LatestInstruction == "" && latestInstruction != "" && latestInstruction != initialPrompt {
						rec.LatestInstruction = latestInstruction
					}
				}
			})
			c.rollbackWorkflowModeStamp()
			c.refreshWorkflowModeState()
			if pendingSlot != "" {
				c.changed(false)
				c.watched()
			}
		}
		return nil
	})
	if err != nil {
		c.failStartedRotation(started || in.earlyCompactStart, err)
		return false, err
	}
	if old.SessionID != "" && old.SessionID != c.record().SessionID {
		c.r.discardRotatedNativeSession(old.ReplyID, old.Backend, old.SessionID, old.AccountSlotID)
	}
	return true, nil
}

// failStartedRotation reports a rotation that failed after its CompactStart
// (in the send callback, or early before a retire-first summary) exactly once.
func (c *conv) failStartedRotation(started bool, err error) {
	if started && c.compacting {
		c.compactCommand = false
		c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
		c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed, Text: err.Error()})
	}
}

func (c *conv) retireCompactionProcess() error {
	proc := c.proc
	c.setStatus(func() { c.proc = nil })
	c.events = nil
	c.clearProcessMCP()
	c.clearWorkerRejoin()
	if proc != nil {
		// Werk Close joins the loop (including its callbacks) before switch
		// staging can mutate c.rec. Actor-owned events cannot run in this call.
		_ = proc.Close()
		if audited, ok := proc.(interface{ waitForAudit() }); ok {
			audited.waitForAudit()
		}
		c.releaseHolder(proc)
	}
	return c.retireHolder()
}
