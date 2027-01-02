package wswhiteboard

import (
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
)

// historyContext contains board-wide summary facts, never other topics' entries.
type historyContext struct {
	facts   map[string]topicFacts
	observe func(string)
}

// HistoryTopics projects only requested topics. Zero tail selects full topic
// history for eager rendering; positive tail is clamped to the display limit.
// Both modes preserve board-wide metadata without cloning the entry ledger.
func (b *BoardDB) HistoryTopics(names []string, tail int) (*BoardDisplayProjection, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.historyTopicsLocked(names, tail)
}

func (b *BoardDB) historyTopicsLocked(names []string, tail int) (*BoardDisplayProjection, uint64, []int, error) {
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	b.observe("history-topics-projection")
	meta := boardMetadata(b.state)
	context := &historyContext{facts: map[string]topicFacts{}, observe: b.opts.Observe}
	for name, summary := range b.display.Topics {
		context.facts[name] = summary.Facts
	}
	if tail != 0 {
		tail = ClampDisplayLimit(tail)
	}
	p := newDisplayProjection(meta, nil, b.display.References, b.generationLookupLocked(), slices.Clone(held), tail, b.display.ImagePaths)
	p.history = context
	var itemsByTopic map[string]map[int]Item
	if tail > 0 && len(names) > 1 {
		itemsByTopic = map[string]map[int]Item{}
		for _, item := range meta.Items {
			byID := itemsByTopic[item.Topic]
			if byID == nil {
				byID = map[int]Item{}
				itemsByTopic[item.Topic] = byID
			}
			byID[item.ID] = item
		}
	}
	seen := map[string]bool{}
	for _, name := range names {
		if seen[name] {
			continue
		}
		seen[name] = true
		summary := b.display.Topics[name]
		if summary == nil {
			continue
		}
		var entries []Entry
		var err error
		if tail == 0 {
			if b.full {
				if doc := folderDoc(b.state, name); doc != nil {
					entries = slices.Clone(doc.Entries)
				}
			} else if dir, ok := b.topicDirs[name]; ok {
				entries, err = b.queryEntriesLocked("topic-entries-read", boardEntrySelect+" WHERE e.topic_dir=? ORDER BY e.entry_seq", dir)
			}
		} else {
			entries, err = b.historyTailLocked(name, summary, tail)
		}
		if err != nil {
			return nil, gen, held, err
		}
		facts, err := b.historyFactsLocked(summary, entries)
		if err != nil {
			return nil, gen, held, err
		}
		if tail > 0 {
			entries, facts, err = b.historyPairsLocked(name, summary, entries, facts)
			if err != nil {
				return nil, gen, held, err
			}
			shells, err := b.tailShellsLocked(name, summary)
			if err != nil {
				return nil, gen, held, err
			}
			var items map[int]Item
			if itemsByTopic != nil {
				items = itemsByTopic[name]
			} else {
				items = topicItems(meta.Items, name)
			}
			facts.Timeline = retargetTimeline(facts.Timeline, shells, entries, tail, facts.Stream, facts.Inputs, items)
		}
		doc := TopicDoc{Name: name}
		if d := folderDoc(&meta, name); d != nil {
			doc = *d
		}
		p.topics = append(p.topics, displayTopic{doc, entries, facts})
	}
	return p, gen, held, nil
}

func (b *BoardDB) historyTailLocked(name string, summary *topicDisplaySummary, tail int) ([]Entry, error) {
	entries, err := b.topicEntryRangeLocked(name, 0, 0, tail, true)
	if err != nil {
		return nil, err
	}
	keep := map[string]bool{}
	for _, e := range entries {
		keep[e.ID] = true
	}
	var ids []string
	add := func(id string) {
		if id != "" && !keep[id] {
			keep[id] = true
			ids = append(ids, id)
		}
	}
	shells, err := b.tailShellsLocked(name, summary)
	if err != nil {
		return nil, err
	}
	if len(shells) > 0 {
		add(shells[len(shells)-1].ID)
	}
	f := summary.Facts
	add(f.Stream.LatestMessageEntry)
	if f.Head != nil {
		add(f.Head.ID)
	}
	if f.Stream.LatestAgent != nil {
		add(f.Stream.LatestAgent.ID)
	}
	for _, panel := range f.Stream.Panels {
		add(panel.Latest.ID)
		add(panel.Prior.ID)
	}
	for _, item := range b.state.Items {
		if item.Topic == name && item.Status == StatusOpen {
			add(f.Timeline.FirstAsk[item.ID])
			add(f.Timeline.Comments[item.ID].ID)
		}
	}
	for _, id := range ids {
		target, ok, err := b.lookupEntryLocked(id)
		if err != nil {
			return nil, err
		}
		if ok && target.Topic == name {
			entries = append(entries, target.Entry)
		}
	}
	slices.SortFunc(entries, func(a, c Entry) int { return folderNumber(a.ID, "e") - folderNumber(c.ID, "e") })
	return entries, nil
}

