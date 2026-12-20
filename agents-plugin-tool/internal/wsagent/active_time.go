package wsagent

// This file owns the single persisted union-segment accumulator for a hosted
// child's cumulative active time. Record.ActiveMs only ever grows in
// settleActivitySegment, by one settled segment at a time:
// ActivityStartedAt (epoch ms, 0 when no segment is open) marks the start of
// the current overlap-free union of
//
//   - the child's own open turn (TurnOpen),
//   - a wait on an active resident child subagent,
//   - a wait on owned running hosted exec jobs, and
//   - harness background tasks (bgTasks > 0).
//
// TurnStartedAt remains strictly the own-turn identity and is cleared the
// moment the turn ends; it is never populated for an idle wait. Grace timers,
// queued mail/reports/steers and compaction-resume holding are deliberately
// absent from the predicate, so the generic holding flags must never be read
// as activity.
//
// The accumulator is additive and omitempty on Record (T0): a pre-change
// writer retains the unknown member when it rewrites the record, and a
// union-aware writer recovers the open segment on reopen. Persist the segment
// only on false->true / true->false transitions (see reconcileActivityUnion),
// never per event.

// openActivitySegment starts the union segment at the turn start when a real
// open turn opens it, else at now. A non-open turn's TurnStartedAt (an
// internal prompt boundary) must never backdate an idle wait segment. It is a
// no-op for leads (Parent == nil) and when a segment is already open, which
// keeps overlapping sources from ever starting a second concurrent segment.
func openActivitySegment(rec *Record, now int64) {
	if rec.Parent == nil || rec.ActivityStartedAt != 0 {
		return
	}
	if rec.TurnOpen && rec.TurnStartedAt != 0 {
		rec.ActivityStartedAt = rec.TurnStartedAt
		return
	}
	rec.ActivityStartedAt = now
}

// settleActivitySegment folds the open segment into ActiveMs exactly once. It
// is the only production increment of ActiveMs. It is a no-op when no segment
// is open or on leads.
func settleActivitySegment(rec *Record, now int64) {
	if rec.Parent == nil || rec.ActivityStartedAt == 0 {
		return
	}
	rec.ActiveMs += max(now-rec.ActivityStartedAt, 0)
	rec.ActivityStartedAt = 0
}

// clearActiveTurn is the nonterminal own-turn clear: it promotes a legacy
// turn start (a turn opened before segment tracking, so no segment is open
// yet) into the segment before clearing the turn identity, and preserves an
// already-open segment. Callers sampled the wait sources outside the write
// and settle in the same write only when no wait remains (see
// settleActivityIfWaitsInactive); a still-running wait keeps its segment.
func clearActiveTurn(rec *Record) {
	if rec.Parent == nil || !rec.TurnOpen || rec.TurnStartedAt == 0 {
		return
	}
	if rec.ActivityStartedAt == 0 {
		rec.ActivityStartedAt = rec.TurnStartedAt
	}
	rec.TurnStartedAt = 0
}

// finishActiveTurn is terminal settlement of a child's turn and segment: the
// nonterminal clear above, then the segment settles exactly once. Genuine
// terminal conversation paths (close, dead binding, durable close) call it;
// ordinary turn settlement clears instead and reconciles the waits. Keeping
// the name and signature preserves the direct terminal-turn behavior the
// existing tests pin.
func finishActiveTurn(rec *Record, now int64) {
	clearActiveTurn(rec)
	settleActivitySegment(rec, now)
}

func (c *conv) activityNow() int64 {
	return c.r.now().UnixMilli()
}

// realOwnedExec reports a genuinely observed owned exec job. It must not use
// ownsLiveExec: before BindExecJobs on a runner that expects jobs, execLive
// returns a sentinel 1 for every conversation, and that sentinel is not real
// work and must never open a segment (its own or an ancestor's).
func (c *conv) realOwnedExec() bool {
	id := c.id
	if id == "" {
		id = c.rec.ReplyID
	}
	return c.r.observedExecLive(id) > 0
}

// execInventoryPending reports whether the hosted exec inventory has not been
// bound yet, so an observed zero may still become a surviving job. While it
// is pending the exec source is unknown: never settle a persisted segment
// before the full inventory (BindExecJobs / ExecJobsChanged) has run, and
// every such inventory change signals the owner loop back to refreshHolding.
func (c *conv) execInventoryPending() bool {
	return c.r != nil && c.r.exec.deferred.Load() && !c.r.exec.bound.Load()
}

