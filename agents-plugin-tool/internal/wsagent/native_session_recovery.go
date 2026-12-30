package wsagent

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wslive"
)

// missingNativeSessionError is process-local. The hosted identity survives a
// native harness's shorter history retention; no record or wire shape changes.
type missingNativeSessionError struct{ cause error }

func (e *missingNativeSessionError) Error() string { return e.cause.Error() }
func (e *missingNativeSessionError) Unwrap() error { return e.cause }

func missingNativeSessionMessage(message string) bool {
	message = strings.ToLower(message)
	for _, needle := range []string{"no conversation found", "session not found", "session file not found", "session file does not exist", "failed to load session", "cannot read session", "unable to read session"} {
		if strings.Contains(message, needle) {
			return true
		}
	}
	return false
}

func missingCodexSession(err error) bool {
	var rpc *CodexRPCError
	if !errors.As(err, &rpc) {
		return false
	}
	// 0.160.0's missing-thread fixture is -32600, "no rollout found for thread id".
	// Auth, configuration and arbitrary invalid-request errors must stay errors.
	msg := strings.ToLower(rpc.Message)
	return rpc.Info == "thread_not_found" || rpc.Info == "session_not_found" ||
		(rpc.HasCode && (rpc.Code == -32600 || rpc.Code == -32602) &&
			(strings.Contains(msg, "no rollout found") || strings.Contains(msg, "thread not found")))
}

// queueNativeRecoveryRestore combines rolling ring dialog with current-window
// audit evidence, without a subprocess or worktree file rereads.
func (c *conv) queueNativeRecoveryRestore() {
	rec := c.record()
	// Sync startup has no process; an async rejection can still have accepted
	// capture work. The shared barrier skips absent pipelines and bounds live ones.
	tools := c.captureCompactionEvidence(rec.ReplyID)
	var history []wslive.RingRecord
	if page, err := wslive.ReadRingPage(filepath.Join(c.dir, "ring"), "", wslive.RingHistoryCap); err == nil {
		// A fresh native thread has no context from prior native compactions.
		// Keep the bounded pinned dialog across those cuts as ACP recovery does.
		for _, record := range page.Records {
			if record.Kind != wslive.RingCompact {
				history = append(history, record)
			}
		}
	} else {
		fmt.Fprintf(c.r.opts.Log, "agent %s: native history fallback ring: %v\n", rec.ReplyID, err)
	}
	history = wscompact.MaskRing(history, c.r.LiveTokens)
	dialog := wscompact.BuildRingDialog(history, "ring", rec.WSKey)
	transcript := recoveryEvidenceTranscript(dialog, tools, rec.WSKey)
	summary := wscompact.BuildEvidenceFallbackSummary(history, rec.Root, transcript, rec.WSKey)
	initial, latest := rec.InitialPrompt, rec.LatestInstruction
	if !rec.Lead && initial == "" {
		initial, latest = workerTaskFromRing(history)
		if rec.LatestInstruction != "" {
			latest = rec.LatestInstruction
		}
	}
	checkpoint := wscompact.BuildCheckpoint(wscompact.CheckpointInput{
		Lead: rec.Lead, Ticket: dialog.Ticket, InitialPrompt: initial, LatestInstruction: latest,
		Prose: summary.Prose, Dialog: dialog.Dialog, FailedTools: tools.Records, Secrets: []string{rec.WSKey},
		LiveTokens: c.r.LiveTokens,
	})
	note := restartRestoreMarker
	if c.r.opts.RestoreBundle == nil {
		note = c.compactionFallbackRestoreNote()
	}
	c.compactNote = note + "\n\n" + checkpoint
}

