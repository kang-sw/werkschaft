// user_message_pre_router.go keeps a hosted lead's opt-in pre-router mode and
// its independent live revision. The mode is independent of whiteboard-only.
package wsagent

import "net/http"

// userMessagePreRouterCapable reports whether rec is a top-level interactive
// lead that may own the pre-router mode.
func (r *Runner) userMessagePreRouterCapable(rec Record) bool {
	return rec.topLevelInteractiveLead() && !r.isChildRecord(rec)
}

// userMessagePreRouterActive reports whether rec may route input right now.
// Check the disabled flag first so the common off path skips child lookup.
func (r *Runner) userMessagePreRouterActive(rec Record) bool {
	return rec.UserMessagePreRouter && r.userMessagePreRouterCapable(rec)
}

// bumpUserMessagePreRouterRevLocked advances c.userMessagePreRouterRev
// monotonically. Caller holds c.mu (or owns c before its loop starts).
func (c *conv) bumpUserMessagePreRouterRevLocked() int64 {
	c.userMessagePreRouterRev = bumpLiveModeRevLocked(c, c.userMessagePreRouterRev)
	return c.userMessagePreRouterRev
}

// commitUserMessagePreRouter persists next before mutating
// c.rec.UserMessagePreRouter and bumping c.userMessagePreRouterRev so a
// persistence failure leaves memory, revision, and disk consistent and a
// retry re-attempts persistence.
func (c *conv) commitUserMessagePreRouter(next bool) (int64, error) {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	c.mu.Lock()
	candidate := c.rec
	candidate.UserMessagePreRouter = next
	c.mu.Unlock()
	if !c.deferRecordPersist {
		if err := c.writeRecord(candidate); err != nil {
			return 0, err
		}
	}
	c.mu.Lock()
	c.rec.UserMessagePreRouter = next
	rev := c.bumpUserMessagePreRouterRevLocked()
	c.syncStateLocked()
	c.mu.Unlock()
	if c.deferRecordPersist {
		c.recordDirty = true
	} else {
		c.recordDirty = false
	}
	return rev, nil
}

// setUserMessagePreRouterOp handles an explicit dashboard toggle of the
// pre-router mode for a top-level interactive hosted lead session, returning
// the session's current monotonic pre-router revision.
func (c *conv) setUserMessagePreRouterOp(next bool) (int64, error) {
	rec := c.record()
	if !c.r.userMessagePreRouterCapable(rec) {
		return 0, &requestError{status: http.StatusForbidden, msg: "user_message_pre_router requires a top-level lead"}
	}
	changed := next != rec.UserMessagePreRouter
	var rev int64
	if changed {
		var err error
		if rev, err = c.commitUserMessagePreRouter(next); err != nil {
			return 0, err
		}
	} else {
		c.mu.Lock()
		rev = c.userMessagePreRouterRev
		c.mu.Unlock()
	}
	if changed {
		c.changed(false)
		if next {
			// Committed OFF->ON only: fire-and-forget prewarm. It never
			// blocks the toggle and its errors stay silent.
			c.r.arrangeRouterWarm(c)
		}
	}
	return rev, nil
}
