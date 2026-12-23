package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
)

// storedAccountSlotID normalizes a slot ID for persistence on Record (empty
// represents the implicit default slot for T0 compatibility).
func storedAccountSlotID(slotID string) string {
	id := wscred.NormalizeAccountSlotID(slotID)
	if id == wscred.DefaultAccountSlotID {
		return ""
	}
	return id
}

// clearPendingAccountSlotIfApplied clears rec.PendingAccountSlotID only when
// it is non-empty and matches appliedSlotID, so an unrelated newer user-queued
// slot choice is never silently discarded when starting a process.
func clearPendingAccountSlotIfApplied(rec *Record, appliedSlotID string) {
	if rec == nil || strings.TrimSpace(rec.PendingAccountSlotID) == "" {
		return
	}
	if wscred.NormalizeAccountSlotID(rec.PendingAccountSlotID) == wscred.NormalizeAccountSlotID(appliedSlotID) {
		rec.PendingAccountSlotID = ""
	}
}

// resolveAccountSlotID returns the normalized slot ID ("default" or named slot)
// for a slot-capable harness launch, or "" for unsupported harnesses.
func (r *Runner) resolveAccountSlotID(backend, slotID string) string {
	if r == nil || !wscred.SupportedSlotHarness(backend) {
		return ""
	}
	return wscred.NormalizeAccountSlotID(slotID)
}

func normalizedPendingSlotID(pending string) string {
	p := strings.TrimSpace(pending)
	if p == "" {
		return ""
	}
	return wscred.NormalizeAccountSlotID(p)
}

func cloneAccountSlotStamp(s *AccountSlotStamp) *AccountSlotStamp {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}

// stampAccountSlot writes rev and its matching authoritative provenance
// (Backend, AccountSlotID, PendingAccountSlotID) onto rec.
func (rec *Record) stampAccountSlot(rev uint64) {
	if rec == nil {
		return
	}
	rec.AccountSlotRev = rev
	if rev == 0 || !wscred.SupportedSlotHarness(rec.Backend) {
		rec.AccountSlotStamp = nil
		return
	}
	rec.AccountSlotStamp = &AccountSlotStamp{
		Harness: rec.Backend,
		SlotID:  wscred.NormalizeAccountSlotID(rec.AccountSlotID),
		Pending: normalizedPendingSlotID(rec.PendingAccountSlotID),
	}
}

// validAccountSlotRev returns rec.AccountSlotRev only when its provenance stamp
// belongs to rec.Backend (ignoring stale revisions left behind by an older
// daemon's SwitchHarness across a downgrade/re-upgrade).
func (rec Record) validAccountSlotRev() uint64 {
	if rec.AccountSlotRev == 0 || rec.AccountSlotStamp == nil {
		return 0
	}
	if rec.AccountSlotStamp.Harness != rec.Backend {
		return 0
	}
	return rec.AccountSlotRev
}

// advanceAccountSlotStamp refreshes rec.AccountSlotStamp for the record's
// current harness and slot bindings at max(validAccountSlotRev, rev).
func (rec *Record) advanceAccountSlotStamp(rev uint64) {
	if rec == nil {
		return
	}
	eff := rec.validAccountSlotRev()
	if rev > eff {
		eff = rev
	}
	rec.stampAccountSlot(eff)
}

// reconcileLoadedSlotProvenance validates a loaded record's AccountSlotRev and
// AccountSlotStamp against its authoritative Backend, AccountSlotID, and
// PendingAccountSlotID fields to handle T0 downgrade/re-upgrade mutations by an
// older daemon (which preserves unknown JSON members verbatim):
//   - Missing or foreign-harness stamp (e.g. old SwitchHarness A -> B): clears
//     the stale revision so harness B's lower revisions reconcile cleanly.
//   - Same-harness binding mismatch (e.g. old explicit per-session switch or
//     queue): preserves the legacy slot choice by anchoring its cursor and
//     stamp at the current in-memory registry revision (0 disk I/O unless
//     repaired), preventing silent overwrite while accepting future switches.
func (r *Runner) reconcileLoadedSlotProvenance(rec *Record) (cur slotCursor, repaired bool) {
	if rec == nil || rec.AccountSlotRev == 0 {
		if rec != nil {
			rec.AccountSlotStamp = nil
		}
		return slotCursor{}, false
	}
	stamp := rec.AccountSlotStamp
	if stamp == nil || stamp.Harness != rec.Backend {
		rec.AccountSlotRev = 0
		rec.AccountSlotStamp = nil
		return slotCursor{}, false
	}
	normSlot := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	normPending := normalizedPendingSlotID(rec.PendingAccountSlotID)
	if stamp.SlotID != normSlot || stamp.Pending != normPending {
		// An older daemon can consume an already-stamped pending choice at
		// /clear or compaction without knowing the stamp. This is completion
		// of the earlier choice, so retain its revision for newer globals.
		if stamp.Pending != "" && normSlot == stamp.Pending && normPending == "" {
			rec.stampAccountSlot(rec.AccountSlotRev)
			return slotCursor{rev: rec.AccountSlotRev}, true
		}
		var regRev uint64
		if r != nil && r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(rec.Backend) {
			_, regRev = r.opts.AccountSlots.ActiveSlotState(rec.Backend)
		}
		rec.stampAccountSlot(regRev)
		return slotCursor{rev: regRev}, true
	}
	return slotCursor{rev: rec.AccountSlotRev}, false
}

// resolveAccountSlotConfigDir returns the explicit isolated config_dir to
// inject via StartSpec.AccountConfigDir for (backend, slotID), or "" for the
// implicit default slot (preserving the user's default home untouched).
func (r *Runner) resolveAccountSlotConfigDir(backend, slotID string) string {
	if r == nil || r.opts.AccountSlots == nil || !wscred.SupportedSlotHarness(backend) {
		return ""
	}
	id := wscred.NormalizeAccountSlotID(slotID)
	if id == wscred.DefaultAccountSlotID {
		return ""
	}
	slot, ok := r.opts.AccountSlots.ResolveSlot(backend, id)
	if !ok {
		return ""
	}
	return strings.TrimSpace(slot.ConfigDir)
}

