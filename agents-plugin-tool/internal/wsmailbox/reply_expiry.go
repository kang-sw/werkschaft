package wsmailbox

import (
	"maps"
	"time"
)

// reply_expiry.go is the bounded reply-entry reap: the same expiry rule
// ReapReplyEntries applies at ring rotation, callable periodically on the
// daemon-held instance without cloning the registry or opening the ring.
//
// Performance rule 9: a periodic reap must not rescan every entry on every
// tick. state carries a conservative bound
// (see memstore.go): the earliest instant at which an empty-queue entry
// could become reapable. The bound is initialized by the first scan, only
// ever lowered afterwards (changed entries and emptied queues, including
// the sparse updateReplyQueues path), and recomputed by a scan that finds
// nothing due. Reaping itself is a read-only pre-scan: the entries map is
// cloned only when at least one entry actually expired, and the previous
// map is never mutated, so snapshots already handed out stay intact.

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
	var (
		reaped       []string
		bound        time.Time
		hasCandidate bool
	)
	for id, entry := range st.Reply.Entries {
		queueLen := len(st.Reply.Queues[id])
		if replyEntryExpired(entry, queueLen, now) {
			reaped = append(reaped, id)
			continue
		}
		if queueLen == 0 {
			// A remaining empty-queue entry: its expiry instant is the
			// next candidate. (Malformed empty-queue entries were
			// reaped above, so no due candidate remains here.)
			if expiry, malformed := replyEntryExpiry(entry); !malformed && (!hasCandidate || expiry.Before(bound)) {
				bound, hasCandidate = expiry, true
			}
		}
	}
	st.replyExpiryBoundSet = true
	st.replyExpiryBoundNone = !hasCandidate
	st.replyExpiryBound = bound
	st.replyExpiryDue = false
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

// replyExpiryMayBeDue reports whether a reap scan could find an expired
// entry at now. An unset bound (freshly loaded state) always scans once to
// initialize it; a set bound scans only strictly after the earliest
// candidate expiry (expiry is strict: exactly at the bound nothing is due).
func (st *state) replyExpiryMayBeDue(now time.Time) bool {
	if !st.replyExpiryBoundSet {
		return true
	}
	if st.replyExpiryDue {
		return true
	}
	if st.replyExpiryBoundNone {
		return false
	}
	return now.After(st.replyExpiryBound)
}

// lowerReplyExpiryForDelta lowers the expiry bound for the entries and
// queues a committed delta changed. It is a no-op until the bound is
// initialized (the first reap scan computes it from the whole registry),
// and it never raises the bound: a refreshed LastSeen may leave the bound
// stale-early, which only costs one recomputing scan at the old bound.
func (st *state) lowerReplyExpiryForDelta(d *replyDelta) {
	if d == nil || !st.replyExpiryBoundSet {
		return
	}
	for id := range d.Entries {
		st.lowerReplyExpiry(id)
	}
	for id := range d.Queues {
		st.lowerReplyExpiry(id)
	}
}

// lowerReplyExpiry folds id's current expiry candidate into the bound when
// id now has an empty queue. Queued entries contribute nothing until their
// queue empties, which is itself a queue delta that lowers the bound then.
func (st *state) lowerReplyExpiry(id string) {
	entry, ok := st.Reply.Entries[id]
	if !ok || len(st.Reply.Queues[id]) > 0 {
		return
	}
	wasNone := st.replyExpiryBoundNone
	st.replyExpiryBoundNone = false
	expiry, malformed := replyEntryExpiry(entry)
	if malformed {
		st.replyExpiryDue = true
		return
	}
	if !st.replyExpiryDue && (wasNone || expiry.Before(st.replyExpiryBound)) {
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
