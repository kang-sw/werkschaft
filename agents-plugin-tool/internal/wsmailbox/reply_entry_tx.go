package wsmailbox

import (
	"maps"
	"time"
)

// EditReplyEntry edits one private entry under Store.Update's lock. Missing
// or expired entries start at zero. Use the publication clock for now, also
// for any ReplyPeer calls inside edit; queue edits in this Tx protect entries
// from expiry. The callback must not retain the entry after Update returns.
func (tx *Tx) EditReplyEntry(id string, now time.Time, edit func(*ReplyEntry)) {
	tx.stageReplyExpiry(now)
	entry, ok := tx.replyEntry(id)
	if !ok || replyEntryExpired(entry, len(tx.replyQueueView()[id]), now) {
		entry = ReplyEntry{}
	}
	entry.Contacts = maps.Clone(entry.Contacts)
	tx.setReplyEntry(id, &entry)
	edit(&entry)
	// Reply may have adopted the overlay inside edit. Write through the
	// current view so edits after adoption are kept as well.
	tx.setReplyEntry(id, &entry)
}

// ReplyPeer returns scalar metadata only (Contacts is always nil). It checks
// this ID's expiry against the current staged queues even when the global
// expiry bound is not due, staging deletion rather than changing live state.
func (tx *Tx) ReplyPeer(id string, now time.Time) (ReplyEntry, bool) {
	entry, ok := tx.replyEntry(id)
	if ok && replyEntryExpired(entry, len(tx.replyQueueView()[id]), now) {
		tx.setReplyEntry(id, nil)
		return ReplyEntry{}, false
	}
	entry.Contacts = nil
	return entry, ok
}

func (tx *Tx) replyEntry(id string) (ReplyEntry, bool) {
	if tx.reply != nil {
		entry, ok := tx.reply.Entries[id]
		return entry, ok
	}
	if entry, ok := tx.replyEntries[id]; ok {
		if entry == nil {
			return ReplyEntry{}, false
		}
		return *entry, true
	}
	entry, ok := tx.in.st.Reply.Entries[id]
	return entry, ok
}

func (tx *Tx) setReplyEntry(id string, entry *ReplyEntry) {
	if tx.reply != nil {
		if entry == nil {
			delete(tx.reply.Entries, id)
		} else {
			if tx.reply.Entries == nil {
				tx.reply.Entries = map[string]ReplyEntry{}
			}
			tx.reply.Entries[id] = *entry
		}
		return
	}
	if tx.replyEntries == nil {
		tx.replyEntries = map[string]*ReplyEntry{}
	}
	tx.replyEntries[id] = entry
}

// replyQueueView reads the effective queues without staging a copy for an
// entry-only transaction. Once queues are staged, replacements (nil included)
// take precedence over the committed queues.
func (tx *Tx) replyQueueView() map[string][]Envelope {
	if tx.reply != nil {
		return tx.reply.Queues
	}
	if tx.replyQueuesStaged {
		return tx.replyQueues
	}
	return tx.in.st.Reply.Queues
}

// diffReplyEntries compares presence and values only for targeted keys.
func (tx *Tx) diffReplyEntries() map[string]*ReplyEntry {
	var entries map[string]*ReplyEntry
	for id, entry := range tx.replyEntries {
		before, present := tx.in.st.Reply.Entries[id]
		if entry == nil && !present || entry != nil && present && entryEqual(before, *entry) {
			continue
		}
		if entries == nil {
			entries = map[string]*ReplyEntry{}
		}
		entries[id] = entry
	}
	return entries
}

// diffFullReply also covers arbitrary generic entry/queue replacements after
// a due scan, including restorations that produce no delta. The expiry fold
// rides the existing full diff rather than adding another registry sweep.
func (tx *Tx) diffFullReply() *replyDelta {
	if !tx.replyExpiryStaged {
		return diffReply(tx.in.st.Reply, *tx.reply)
	}
	expiry := state{replyExpiryBound: tx.replyExpiryBound, replyExpiryValid: true}
	d := diffReplyWithExpiry(tx.in.st.Reply, *tx.reply, &expiry)
	tx.replyExpiryBound = expiry.replyExpiryBound
	tx.replyExpiryInvalid = !expiry.replyExpiryValid
	return d
}

func (tx *Tx) clearReplyEdits() {
	tx.replyEntries = nil
	tx.replyExpiryBound = time.Time{}
	tx.replyExpiryStaged = false
	tx.replyExpiryInvalid = false
	tx.replyExpiryQueues = nil
}