// recoverMissingNativeSession invalidates the native binding exactly once
// until the fresh process confirms its session or completes a turn. Both the
// synchronous open path and asynchronous startup rejection use this latch.
func (c *conv) recoverMissingNativeSession(err error) (bool, error) {
	var missing *missingNativeSessionError
	if !errors.As(err, &missing) || c.resumeFallbackRetried {
		return false, err
	}
	c.resumeFallbackRetried = true
	if c.sessionRecoveryWired() {
		return true, c.stageSessionRecovery(nativeRecoveryTriggerPath, c.resumeInputs, c.turn)
	}
	if saveErr := c.update(func(rec *Record) { rec.SessionID, rec.SessionFile = "", "" }); saveErr != nil {
		return true, fmt.Errorf("clear missing native session: %w", saveErr)
	}
	c.queueNativeRecoveryRestore()
	return true, nil
}

// sendNativePrompt keeps unacknowledged startup input in memory. Claude can
// accept stdin before --resume reports that its history is gone.
func (c *conv) sendNativePrompt(text string) error {
	err := c.proc.Send(text)
	if err == nil && !c.sessionConfirmed {
		c.resumeInputs = append(c.resumeInputs, text)
	}
	return err
}

func (c *conv) confirmNativeSession() {
	c.sessionConfirmed = true
	c.resumeFallbackRetried = false
	c.resumeInputs = nil
}

func (c *conv) handleMissingNativeSession(ev Event) bool {
	if c.closedMirror.Load() || c.quitting || c.interruptAsked {
		return false
	}
	err := ev.Fatal
	if err == nil && ev.TurnEnd && ev.TurnError != "" {
		err = errors.New(ev.TurnError)
	}
	if err == nil {
		return false
	}
	// ACP's established mid-turn recovery retains its compaction/replay rules.
	var dead *acpDeadSessionError
	if errors.As(err, &dead) {
		return false
	}
	var missing *missingNativeSessionError
	if !errors.As(err, &missing) {
		if c.sessionConfirmed || c.rec.SessionID == "" ||
			!c.r.lifecycle(c.rec.Backend).AsyncResumeErrors || !missingNativeSessionMessage(err.Error()) {
			return false
		}
		err = &missingNativeSessionError{cause: err}
	}
	inputs := append([]string(nil), c.resumeInputs...)
	boundary := c.record()
	handled, recoveryErr := c.recoverMissingNativeSession(err)
	if !handled {
		return false
	}
	if recoveryErr == nil && sessionRecoveryOf(c.record()) != nil {
		afterRotation(c.startProcessOnce(), c.finishSessionRecovery)
		return true
	}
	if recoveryErr == nil {
		recoveryErr = c.retireCompactionProcess()
	}
	if recoveryErr == nil {
		c.eventSeq, c.lineOpen = 0, 0
		recoveryErr = c.startProcessOnce()
	}
	if recoveryErr == nil && c.turn {
		prompt := "[system] Native session history is unavailable. Continue the unfinished task from the restored state. Check completed actions before acting."
		if len(inputs) > 0 {
			prompt += "\n\n" + strings.Join(inputs, "\n\n")
		}
		recoveryErr = c.sendRestoredSlotContinuation(prompt, c.compactInternalTurn || c.idleNudge.nudgeTurn, c.idleNudge.continuationTurn)
		c.update(func(rec *Record) {
			rec.TurnOpen, rec.TurnStartedAt, rec.LastTurnStartedAt = boundary.TurnOpen, boundary.TurnStartedAt, boundary.LastTurnStartedAt
			rec.ActivityStartedAt = boundary.ActivityStartedAt
			if rec.TurnOpen {
				openActivitySegment(rec, rec.TurnStartedAt)
			}
		})
	}
	if recoveryErr != nil {
		c.setStatus(func() { c.lastErr = "recover missing native session: " + recoveryErr.Error() })
		c.stopProcess("")
		// Retirement already removed proc; settle the original turn on a
		// failed replacement as the normal process-loss path would.
		if c.turn {
			c.processEnded()
		}
		var refused *admissionRefusal
		if errors.As(recoveryErr, &refused) {
			c.refuseStart(refused)
			c.closeDeadAfterRefusal(refused)
		}
		c.notifyProcessCrash()
	} else if c.turn {
		c.startModelWait(c.r.opts.Now())
	} else {
		c.kick()
	}
	return true
}
