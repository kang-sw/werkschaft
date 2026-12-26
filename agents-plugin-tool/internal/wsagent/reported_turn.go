package wsagent

// reportedTurn names a turn whose terminal mail was admitted before its
// checkpoint. The parent can read that mail and finish while the write is
// still pending, so the turn must no longer count as work the parent waits
// for. It outlives failed checkpoint attempts, publishTurn clears it, and it
// is never persisted: the admission witness carries the fact across a restart.
type reportedTurn struct {
	key  string // the admission key, see childSettlementKey
	mark uint64 // the sends the turn covers
	// closed keeps the match after a close erased the turn's identity. Every
	// close samples it in the mu hold that marks the conversation closed.
	closed bool
}

// reportedMarkLocked returns the sends covered by the current turn's admitted
// result. A state left from another turn does not match. Caller holds c.mu.
func (c *conv) reportedMarkLocked() (mark uint64, ok bool) {
	rep := c.reported
	if rep.key == "" {
		return 0, false
	}
	if rep.closed {
		return rep.mark, true
	}
	// A durable turn keeps its identity while a restart has yet to reopen it.
	if rep.key != c.r.childSettlementKey(c.rec, rep.mark) && (c.rec.DurableTurn == nil || rep.key != c.r.childTurnKey(c.rec)) {
		return 0, false
	}
	return rep.mark, true
}

// markReported records that the running settlement attempt's mail is admitted
// under key. Mail that belongs to no running attempt (a late quota handoff)
// does not match and is ignored.
func (c *conv) markReported(key string) {
	if c == nil || c.r.awaitsCollectionDischarge(c.id) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if attempt := c.settling; attempt != nil && key == c.r.childSettlementKey(c.rec, attempt.mark) {
		c.reported = reportedTurn{key: key, mark: attempt.mark}
	}
}

// restoreReported derives the state from the admission witness when a record
// is loaded, before the parent can scan this child. A failed lookup leaves it
// unset, so the child holds its parent until it settles again.
func (c *conv) restoreReported() {
	rec := c.record()
	if rec.Parent == nil || rec.silent != nil || !rec.TurnOpen && rec.DurableTurn == nil ||
		c.r.opts.ChildMailStore == nil || c.r.awaitsCollectionDischarge(rec.ReplyID) {
		return
	}
	key := c.r.childTurnKey(rec)
	admitted, err := c.r.opts.ChildMailStore().HasAdmission(key)
	if err != nil {
		c.r.logf("agent %s: child mail admission: %v\n", rec.ReplyID, err)
		return
	}
	if admitted {
		c.mu.Lock()
		c.reported = reportedTurn{key: key, mark: rec.TurnMark}
		c.mu.Unlock()
	}
}

// awaitsCollectionDischarge reports a collection member whose own mail is not
// in the group. Quota routing can send it past the collecting parent, and only
// the checkpoint then discharges the member and releases its siblings' mail,
// which the parent cannot see yet.
func (r *Runner) awaitsCollectionDischarge(id string) bool {
	r.collectionMu.Lock()
	defer r.collectionMu.Unlock()
	m := r.collectionMembers[id]
	return m != nil && !m.mailed
}

// unreadMail reports mail waiting in this conversation's own mailbox without
// a pending signal. A reported child is excused before its wake arrives, so a
// turn ending in between must still wait for that mail. A failed peek does not
// hold: with no signal pending, nothing would release the parent again.
func (c *conv) unreadMail(root, key string) bool {
	peeker, ok := c.r.opts.Mail.(MailPeeker)
	if !ok {
		return false
	}
	senders, err := c.peekMail(peeker, root, key)
	return err == nil && len(senders) > 0
}
