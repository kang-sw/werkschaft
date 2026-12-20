package wsagent

import "time"

// This file owns the single persisted union-segment accumulator for a hosted
// child's cumulative active time. Record.ActiveMs only ever grows by one
// settled segment at a time: ActivityStartedAt (epoch ms, 0 when no segment
// is open) marks the start of the current overlap-free union of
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

// openActivitySegment starts the union segment at the turn start when the
// segment is opened by an own turn, else at now. It is a no-op for leads
// (Parent == nil) and when a segment is already open, which is what keeps
// overlapping sources from ever starting a second concurrent segment.
func openActivitySegment(rec *Record, now int64) {
	if rec.Parent == nil || rec.ActivityStartedAt != 0 {
		return
	}
	if rec.TurnStartedAt != 0 {
		rec.ActivityStartedAt = rec.TurnStartedAt
		return
	}
	rec.ActivityStartedAt = now
}

// settleActivitySegment folds the open segment into ActiveMs exactly once.
// It is a no-op when no segment is open, on leads, or when the clock has not
// advanced past the segment start.
func settleActivitySegment(rec *Record, now int64) {
	if rec.Parent == nil || rec.ActivityStartedAt == 0 {
		return
	}
	rec.ActiveMs += max(now-rec.ActivityStartedAt, 0)
	rec.ActivityStartedAt = 0
}

func (c *conv) activityNow() int64 {
	if c.r != nil {
		return c.r.now().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// realOwnedExec reports a genuinely observed owned exec job. It must not use
// ownsLiveExec: before BindExecJobs on a runner that expects jobs, execLive
// returns a sentinel 1 for every conversation, and that sentinel is not real
// work and must never open a segment.
func (c *conv) realOwnedExec() bool {
	if c.r == nil {
		return false
	}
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

// sampleActivityUnion evaluates the four-way active predicate for a hosted
// child. Child subagents are sampled through hasActiveResidentChild outside
// c.mu (it takes r.mu and each child's own lock); cheap sources short-circuit
// before that scan. known is false only when no source is active but the
// exec inventory is still pending, in which case callers must leave any
// persisted segment untouched. excludeTurn evaluates only the wait sources,
// for settlement decisions taken while the own turn is about to close.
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
	c.mu.Unlock()

	if !excludeTurn && turnOpen {
		return true, true
	}
	if bg > 0 {
		return true, true
	}
	if c.realOwnedExec() {
		return true, true
	}
	if c.r != nil && replyID != "" &&
		c.hasActiveResidentChild(ParentRef{Kind: ParentConversation, ReplyID: replyID}) {
		return true, true
	}
	if c.execInventoryPending() {
		return false, false
	}
	return false, true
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
		if c.r == nil {
			// Literal test conversations have no store to persist through.
			c.mu.Lock()
			settleActivitySegment(&c.rec, c.activityNow())
			c.mu.Unlock()
			return true
		}
		applied := false
		_ = c.update(func(rec *Record) {
			if rec.ActivityStartedAt != 0 {
				settleActivitySegment(rec, c.activityNow())
				applied = true
			}
		})
		return applied
	}

	active, known := c.sampleActivityUnion(false)
	if !active && !known {
		// Exec inventory pending: neither open from the sentinel nor settle
		// a persisted segment before BindExecJobs reports. The inventory
		// signal re-runs refreshHolding, which reconciles then.
		return false
	}
	if active && segment != 0 || !active && segment == 0 {
		// Already in the sampled state: no transition, no record write.
		return false
	}
	now := c.activityNow()
	if c.r == nil {
		c.mu.Lock()
		applied := false
		if active {
			if c.rec.ActivityStartedAt == 0 {
				openActivitySegment(&c.rec, now)
				applied = true
			}
		} else if c.rec.ActivityStartedAt != 0 && !c.rec.TurnOpen {
			settleActivitySegment(&c.rec, now)
			applied = true
		}
		c.mu.Unlock()
		return applied
	}
	applied := false
	_ = c.update(func(rec *Record) {
		if active {
			if rec.Parent != nil && rec.ActivityStartedAt == 0 && rec.ClosedAt == "" {
				openActivitySegment(rec, now)
				applied = true
			}
			return
		}
		// Re-checked under the write lock: a turn that opened after the
		// sample owns the segment and must not be settled under it.
		if rec.ActivityStartedAt != 0 && !rec.TurnOpen {
			settleActivitySegment(rec, now)
			applied = true
		}
	})
	return applied
}
