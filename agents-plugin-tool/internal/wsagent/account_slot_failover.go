package wsagent

import (
	"fmt"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
)

// slotFailoverDefaultCooldown bounds how long an exhausted account slot is
// excluded from automatic failover when NoticeUsageLimit provides no future
// ResetsAt timestamp (ping-pong guard).
const slotFailoverDefaultCooldown = 15 * time.Minute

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
	cur := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	nowMs := now.UnixMilli()
	until := resetsAt
	if until <= nowMs {
		until = now.Add(slotFailoverDefaultCooldown).UnixMilli()
	}
	if c.slotExhaustedUntil == nil {
		c.slotExhaustedUntil = map[string]int64{}
	}
	if prev := c.slotExhaustedUntil[cur]; until > prev {
		c.slotExhaustedUntil[cur] = until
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
		if c.slotExhaustedUntil[cand] > nowMs {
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
		return c.executeQuotaSlotFailover()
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
// alternate account slot using Path 2a when supported (claude, codex, pi-rpc)
// and Path 2b rotateExternalSession (<ws-restore>) otherwise (agy or 2a
// fallback), then opens a continuation turn on the new slot.
// Loop-owned; returns true when the slot switch succeeded.
func (c *conv) executeQuotaSlotFailover() bool {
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
	now := c.r.opts.Now()
	rec := c.record()
	fromSlot := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	target = wscred.NormalizeAccountSlotID(target)
	if target == fromSlot {
		return false
	}
	if c.slotExhaustedUntil[target] > now.UnixMilli() ||
		c.r.quotaResetAt(rec.Backend, target, rec.Model) > now.UnixMilli() ||
		c.r.slotTargetAuthPreflight(rec, target) != nil {
		target = c.findHealthyFailoverSlot(now)
		if target == "" {
			if c.rec.Lead && savedNotice != nil {
				c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
			}
			return false
		}
	}

	mode := ""
	if rec.SessionID == "" {
		rp, err := c.r.resolve(rec.Profile, rec.Root)
		if err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s resolve failed: %v\n", rec.ReplyID, fromSlot, target, err)
			if c.rec.Lead && savedNotice != nil {
				c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
			}
			return false
		}
		if err := c.retireCompactionProcess(); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s retire failed: %v\n", rec.ReplyID, fromSlot, target, err)
			if c.rec.Lead && savedNotice != nil {
				c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
			}
			return false
		}
		fresh := c.record()
		fresh.AccountSlotID = storedAccountSlotID(target)
		fresh.PendingAccountSlotID = ""
		start := c.startLead
		if !fresh.Lead {
			start = c.startWorker
		}
		if err := start(fresh, rp.Definition, false); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s start failed: %v\n", rec.ReplyID, fromSlot, target, err)
			if c.rec.Lead && savedNotice != nil {
				c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
			}
			return false
		}
		c.accountSlotBoundaryPending = false
		c.slot2aVerifyPending = false
		c.slot2aFallbackRetried = false
		c.update(func(r *Record) {
			r.AccountSlotID = storedAccountSlotID(target)
			r.PendingAccountSlotID = ""
			r.QuotaContinuation = nil
		})
		mode = "direct"
	} else {
		if c.r.slotContinuity(rec.Backend) != nil {
			if ok, err := c.trySlot2aSwitch(rec, target); ok && err == nil {
				mode = "restarted_2a"
			} else if isNonFallbackStartError(err) {
				fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s refused: %v\n", rec.ReplyID, fromSlot, target, err)
				if c.rec.Lead && savedNotice != nil {
					c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
				}
				return false
			}
		}
		if mode == "" {
			prevPending := rec.PendingAccountSlotID
			c.update(func(r *Record) { r.PendingAccountSlotID = target })
			req := &compactRequest{
				resume:      false,
				triggerPath: "quota_slot_failover_2b",
				lead:        emptyWorkerSummary(),
			}
			rotated, err := c.rotateExternalSession(req, wslive.TriggerAuto)
			if err != nil || !rotated {
				c.update(func(r *Record) { r.PendingAccountSlotID = prevPending })
				fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover %s -> %s 2b rotation failed: %v\n", rec.ReplyID, fromSlot, target, err)
				if c.rec.Lead && savedNotice != nil {
					c.scheduleQuotaContinuationAfterAlert(*savedNotice, savedManual)
				}
				return false
			}
			mode = "rotated_2b"
		}
	}

	c.stopQuotaTimer()
	c.usageLimitSettled = false
	c.quotaUsageLimitAlerted = false
	c.quotaUsageLimitHandled = false
	if mode == "rotated_2b" && c.compactPending != nil {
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

	c.sendQuotaFailoverContinuation(fromSlot, target)
	return true
}

func (c *conv) sendQuotaFailoverContinuation(fromSlot, target string) {
	if c.proc == nil {
		return
	}
	buildPrompt := func() string {
		prompt := quotaSlotFailoverPrompt(fromSlot, target)
		if c.compactNote != "" {
			note := strings.TrimSpace(c.renderPendingNote(c.compactNote))
			if held := formatHeldMailRestore(c.record().Mail); held != "" {
				note = insertBeforeRestoreClose(note, held)
			}
			prompt = note + "\n\n" + prompt
		}
		if c.rec.Lead {
			prompt = c.appendAmbient(prompt, c.rec.WhiteboardOnly)
		}
		return prompt
	}
	err := c.sendStandalonePrompt(true, func() error { return c.proc.Send(buildPrompt()) })
	if err != nil && c.slot2aVerifyPending && !c.slot2aFallbackRetried && c.isSlot2aTurnRejection(err) {
		c.slot2aVerifyPending = false
		c.slot2aFallbackRetried = true
		if fbErr := c.fallbackSlot2aTo2b(err); fbErr == nil {
			err = c.sendStandalonePrompt(true, func() error { return c.proc.Send(buildPrompt()) })
		} else {
			err = fbErr
		}
	}
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: quota slot failover continuation send failed: %v\n", c.rec.ReplyID, err)
		if !c.turn {
			c.armIdle()
		}
		return
	}
	c.compactNote = ""
	if c.rec.PendingCompaction != nil {
		c.update(func(r *Record) { r.PendingCompaction = nil })
	}
	c.beginTurn(false)
}
