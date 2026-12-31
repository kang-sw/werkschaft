package wsmailbox

import (
	"maps"
	"time"
)

// reply_expiry.go: bounded reply-entry reap — ReapReplyEntries' rule,
// callable periodically on the daemon-held instance in memory only.
// state.replyExpiryBound is a conservative earliest expiry among
// empty-queue entries (see memstore.go for the valid/zero encoding):
// initialized by the first scan, only lowered by committed deltas, so
// not-due reaps skip the scan. The entries map is cloned only when an
// entry actually expires; the previous map is never mutated.

// ReapReply applies reply-entry expiry (30-day ReplyRetention, malformed
// timestamps expire, queued entries are protected) to this store's
// daemon-held instance, in memory only: it appends no ring record and
// opens no ring. When this process holds no persistent instance for the
// store it is a no-op. Revision bumps match the rotation-time reap.
func (s Store) ReapReply(now time.Time) error {
	if s.err != nil {
		return s.err
	}
	registryMu.Lock()
	in := registry[s.ringDir]
	registryMu.Unlock()
	if in == nil {
		return nil
	}
	in.mu.Lock()
	defer in.mu.Unlock()
	if in.closed {
		return nil
	}
	in.st.reapReply(now)
	return nil
}

// reapReply deletes expired empty-queue entries (ReapReplyEntries' rule),
// skipping the scan entirely while the expiry bound says nothing can be
// due. The caller holds the instance lock (or owns the state, in tests).
func (st *state) reapReply(now time.Time) {
	if !st.replyExpiryMayBeDue(now) {
		return
	}
	var reaped []string
	var scan replyExpiryScan
	for id, entry := range st.Reply.Entries {
		if scan.expired(entry, len(st.Reply.Queues[id]), now) {
			reaped = append(reaped, id)
		}
	}
	st.replyExpiryBound = scan.bound // zero when no candidate remains
	st.replyExpiryValid = true
	if len(reaped) == 0 {
		return
	}
	entries := maps.Clone(st.Reply.Entries)
	for _, id := range reaped {
		delete(entries, id)
	}
	st.Reply.Entries = entries
	st.revs.bumpReplyReap(reaped)
}

// replyExpiryScan shares the reap predicate and conservative bound between
// the in-memory reaper and transaction staging, without cloning Contacts.
type replyExpiryScan struct {
	bound        time.Time
	hasCandidate bool
}

func (scan *replyExpiryScan) expired(entry ReplyEntry, queueLen int, now time.Time) bool {
	if queueLen > 0 {
		return false
	}
	expiry, malformed := replyEntryExpiry(entry)
	if malformed || now.After(expiry) {
		return true
	}
	if !scan.hasCandidate || expiry.Before(scan.bound) {
		scan.bound, scan.hasCandidate = expiry, true
	}
	return false
}

// stageReplyExpiry scans only when the existing bound (or a bound already
// scanned by this Tx) may be due. Direct entry checks remain independent of
// this gate, since a staged claim can empty a previously protected queue.
func (tx *Tx) stageReplyExpiry(now time.Time) {
	bound := &tx.in.st
	if tx.replyExpiryStaged {
		bound = &state{replyExpiryValid: true, replyExpiryBound: tx.replyExpiryBound}
	}
	if !bound.replyExpiryMayBeDue(now) {
		return
	}
	queues := tx.replyQueueView()
	tx.replyExpiryQueues = nil
	var scan replyExpiryScan
	visit := func(id string, entry ReplyEntry) {
		if len(queues[id]) > 0 && len(tx.in.st.Reply.Queues[id]) == 0 {
			tx.replyExpiryQueues = append(tx.replyExpiryQueues, id)
		}
		if scan.expired(entry, len(queues[id]), now) {
			tx.setReplyEntry(id, nil)
		}
	}
	if tx.reply != nil {
		for id, entry := range tx.reply.Entries {
			visit(id, entry)
		}
	} else {
		for id := range tx.in.st.Reply.Entries {
			if entry, ok := tx.replyEntry(id); ok {
				visit(id, entry)
			}
		}
		for id, entry := range tx.replyEntries {
			if _, committed := tx.in.st.Reply.Entries[id]; !committed && entry != nil {
				visit(id, *entry)
			}
		}
	}
	tx.replyExpiryBound = scan.bound
	tx.replyExpiryStaged = true
}

// installReplyExpiry runs only after a successful callback and append (or a
// successful no-record transaction), before apply folds in final deltas and
// rotation may compute a fresher bound. Fold even unchanged staged keys:
// an entry or queue may have temporarily hidden a candidate during the scan
// and then returned to its committed value, producing no delta to lower it.
func (tx *Tx) installReplyExpiry() {
	if !tx.replyExpiryStaged {
		return
	}
	st := &tx.in.st
	st.replyExpiryBound, st.replyExpiryValid = tx.replyExpiryBound, !tx.replyExpiryInvalid
	queues := tx.replyQueueView()
	if tx.reply != nil {
		// diffFullReply already folded every generic entry during its diff.
		return
	}
	lower := func(id string) {
		if entry, ok := tx.replyEntry(id); ok {
			st.lowerReplyExpiryEntry(entry, len(queues[id]))
		}
	}
	for id := range tx.replyEntries {
		lower(id)
	}
	for _, id := range tx.replyExpiryQueues {
		lower(id)
	}
}

// replyExpiryMayBeDue reports whether a scan could find an expired
// entry at now: unknown/invalidated always scans; valid+zero never;
// otherwise only strictly after the bound (expiry is strict).
func (st *state) replyExpiryMayBeDue(now time.Time) bool {
	if !st.replyExpiryValid {
		return true
	}
	return !st.replyExpiryBound.IsZero() && now.After(st.replyExpiryBound)
}

// lowerReplyExpiryForDelta lowers the bound for entries/queues a
// committed delta changed. No-op until the first scan initializes the
// bound; never raises it (a stale-early bound costs one rescan).
func (st *state) lowerReplyExpiryForDelta(d *replyDelta) {
	if d == nil || !st.replyExpiryValid {
		return
	}
	for id := range d.Entries {
		st.lowerReplyExpiry(id)
	}
	for id := range d.Queues {
		st.lowerReplyExpiry(id)
	}
}

// lowerReplyExpiry folds id's expiry into the bound when its queue is
// now empty. A malformed stamp invalidates the bound (zero it), forcing
// a recomputing scan at the next reap.
func (st *state) lowerReplyExpiry(id string) {
	entry, ok := st.Reply.Entries[id]
	if ok {
		st.lowerReplyExpiryEntry(entry, len(st.Reply.Queues[id]))
	}
}

func (st *state) lowerReplyExpiryEntry(entry ReplyEntry, queueLen int) {
	if queueLen > 0 || !st.replyExpiryValid {
		return
	}
	expiry, malformed := replyEntryExpiry(entry)
	if malformed {
		st.replyExpiryBound = time.Time{}
		st.replyExpiryValid = false
		return
	}
	if st.replyExpiryBound.IsZero() || expiry.Before(st.replyExpiryBound) {
		st.replyExpiryBound = expiry
	}
}

// replyEntryExpiry is the first instant strictly after which entry expires
// on age alone; malformed reports a LastSeen replyEntryExpired treats as
// already expired.
func replyEntryExpiry(entry ReplyEntry) (expiry time.Time, malformed bool) {
	last, err := time.Parse(time.RFC3339, entry.LastSeen)
	if err != nil {
		return time.Time{}, true
	}
	return last.Add(ReplyRetention), false
}