// resolveAccountSlotHome resolves the full config directory path for
// (backend, slotID) through the D10 single slot-aware home resolver.
func (r *Runner) resolveAccountSlotHome(backend, slotID string) string {
	if r == nil || !wscred.SupportedSlotHarness(backend) {
		return ""
	}
	return wscred.ResolveHarnessHomeFromRegistry(r.opts.AccountSlots, backend, wscred.NormalizeAccountSlotID(slotID), r.opts.ExplicitHome, nil)
}

func (r *Runner) slotAuthPreflight(backend, configDir string, sc accountSlotContinuity) error {
	if r != nil && r.opts.SlotAuthPreflight != nil {
		return r.opts.SlotAuthPreflight(backend, configDir)
	}
	if sc == nil {
		return errors.New("slot_continuity_unsupported")
	}
	return sc.slotAuthPreflight(configDir)
}

// A slot admission belongs to one switch or restart. Keep the exact target
// through native resume and any fresh-session fallback, never on Record.
type slotAdmission struct {
	backend, id, configDir string
}

// slotTargetAuthPreflight checks a switch, pending choice or launch target
// using the registered backend and session provider. It takes neither runner
// nor conversation locks.
func (r *Runner) slotTargetAuthPreflight(rec Record, targetSlotID string) error {
	_, err := r.admitSlotTarget(rec, targetSlotID)
	return err
}

func (r *Runner) admitSlotTarget(rec Record, targetSlotID string) (slotAdmission, error) {
	backend := rec.Backend
	target := wscred.NormalizeAccountSlotID(targetSlotID)
	if !wscred.SupportedSlotHarness(backend) {
		return slotAdmission{}, errors.New("account_slot_unsupported")
	}
	var configDir string
	if target != wscred.DefaultAccountSlotID {
		if r != nil && r.opts.AccountSlots != nil {
			slot, ok := r.opts.AccountSlots.ResolveSlot(backend, target)
			if !ok {
				return slotAdmission{}, errors.New("account_slot_not_found")
			}
			configDir = strings.TrimSpace(slot.ConfigDir)
		}
		if configDir == "" {
			return slotAdmission{}, errors.New("slot_unauthenticated")
		}
	} else {
		configDir = r.resolveAccountSlotHome(backend, target)
	}
	if err := r.checkSlotAuth(rec, target, configDir); err != nil {
		return slotAdmission{}, err
	}
	return slotAdmission{backend, target, configDir}, nil
}

func (r *Runner) checkSlotAuth(rec Record, target, configDir string) error {
	backend := rec.Backend
	if r != nil && r.opts.SlotAuthPreflight != nil {
		return r.opts.SlotAuthPreflight(backend, configDir)
	}
	if target == wscred.DefaultAccountSlotID && r != nil && r.lifecycle(backend).DefaultSlotUsesKeychain {
		return nil
	}
	if ac := r.slotAuthChecker(backend); ac != nil {
		return ac.slotTargetAuthPreflight(rec, target, configDir)
	}
	if sc := r.slotContinuity(backend); sc != nil {
		return sc.slotAuthPreflight(configDir)
	}
	if !wscred.SlotAuthReady(backend, configDir) {
		return errors.New("slot_unauthenticated")
	}
	return nil
}

// checkRotationSlot runs just before consuming a pending choice. A summary
// can outlive a restart's credentials, but Switch Now keeps its single
// admission through migration and fallback.
func (c *conv) checkRotationSlot(rec Record, req *compactRequest, target string) error {
	if req.triggerPath == "account_slot_2b" {
		return nil
	}
	if req.restartProbe != nil {
		return c.validatePendingRestart(rec, req.targetSlotID, req.admittedSlot, req.restartProbe)
	}
	if !c.r.strictSlotAdmission(rec.Backend) {
		return c.r.slotTargetAuthPreflight(rec, target)
	}
	if req.triggerPath == "account_slot_restart_2b" {
		return errors.New("account_slot_not_found")
	}
	return nil
}

// launchSlotConfigDir never redirects a missing named slot to the default
// home. A held process already has its environment, so rejoin only observes it.
func (r *Runner) launchSlotConfigDir(rec Record, attach bool, admitted slotAdmission) (string, error) {
	dir := r.resolveAccountSlotConfigDir(rec.Backend, rec.AccountSlotID)
	if attach || !r.strictSlotAdmission(rec.Backend) {
		return dir, nil
	}
	id := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	if admitted.id != "" {
		// The registry can change while an asynchronous rotation is pending.
		home := dir
		if id == wscred.DefaultAccountSlotID {
			home = r.resolveAccountSlotHome(rec.Backend, id)
		}
		if admitted != (slotAdmission{rec.Backend, id, home}) {
			return "", errors.New("account_slot_not_found")
		}
		return dir, nil
	}
	if id == wscred.DefaultAccountSlotID {
		// Explicit defaults were checked before storage normalized them to "".
		// Ordinary launches leave authentication to the CLI.
		return "", nil
	}
	if dir == "" {
		return "", errors.New("account_slot_not_found")
	}
	return dir, r.checkSlotAuth(rec, id, dir)
}

func isNonFallbackStartError(err error) bool {
	if err == nil {
		return false
	}
	var refused *admissionRefusal
	return errors.As(err, &refused) || errors.Is(err, errExecNotBound) || errors.Is(err, errHandedOff) || errors.Is(err, errDurableStopping) || errors.Is(err, errRunnerStopping)
}

// authenticatedPendingAccountSlot returns PendingAccountSlotID when it targets
// a different slot AND passes slotTargetAuthPreflight; otherwise logs once and
// returns "" so callers never switch into an unauthenticated slot.
func (c *conv) authenticatedPendingAccountSlot(reason string) string {
	return c.admitPendingAccountSlot(reason).id
}

func (c *conv) admitPendingAccountSlot(reason string) slotAdmission {
	pending := c.pendingAccountSlot()
	if pending == "" {
		return slotAdmission{}
	}
	admitted, err := c.r.admitSlotTarget(c.record(), pending)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: refusing pending account slot %s (%s): %v\n", c.rec.ReplyID, pending, reason, err)
		return slotAdmission{}
	}
	return admitted
}

