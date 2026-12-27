package wsagent

import (
	"errors"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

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
	var denial bool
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
		} else if !internal {
			prompt, denial = c.continuationDenial(prompt)
		}
		return c.sendNativePrompt(prompt)
	}); err != nil {
		return err
	}
	c.restartDenialCarried(denial)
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
