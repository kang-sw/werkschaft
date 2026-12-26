package wsagent

// ActivityStartedAt (epoch ms, 0 = no open segment) bounds one segment of the
// overlap-free union of a hosted child's own turn, waits on resident child
// subagents, owned running exec jobs, and harness background tasks.
// Record.ActiveMs grows only in settleActivitySegment, once per segment.
// TurnStartedAt stays turn-only and is never set for an idle wait; grace
// timers, queued mail/reports/steers and compaction-resume holding of the
// child itself are not union sources (see holdingGenuine for the
// parent-side view of a child).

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

func settleActivitySegment(rec *Record, now int64) {
	if rec.Parent == nil || rec.ActivityStartedAt == 0 {
		return
	}
	rec.ActiveMs += max(now-rec.ActivityStartedAt, 0)
	rec.ActivityStartedAt = 0
}

// clearActiveTurn ends the own-turn identity without settling: a legacy turn
// start is promoted into the segment first, an open segment is kept.
func clearActiveTurn(rec *Record) {
	rec.CodexPromptSeq = 0
	rec.CodexWorkerTurn = nil
	if rec.Parent == nil || !rec.TurnOpen || rec.TurnStartedAt == 0 {
		return
	}
	if rec.ActivityStartedAt == 0 {
		rec.ActivityStartedAt = rec.TurnStartedAt
	}
	rec.TurnStartedAt = 0
}

// finishActiveTurn is terminal settlement: clear the turn, settle once.
func finishActiveTurn(rec *Record, now int64) {
	clearActiveTurn(rec)
	settleActivitySegment(rec, now)
}

// realOwnedExec counts only genuinely observed jobs. ownsLiveExec's
// pre-BindExecJobs sentinel (1 for every conversation) is not work and must
// never open a segment, its own or an ancestor's.
func (c *conv) realOwnedExec() bool {
	id := c.id
	if id == "" {
		id = c.rec.ReplyID
	}
	return c.r.observedExecLive(id) > 0
}

// activityInventoryKnown reports whether an inactive sample may settle:
// exec inventory bound, startup records installed, holder scan done for
// holder-backed records, and no replay in flight. An active sample is never
// gated by it.
func (c *conv) activityInventoryKnown(holderID string, replaying bool) bool {
	if c.r != nil && c.r.exec.deferred.Load() && !c.r.exec.bound.Load() {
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

// waitsInactive is the single settlement decision sampled before a
// nonterminal turn clear: true only when no wait source is active and the
// inventory is fully known, so settling cannot lose a still-running wait.
func (c *conv) waitsInactive() bool {
	if c == nil {
		return true
	}
	c.mu.Lock()
	if c.rec.Parent == nil {
		c.mu.Unlock()
		return true
	}
	bg := c.bgTasks
	replyID := c.rec.ReplyID
	holderID := c.rec.HolderID
	replaying := c.replaying
	c.mu.Unlock()

	if bg > 0 || c.realOwnedExec() {
		return false
	}
	if replyID != "" {
		if real, _, _ := c.childActivity(ParentRef{Kind: ParentConversation, ReplyID: replyID}); real {
			return false
		}
	}
	return c.activityInventoryKnown(holderID, replaying)
}

func settleActivityIfWaitsInactive(rec *Record, now int64, waitsInactive bool) {
	if rec.TurnOpen || !waitsInactive {
		return
	}
	settleActivitySegment(rec, now)
}

// reconcileActivityUnion drives the segment toward a sampled predicate and
// reports whether a transition was applied. Unknown inventory neither opens
// nor settles; a closed conversation force-settles any leftover segment.
func (c *conv) reconcileActivityUnion(active, known bool) bool {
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
		if !active && !known {
			return false
		}
		if active == (segment != 0) {
			return false
		}
	}
	now := c.r.now().UnixMilli()
	applied := false
	_ = c.update(func(rec *Record) {
		if closed {
			if rec.ActivityStartedAt != 0 {
				settleActivitySegment(rec, now)
				applied = true
			}
			return
		}
		if active {
			if rec.Parent != nil && rec.ActivityStartedAt == 0 && rec.ClosedAt == "" {
				openActivitySegment(rec, now)
				applied = true
			}
			return
		}
		// A turn opened after the sample owns the segment; never settle under it.
		if rec.ActivityStartedAt != 0 && !rec.TurnOpen {
			settleActivitySegment(rec, now)
			applied = true
		}
	})
	return applied
}
