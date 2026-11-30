package wsagent

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"sort"
	"strings"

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

func (c *conv) hasPendingAccountSlot() bool {
	return c.pendingAccountSlot() != ""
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
func (c *conv) retireAndCommitPendingSlot() error {
	pending := c.pendingAccountSlot()
	if pending == "" {
		return nil
	}
	if err := c.retireCompactionProcess(); err != nil {
		return fmt.Errorf("retire process: %w", err)
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = false
	c.slot2aFallbackRetried = false
	c.passive.clearAdvisory()
	c.update(func(rec *Record) {
		rec.AccountSlotID = storedAccountSlotID(pending)
		rec.PendingAccountSlotID = ""
		rec.SessionID, rec.SessionFile = "", ""
	})
	c.changed(false)
	c.watched()
	return nil
}

// coldRestartPendingAccountSlot executes a forced cold teardown, commits the
// pending account slot, clears native thread identity, and respawns on the new
// slot with <ws-restore> queued for the next turn (D6).
func (c *conv) coldRestartPendingAccountSlot(reason string) error {
	pending := c.pendingAccountSlot()
	if pending == "" {
		return nil
	}
	rec := c.record()
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return fmt.Errorf("resolve profile: %w", err)
	}
	if err := c.retireCompactionProcess(); err != nil {
		return fmt.Errorf("retire process: %w", err)
	}
	fresh := c.record()
	fresh.AccountSlotID = storedAccountSlotID(pending)
	fresh.PendingAccountSlotID = ""
	fresh.SessionID, fresh.SessionFile = "", ""
	start := c.startLead
	if !fresh.Lead {
		start = c.startWorker
	}
	if err := start(fresh, rp.Definition, false); err != nil {
		return fmt.Errorf("start session on slot %s (%s): %w", pending, reason, err)
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = false
	c.slot2aFallbackRetried = false
	c.passive.clearAdvisory()
	c.queueRestore(RestoreCompaction)
	c.appendRestoreInstructions()
	c.update(func(rec *Record) {
		rec.AccountSlotID = storedAccountSlotID(pending)
		rec.PendingAccountSlotID = ""
		rec.SessionID, rec.SessionFile = "", ""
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
	req := &compactRequest{
		resume:      false,
		triggerPath: "account_slot_2b_fallback",
		lead:        emptyWorkerSummary(),
	}
	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	if err != nil {
		return fmt.Errorf("slot 2b fallback rotation: %w", err)
	}
	if !rotated {
		return errors.New("slot 2b fallback rotation did not complete")
	}
	return nil
}

// switchAccountSlotNow performs an immediate Stop+Restart account slot switch
// on a single conversation, using Path 2a (pre-flight + transcript copy +
// native resume) when the backend implements accountSlotContinuity and
// automatically falling back to Path 2b (rotateExternalSession) on any
// pre-flight, copy, or resume failure (D2).
func (c *conv) switchAccountSlotNow(slotID string) (wsdashboard.AccountSlotSwitchResult, error) {
	rec := c.record()
	if c.closed || rec.ClosedAt != "" || rec.handedOff() {
		return wsdashboard.AccountSlotSwitchResult{}, endedError(rec)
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
	if c.turn || c.compacting || c.compactCommand {
		return wsdashboard.AccountSlotSwitchResult{}, &requestError{status: http.StatusConflict, msg: "conversation_busy"}
	}
	// Capture the harness cursor at admission, but commit it only on a
	// successful switch so a failed 2a/2b attempt never suppresses an earlier
	// in-flight harness broadcast.
	admitCur := c.r.currentHarnessSlotCursor(rec.Backend)
	current := wscred.NormalizeAccountSlotID(rec.AccountSlotID)
	if current == target {
		c.commitHarnessSlotCursor(admitCur)
		if rec.PendingAccountSlotID != "" || admitCur.rev > rec.AccountSlotRev {
			c.update(func(r *Record) {
				r.PendingAccountSlotID = ""
				if admitCur.rev > r.AccountSlotRev {
					r.AccountSlotRev = admitCur.rev
				}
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
	// If no backend session exists yet and no process is running, bind directly.
	if rec.SessionID == "" && c.proc == nil {
		c.commitHarnessSlotCursor(admitCur)
		c.update(func(r *Record) {
			r.AccountSlotID = storedAccountSlotID(target)
			r.PendingAccountSlotID = ""
			if admitCur.rev > r.AccountSlotRev {
				r.AccountSlotRev = admitCur.rev
			}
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
		if ok, err := c.trySlot2aSwitch(rec, target, admitCur); ok && err == nil {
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
	c.update(func(r *Record) { r.PendingAccountSlotID = target })
	req := &compactRequest{
		resume:          false,
		triggerPath:     "account_slot_2b",
		lead:            emptyWorkerSummary(),
		slotOverrideRev: admitCur.rev,
	}
	rotated, err := c.rotateExternalSession(req, wslive.TriggerManual)
	if err != nil || !rotated {
		// Restore prior pending slot on rotation failure without advancing
		// harnessSlotCursor so earlier in-flight broadcasts remain eligible.
		c.update(func(r *Record) { r.PendingAccountSlotID = prevPending })
		if err == nil {
			err = errors.New("account_slot_switch_failed")
		}
		return wsdashboard.AccountSlotSwitchResult{}, err
	}
	c.commitHarnessSlotCursor(admitCur)
	return wsdashboard.AccountSlotSwitchResult{
		ConversationID: rec.ReplyID,
		AccountSlotID:  target,
		Mode:           "rotated_2b",
	}, nil
}

func (c *conv) trySlot2aSwitch(rec Record, target string, admitCur slotCursor) (bool, error) {
	sc := c.r.slotContinuity(rec.Backend)
	if sc == nil {
		return false, nil
	}
	rp, err := c.r.resolve(rec.Profile, rec.Root)
	if err != nil {
		return false, err
	}
	srcHome := c.r.resolveAccountSlotHome(rec.Backend, rec.AccountSlotID)
	dstHome := c.r.resolveAccountSlotHome(rec.Backend, target)
	if err := c.r.slotAuthPreflight(rec.Backend, dstHome, sc); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a preflight failed (%v); falling back to 2b\n", rec.ReplyID, err)
		return false, err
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
	fresh.PendingAccountSlotID = ""
	start := c.startLead
	if !fresh.Lead {
		start = c.startWorker
	}
	if err := start(fresh, rp.Definition, false); err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: slot 2a native resume failed (%v); falling back to 2b\n", rec.ReplyID, err)
		return false, err
	}
	c.accountSlotBoundaryPending = false
	c.slot2aVerifyPending = true
	c.slot2aFallbackRetried = false
	c.commitHarnessSlotCursor(admitCur)
	c.update(func(r *Record) {
		r.AccountSlotID = storedAccountSlotID(target)
		r.PendingAccountSlotID = ""
		if admitCur.rev > r.AccountSlotRev {
			r.AccountSlotRev = admitCur.rev
		}
	})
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
	if changed && rev > rec.AccountSlotRev {
		rec.AccountSlotRev = rev
	}
	return changed
}

// reconcileAdoptedAccountSlot adopts any newer harness-wide slot target onto c
// (runs on c's loop). Used by the unpark pre-kick startup gate, kickInput's
// pre-start check, unarchive, and failed archive / SwitchHarness rollbacks.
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

	if !applyAdoptedAccountSlotToRecord(&rec, target, true, !hasProc, harnessCur.rev) {
		return
	}
	newSlot, newPending, newRev := rec.AccountSlotID, rec.PendingAccountSlotID, rec.AccountSlotRev
	c.update(func(r *Record) {
		r.AccountSlotID = newSlot
		r.PendingAccountSlotID = newPending
		if newRev > r.AccountSlotRev {
			r.AccountSlotRev = newRev
		}
	})
	c.changed(false)
	c.watched()
}

func (c *conv) applyQueuedAccountSlot(harness, target string, cur slotCursor) (queued, skipped bool) {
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
	curSlot := wscred.NormalizeAccountSlotID(c.rec.AccountSlotID)
	curPending := c.rec.PendingAccountSlotID
	curRev := c.rec.AccountSlotRev
	c.mu.Unlock()

	if curSlot == target {
		if curPending != "" {
			c.update(func(r *Record) {
				r.PendingAccountSlotID = ""
				if cur.rev > r.AccountSlotRev {
					r.AccountSlotRev = cur.rev
				}
			})
			c.changed(false)
			c.watched()
		}
		return false, true
	}
	if curPending != target || cur.rev > curRev {
		c.update(func(r *Record) {
			r.PendingAccountSlotID = target
			if cur.rev > r.AccountSlotRev {
				r.AccountSlotRev = cur.rev
			}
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
	if r.opts.AccountSlots != nil {
		if _, ok := r.opts.AccountSlots.ResolveSlot(harness, target); !ok {
			return 0, 0, &requestError{status: http.StatusNotFound, msg: "account_slot_not_found"}
		}
	}
	var regTarget string
	var regRev uint64
	if rev == 0 && r.opts.AccountSlots != nil {
		regTarget, regRev = r.opts.AccountSlots.ActiveSlotState(harness)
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
		if rev <= prev.rev {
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
			if c.closed || rec.ClosedAt != "" || rec.handedOff() {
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
				if rec.PendingAccountSlotID != "" || admitCur.rev > rec.AccountSlotRev {
					c.update(func(r *Record) {
						r.PendingAccountSlotID = ""
						if admitCur.rev > r.AccountSlotRev {
							r.AccountSlotRev = admitCur.rev
						}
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
				if admitCur.rev > r.AccountSlotRev {
					r.AccountSlotRev = admitCur.rev
				}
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
		return res, err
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