// applyPendingAccountSlotOnStart handles starts without a native session
// and non-strict backends. Strict native restarts enter restartOnPendingSlot
// after their off-loop credential check:
//   - SessionID == "": commits directly and starts on the target slot.
//   - accountSlotContinuity backend (claude, codex, pi-rpc): runs Path 2a
//     native resume (falling back to Path 2b rotateExternalSession on migration
//     or resume failure).
//   - Other slot harnesses (agy): runs Path 2b rotateExternalSession
//     (<ws-restore>) to start fresh on the target slot with ws state intact.
//
// When target auth preflight fails, it refuses the switch and returns
// (false, nil) so the caller starts on the current slot safely.
func (c *conv) applyPendingAccountSlotOnStart(rec Record, rp ResolvedProfile) (bool, error) {
	admitCur := c.r.currentHarnessSlotCursor(rec.Backend)
	admitted := c.admitPendingAccountSlot("start")
	pending := admitted.id
	if pending == "" {
		return false, nil
	}
	if rec.SessionID == "" {
		fresh := rec
		fresh.AccountSlotID = storedAccountSlotID(pending)
		fresh.PendingAccountSlotID = ""
		if err := c.startOnSlot(fresh, rp.Definition, admitted); err != nil {
			return true, err
		}
		c.accountSlotBoundaryPending = false
		c.slot2aVerifyPending = false
		c.slot2aFallbackRetried = false
		c.update(func(r *Record) {
			r.AccountSlotID = storedAccountSlotID(pending)
			clearPendingAccountSlotIfApplied(r, pending)
			r.advanceAccountSlotStamp(admitCur.rev)
		})
		c.commitHarnessSlotCursor(admitCur)
		c.changed(false)
		c.watched()
		return true, nil
	}
	return true, c.restartOnPendingSlot(rec, admitted, admitCur, nil)
}

func (c *conv) restartOnPendingSlot(rec Record, admitted slotAdmission, admitCur slotCursor, probe *pendingRestartProbe) error {
	pending := admitted.id
	if c.r.slotContinuity(rec.Backend) != nil {
		ok, err := c.resumeSlot2a(rec, pending, admitCur, admitted)
		if ok && err == nil {
			return nil
		}
		if isNonFallbackStartError(err) {
			return err
		}
	}
	req := &compactRequest{
		resume:          false,
		rotate:          true,
		triggerPath:     "account_slot_restart_2b",
		targetSlotID:    pending,
		admittedSlot:    admitted,
		restartProbe:    probe,
		slotOverrideRev: admitCur.rev,
	}
	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	return afterSessionRotation(rotated, err, func(rotated bool, err error) error {
		if err != nil {
			if checkout, ok := releasedInput(err); ok {
				return deadCheckoutRefusal(checkout)
			}
			return err
		}
		if !rotated {
			return errors.New("account slot restart rotation did not complete")
		}
		c.commitHarnessSlotCursor(admitCur)
		return nil
	})
}

func (c *conv) isSlot2aTurnRejection(err error) bool {
	if err == nil {
		return false
	}
	sc := c.r.slotContinuity(c.record().Backend)
	if sc == nil {
		return false
	}
	return sc.isSlot2aTurnRejection(err)
}

func (c *conv) pendingAccountSlot() string {
	rec := c.record()
	if c.r.durableProcess(rec.Backend) {
		return ""
	}
	pending := strings.TrimSpace(rec.PendingAccountSlotID)
	if pending == "" {
		return ""
	}
	normPending := wscred.NormalizeAccountSlotID(pending)
	normCurrent := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	if normPending == normCurrent {
		return ""
	}
	return normPending
}

// frontBoundaryCommandPending peeks at the queued/held front command before
// startProcess runs so a /clear or /compact with a pending account switch never
// cold-starts the old slot (which may be dead or expired) only to retire it.
func (c *conv) frontBoundaryCommandPending(held []wsinbox.Record) bool {
	if len(c.rec.Queued) > 0 {
		cmd := c.rec.Queued[0].Command
		return cmd != nil && (cmd.Name == "clear" || cmd.Name == "compact")
	}
	if len(held) > 0 {
		cmd := held[0].Entry.Command
		return cmd != nil && (cmd.Name == "clear" || cmd.Name == "compact")
	}
	return false
}

