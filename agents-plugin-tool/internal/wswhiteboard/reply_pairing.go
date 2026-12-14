package wswhiteboard

import (
	"fmt"
)

// finishReplyPairings runs after the command loop, so forward selectors
// and earlier replies both pin the final version written in this batch. Only
// emitted reply IDs participate: failed commands and historical dangling replies
// never acquire pairing metadata as a side effect of a later Apply.
func finishReplyPairings(work *State, out *Outcome) {
	finishReplyPairingsWithOwned(work, out, nil)
}

// finishReplyPairingsWithOwned is finishReplyPairings given the batch's
// starting topics (the applied state's, before renames): a topic whose Entries
// start at none of their backings was reallocated by this batch's appends (CoW
// slices are capacity clipped), so its fresh reply is patched in place without
// re-copying the whole topic. A nil origins (unknown provenance) detaches
// every patched topic; an empty starting board passes a non-nil empty slice.
func finishReplyPairingsWithOwned(work *State, out *Outcome, origins []TopicDoc) {
	replies := map[string]int{}
	for i, effect := range out.Effects {
		if effect.Kind == "log" && effect.Role == EntryRoleReply && effect.ForPanel != "" {
			replies[effect.EntryID] = i
		}
	}
	if len(replies) == 0 {
		return
	}
	type target struct{ panel, entry, topic string }
	type binding struct{ topic, name string }
	latest := map[string]target{}
	names := map[binding]string{}
	for _, doc := range work.Topics {
		for _, entry := range doc.Entries {
			if entry.Kind != EntryPanel || entry.PanelID == "" {
				continue
			}
			latest[entry.PanelID] = target{entry.PanelID, entry.ID, doc.Name}
			if entry.PanelName != "" {
				names[binding{doc.Name, entry.PanelName}] = entry.PanelID
			}
		}
	}
	var originHeads map[*Entry]bool
	detached := func(doc *TopicDoc) bool {
		if originHeads == nil && origins != nil {
			originHeads = originEntryHeads(origins)
		}
		return entriesDetachedFrom(doc, originHeads)
	}
	for i := range work.Topics {
		doc := &work.Topics[i]
		copied := false
		for j, entry := range doc.Entries {
			effectIndex, added := replies[entry.ID]
			if !added || !entry.IsReply() {
				continue
			}
			selector := entry.ForPanel
			panel := selector
			if !panelIDPattern.MatchString(selector) {
				panel = names[binding{doc.Name, selector}]
			}
			resolved, found := latest[panel]
			if !found {
				out.Warnings = append(out.Warnings, fmt.Sprintf("reply %s (topic %q): panel selector %q unresolved at batch end; reply committed without pairing", entry.ID, doc.Name, selector))
				continue
			}
			// Command snapshots and CoW clones share entry backing arrays. Replace
			// a still-shared slice once before patching values.
			if !copied {
				if !detached(doc) {
					doc.MutableEntries()
				}
				copied = true
			}
			doc.Entries[j].ForPanel, doc.Entries[j].ForEntry = resolved.panel, resolved.entry
			effect := &out.Effects[effectIndex]
			effect.ForPanel, effect.ForEntry = resolved.panel, resolved.entry
			if resolved.topic != doc.Name {
				out.Warnings = append(out.Warnings, fmt.Sprintf("reply %s: panel %s belongs to topic %q; pairing is topic-local to %q", entry.ID, resolved.panel, resolved.topic, doc.Name))
			}
		}
	}
}

// originEntryHeads indexes the first element of every starting topic's
// Entries backing.
func originEntryHeads(origins []TopicDoc) map[*Entry]bool {
	heads := make(map[*Entry]bool, len(origins))
	for i := range origins {
		if len(origins[i].Entries) > 0 {
			heads[&origins[i].Entries[0]] = true
		}
	}
	return heads
}

// entriesDetachedFrom reports whether doc's non-empty Entries provably start
// at no starting topic's backing. CoW slices are capacity clipped, so an
// append in this batch reallocated them. False for a nil index (unknown
// provenance).
func entriesDetachedFrom(doc *TopicDoc, originHeads map[*Entry]bool) bool {
	if originHeads == nil || len(doc.Entries) == 0 {
		return false
	}
	return !originHeads[&doc.Entries[0]]
}
