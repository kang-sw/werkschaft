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
	var (
		reaped       []string
		bound        time.Time
		hasCandidate bool
	)
	for id, entry := range st.Reply.Entries {
		if len(st.Reply.Queues[id]) > 0 {
			continue
		}
		expiry, malformed := replyEntryExpiry(entry)
		if malformed || now.After(expiry) {
			reaped = append(reaped, id)
			continue
		}
		if !hasCandidate || expiry.Before(bound) {
			bound, hasCandidate = expiry, true
		}
	}
	st.replyExpiryBound = bound // zero when no candidate remains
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
	if !ok || len(st.Reply.Queues[id]) > 0 || !st.replyExpiryValid {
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
