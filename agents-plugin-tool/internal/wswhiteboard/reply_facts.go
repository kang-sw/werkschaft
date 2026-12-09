package wswhiteboard

// collectReplyPairFacts resolves only immutable in-memory history. Walking
// backwards makes a dangling selector bind the first matching future version,
// rather than today's newest version. Queries and display facts share this fold.
func collectReplyPairFacts(doc TopicDoc) (map[string]replyPairFact, map[string]string) {
	var replies map[string]replyPairFact
	var embeds map[string]string
	panels := map[string]Entry{}
	positions := map[string]int{}
	names, ids := map[string]Entry{}, map[string]Entry{}
	position := 0
	for _, e := range doc.Entries {
		if renderableEntry(e) {
			position++
			positions[e.ID] = position
		}
		if e.Kind == EntryPanel {
			panels[e.ID] = e
		}
	}
	for i := len(doc.Entries) - 1; i >= 0; i-- {
		e := doc.Entries[i]
		if e.Kind == EntryPanel {
			ids[e.PanelID] = e
			if e.PanelName != "" {
				names[e.PanelName] = e
			}
		}
		if !e.IsReply() || e.ForPanel == "" {
			continue
		}
		fact := replyPairFact{Panel: e.ForPanel, Entry: e.ForEntry}
		if fact.Entry == "" {
			target := names[e.ForPanel]
			if panelIDPattern.MatchString(e.ForPanel) {
				target = ids[e.ForPanel]
			}
			if target.ID != "" {
				fact.Panel, fact.Entry = target.PanelID, target.ID
			}
		}
		if replies == nil {
			replies = map[string]replyPairFact{}
		}
		replies[e.ID] = fact
	}
	// Cardinality is decided in durable write order, independently of the
	// direction used for forward binding. Cross-topic pins have no local row.
	for _, e := range doc.Entries {
		fact, ok := replies[e.ID]
		if !ok || fact.Entry == "" || embeds[fact.Entry] != "" {
			continue
		}
		panel, local := panels[fact.Entry]
		distance := positions[e.ID] - positions[panel.ID]
		adjacent := positions[e.ID] > 0 && positions[panel.ID] > 0 && (distance == 1 || distance == -1)
		if local && (e.Seq > 0 && e.Seq == panel.Seq || adjacent) {
			fact.Paired = true
			replies[e.ID] = fact
			if embeds == nil {
				embeds = map[string]string{}
			}
			embeds[fact.Entry] = e.ID
		}
	}
	return replies, embeds
}

// extendPairSelection keeps both payloads whenever either member is retained.
// Paired edges are disjoint: one reply pins one version, one version embeds
// one reply, so one pass is sufficient and never selects a cross-topic pin.
func extendPairSelection(selected map[string]bool, facts streamFacts) {
	for panel, reply := range facts.Embeds {
		if selected[panel] || selected[reply] {
			selected[panel], selected[reply] = true, true
		}
	}
	for reply, fact := range facts.Replies {
		if fact.Paired && (selected[reply] || selected[fact.Entry]) {
			selected[reply], selected[fact.Entry] = true, true
		}
	}
}

// The destination is a private per-read map; published summaries stay immutable.
func mergeReplyFacts(dst *streamFacts, src streamFacts) {
	for id, fact := range src.Replies {
		if dst.Replies == nil {
			dst.Replies = map[string]replyPairFact{}
		}
		dst.Replies[id] = fact
	}
	for id, reply := range src.Embeds {
		if dst.Embeds == nil {
			dst.Embeds = map[string]string{}
		}
		dst.Embeds[id] = reply
	}
}

// pairedReplies accepts either edge because range facts contain only selected
// entries. Embeds also identifies a point-read reply lacking its forward fact.
func pairedReplies(f streamFacts) map[string]bool {
	out := map[string]bool{}
	for id, fact := range f.Replies {
		if fact.Paired {
			out[id] = true
		}
	}
	for _, id := range f.Embeds {
		out[id] = true
	}
	return out
}