// retireAndCommitPendingSlot retires any running process and commits the queued
// PendingAccountSlotID with cleared native session identity, leaving the
// conversation idle so its next wake launches cleanly on the target slot (D6).
// Callers have admitted a boundary; it still executes if reconciliation cancels
// the pending switch by returning to the current slot.
func (c *conv) retireAndCommitPendingSlot() error {
	if err := c.retireCompactionProcess(); err != nil {
		return fmt.Errorf("retire process: %w", err)
	}
	c.reconcileAdoptedAccountSlot()
	pending := c.authenticatedPendingAccountSlot("retire")
	if pending == "" {
		pending = wscred.NormalizeAccountSlotID(c.record().AccountSlotID)
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = false
	c.slot2aFallbackRetried = false
	c.passive.clearAdvisory()
	c.update(func(rec *Record) {
		rec.AccountSlotID = storedAccountSlotID(pending)
		clearPendingAccountSlotIfApplied(rec, pending)
		rec.SessionID, rec.SessionFile = "", ""
		rec.advanceAccountSlotStamp(0)
	})
	c.changed(false)
	c.watched()
	return nil
}

// coldRestartPendingAccountSlot executes a forced cold teardown, commits the
// pending account slot, clears native thread identity, and respawns on the new
// slot with <ws-restore> queued for the next turn (D6).
// Once a caller consumes a boundary command, a cancelled switch still clears
// and restarts the current slot so the boundary itself is preserved.
func (c *conv) coldRestartPendingAccountSlot(reason string) error {
	rec := c.record()
	if err := c.r.checkStoredHarness(rec.Backend); err != nil {
		return err
	}
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return fmt.Errorf("resolve profile: %w", err)
	}
	if err := c.retireCompactionProcess(); err != nil {
		return fmt.Errorf("retire process: %w", err)
	}
	c.reconcileAdoptedAccountSlot()
	admitted := c.admitPendingAccountSlot("cold_restart")
	pending := admitted.id
	if pending == "" {
		pending = wscred.NormalizeAccountSlotID(c.record().AccountSlotID)
	}
	fresh := c.record()
	fresh.AccountSlotID = storedAccountSlotID(pending)
	clearPendingAccountSlotIfApplied(&fresh, pending)
	fresh.SessionID, fresh.SessionFile = "", ""
	if err := c.startOnSlot(fresh, rp.Definition, admitted); err != nil {
		return fmt.Errorf("start session on slot %s (%s): %w", pending, reason, err)
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = false
	c.slot2aFallbackRetried = false
	c.passive.clearAdvisory()
	c.compactRotated = true
	c.queueRestore(RestoreCompaction)
	c.appendRestoreInstructions()
	c.compactRotated = false
	c.update(func(rec *Record) {
		rec.AccountSlotID = storedAccountSlotID(pending)
		clearPendingAccountSlotIfApplied(rec, pending)
		rec.SessionID, rec.SessionFile = "", ""
		rec.advanceAccountSlotStamp(0)
		if reason == "clear" {
			// Mint this successful /clear's reset identity once, with the
			// slot change. The caller propagates it unchanged on KindReset;
			// observation never mints a new one.
			rec.CompactionResetPendingSeq = max(rec.CompactionResetSeq, rec.CompactionResetPendingSeq) + 1
		}
	})
	c.changed(false)
	c.watched()
	if !c.turn {
		c.armIdle()
	}
	return nil
}

// fallbackSlot2aTo2b rotates a conversation whose first post-resume turn was
// rejected into a fresh native session on the current slot via
// rotateExternalSession (<ws-restore> checkpoint inside the same permanent ws
// session).
func (c *conv) fallbackSlot2aTo2b(cause error) error {
	fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a post-resume turn rejected (%v); falling back to 2b session rotation\n", c.rec.ReplyID, cause)
	rec := c.record()
	req := &compactRequest{
		resume:          false,
		rotate:          true,
		triggerPath:     "account_slot_2b_fallback",
		targetSlotID:    wscred.NormalizeAccountSlotID(rec.AccountSlotID),
		slotOverrideRev: rec.validAccountSlotRev(),
	}
	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	return afterSessionRotation(rotated, err, func(rotated bool, err error) error {
		if err != nil {
			return fmt.Errorf("slot 2b fallback rotation: %w", err)
		}
		if !rotated {
			return errors.New("slot 2b fallback rotation did not complete")
		}
		return nil
	})
}

// recoverSlot2aTurn keeps the interrupted logical turn open through rotation
// and one restored continuation. Queued input remains held until that turn ends.
func (c *conv) recoverSlot2aTurn(cause error) error {
	boundary := c.record()
	internal := c.compactInternalTurn || c.idleNudge.nudgeTurn
	idleCont := c.idleNudge.continuationTurn
	return afterRotation(c.fallbackSlot2aTo2b(cause), func(err error) error {
		defer func() {
			// Rotation's internal prompt can replace a held worker's boundary.
			// Retain the original reportable turn even when rotation/send fails.
			if rec := c.record(); rec.TurnOpen != boundary.TurnOpen || rec.TurnStartedAt != boundary.TurnStartedAt || rec.LastTurnStartedAt != boundary.LastTurnStartedAt || rec.TurnStartSeq != boundary.TurnStartSeq {
				c.update(func(rec *Record) {
					rec.TurnOpen = boundary.TurnOpen
					rec.TurnStartedAt = boundary.TurnStartedAt
					rec.LastTurnStartedAt = boundary.LastTurnStartedAt
					rec.TurnStartSeq = boundary.TurnStartSeq
					// Keep the logical turn's union segment with its boundary.
					rec.ActivityStartedAt = boundary.ActivityStartedAt
					if rec.TurnOpen {
						openActivitySegment(rec, rec.TurnStartedAt)
					}
				})
			}
		}()
		if err != nil {
			return err
		}
		if err := c.sendRestoredSlotContinuation("[system] The resumed session rejected your previous turn. Continue the interrupted task from the restored state without repeating completed actions.", internal, idleCont); err != nil {
			return fmt.Errorf("slot 2b fallback continuation: %w", err)
		}
		c.reply = ""
		return nil
	})
}

// switchAccountSlotNow performs an immediate Stop+Restart account slot switch
// on a single conversation, using Path 2a (pre-flight + transcript copy +
// native resume) when the backend implements accountSlotContinuity and
// falling back to Path 2b on copy or resume failure. Strict backends
// require authentication before either path, including a direct binding.
func (c *conv) switchAccountSlotNow(slotID string) (wsdashboard.AccountSlotSwitchResult, error) {
	rec := c.record()
	if c.closedMirror.Load() || rec.ClosedAt != "" || rec.handedOff() {
		return wsdashboard.AccountSlotSwitchResult{}, endedError(rec)
	}
	if err := c.r.checkStoredHarness(rec.Backend); err != nil {
		return wsdashboard.AccountSlotSwitchResult{}, err
	}
	if !wscred.SupportedSlotHarness(rec.Backend) {
		return wsdashboard.AccountSlotSwitchResult{}, badRequest("account_slot_unsupported")
	}
	target := wscred.NormalizeAccountSlotID(slotID)
	if c.r.opts.AccountSlots != nil {
		if _, ok := c.r.opts.AccountSlots.ResolveSlot(rec.Backend, target); !ok {
			return wsdashboard.AccountSlotSwitchResult{}, &requestError{status: http.StatusNotFound, msg: "account_slot_not_found"}
		}
	}
	if c.boardReplace.Load() != nil || c.turn || c.compacting || c.compactCommand {
		return wsdashboard.AccountSlotSwitchResult{}, &requestError{status: http.StatusConflict, msg: "conversation_busy"}
	}
	// Capture the harness cursor at admission, but commit it only on a
	// successful switch so a failed 2a/2b attempt never suppresses an earlier
	// in-flight harness broadcast.
	admitCur := c.r.currentHarnessSlotCursor(rec.Backend)
	current := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	if current == target {
		c.commitHarnessSlotCursor(admitCur)
		if rec.PendingAccountSlotID != "" || admitCur.rev > rec.validAccountSlotRev() {
			c.update(func(r *Record) {
				r.PendingAccountSlotID = ""
				r.advanceAccountSlotStamp(admitCur.rev)
			})
			c.changed(false)
			c.watched()
		}
		return wsdashboard.AccountSlotSwitchResult{
			ConversationID: rec.ReplyID,
			AccountSlotID:  target,
			Mode:           "unchanged",
		}, nil
	}
	var admitted slotAdmission
	if c.r.strictSlotAdmission(rec.Backend) {
		var err error
		admitted, err = c.r.admitSlotTarget(rec, target)
		if err != nil {
			return wsdashboard.AccountSlotSwitchResult{}, err
		}
	}
	// If no backend session exists yet and no process is running, bind directly.
	if rec.SessionID == "" && c.proc == nil {
		c.commitHarnessSlotCursor(admitCur)
		c.update(func(r *Record) {
			r.AccountSlotID = storedAccountSlotID(target)
			r.PendingAccountSlotID = ""
			r.advanceAccountSlotStamp(admitCur.rev)
		})
		c.changed(false)
		c.watched()
		return wsdashboard.AccountSlotSwitchResult{
			ConversationID: rec.ReplyID,
			AccountSlotID:  target,
			Mode:           "immediate",
		}, nil
	}

	// Attempt Path 2a when the backend implements accountSlotContinuity.
	if rec.SessionID != "" {
		if ok, err := c.resumeSlot2a(rec, target, admitCur, admitted); ok && err == nil {
			// An explicit user "Switch Now" supersedes any unrelated queued slot.
			if c.record().PendingAccountSlotID != "" {
				c.update(func(r *Record) {
					r.PendingAccountSlotID = ""
					r.advanceAccountSlotStamp(admitCur.rev)
				})
				c.changed(false)
				c.watched()
			}
			return wsdashboard.AccountSlotSwitchResult{
				ConversationID: rec.ReplyID,
				AccountSlotID:  target,
				Mode:           "restarted_2a",
			}, nil
		}
	}

	// Path 2b: rotateExternalSession with target slot committed between
	// retireCompactionProcess and startLead/startWorker.
	prevPending := rec.PendingAccountSlotID
	prevStamp := cloneAccountSlotStamp(rec.AccountSlotStamp)
	c.update(func(r *Record) {
		r.PendingAccountSlotID = target
		r.advanceAccountSlotStamp(0)
	})
	req := &compactRequest{
		resume:          false,
		rotate:          true,
		triggerPath:     "account_slot_2b",
		admittedSlot:    admitted,
		slotOverrideRev: admitCur.rev,
		targetSlotID:    target,
	}
	staged := c.record()
	rollback := func() {
		fresh := c.record()
		sameStamp := (fresh.AccountSlotStamp == nil && staged.AccountSlotStamp == nil) ||
			(fresh.AccountSlotStamp != nil && staged.AccountSlotStamp != nil && *fresh.AccountSlotStamp == *staged.AccountSlotStamp)
		if fresh.PendingAccountSlotID == staged.PendingAccountSlotID && fresh.AccountSlotRev == staged.AccountSlotRev && sameStamp {
			c.update(func(r *Record) {
				r.PendingAccountSlotID = prevPending
				r.AccountSlotStamp = cloneAccountSlotStamp(prevStamp)
			})
		}
	}
	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	if pending := rotationPending(err); pending != nil {
		pending.abort = append(pending.abort, rollback)
	}
	err = afterSessionRotation(rotated, err, func(rotated bool, err error) error {
		if err != nil || !rotated {
			rollback()
			if err == nil {
				err = errors.New("account_slot_switch_failed")
			}
			return err
		}
		c.commitHarnessSlotCursor(admitCur)
		return nil
	})
	if err != nil && rotationPending(err) == nil {
		return wsdashboard.AccountSlotSwitchResult{}, err
	}
	return wsdashboard.AccountSlotSwitchResult{ConversationID: rec.ReplyID, AccountSlotID: target, Mode: "rotated_2b"}, err
}

func (c *conv) resumeSlot2a(rec Record, target string, admitCur slotCursor, admitted slotAdmission) (bool, error) {
	if admitted.id == "" || !c.r.strictSlotAdmission(rec.Backend) {
		return c.trySlot2aSwitch(rec, target, admitCur)
	}
	return c.resumeAdmittedSlot2a(rec, admitted, admitCur)
}

func (c *conv) trySlot2aSwitch(rec Record, target string, admitCur slotCursor) (bool, error) {
	if c.r.slotContinuity(rec.Backend) == nil {
		return false, nil
	}
	admitted, err := c.r.admitSlotTarget(rec, target)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a preflight failed (%v); falling back to 2b\n", rec.ReplyID, err)
		return false, err
	}
	return c.resumeAdmittedSlot2a(rec, admitted, admitCur)
}

