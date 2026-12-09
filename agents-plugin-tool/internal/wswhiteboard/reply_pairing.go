package wswhiteboard

import (
	"fmt"
	"slices"
)

// finishReplyPairings runs after the command loop, so forward selectors
// and earlier replies both pin the final version written in this batch. Only
// emitted reply IDs participate: failed commands and historical dangling replies
// never acquire pairing metadata as a side effect of a later Apply.
func finishReplyPairings(work *State, out *Outcome) {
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
			// Command snapshots share entry backing arrays. Replace the slice once
			// before patching values, even though work already owns a private clone.
			if !copied {
				doc.Entries = slices.Clone(doc.Entries)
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
