package wswhiteboard

import (
	"fmt"
	"html/template"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdevassets"
)

// rangeScanBudget bounds raw rows decoded per request, hidden rows included.
// The client separately bounds the requests one fill or click may make.
const rangeScanBudget = 4 * RangeLimitMax

// TopicRangeRows owns a raw-entry span accumulated up to the requested
// renderable limit or rangeScanBudget raw rows per request. Its bounds cover
// stored rows, including hidden presentation records. Remaining counts raw
// stored entries beyond that span in the request direction, not rendered rows.
type TopicRangeRows struct {
	FirstSeq, LastSeq *int
	Remaining         int
	projection        *BoardDisplayProjection
	name              string
	atStart           bool
	starts            map[string]bool // TopicRangeStubs: the oldest member of each stub
	members           []string        // TopicFoldRange: the validated member IDs
}

func (r *TopicRangeRows) Metadata() *State { return r.projection.Metadata() }

// TopicRange first reads limit raw rows, accumulating further pages only when
// hidden entries leave fewer than limit renderable entries. Each request stops
// at that renderable limit, exhaustion, or rangeScanBudget raw rows decoded,
// plus indexed point lookups needed by rendering. before selects newest rows
// below cursor; otherwise it selects oldest rows above cursor. It never loads
// full history.
func (b *BoardDB) TopicRange(topic string, cursor, limit int, before bool) (*TopicRangeRows, uint64, []int, error) {
	return b.topicRange(topic, cursor, limit, before, false)
}

func (b *BoardDB) topicRange(topic string, cursor, limit int, before, stubs bool) (*TopicRangeRows, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	limit = ClampDisplayLimit(limit)
	meta := boardMetadata(b.state)
	p := newDisplayProjection(meta, nil, b.display.References, b.generationLookupLocked(), slices.Clone(held), limit, nil)
	p.priorLookup = b.generationPanelPriorLookupLocked()
	out := &TopicRangeRows{projection: p, name: topic}
	summary := b.display.Topics[topic]
	if summary == nil || before && cursor == 0 {
		return out, gen, held, nil
	}
	after, upper := cursor, 0
	if before {
		after, upper = 0, cursor
	}
	var entries []Entry
	var facts topicFacts
	pageLimit, scanned, renderable := limit, 0, 0
	var walk *foldWalk
	if stubs {
		walk = newFoldWalk(limit, before, topicItems(meta.Items, topic))
		out.starts = walk.starts
	}
	for {
		page, err := b.topicEntryRangeLocked(topic, after, upper, pageLimit, before)
		if err != nil {
			return nil, gen, held, err
		}
		if len(page) == 0 {
			break
		}
		pageFacts, err := b.rangeFactsLocked(summary, page)
		if err != nil {
			return nil, gen, held, err
		}
		hidden := pairedReplies(pageFacts.Stream)
		rawCount, filled := len(page), false
		scanned += rawCount
		// Walk in the request direction; retain only through the limit-th
		// renderable entry, even if its raw page extends farther. A stub page
		// retains everything before the unit after its limit-th one.
		for i := 0; i < rawCount; i++ {
			index := i
			if before {
				index = rawCount - 1 - i
			}
			if !renderableEntry(page[index]) || hidden[page[index].ID] {
				continue
			}
			taken := true
			if walk != nil {
				taken = walk.add(page[index], pageFacts)
				filled = !taken || walk.full()
			} else {
				renderable++
				filled = renderable == limit
			}
			if !filled {
				continue
			}
			switch {
			case before && taken:
				page = page[index:]
			case before:
				page = page[index+1:]
			case taken:
				page = page[:index+1]
			default:
				page = page[:index]
			}
			break
		}
		// Reuse the bounded facts read for rendering; suppression must not
		// double the number of fact rows decoded on ordinary range requests.
		if len(entries) == 0 {
			facts = pageFacts
		} else {
			mergeHistoryFacts(&facts, pageFacts)
		}
		if before {
			entries = append(page, entries...)
		} else {
			entries = append(entries, page...)
		}
		if filled || rawCount < pageLimit || scanned == rangeScanBudget {
			break
		}
		if before {
			upper = folderNumber(page[0].ID, "e")
		} else {
			after = folderNumber(page[len(page)-1].ID, "e")
		}
		pageLimit = min(RangeLimitMax, rangeScanBudget-scanned)
	}
	if len(entries) == 0 {
		return out, gen, held, nil
	}
	first, last := folderNumber(entries[0].ID, "e"), folderNumber(entries[len(entries)-1].ID, "e")
	out.FirstSeq, out.LastSeq = &first, &last
	// Both counts use indexed SQL aggregates (no entry JSON decoding), or
	// binary searches against the resident topic on fully loaded boards.
	older, err := b.countTopicRangeLocked(topic, 0, first)
	if err != nil {
		return nil, gen, held, err
	}
	out.atStart = older == 0
	out.Remaining = older
	if !before {
		out.Remaining, err = b.countTopicRangeLocked(topic, last, 0)
	}
	if err != nil {
		return nil, gen, held, err
	}
	doc := TopicDoc{Name: topic}
	if d := folderDoc(&meta, topic); d != nil {
		doc = *d
	}
	facts = selectTopicFacts(facts, entries)
	p.topics = []displayTopic{{Metadata: doc, Entries: entries, Facts: facts}}
	return out, gen, held, nil
}

func (b *BoardDB) countTopicRangeLocked(topic string, after, before int) (int, error) {
	if b.full {
		if doc := folderDoc(b.state, topic); doc != nil {
			lo, hi := memoryEntryBounds(doc.Entries, after, before)
			return hi - lo, nil
		}
		return 0, nil
	}
	dir, ok := b.topicDirs[topic]
	if !ok {
		return 0, nil
	}
	bounds, args := topicEntryBounds(dir, after, before)
	var n int
	err := b.db.QueryRow("SELECT COUNT(*) FROM entries e"+bounds, args...).Scan(&n)
	return n, err
}

