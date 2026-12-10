package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// slotFailoverDefaultCooldown bounds how long an exhausted account slot is
// excluded from automatic failover when NoticeUsageLimit provides no future
// ResetsAt timestamp (ping-pong guard).
const slotFailoverDefaultCooldown = 15 * time.Minute

func slotExhaustedKey(backend, slotID string) string {
	return strings.TrimSpace(backend) + "\x00" + wscred.NormalizeAccountSlotID(slotID)
}

func quotaSlotFailoverPrompt(fromSlot, toSlot string) string {
	return fmt.Sprintf("[system] Your previous turn hit a provider usage limit on account slot %q, so ws automatically failed over this session to healthy account slot %q. Inspect your current session state (agenda, todos, working tree, and any pending work) and continue from where you left off without repeating completed actions.", fromSlot, toSlot)
}

// markSlotExhausted records the conversation's current slot as exhausted until
// resetsAt (when in the future) or now + slotFailoverDefaultCooldown.
// Loop-owned; never acquires c.mu or r.mu.
func (c *conv) markSlotExhausted(now time.Time, resetsAt int64) {
	rec := c.record()
	if !wscred.SupportedSlotHarness(rec.Backend) {
		return
	}
	key := slotExhaustedKey(rec.Backend, rec.AccountSlotID)
	nowMs := now.UnixMilli()
	until := resetsAt
	if until <= nowMs {
		until = now.Add(slotFailoverDefaultCooldown).UnixMilli()
	}
	if c.slotExhaustedUntil == nil {
		c.slotExhaustedUntil = map[string]int64{}
	}
	if prev := c.slotExhaustedUntil[key]; until > prev {
		c.slotExhaustedUntil[key] = until
	}
}

