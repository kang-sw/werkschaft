package wsagent

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wslive"
)

// sessionRecovery is the unacknowledged input of a lost native session. It
// belongs to the logical turn, not the retired holder or its unanswered journal.
// Small mutable state uses the existing record store, with one top-level wire
// receipt because older writers rewrite the known PendingCompaction struct.
type sessionRecovery struct {
	TriggerPath       string   `json:"trigger_path"`
	Inputs            []string `json:"inputs,omitempty"`
	TurnOpen          bool     `json:"turn_open,omitempty"`
	TurnStartedAt     int64    `json:"turn_started_at,omitempty"`
	LastTurnStartedAt int64    `json:"last_turn_started_at,omitempty"`
	ActivityStartedAt int64    `json:"activity_started_at,omitempty"`
	TurnMark          uint64   `json:"turn_mark,omitempty"`
	Internal          bool     `json:"internal,omitempty"`
	DaemonInternal    bool     `json:"daemon_internal,omitempty"`
	IdleContinuation  bool     `json:"idle_continuation,omitempty"`
	NativeRetried     bool     `json:"native_retried,omitempty"`
	ACPRetried        bool     `json:"acp_retried,omitempty"`
}

// sessionRecoveryReceipt is immutable wire metadata, derived from the current
// in-memory owner at each write. Clearing Recovery never leaves a second owner.
type sessionRecoveryReceipt struct {
	Fence    string           `json:"fence"`
	Recovery *sessionRecovery `json:"recovery"`
}