func (c *conv) resumeAdmittedSlot2a(rec Record, admitted slotAdmission, admitCur slotCursor) (bool, error) {
	target := admitted.id
	sc := c.r.slotContinuity(rec.Backend)
	if sc == nil {
		return false, nil
	}
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return false, err
	}
	srcHome := c.r.resolveAccountSlotHome(rec.Backend, rec.AccountSlotID)
	dstHome := admitted.configDir
	if !c.r.strictSlotAdmission(rec.Backend) {
		dstHome = c.r.resolveAccountSlotHome(rec.Backend, target)
	}
	if err := sc.migrateSlotSession(srcHome, dstHome, rec.SessionID); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a session migration failed (%v); falling back to 2b\n", rec.ReplyID, err)
		return false, err
	}
	if err := c.retireCompactionProcess(); err != nil {
		return false, err
	}
	fresh := c.record()
	fresh.AccountSlotID = storedAccountSlotID(target)
	clearPendingAccountSlotIfApplied(&fresh, target)
	if err := c.startOnSlot(fresh, rp.Definition, admitted); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a native resume failed (%v); falling back to 2b\n", rec.ReplyID, err)
		return false, err
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = true
	c.slot2aVerifyGen++
	c.slot2aFallbackRetried = false
	c.commitHarnessSlotCursor(admitCur)
	if err := c.update(func(r *Record) {
		r.AccountSlotID = storedAccountSlotID(target)
		clearPendingAccountSlotIfApplied(r, target)
		r.advanceAccountSlotStamp(admitCur.rev)
	}); err != nil {
		return false, err
	}
	if filepath.Clean(srcHome) != filepath.Clean(dstHome) {
		c.r.cleanupMigratedSlotCopy(rec.ReplyID, rec.Backend, rec.AccountSlotID, srcHome, rec.SessionID)
	}
	c.changed(false)
	c.watched()
	if !c.turn {
		c.armIdle()
	}
	return true, nil
}