// findHealthyFailoverSlot returns the first alternate authenticated account
// slot on the conversation's harness that is neither marked locally exhausted
// (ping-pong guard) nor reported quota-exhausted by the daemon's in-memory
// plan usage cache. Returns "" when no healthy alternate slot exists.
// Loop-owned; never holds c.mu or r.mu while calling AccountSlots or preflight.
func (c *conv) findHealthyFailoverSlot(now time.Time) string {
	if c.r == nil || c.r.opts.AccountSlots == nil || c.closed || c.hidden || c.isForeign() {
		return ""
	}
	rec := c.record()
	if c.r.durableProcess(rec.Backend) || !wscred.SupportedSlotHarness(rec.Backend) {
		return ""
	}
	current := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	slots := c.r.opts.AccountSlots.Slots(rec.Backend)
	if len(slots) < 2 {
		return ""
	}
	nowMs := now.UnixMilli()

	// Build deterministic candidate order: prefer queued PendingAccountSlotID
	// first, then the harness's active slot, then remaining registered slots.
	candidates := make([]string, 0, len(slots))
	seen := map[string]bool{current: true}
	addCand := func(id string) {
		id = wscred.NormalizeAccountSlotID(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		candidates = append(candidates, id)
	}
	if p := strings.TrimSpace(rec.PendingAccountSlotID); p != "" {
		if _, ok := c.r.opts.AccountSlots.ResolveSlot(rec.Backend, wscred.NormalizeAccountSlotID(p)); ok {
			addCand(p)
		}
	}
	for _, s := range slots {
		if s.Active {
			addCand(s.ID)
		}
	}
	for _, s := range slots {
		addCand(s.ID)
	}

	for _, cand := range candidates {
		if c.slotExhaustedUntil[slotExhaustedKey(rec.Backend, cand)] > nowMs {
			continue
		}
		if c.r.quotaResetAt(rec.Backend, cand, rec.Model) > nowMs {
			continue
		}
		if err := c.r.slotTargetAuthPreflight(rec, cand); err != nil {
			continue
		}
		return cand
	}
	return ""
}

// tryStageQuotaSlotFailover checks whether a healthy alternate account slot is
// available after a NoticeUsageLimit alert. When one exists, it stages the
// failover (executing immediately if idle, or at endTurn if a turn is open)
// and returns true so the caller does not arm a long wait timer.
func (c *conv) tryStageQuotaSlotFailover(n wslive.Notice, manualOnly bool) bool {
	now := c.r.opts.Now()
	c.markSlotExhausted(now, n.ResetsAt)
	alt := c.findHealthyFailoverSlot(now)
	if alt == "" {
		return false
	}
	noticeCopy := n
	c.quotaFailoverSlot = alt
	c.quotaFailoverNotice = &noticeCopy
	c.quotaFailoverManualOnly = manualOnly
	if !c.turn {
		return c.executeQuotaSlotFailover(false)
	}
	// Cancel any stale long wait timer while we wait for endTurn to fail over.
	if c.rec.Lead && c.hasQuotaContinuation() {
		c.stopQuotaTimer()
		if c.rec.QuotaContinuation != nil {
			c.update(func(rec *Record) { rec.QuotaContinuation = nil })
		}
	}
	return true
}

// executeQuotaSlotFailover performs a staged 429 failover onto a healthy
// alternate account slot using Path 2a when supported (claude, codex, pi-rpc
// with an existing native SessionID) and Path 2b rotateExternalSession
// (<ws-restore> + <compaction-checkpoint>) otherwise (agy, SessionID == "", or
// 2a fallback), then opens a continuation turn on the new slot.
// Loop-owned; true means the continuation succeeded or a pooled rotation now
// owns its completion. Callers defer turn settlement while summaryPending is set.
func (c *conv) executeQuotaSlotFailover(scheduleFallback bool) bool {
	target := strings.TrimSpace(c.quotaFailoverSlot)
	savedNotice := c.quotaFailoverNotice
	savedManual := c.quotaFailoverManualOnly
	c.quotaFailoverSlot = ""
	c.quotaFailoverNotice = nil
	c.quotaFailoverManualOnly = false
	if target == "" || c.closed || c.hidden || c.isForeign() || c.turn || c.compacting || c.compactCommand {
		return false
	}
	if c.released() != "" {
		return false
	}
	// Preserve non-reportable internal-turn status separately from the idle-nudge
	// continuation flag: a reportable compaction continuation sets
	// idleNudge.continuationTurn to keep the idle latch intact, but must still
	// settle and publish worker reports if it fails over.
	internal := c.compactInternalTurn || c.idleNudge.nudgeTurn || c.idleNudge.lastTurnNonReportable
	idleContinuation := internal || c.idleNudge.lastTurnInternal || c.idleNudge.continuationTurn
	now := c.r.opts.Now()
	nowMs := now.UnixMilli()
	rec := c.record()
	fromSlot := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	target = wscred.NormalizeAccountSlotID(target)

	fallbackQuota := func() {
		if scheduleFallback && c.rec.Lead && savedNotice != nil {
			c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
		}
	}
	slotHealthy := func(slotID string) bool {
		if slotID == "" || slotID == fromSlot {
			return false
		}
		if c.slotExhaustedUntil[slotExhaustedKey(rec.Backend, slotID)] > nowMs {
			return false
		}
		if c.r.quotaResetAt(rec.Backend, slotID, rec.Model) > nowMs {
			return false
		}
		return c.r.slotTargetAuthPreflight(rec, slotID) == nil
	}

	// If the user explicitly queued a different slot after staging on Alert,
	// prefer it when it is authenticated and not exhausted; otherwise keep
	// PendingAccountSlotID intact if failover uses another healthy slot.
	if pending := c.pendingAccountSlot(); pending != "" && pending != target && slotHealthy(pending) {
		target = pending
	}
	if !slotHealthy(target) {
		target = c.findHealthyFailoverSlot(now)
		if target == "" {
			fallbackQuota()
			return false
		}
	}

	mode := ""
	admitCur := c.r.currentHarnessSlotCursor(rec.Backend)
	if rec.SessionID != "" && c.r.slotContinuity(rec.Backend) != nil {
		if ok, err := c.trySlot2aSwitch(rec, target, admitCur); ok && err == nil {
			mode = "restarted_2a"
		} else if isNonFallbackStartError(err) {
			fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s refused: %v\n", rec.ReplyID, fromSlot, target, err)
			fallbackQuota()
			return false
		}
	}
	finish := func(mode string) error {
		rotated2b, sendErr := c.sendQuotaFailoverContinuation(fromSlot, target, internal, idleContinuation)
		return afterSessionRotation(rotated2b, sendErr, func(rotated2b bool, sendErr error) error {
			if sendErr != nil {
				fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s continuation send failed: %v\n", rec.ReplyID, fromSlot, target, sendErr)
				errMsg := fmt.Sprintf("quota slot failover continuation failed: %v", sendErr)
				released := false
				if checkout, ok := releasedInput(sendErr); ok {
					released = true
					errMsg = deadCheckoutRefusal(checkout).Error()
				}
				c.setStatus(func() {
					c.lastErr = errMsg
					if c.failure == nil && savedNotice != nil {
						n := *savedNotice
						c.failure = &n
					}
				})
				if !released {
					fallbackQuota()
				}
				c.syncHost(false)
				c.changed(false)
				c.watched()
				if !c.turn {
					c.armIdle()
				}
				return sendErr
			}

			c.stopQuotaTimer()
			c.usageLimitSettled = false
			c.quotaUsageLimitAlerted = false
			c.quotaUsageLimitHandled = false
			if (mode == "rotated_2b" || rotated2b) && c.compactPending != nil {
				c.compactPending = nil
				c.publishCompaction(false)
			}
			c.setStatus(func() {
				c.failure = nil
				c.lastErr = ""
			})
			if c.rec.QuotaContinuation != nil {
				c.update(func(r *Record) { r.QuotaContinuation = nil })
			}
			c.syncHost(false)
			c.changed(false)
			c.watched()
			fmt.Fprintf(c.r.opts.Log, "agent %s: usage limit on slot %s; failed over to healthy slot %s (mode=%s)\n", rec.ReplyID, fromSlot, target, mode)
			return nil
		})
	}

	if mode == "" {
		req := &compactRequest{
			resume:          false,
			rotate:          true,
			triggerPath:     "quota_slot_failover_2b",
			targetSlotID:    target,
			slotOverrideRev: admitCur.rev,
		}
		rotated, err := c.rotateExternalSession(req, wslive.TriggerAuto)
		err = afterSessionRotation(rotated, err, func(rotated bool, err error) error {
			if err != nil || !rotated {
				fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s 2b rotation failed: %v\n", rec.ReplyID, fromSlot, target, err)
				fallbackQuota()
				if err == nil {
					err = errors.New("quota slot rotation did not complete")
				}
				return err
			}
			mode = "rotated_2b"
			c.commitHarnessSlotCursor(admitCur)
			return finish(mode)
		})
		return err == nil || rotationPending(err) != nil
	}

	err := finish(mode)
	return err == nil || rotationPending(err) != nil
}

func (c *conv) sendQuotaFailoverContinuation(fromSlot, target string, internal, idleContinuation bool) (rotated2b bool, err error) {
	err = c.sendRestoredSlotContinuation(quotaSlotFailoverPrompt(fromSlot, target), internal, idleContinuation)
	if err != nil && c.slot2aVerifyPending && !c.slot2aFallbackRetried && c.isSlot2aTurnRejection(err) {
		c.slot2aVerifyPending = false
		c.slot2aFallbackRetried = true
		rotated2b = true
		err = afterRotation(c.fallbackSlot2aTo2b(err), func(fbErr error) error {
			if fbErr != nil {
				return fbErr
			}
			return c.sendRestoredSlotContinuation(quotaSlotFailoverPrompt(fromSlot, target), internal, idleContinuation)
		})
	}
	return rotated2b, err
}

func (c *conv) sendRestoredSlotContinuation(prompt string, internal, idleContinuation bool) error {
	if c.proc == nil {
		return errors.New("failover target process not running")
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