// rangeView builds only the requested topic. Complete facts number panels,
// locate input headers and item transitions without folding the entry ledger.
func (r *TopicRangeRows) rangeView(in ViewInput) (View, TopicView) {
	p := r.projection
	view := View{Layout: LayoutFull, ReplyID: in.ReplyID, Seq: p.board.Seq,
		Stored: map[int]bool{}, StoredPanels: map[string]bool{},
		FileText: in.FileText, ImageSrc: in.ImageSrc, DocImageSrc: in.DocImageSrc,
		FileActions: in.FileActions, OutsideImage: in.OutsideImage, MockupSrc: in.MockupSrc}
	for _, item := range p.board.Items {
		view.Stored[item.ID] = true
	}
	for _, ref := range p.references {
		if ref.Kind == "p" {
			view.StoredPanels[ref.ID] = true
		}
	}
	if len(p.topics) == 0 {
		return view, TopicView{Name: r.name}
	}
	selected := p.topics[0]
	f, doc := selected.Facts, selected.Metadata
	doc.Entries = slices.Clone(selected.Entries)
	wanted := map[string]bool{}
	for _, e := range selected.Entries {
		wanted[e.ID] = true
	}
	// A selected panel may embed a reply or compare with a predecessor outside
	// the slice. Point-read those payloads without adding separately wanted rows.
	var ids []string
	for _, e := range selected.Entries {
		if reply := f.Stream.Embeds[e.ID]; reply != "" && !wanted[reply] {
			ids = append(ids, reply)
		}
		if e.Kind == EntryPanel && f.Stream.Panels[e.PanelID].Latest.ID == e.ID {
			prior := f.Stream.Versions[e.ID].Prior.ID
			if prior != "" && !wanted[prior] {
				ids = append(ids, prior)
			}
		}
	}
	if p.lookup != nil {
		for _, target := range p.lookup(ids) {
			if target.Topic == r.name {
				doc.Entries = append(doc.Entries, target.Entry)
			}
		}
	}
	slices.SortFunc(doc.Entries, func(a, b Entry) int { return folderNumber(a.ID, "e") - folderNumber(b.ID, "e") })
	refsProjection := *p
	refsProjection.topics = []displayTopic{{Metadata: selected.Metadata, Entries: doc.Entries, Facts: f}}
	view.References = refsProjection.projectedReferences(p.board, in)
	t := TopicView{Name: r.name, Closed: p.board.topicClosed(r.name)}
	var settled []ItemView
	for _, item := range p.board.Items {
		if item.Topic == r.name && item.Status != StatusOpen {
			settled = append(settled, itemView(item))
		}
	}
	t.PanelRecaps, t.Stream, t.Older = streamViewFacts(doc, t.Closed, in.Location, settled, f.Stream)
	// streamViewFacts already opened every latest panel version of an open
	// topic from the whole-history panel facts ((8291)), so a slice agrees
	// with the full view.
	filter := func(page EntryPage) EntryPage {
		out := EntryPage{}
		for _, e := range timelineEntries(page) {
			if e.Kind == "item" || !wanted[e.ID] {
				continue
			}
			out.Count++
			out.Runs = append(out.Runs, EntryRun{Entry: e})
		}
		return out
	}
	t.Stream = filter(t.Stream)
	for i := range t.Older {
		t.Older[i] = filter(t.Older[i])
	}
	held := map[int]bool{}
	for _, id := range p.held {
		held[id] = true
	}
	t.Timeline, _ = timelineViewFacts(t, p.board.Items, f.Inputs, in.Location, held, f.Timeline)
	if !r.atStart {
		for i := range t.Timeline {
			t.Timeline[i].Rows = slices.DeleteFunc(t.Timeline[i].Rows, func(row timelineRow) bool { return strings.HasPrefix(row.Key, "item-") })
		}
	}
	if r.starts != nil {
		for i := range t.Timeline {
			t.Timeline[i].Rows = stubFoldRows(t.Timeline[i].Rows, r.starts)
		}
	}
	return view, t
}

// RenderRangeRows uses the eager timelinerow template and renders only rows
// covered by the raw slice. System folds are page-local: a run crossing a page
// seam yields adjacent folds, whose entry bodies are byte-identical to eager
// history. The client merges those folds using js.wb.fold.count. Rows from
// TopicRangeStubs render folds as stubs, and rows from TopicFoldRange render
// only that fold's members.
func RenderRangeRows(rows *TopicRangeRows, in ViewInput, lang string) (template.HTML, error) {
	return RenderRangeRowsFor(wsdevassets.Current(), rows, in, lang)
}

// RenderRangeRowsFor uses the captured source for every asset in this render.
func RenderRangeRowsFor(snap *wsdevassets.Snapshot, rows *TopicRangeRows, in ViewInput, lang string) (template.HTML, error) {
	if rows == nil || rows.FirstSeq == nil {
		return "", nil
	}
	a, err := loadAssetsFor(snap)
	if err != nil {
		return "", err
	}
	view, t := rows.rangeView(in)
	view.Lang = lang
	p := pageDataBase(view, a)
	p.prepareTopic(t, a)
	if rows.members != nil {
		return p.foldMembersHTML(t, rows.members)
	}
	var out strings.Builder
	for _, part := range t.Timeline {
		for _, row := range part.Rows {
			if err := p.tmpl.ExecuteTemplate(&out, "timelinerow", p.TimelineOf(row)); err != nil {
				return "", err
			}
		}
	}
	return template.HTML(out.String()), nil
}