// TargetTopic uses one entry primary-key read or the summary's panel/item map.
func (b *BoardDB) TargetTopic(target string) (string, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.closed {
		return "", false, fmt.Errorf("whiteboard board DB is closed")
	}
	if strings.HasPrefix(target, "e") {
		entry, ok, err := b.lookupEntryLocked(target)
		return entry.Topic, ok, err
	}
	kind, id := "p", target
	if value, ok := strings.CutPrefix(target, "item-"); ok {
		kind, id = "q", value
	}
	ref, ok := b.display.References[referenceKey(kind, id)]
	if !ok || !ref.Resolved {
		return "", false, nil
	}
	name, err := hex.DecodeString(strings.TrimPrefix(ref.Topic, "topic-"))
	if err != nil {
		return "", false, err
	}
	return string(name), true, nil
}

func observeView(in ViewInput, stage string) {
	if in.Observe != nil {
		in.Observe(stage)
	}
}

// Full-topic legacy answers can exceed SQLite's variable limit. Each facts
// query remains bounded; only facts for the requested topic are accumulated.
func (b *BoardDB) historyFactsLocked(summary *topicDisplaySummary, entries []Entry) (topicFacts, error) {
	f, err := b.rangeFactsLocked(summary, entries[:min(len(entries), RangeLimitMax)])
	if err != nil {
		return f, err
	}
	for offset := RangeLimitMax; offset < len(entries); offset += RangeLimitMax {
		part, err := b.rangeFactsLocked(summary, entries[offset:min(offset+RangeLimitMax, len(entries))])
		if err != nil {
			return f, err
		}
		mergeHistoryFacts(&f, part)
	}
	return f, nil
}

// Complete the disjoint pair edges from selected per-entry facts. Only missing
// partners are point-read; boards without pairs retain their original read cost.
func (b *BoardDB) historyPairsLocked(name string, summary *topicDisplaySummary, entries []Entry, facts topicFacts) ([]Entry, topicFacts, error) {
	present := map[string]bool{}
	for _, e := range entries {
		present[e.ID] = true
	}
	keep := cloneMap(present)
	extendPairSelection(keep, facts.Stream)
	var partners []Entry
	for id := range keep {
		if present[id] {
			continue
		}
		target, ok, err := b.lookupEntryLocked(id)
		if err != nil {
			return nil, facts, err
		}
		if ok && target.Topic == name {
			partners = append(partners, target.Entry)
		}
	}
	if len(partners) > 0 {
		part, err := b.historyFactsLocked(summary, partners)
		if err != nil {
			return nil, facts, err
		}
		mergeHistoryFacts(&facts, part)
		entries = append(entries, partners...)
		slices.SortFunc(entries, func(a, c Entry) int { return folderNumber(a.ID, "e") - folderNumber(c.ID, "e") })
	}
	return entries, facts, nil
}

func mergeHistoryFacts(f *topicFacts, part topicFacts) {
	mergeReplyFacts(&f.Stream, part.Stream)
	for id, v := range part.Stream.Versions {
		f.Stream.Versions[id] = v
	}
	for id, v := range part.Timeline.CreatedAt {
		f.Timeline.CreatedAt[id] = v
	}
	for seq, v := range part.Timeline.FirstBatch {
		f.Timeline.FirstBatch[seq] = v
	}
	for seq, v := range part.Timeline.Changed {
		f.Timeline.Changed[seq] = v
	}
	for seq, v := range part.Inputs {
		f.Inputs[seq] = v
	}
}