// Bind the receipt to the baseline writer's known handoff, logical turn and
// launch target. An older daemon may preserve unknown top-level metadata after
// settling, withdrawing or replacing that owner. None of those stale receipts
// may supply input on reopen. Label and other unrelated edits do not invalidate it.
func (rec Record) sessionRecoveryFence() string {
	pc := rec.PendingCompaction
	if pc == nil {
		return ""
	}
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q %q %q %q %q %q %q %q %q %d %d ",
		rec.ReplyID, rec.Root, rec.Cwd, rec.Backend, rec.Profile, rec.Model, rec.Provider, rec.Effort,
		rec.AccountSlotID, rec.PendingAccountSlotID, rec.SessionID, rec.SessionFile, rec.OpenGen, rec.Sends)
	fmt.Fprintf(h, "%q %q %q %t %d %d %d %d %v ", rec.PendingRestoreID, rec.HolderID, rec.ClosedAt,
		rec.TurnOpen, rec.TurnMark, rec.TurnStartedAt, rec.LastTurnStartedAt, rec.ActivityStartedAt, rec.LastTurn)
	fmt.Fprintf(h, "%q %t %t %t %q %q %d %q ", pc.Note, pc.RestoreBundle, pc.Resume,
		pc.ResumeInternal, pc.Origin, pc.Stage, pc.AfterSeq, pc.Hint)
	if pc.RotatedAfterSends == nil {
		fmt.Fprint(h, "nil")
	} else {
		fmt.Fprintf(h, "%d", *pc.RotatedAfterSends)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (rec Record) sessionRecoveryReceipt() *sessionRecoveryReceipt {
	if recovery := sessionRecoveryOf(rec); recovery != nil {
		return &sessionRecoveryReceipt{Fence: rec.sessionRecoveryFence(), Recovery: recovery}
	}
	return nil
}

func (rec *Record) restoreSessionRecoveryReceipt() {
	receipt := rec.PendingSessionRecovery
	// The logical owner remains PendingCompaction.Recovery in RAM. Do not
	// retain stale wire state that a later unrelated write could resurrect.
	rec.PendingSessionRecovery = nil
	if receipt == nil || receipt.Recovery == nil || receipt.Fence == "" ||
		receipt.Fence != rec.sessionRecoveryFence() {
		return
	}
	rec.PendingCompaction.Recovery = receipt.Recovery
}

func cloneSessionRecovery(in *sessionRecovery) *sessionRecovery {
	if in == nil {
		return nil
	}
	out := *in
	out.Inputs = slices.Clone(in.Inputs)
	return &out
}

func sessionRecoveryOf(rec Record) *sessionRecovery {
	if rec.PendingCompaction == nil {
		return nil
	}
	return rec.PendingCompaction.Recovery
}

func recoveryRotation(req *compactRequest) bool {
	return req != nil && (req.triggerPath == nativeRecoveryTriggerPath || req.triggerPath == acpRecoveryTriggerPath)
}

// Only inspect wiring here: rememberDeadACP runs before Close and must never
// capture evidence, resolve a summary route, or begin inference during teardown.
func (c *conv) sessionRecoveryWired() bool {
	w := c.r.compactionSummaryWiring()
	return w.Pool != nil && strings.TrimSpace(w.Stage.SystemPrompt) != "" && len(w.Stage.Schema) > 0
}

func (c *conv) stageSessionRecovery(path string, inputs []string, resume bool) error {
	rec := c.record()
	if pc := rec.PendingCompaction; pc != nil && pc.Recovery != nil {
		if !resume || pc.Resume {
			return nil
		}
		// Control teardown can stage invalidation before its fatal event is
		// drained. That later event owns the still-open logical continuation.
		return c.update(func(rec *Record) {
			next := clonePendingCompaction(rec.PendingCompaction)
			next.Resume, next.ResumeInternal = true, c.compactInternalTurn || c.idleNudge.nudgeTurn
			next.Recovery.Inputs = slices.Clone(inputs)
			next.Recovery.TurnOpen, next.Recovery.TurnStartedAt = rec.TurnOpen, rec.TurnStartedAt
			next.Recovery.LastTurnStartedAt, next.Recovery.ActivityStartedAt = rec.LastTurnStartedAt, rec.ActivityStartedAt
			next.Recovery.TurnMark, next.Recovery.Internal = c.turnMark, next.ResumeInternal
			next.Recovery.IdleContinuation = c.idleNudge.continuationTurn
			next.Recovery.DaemonInternal = c.turnDaemonInternal
			next.Recovery.NativeRetried, next.Recovery.ACPRetried = c.resumeFallbackRetried, c.acpRecoveryRetried
			rec.PendingCompaction = next
		})
	}
	recovery := &sessionRecovery{
		TriggerPath: path, Inputs: slices.Clone(inputs),
		TurnOpen: rec.TurnOpen, TurnStartedAt: rec.TurnStartedAt,
		LastTurnStartedAt: rec.LastTurnStartedAt, ActivityStartedAt: rec.ActivityStartedAt,
		TurnMark: c.turnMark, Internal: c.compactInternalTurn || c.idleNudge.nudgeTurn,
		DaemonInternal:   c.turnDaemonInternal,
		IdleContinuation: c.idleNudge.continuationTurn,
		NativeRetried:    c.resumeFallbackRetried, ACPRetried: c.acpRecoveryRetried,
	}
	return c.update(func(rec *Record) {
		rec.SessionID, rec.SessionFile = "", ""
		rec.PendingCompaction = &PendingCompaction{
			Stage: compactStageQueued, Origin: wslive.TriggerManual,
			Resume: resume, ResumeInternal: resume && recovery.Internal, Recovery: recovery,
		}
	})
}

func (c *conv) hasSessionRecoveryResume() bool {
	pc := c.rec.PendingCompaction
	return pc != nil && pc.Recovery != nil && pc.Resume
}

func (c *conv) restoreSessionRecovery(pc *PendingCompaction) {
	recovery := pc.Recovery
	c.turnMark = recovery.TurnMark
	c.resumeFallbackRetried, c.acpRecoveryRetried = recovery.NativeRetried, recovery.ACPRetried
	// Recovery owns its continuation. Ordinary compaction must not synthesize
	// another resume or settle the original worker boundary in the meantime.
	c.compactResume, c.compactResumeInternal = false, false
	if pc.Stage == compactStageRetired || pc.Stage != compactStageCompleted && pc.Resume {
		c.compactPending = &compactRequest{
			forceRotate: true, rotate: true, triggerPath: recovery.TriggerPath,
			retiredSummary: pc.Stage == compactStageRetired, hint: pc.Hint,
		}
	}
}

// Called only after startProcessAttempt's normal release/profile/admission
// checks. A processless restart loads the same immutable summary routes as an
// ordinary retired handoff; its restart limits take precedence over live limits.
func (c *conv) startSessionRecoveryRotation() error {
	if c.summaryPending != nil {
		return c.summaryPending
	}
	pc := c.record().PendingCompaction
	if pc == nil || pc.Recovery == nil || pc.Stage == compactStageCompleted {
		return nil
	}
	c.sessionRecoveryFailed = false
	req := c.compactPending
	if !recoveryRotation(req) {
		req = &compactRequest{forceRotate: true, rotate: true, triggerPath: pc.Recovery.TriggerPath}
	}
	c.compactPending = nil
	c.loadCompactionSummary(compactionConfigGen.Load())
	c.compactResume, c.compactResumeInternal = false, false
	c.compactCommand, c.compactOrigin = true, wslive.TriggerManual
	c.disarmModelWait()
	c.eventSeq, c.lineOpen = 0, 0
	_, err := c.rotateExternalSession(req, wslive.TriggerManual)
	return afterRotation(err, c.continueSessionRecovery)
}

func (c *conv) continueSessionRecovery(err error) error {
	if err != nil {
		return err
	}
	pc := c.record().PendingCompaction
	if pc == nil || pc.Recovery == nil || !pc.Resume {
		return nil
	}
	// Input acceptance is a separate boundary from checkpoint completion. Take
	// user intent again here, including interrupts queued during the summary.
	c.checkInterrupt()
	pc = c.record().PendingCompaction
	if pc == nil || pc.Recovery == nil || !pc.Resume {
		return nil
	}
	if c.quitting || c.r.stopping.Load() {
		return errRunnerStopping
	}
	if c.closedMirror.Load() || c.interruptAsked {
		c.withdrawSessionRecovery()
		return nil
	}
	recovery := cloneSessionRecovery(pc.Recovery)
	prompt := "[system] Native session history is unavailable. Continue the unfinished task from the restored state. Check completed actions before acting."
	if recovery.TriggerPath == acpRecoveryTriggerPath {
		prompt = "[system] The process serving your previous ACP session died. Continue the interrupted task from the restored state. Check completed actions and tool results before acting; do not repeat completed actions."
	}
	if len(recovery.Inputs) > 0 {
		prompt += "\n\n" + strings.Join(recovery.Inputs, "\n\n")
	}
	// A restarted worker has no live turn yet. Restore its logical ownership
	// before beginTurn so sending a continuation cannot reset its retry latch.
	c.setStatus(func() { c.turn = true; c.turnMark = recovery.TurnMark })
	c.resumeFallbackRetried, c.acpRecoveryRetried = recovery.NativeRetried, recovery.ACPRetried
	if err := c.sendRestoredSlotContinuation(prompt, recovery.Internal, recovery.IdleContinuation); err != nil {
		return err
	}
	c.turnDaemonInternal = recovery.DaemonInternal
	c.sessionRecoveryFailed = false
	c.update(func(rec *Record) {
		rec.TurnOpen, rec.TurnStartedAt, rec.LastTurnStartedAt = recovery.TurnOpen, recovery.TurnStartedAt, recovery.LastTurnStartedAt
		rec.ActivityStartedAt, rec.TurnMark = recovery.ActivityStartedAt, recovery.TurnMark
		if rec.TurnOpen {
			openActivitySegment(rec, rec.TurnStartedAt)
		}
	})
	if recovery.TriggerPath == acpRecoveryTriggerPath {
		for _, text := range recovery.Inputs {
			c.steerTaken(text, false)
		}
		c.requeueSteered()
		c.reply = ""
	}
	c.startModelWait(c.r.opts.Now())
	fmt.Fprintf(c.r.opts.Log, "agent %s: continued interrupted turn after %s\n", c.rec.ReplyID, recovery.TriggerPath)
	return nil
}

// Completion errors retain normal admission-refusal handling. This callback is
// for an already-open task; pending starts retain holdPendingProcessStart.
func (c *conv) finishSessionRecovery(err error) error {
	if err == nil || c.quitKeepsRetiredHandoff() {
		return err
	}
	c.sessionRecoveryFailed = true
	c.setStatus(func() { c.lastErr = "recover native session: " + err.Error() })
	pc := c.record().PendingCompaction
	if pc != nil && pc.Recovery != nil && pc.Stage == compactStageQueued {
		// Retirement was not confirmed. Retain its holder and input without
		// attempting another stop or launching a replacement on this failure.
		c.setStatus(func() { c.turn = false })
		return err
	}
	if pc != nil && pc.Recovery != nil {
		if pc.Resume {
			c.setStatus(func() { c.turn = true; c.turnMark = pc.Recovery.TurnMark })
		}
		// A terminal replacement failure withdraws its input. The ordinary
		// process-loss path owns the one failed worker result below.
		c.clearSessionRecovery()
	}
	c.compactCommand = false
	c.stopProcess("")
	if c.turn {
		c.processEnded()
	}
	// A failed ACP replacement can invalidate its binding during Close too.
	// That teardown must not leave new recovery intent for this failed turn.
	c.clearSessionRecovery()
	var refused *admissionRefusal
	if checkout, ok := releasedInput(err); ok {
		// The last automatic-input gate can refuse before startRecoveryOnSlot
		// runs. Keep the refusal latch, but leave closure and unrelated held
		// input to the worktree release's own close.
		c.refuseStart(deadCheckoutRefusal(checkout))
	} else if errors.As(err, &refused) {
		c.refuseStart(refused)
		c.closeDeadAfterRefusal(refused)
	}
	c.notifyProcessCrash()
	return err
}

// Withdrawal is explicit: a failed fold alone never consumes recovery input.
func (c *conv) withdrawSessionRecovery() {
	pc := c.rec.PendingCompaction
	if pc == nil || pc.Recovery == nil {
		return
	}
	resume := pc.Resume
	c.clearSessionRecovery()
	c.compactResume, c.compactResumeInternal = false, false
	if resume {
		c.compactCutResume = false
		c.setStatus(func() { c.turn = false })
		c.apply(wslive.Event{Kind: wslive.KindTurnEnd})
		c.settleInterruptedCut()
	}
}

// Clear only the input receipt; its caller owns task settlement.
func (c *conv) clearSessionRecovery() {
	if sessionRecoveryOf(c.record()) == nil {
		return
	}
	c.update(func(rec *Record) {
		next := clonePendingCompaction(rec.PendingCompaction)
		next.Recovery, next.Resume, next.ResumeInternal = nil, false, false
		if next.Stage == compactStageQueued {
			rec.PendingCompaction = nil
		} else {
			rec.PendingCompaction = next
		}
		rec.rebindUnanswered()
	})
}

// Restarted recovery is dispatched before ordinary inbox/mail. A completed
// checkpoint only starts its process and sends its owed continuation once.
func (c *conv) kickSessionRecovery() bool {
	pc := c.rec.PendingCompaction
	if pc == nil || pc.Recovery == nil || c.summaryPending != nil {
		return false
	}
	if c.sessionRecoveryFailed {
		return pc.Resume // retained retirement failure keeps later input held
	}
	if !pc.Resume && !recoveryRotation(c.compactPending) {
		return false
	}
	var err error
	if c.proc == nil || pc.Stage != compactStageCompleted {
		err = c.startProcess()
	}
	if pc.Stage == compactStageCompleted {
		err = afterRotation(err, c.continueSessionRecovery)
	}
	afterRotation(err, c.finishSessionRecovery)
	return true
}

// The fold may outlive settings, tree stops or profile edits. Recheck the same
// launch gates as startProcessAttempt while the ordinary rotation keeps its
// already-admitted account-slot choice. The starting counter spans publication.
func (c *conv) startRecoveryOnSlot(rec Record, admitted slotAdmission) error {
	c.procStarting.Add(1)
	defer func() {
		c.procStarting.Add(-1)
		c.r.broadcastSpawnChange()
	}()
	if c.treeBarrier.Load() > 0 {
		c.deferTreeWake()
		return errTreeWakeBarrier
	}
	if c.closedMirror.Load() || c.quitting || c.r.stopping.Load() {
		return errRunnerStopping
	}
	if c.degenerationFenced {
		return errors.New("degeneration disposal unconfirmed")
	}
	if c.hiddenMirror.Load() {
		return conflict("the session is archived; unhide it before starting")
	}
	gone := goneBinding(rec, c.canonRoot, c.canonCwd, c.checkouts)
	c.mu.Lock()
	checkout := c.releasedOnDiskLocked()
	if checkout == "" && gone != "" {
		c.releasedCheckout, checkout = gone, gone
	}
	if checkout == "" {
		c.starting = true
	}
	c.mu.Unlock()
	if checkout != "" {
		return deadCheckoutRefusal(checkout)
	}
	defer c.setStatus(func() { c.starting = false })
	if c.silent == nil {
		c.rearmGrantLaunch()
		if err := c.applyGrantLaunch(); err != nil {
			return err
		}
	}
	if err := c.r.admitWorkerRecord(rec); err != nil {
		return err
	}
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return err
	}
	if rp.Definition.Backend != rec.Backend || rp.Definition.Lead != rec.Lead {
		return errors.New("agent profile changed its backend or lead setting; refusing recovery start")
	}
	return c.startOnSlot(rec, rp.Definition, admitted)
}