// activityInventoryKnown reports whether an inactive sample may settle a
// persisted segment. Settlement waits for the actual inventory: every
// resident record installed (startupReady, so a parent loop starting before
// its children were installed cannot settle on a child scan that has not
// seen them yet), the deferred exec bind, and this conversation's holder
// replay (a holder-backed record whose scan/replay has not run may still
// show its turn and background tasks running). An active sample is never
// gated by this: opening from a real source is always safe.
func (c *conv) activityInventoryKnown(holderID string, replaying bool) bool {
	if c.execInventoryPending() {
		return false
	}
	if c.r != nil && !c.r.startupReady() {
		return false
	}
	if replaying {
		return false
	}
	if holderID != "" && c.r != nil && c.r.opts.Holders != nil && !c.r.scanDone() {
		return false
	}
	return true
}

// activitySample is one evaluation of the four-way union predicate. known is
// false only when no source is active but the inventory is incomplete, in
// which case callers must leave any persisted segment untouched.
type activitySample struct {
	active bool
	known  bool
}

// sampleActivityUnion evaluates the four-way active predicate for a hosted
// child. Child subagents are sampled through childActivity outside c.mu (it
// takes r.mu and each child's own lock); cheap sources short-circuit before
// that scan. excludeTurn evaluates only the wait sources, for settlement
// decisions taken while the own turn is about to close.
func (c *conv) sampleActivityUnion(excludeTurn bool) (active, known bool) {
	if c == nil {
		return false, true
	}
	c.mu.Lock()
	if c.rec.Parent == nil {
		c.mu.Unlock()
		return false, true
	}
	turnOpen := c.rec.TurnOpen
	bg := c.bgTasks
	replyID := c.rec.ReplyID
	holderID := c.rec.HolderID
	replaying := c.replaying
	c.mu.Unlock()

	if !excludeTurn && turnOpen {
		return true, true
	}
	if bg > 0 || c.realOwnedExec() {
		return true, true
	}
	if replyID != "" {
		if real, _ := c.childActivity(ParentRef{Kind: ParentConversation, ReplyID: replyID}); real {
			return true, true
		}
	}
	return false, c.activityInventoryKnown(holderID, replaying)
}

// settleActivityIfWaitsInactive folds the open segment into ActiveMs when a
// pre-settlement sample proved every wait source inactive. It runs inside the
// same record write that clears the own turn, so an ordinary (nonterminal)
// settlement never fragments a wait segment that is still running.
func settleActivityIfWaitsInactive(rec *Record, now int64, waitsActive, waitsKnown bool) {
	if rec.TurnOpen || waitsActive || !waitsKnown {
		return
	}
	settleActivitySegment(rec, now)
}

// reconcileActivityUnion drives the persisted segment toward the sampled
// four-way predicate and reports whether a transition was applied. It
// persists through update, so a deferred record owner (harness switch)
// keeps the transition in memory and marks the record dirty instead of
// writing early. A closed conversation force-settles any segment a terminal
// path left open; ordinary callers reach that state only as a safety net.
func (c *conv) reconcileActivityUnion() bool {
	active, known := c.sampleActivityUnion(false)
	return c.reconcileActivityUnionSampled(activitySample{active: active, known: known})
}

func (c *conv) reconcileActivityUnionSampled(s activitySample) bool {
	if c == nil {
		return false
	}
	c.mu.Lock()
	if c.rec.Parent == nil {
		c.mu.Unlock()
		return false
	}
	closed := c.closed
	segment := c.rec.ActivityStartedAt
	c.mu.Unlock()

	if closed {
		if segment == 0 {
			return false
		}
	} else {
		if !s.active && !s.known {
			// Inventory incomplete: neither open from a guess nor settle
			// a persisted segment before the sources are actually known.
			// The completing signal (startup load, holder scan/replay,
			// exec bind) re-runs refreshHolding, which reconciles then.
			return false
		}
		if s.active && segment != 0 || !s.active && segment == 0 {
			// Already in the sampled state: no transition, no record write.
			return false
		}
	}
	now := c.activityNow()
	apply := func(rec *Record) bool {
		if closed {
			if rec.ActivityStartedAt == 0 {
				return false
			}
			settleActivitySegment(rec, now)
			return true
		}
		if s.active {
			if rec.Parent != nil && rec.ActivityStartedAt == 0 && rec.ClosedAt == "" {
				openActivitySegment(rec, now)
				return true
			}
			return false
		}
		// Re-checked under the write lock: a turn that opened after the
		// sample owns the segment and must not be settled under it.
		if rec.ActivityStartedAt != 0 && !rec.TurnOpen {
			settleActivitySegment(rec, now)
			return true
		}
		return false
	}
	if c.r == nil {
		// Literal test conversations have no store to persist through;
		// update would panic in the write. The in-memory record is the
		// whole state to drive.
		c.mu.Lock()
		applied := apply(&c.rec)
		c.mu.Unlock()
		return applied
	}
	applied := false
	_ = c.update(func(rec *Record) {
		applied = apply(rec)
	})
	return applied
}