// AccountSlotConversations implements wsdashboard.AgentAccountSlotHost from
// in-memory resident conversations only (zero disk I/O). Parked children,
// archived leads, closed/handed-off sessions, and processless dormant sessions
// are excluded so the Usage popover shows only truly live/active sessions.
func (r *Runner) AccountSlotConversations(harness string) []wsdashboard.AccountSlotConversation {
	harness = strings.TrimSpace(harness)
	r.mu.Lock()
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()

	var out []wsdashboard.AccountSlotConversation
	for _, c := range convs {
		st := c.memoryState()
		if st.Status == StatusClosed || st.Status == StatusHandedOff {
			continue
		}
		if st.Hidden || st.Lifecycle == wsdashboard.SessionArchived {
			continue
		}
		if !st.Process && st.Status != StatusRunning && !st.Holding {
			continue
		}
		if harness != "" && st.Backend != harness {
			continue
		}
		if harness == "" && !wscred.SupportedSlotHarness(st.Backend) {
			continue
		}
		label := st.Label
		if label == "" {
			label = filepath.Base(st.Root)
		}
		lifecycle := st.Lifecycle
		if lifecycle == "" {
			lifecycle = wsdashboard.SessionActiveOn
		}
		out = append(out, wsdashboard.AccountSlotConversation{
			ID:                   st.ID,
			Backend:              st.Backend,
			Root:                 st.Root,
			Label:                label,
			Lead:                 st.Lead,
			Status:               st.Status,
			Process:              st.Process,
			Hidden:               st.Hidden,
			Lifecycle:            lifecycle,
			AccountSlotID:        wscred.NormalizeAccountSlotID(st.AccountSlotID),
			PendingAccountSlotID: st.PendingAccountSlotID,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Lead != out[j].Lead {
			return out[i].Lead
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// slotCursor totally orders global harness account-slot switches against
// per-session explicit choices for one harness: durable AccountSlotRegistry
// revisions take precedence across restarts, while runner-wide monotonic epochs
// order in-memory broadcasts that did not advance the registry revision.
type slotCursor struct {
	rev   uint64
	epoch uint64
}

func (c slotCursor) after(other slotCursor) bool {
	if c.rev != other.rev {
		return c.rev > other.rev
	}
	return c.epoch > other.epoch
}

func maxSlotCursor(a, b slotCursor) slotCursor {
	if b.after(a) {
		return b
	}
	return a
}

// effectiveHarnessSlotTarget returns the latest known global target slot and
// cursor for harness, combining AccountSlotRegistry's durable active state with
// Runner's in-memory QueueHarnessAccountSlot broadcast state. Never holds r.mu
// across AccountSlots.mu.
func (r *Runner) effectiveHarnessSlotTarget(harness string) (string, slotCursor) {
	var regTarget string
	var regRev uint64
	if r.opts.AccountSlots != nil && wscred.SupportedSlotHarness(harness) {
		regTarget, regRev = r.opts.AccountSlots.ActiveSlotState(harness)
	}
	r.mu.Lock()
	memCur := r.harnessSlotCursor[harness]
	memTarget := r.harnessSlotTarget[harness]
	r.mu.Unlock()

	regCur := slotCursor{rev: regRev}
	if regRev > memCur.rev && regTarget != "" {
		return regTarget, regCur
	}
	if memTarget != "" {
		return memTarget, memCur
	}
	if regRev > 0 && regTarget != "" {
		return regTarget, regCur
	}
	return "", memCur
}

func (r *Runner) currentHarnessSlotCursor(harness string) slotCursor {
	_, cur := r.effectiveHarnessSlotTarget(harness)
	return cur
}

func (c *conv) commitHarnessSlotCursor(cur slotCursor) {
	c.mu.Lock()
	if cur.after(c.harnessSlotCursor) {
		c.harnessSlotCursor = cur
	}
	c.mu.Unlock()
}

func (c *conv) slotFanoutEligible(harness string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.closed && !c.hidden && c.rec.Backend == harness && c.rec.ClosedAt == "" && !c.rec.handedOff()
}

// applyAdoptedAccountSlotToRecord lazily adopts a harness active/switched slot
// onto a record (unparking child, unarchiving lead, or rolled-back transition)
// without rewriting parked files during QueueHarnessAccountSlot. When
// allowDirectBind is true and no native session exists yet (SessionID == ""),
// AccountSlotID is bound directly; otherwise PendingAccountSlotID is updated
// for the next compaction or /clear boundary.
func applyAdoptedAccountSlotToRecord(rec *Record, target string, overwritePending, allowDirectBind bool, rev uint64) bool {
	if rec == nil || rec.ClosedAt != "" || rec.handedOff() || !wscred.SupportedSlotHarness(rec.Backend) {
		return false
	}
	target = wscred.NormalizeAccountSlotID(target)
	cur := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	changed := false
	switch {
	case cur == target:
		if overwritePending && rec.PendingAccountSlotID != "" {
			rec.PendingAccountSlotID = ""
			changed = true
		}
	case !overwritePending && strings.TrimSpace(rec.PendingAccountSlotID) != "":
		return false
	case allowDirectBind && rec.SessionID == "":
		stored := storedAccountSlotID(target)
		if rec.AccountSlotID != stored || rec.PendingAccountSlotID != "" {
			rec.AccountSlotID = stored
			rec.PendingAccountSlotID = ""
			changed = true
		}
	default:
		if rec.PendingAccountSlotID != target {
			rec.PendingAccountSlotID = target
			changed = true
		}
	}
	if changed {
		rec.advanceAccountSlotStamp(rev)
	}
	return changed
}

// reconcileAdoptedAccountSlot adopts any newer harness-wide slot target onto c
// (runs on c's loop). Used by the unpark pre-kick startup gate, kickInput's
// pre-start and live account-boundary checks, unarchive, and failed archive /
// SwitchHarness rollbacks.
// Uses the unified direct-bind (SessionID == "" && proc == nil) vs. pending
// rule, writes zero files when unchanged, and launches nothing.
func (c *conv) reconcileAdoptedAccountSlot() {
	c.mu.Lock()
	closed, hidden := c.closed, c.hidden
	rec := c.rec
	c.mu.Unlock()
	harness := rec.Backend
	if closed || hidden || rec.ClosedAt != "" || rec.handedOff() || !wscred.SupportedSlotHarness(harness) {
		return
	}
	target, harnessCur := c.r.effectiveHarnessSlotTarget(harness)
	if target == "" {
		return
	}
	c.mu.Lock()
	if c.closed || c.hidden || c.rec.ClosedAt != "" || c.rec.handedOff() || c.rec.Backend != harness {
		c.mu.Unlock()
		return
	}
	convCur := c.harnessSlotCursor
	if !harnessCur.after(convCur) {
		c.mu.Unlock()
		return
	}
	c.harnessSlotCursor = harnessCur
	rec = c.rec
	hasProc := c.proc != nil
	c.mu.Unlock()

	// Queue unauthenticated global targets for a later authenticated boundary;
	// never bind them directly into a processless session's first launch.
	allowDirect := !hasProc && rec.SessionID == ""
	if allowDirect && wscred.NormalizeAccountSlotID(rec.AccountSlotID) != target {
		allowDirect = c.r.slotTargetAuthPreflight(rec, target) == nil
	}
	changed := applyAdoptedAccountSlotToRecord(&rec, target, true, allowDirect, harnessCur.rev)
	if !changed && harnessCur.rev <= rec.validAccountSlotRev() {
		return
	}
	rec.advanceAccountSlotStamp(harnessCur.rev)
	newSlot, newPending, newRev, newStamp := rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, cloneAccountSlotStamp(rec.AccountSlotStamp)
	c.update(func(r *Record) {
		r.AccountSlotID = newSlot
		r.PendingAccountSlotID = newPending
		r.AccountSlotRev = newRev
		r.AccountSlotStamp = newStamp
	})
	c.changed(false)
	c.watched()
}

func (c *conv) applyQueuedAccountSlot(harness, target string, cur slotCursor) (queued, skipped bool) {
	// Fan-out can wait on an earlier conversation while a newer registry
	// generation commits. Revalidate on this loop, outside c.mu/r.mu; the
	// registry getter is memory-only and releases reg.mu before we lock c.
	if cur.rev > 0 && c.r.opts.AccountSlots != nil {
		_, regRev := c.r.opts.AccountSlots.ActiveSlotState(harness)
		if regRev > cur.rev {
			return false, false
		}
	}
	c.mu.Lock()
	if c.closed || c.hidden || c.rec.ClosedAt != "" || c.rec.handedOff() || c.rec.Backend != harness {
		c.mu.Unlock()
		return false, false
	}
	if !cur.after(c.harnessSlotCursor) {
		c.mu.Unlock()
		return false, false
	}
	c.harnessSlotCursor = cur
	rec := c.rec
	hasProc := c.proc != nil
	c.mu.Unlock()

	curSlot := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	curPending := rec.PendingAccountSlotID
	curRev := rec.validAccountSlotRev()
	if curSlot == target {
		if curPending != "" {
			c.update(func(r *Record) {
				r.PendingAccountSlotID = ""
				r.advanceAccountSlotStamp(cur.rev)
			})
			c.changed(false)
			c.watched()
		}
		return false, true
	}
	// Unified adoption rule (matching reconcileAdoptedAccountSlot /
	// switchAccountSlotNow): when no native session exists yet and no process
	// is running, direct-bind AccountSlotID instead of queueing a pending slot
	// so the first ordinary turn launches directly on target (including across
	// the post-publication unpark window).
	allowDirect := !hasProc && rec.SessionID == ""
	if allowDirect && curSlot != target {
		allowDirect = c.r.slotTargetAuthPreflight(rec, target) == nil
	}
	changed := applyAdoptedAccountSlotToRecord(&rec, target, true, allowDirect, cur.rev)
	if changed || cur.rev > curRev {
		if !changed {
			rec.advanceAccountSlotStamp(cur.rev)
		}
		newSlot, newPending, newRev, newStamp := rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev, cloneAccountSlotStamp(rec.AccountSlotStamp)
		c.update(func(r *Record) {
			r.AccountSlotID = newSlot
			r.PendingAccountSlotID = newPending
			r.AccountSlotRev = newRev
			r.AccountSlotStamp = newStamp
		})
		c.changed(false)
		c.watched()
	}
	return true, false
}

// QueueHarnessAccountSlot implements wsdashboard.AgentAccountSlotHost (D13):
// records the new harness slot target/cursor in memory and fans out
// PendingAccountSlotID only to non-archived resident conversations of harness
// (zero disk I/O for parked children or archived leads). Parked children and
// archived leads adopt the newer cursor lazily when unparked or unarchived.
// Already-on-target conversations are skipped (clearing any stale pending
// slot); an existing pending slot on a conversation is overwritten (last write
// wins).
func (r *Runner) QueueHarnessAccountSlot(harness, slotID string) (queued, skipped int, err error) {
	return r.queueHarnessAccountSlot(harness, slotID, 0)
}

// QueueHarnessAccountSlotAt implements wsdashboard.AgentAccountSlotRevisionHost,
// ordering harness-wide fan-out directly by the committed monotonic registry
// revision rev returned by AccountSlotRegistry.SetActiveWithRevision so a
// delayed older HTTP switch request can never overwrite a newer committed one.
func (r *Runner) QueueHarnessAccountSlotAt(harness, slotID string, rev uint64) (queued, skipped int, err error) {
	return r.queueHarnessAccountSlot(harness, slotID, rev)
}

func (r *Runner) queueHarnessAccountSlot(harness, slotID string, rev uint64) (queued, skipped int, err error) {
	harness = strings.TrimSpace(harness)
	if !wscred.SupportedSlotHarness(harness) {
		return 0, 0, badRequest("account_slot_unsupported")
	}
	target := wscred.NormalizeAccountSlotID(slotID)
	var regTarget string
	var regRev uint64
	if r.opts.AccountSlots != nil {
		// Always read the authoritative memory-only registry revision before
		// acquiring r.mu (never hold r.mu across AccountSlots.mu) so a delayed
		// callback for an older rev is rejected immediately once a newer rev
		// has committed to the registry, even before that newer callback runs.
		regTarget, regRev = r.opts.AccountSlots.ActiveSlotState(harness)
		if rev > 0 && regRev > 0 && rev < regRev {
			return 0, 0, nil
		}
		if _, ok := r.opts.AccountSlots.ResolveSlot(harness, target); !ok {
			return 0, 0, &requestError{status: http.StatusNotFound, msg: "account_slot_not_found"}
		}
	}

	r.mu.Lock()
	if r.harnessSlotCursor == nil {
		r.harnessSlotCursor = map[string]slotCursor{}
	}
	if r.harnessSlotTarget == nil {
		r.harnessSlotTarget = map[string]string{}
	}
	prev := r.harnessSlotCursor[harness]
	var cur slotCursor
	if rev > 0 {
		if rev <= prev.rev || rev < regRev {
			r.mu.Unlock()
			return 0, 0, nil
		}
		cur = slotCursor{rev: rev}
	} else if regRev > prev.rev && regTarget == target {
		cur = slotCursor{rev: regRev}
	} else {
		r.slotEpoch++
		cur = slotCursor{rev: max(prev.rev, regRev), epoch: r.slotEpoch}
	}
	r.harnessSlotCursor[harness] = cur
	r.harnessSlotTarget[harness] = target
	convs := make([]*conv, 0, len(r.convs))
	for _, c := range r.convs {
		convs = append(convs, c)
	}
	r.mu.Unlock()

	for _, c := range convs {
		if !c.slotFanoutEligible(harness) {
			continue
		}
		var didQueue, didSkip bool
		if !c.do(func() {
			didQueue, didSkip = c.applyQueuedAccountSlot(harness, target, cur)
		}) {
			continue
		}
		if didQueue {
			queued++
		} else if didSkip {
			skipped++
		}
	}
	return queued, skipped, nil
}

// QueueConversationAccountSlot queues PendingAccountSlotID on one open
// conversation (applied at the next compaction or /clear boundary, D6/D11).
func (r *Runner) QueueConversationAccountSlot(id, slotID string) (wsdashboard.AccountSlotSwitchResult, error) {
	for {
		c, err := r.open(id)
		if err != nil {
			return wsdashboard.AccountSlotSwitchResult{}, err
		}
		var res wsdashboard.AccountSlotSwitchResult
		if !c.do(func() {
			rec := c.record()
			if c.closedMirror.Load() || rec.ClosedAt != "" || rec.handedOff() {
				err = endedError(rec)
				return
			}
			if !wscred.SupportedSlotHarness(rec.Backend) {
				err = badRequest("account_slot_unsupported")
				return
			}
			target := wscred.NormalizeAccountSlotID(slotID)
			if r.opts.AccountSlots != nil {
				if _, ok := r.opts.AccountSlots.ResolveSlot(rec.Backend, target); !ok {
					err = &requestError{status: http.StatusNotFound, msg: "account_slot_not_found"}
					return
				}
			}
			admitCur := c.r.currentHarnessSlotCursor(rec.Backend)
			c.commitHarnessSlotCursor(admitCur)
			cur := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
			if cur == target {
				if rec.PendingAccountSlotID != "" || admitCur.rev > rec.validAccountSlotRev() {
					c.update(func(r *Record) {
						r.PendingAccountSlotID = ""
						r.advanceAccountSlotStamp(admitCur.rev)
					})
					c.changed(false)
					c.watched()
				}
				res = wsdashboard.AccountSlotSwitchResult{
					ConversationID: rec.ReplyID,
					AccountSlotID:  cur,
					Mode:           "unchanged",
				}
				return
			}
			c.update(func(r *Record) {
				r.PendingAccountSlotID = target
				r.advanceAccountSlotStamp(admitCur.rev)
			})
			c.changed(false)
			c.watched()
			res = wsdashboard.AccountSlotSwitchResult{
				ConversationID:       rec.ReplyID,
				AccountSlotID:        cur,
				PendingAccountSlotID: target,
				Mode:                 "queued",
			}
		}) {
			if c.isParkedOut() {
				continue
			}
			return wsdashboard.AccountSlotSwitchResult{}, endedError(c.record())
		}
		return res, err
	}
}

// SwitchConversationAccountSlotNow performs an immediate Stop+Restart switch
// (2a -> 2b) on one open conversation (D2/D11).
func (r *Runner) SwitchConversationAccountSlotNow(id, slotID string) (wsdashboard.AccountSlotSwitchResult, error) {
	for {
		c, err := r.open(id)
		if err != nil {
			return wsdashboard.AccountSlotSwitchResult{}, err
		}
		var res wsdashboard.AccountSlotSwitchResult
		if !c.do(func() {
			res, err = c.switchAccountSlotNow(slotID)
		}) {
			if c.isParkedOut() {
				continue
			}
			return wsdashboard.AccountSlotSwitchResult{}, endedError(c.record())
		}
		err = awaitRotation(err)
		if err != nil {
			return wsdashboard.AccountSlotSwitchResult{}, err
		}
		return res, nil
	}
}

var (
	_ wsdashboard.AgentAccountSlotHost         = (*Runner)(nil)
	_ wsdashboard.AgentAccountSlotRevisionHost = (*Runner)(nil)
)

// SlotAuthPreflight validates a harness account slot directory using the
// backend's registered accountSlotContinuity pre-flight check (D14).
func SlotAuthPreflight(harness, configDir string) error {
	reg, ok := BuiltinBackendRegistrations()[harness]
	if ok && reg.Backend != nil {
		if sc, ok := reg.Backend.(accountSlotContinuity); ok {
			return sc.slotAuthPreflight(configDir)
		}
	}
	if !wscred.SlotAuthReady(harness, configDir) {
		return errors.New("slot_unauthenticated")
	}
	return nil
}

func (c *conv) sendRestoredSlotContinuation(prompt string, internal, idleContinuation bool) error {
	if err := c.r.checkStoredHarness(c.record().Backend); err != nil {
		return err
	}
	if c.proc == nil {
		return errors.New("target process not running")
	}
	if err := c.sendStandalonePrompt(!internal, func() error {
		if c.compactNote != "" {
			note := c.renderPendingNote(c.compactNote)
			if held := formatHeldMailRestore(c.record().Mail); held != "" {
				note = insertBeforeRestoreClose(note, held)
			}
			note = new(wscompact.MailProjection).Project(note)
			c.measurePendingCompactionNote(c.compactNote, note)
			prompt = strings.TrimSpace(note) + "\n\n" + prompt
		}
		if c.rec.Lead {
			prompt = c.appendAmbient(prompt, c.rec.WhiteboardOnly)
		}
		return c.sendNativePrompt(prompt)
	}); err != nil {
		return err
	}
	c.clearPendingNote()
	if c.rec.PendingCompaction != nil {
		c.update(func(r *Record) { r.PendingCompaction = nil })
	}
	if internal {
		c.compactInternalTurn = true
	}
	if internal || idleContinuation {
		c.markIdleCompactionContinuationTurn()
	}
	c.beginTurn(false)
	return nil
}
