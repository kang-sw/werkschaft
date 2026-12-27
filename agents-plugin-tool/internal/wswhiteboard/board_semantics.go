package wswhiteboard

import (
	"strconv"
	"strings"
)

func topicSemantics(t TopicView) TopicProjection {
	p := TopicProjection{Name: t.Name, Label: t.Label, Closed: t.Closed, UpdatedAt: t.UpdatedAt,
		Nodes: map[string]NodeProjection{}, Entries: map[string]EntryProjection{}, Items: map[string]ItemProjection{}, Pairings: map[string]ReplyPairFact{},
		EntriesOrder: []string{}, ItemsOrder: []string{}, SettledItems: []HistoryItemProjection{},
		Relations: TopicRelations{Agents: []KeyedChip{}, Tickets: []KeyedChip{}, Topics: []KeyedChip{}, Deps: []KeyedChip{}},
		Counts:    TopicCounts{Open: t.UnheldAskCount(), Held: t.HeldAskCount(), Ack: t.UnheldAckCount()}}
	if t.State != nil {
		p.State, p.Owner = t.State.Value, t.State.Owner
		if run := t.State.Run; run != nil {
			p.Owner = run.Owner
			p.Eta = &TopicEtaState{Minutes: run.ETAMinutes, StartedAt: run.StartedAt, DueAt: run.DeadlineAt}
		}
	}
	if t.Closed {
		p.State = "closed"
	}
	for _, a := range t.Agents {
		p.Relations.Agents = append(p.Relations.Agents, KeyedChip{Key: a.ReplyID, Label: a.Label, Status: a.Status})
	}
	for _, a := range t.Tickets {
		p.Relations.Tickets = append(p.Relations.Tickets, KeyedChip{Key: a.Stem, Label: a.Name, Status: a.Status})
	}
	for _, a := range t.RelatedTopics {
		p.Relations.Topics = append(p.Relations.Topics, KeyedChip{Key: a.Topic, Label: a.Label, Status: a.Role, Anchor: a.Anchor()})
	}
	var waiting []string
	for _, a := range t.Dependencies {
		p.Relations.Deps = append(p.Relations.Deps, KeyedChip{Key: a.Token, Label: a.Label, Status: a.Status, Anchor: a.Anchor})
		if !a.Resolved {
			waiting = append(waiting, a.Token)
		}
	}
	p.WaitingOn = strings.Join(waiting, ",")
	seen := map[int]bool{}
	for _, list := range [][]ItemView{t.Expanded, t.Collapsed, t.Checks} {
		for _, item := range list {
			if !seen[item.ID] && (item.Status == StatusAnswered || item.Status == StatusAssumed || item.Status == StatusCommented) {
				p.Counts.Answered++
				seen[item.ID] = true
			}
		}
	}
	return p
}

// recordNodeFacts records a node's projection facts after its children; mark
// is len(EntriesOrder) before those children recorded theirs.
func (p *pageData) recordNodeFacts(key, name string, data any, mark int) {
	t := &p.projection.topic
	switch d := data.(type) {
	case entryData:
		e := d.EntryView
		fact := EntryProjection{Node: key, Kind: e.Kind, Panel: e.PanelID, Historical: e.Historical, Current: e.Current}
		if e.ItemID > 0 {
			fact.Item = "item-" + strconv.Itoa(e.ItemID)
		}
		t.EntriesOrder = append(t.EntriesOrder, e.ID)
		t.Entries[e.ID] = fact
		if e.PanelID != "" && !e.Historical {
			panel := fact
			panel.Parent = e.ID
			t.Entries[e.PanelID] = panel
		}
		if e.PairedReply != nil {
			r := e.PairedReply
			t.Pairings[r.ID] = ReplyPairFact{Reply: r.ID, Panel: e.PanelID, PanelEntry: e.ID, Anchor: r.ID}
			t.Entries[r.ID] = EntryProjection{Node: key, Kind: r.Kind, Parent: e.ID}
		} else if e.IsReply() && e.ReplyEntry != "" {
			t.Pairings[e.ID] = ReplyPairFact{Reply: e.ID, Panel: e.ReplyPanel, PanelEntry: e.ReplyEntry, Anchor: e.ID}
		}
		if e.Item != nil && e.Item.Status != StatusOpen {
			p.projection.recordSettled(key, *e.Item)
			t.recordLockedCheck(key, *e.Item)
		}
	case timelineData:
		if name == "timelineask" || name == "answer" {
			id := d.Event().ID
			if id == "" || d.Key == "" {
				id = key
			}
			t.EntriesOrder = append(t.EntriesOrder, id)
			t.Entries[id] = EntryProjection{Node: key, Kind: EntrySystem, Item: "item-" + strconv.Itoa(d.Item.ID)}
			if d.Item.Status != StatusOpen {
				p.projection.recordSettled(key, *d.Item)
				t.recordLockedCheck(key, *d.Item)
			}
		}
	case rowData:
		if name == "fold" {
			// Replace the children with their visible fold-run identity. A
			// member ask row can record several ask articles for one event,
			// so trim by what the children recorded, not by len(Systems).
			if mark > len(t.EntriesOrder) {
				mark = len(t.EntriesOrder)
			}
			for _, id := range t.EntriesOrder[mark:] {
				fact := t.Entries[id]
				fact.Fold = key
				t.Entries[id] = fact
			}
			t.EntriesOrder = append(t.EntriesOrder[:mark], key)
			t.Entries[key] = EntryProjection{Node: key, Kind: "system"}
		}
	case itemData:
		t.ItemsOrder = append(t.ItemsOrder, key)
		t.Items[key] = ItemProjection{Node: key, Class: d.Class, Status: d.Status, Held: d.Held, Entry: d.AskEntry}
	case gapData:
		if p.LazyHistory {
			if t.LazyHistory == nil {
				t.LazyHistory = &LazyHistoryMeta{}
			}
			t.LazyHistory.Gaps++
			t.LazyHistory.Hidden += d.Count
			t.LazyHistory.More = true
		}
	}
}

func (b *projectionBuilder) recordSettled(node string, item ItemView) {
	t := &b.topic
	id := "item-" + strconv.Itoa(item.ID)
	fact := HistoryItemProjection{ID: id, Node: node, Status: item.Status, Class: item.Class}
	if i, ok := b.settled[id]; ok {
		// An ask and its answer can both show the settled item. Keep the
		// final visible placement rather than duplicating semantic identity.
		t.SettledItems[i] = fact
		return
	}
	if b.settled == nil {
		b.settled = map[string]int{}
	}
	b.settled[id] = len(t.SettledItems)
	t.SettledItems = append(t.SettledItems, fact)
}

func (t *TopicProjection) recordLockedCheck(node string, item ItemView) {
	if item.Class != ClassCheck || (item.Status != StatusAnswered && item.Status != StatusAssumed && item.Status != StatusCommented) {
		return
	}
	id := "item-" + strconv.Itoa(item.ID)
	if _, ok := t.Items[id]; !ok {
		t.ItemsOrder = append(t.ItemsOrder, id)
	}
	t.Items[id] = ItemProjection{Node: node, Class: item.Class, Status: item.Status, Held: item.Held}
}
