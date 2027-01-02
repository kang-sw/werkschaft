package wswhiteboard

import (
	"fmt"
	"html/template"
	"slices"
	"strconv"
	"strings"
	"time"
)

// foldStubMax caps the rendered members of one stub, and so of one expansion.
const foldStubMax = RangeLimitMax

// TopicRangeStubs reads like TopicRange, but limit caps logical units: a fold
// run of up to foldStubMax members is one unit, rendered as a stub without
// its members. A page ends before the unit after the limit-th one, so a run is
// cut only by the member cap or by rangeScanBudget.
func (b *BoardDB) TopicRangeStubs(topic string, cursor, limit int, before bool) (*TopicRangeRows, uint64, []int, error) {
	return b.topicRange(topic, cursor, limit, before, true)
}

// TopicFoldRange reads the members of one stub, both ends included. Nil rows
// without an error mean the pair does not name one fold run of this topic: an
// end is missing or not rendered, another row or a run boundary lies between
// them, or the span exceeds foldStubMax members or rangeScanBudget raw rows.
// Entry numbers are allocated board-wide, so the span is never judged by them.
func (b *BoardDB) TopicFoldRange(topic string, first, last int) (*TopicRangeRows, uint64, []int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	gen, held := uint64(b.generation), b.heldIDsLocked()
	if b.closed {
		return nil, gen, held, fmt.Errorf("whiteboard board DB is closed")
	}
	summary := b.display.Topics[topic]
	if summary == nil || first < 1 || last < first {
		return nil, gen, held, nil
	}
	// The indexed count refuses an oversized span before decoding any row.
	count, err := b.countTopicRangeLocked(topic, first-1, last+1)
	if err != nil || count == 0 || count > rangeScanBudget {
		return nil, gen, held, err
	}
	entries, err := b.topicEntryRangeLocked(topic, first-1, last+1, rangeScanBudget, false)
	if err != nil || len(entries) == 0 {
		return nil, gen, held, err
	}
	if folderNumber(entries[0].ID, "e") != first || folderNumber(entries[len(entries)-1].ID, "e") != last {
		return nil, gen, held, nil
	}
	facts, err := b.historyFactsLocked(summary, entries)
	if err != nil {
		return nil, gen, held, err
	}
	meta := boardMetadata(b.state)
	walk := newFoldWalk(1, false, topicItems(meta.Items, topic))
	hidden := pairedReplies(facts.Stream)
	var members []string
	for _, e := range entries {
		if !renderableEntry(e) || hidden[e.ID] {
			continue
		}
		if !foldEligible(EntryView{Entry: e}) || !walk.add(e, facts) {
			return nil, gen, held, nil
		}
		members = append(members, e.ID)
	}
	if len(members) == 0 || members[0] != entries[0].ID || members[len(members)-1] != entries[len(entries)-1].ID {
		return nil, gen, held, nil
	}
	older, err := b.countTopicRangeLocked(topic, 0, first)
	if err != nil {
		return nil, gen, held, err
	}
	doc := TopicDoc{Name: topic}
	if d := folderDoc(&meta, topic); d != nil {
		doc = *d
	}
	p := newDisplayProjection(meta, nil, b.display.References, b.generationLookupLocked(), slices.Clone(held), foldStubMax, nil)
	b.attachPanelPriorLookupsLocked(p)
	p.topics = []displayTopic{{Metadata: doc, Entries: entries, Facts: selectTopicFacts(facts, entries)}}
	return &TopicRangeRows{FirstSeq: &first, LastSeq: &last, Remaining: older, projection: p, name: topic, members: members}, gen, held, nil
}

func topicItems(items []Item, topic string) map[int]Item {
	out := map[int]Item{}
	for _, item := range items {
		if item.Topic == topic {
			out[item.ID] = item
		}
	}
	return out
}

func topicItemsByName(items []Item) map[string]map[int]Item {
	out := map[string]map[int]Item{}
	for _, item := range items {
		byID := out[item.Topic]
		if byID == nil {
			byID = map[int]Item{}
			out[item.Topic] = byID
		}
		byID[item.ID] = item
	}
	return out
}

// foldWalk groups rendered entries into logical units in the request
// direction. It joins neighbours exactly where assembleTimeline and
// appendTimelineRow do: both are foldable, on the same side of a gap edge, and
// the newer one shows no owner-input header.
type foldWalk struct {
	limit         int
	before        bool
	items         map[int]Item
	units, joined int
	open, anchor  bool // open: the current unit is a fold that can still grow
	start         string
	starts        map[string]bool // the oldest member of every fold unit
}

func newFoldWalk(limit int, before bool, items map[int]Item) *foldWalk {
	return &foldWalk{limit: limit, before: before, items: items, starts: map[string]bool{}}
}

// add takes the next rendered entry. False means it begins a unit past the
// limit and was not taken.
func (w *foldWalk) add(e Entry, facts topicFacts) bool {
	fold, anchor := foldEligible(EntryView{Entry: e}), facts.Timeline.Anchors[e.ID]
	header := fold && len(visibleInputs(e, facts.Inputs[e.Seq], facts.Timeline, w.items, time.UTC)) > 0
	if w.open && fold && anchor == w.anchor && (w.before || !header) {
		w.joined++
		if w.before {
			delete(w.starts, w.start)
			w.start = e.ID
			w.starts[e.ID] = true
		}
	} else {
		if w.units == w.limit {
			return false
		}
		w.units++
		w.joined, w.open, w.anchor = 1, fold, anchor
		if fold {
			w.start = e.ID
			w.starts[e.ID] = true
		}
	}
	// A header stays above the oldest member, so nothing older can join it.
	if w.joined == foldStubMax || w.before && header {
		w.open = false
	}
	return true
}

// full reports that no later entry can join the page.
func (w *foldWalk) full() bool { return w.units == w.limit && !w.open }

// stubFoldRows turns every fold row into stub rows that begin at starts. Owner
// inputs stay on the row holding the run's oldest member.
func stubFoldRows(rows []timelineRow, starts map[string]bool) []timelineRow {
	var out []timelineRow
	for _, row := range rows {
		if len(row.Members) == 0 {
			out = append(out, row)
			continue
		}
		systems, from := row.Page.Runs[0].Systems, 0
		for to := 1; to <= len(systems); to++ {
			if to < len(systems) && !starts[systems[to].ID] {
				continue
			}
			part := timelineRow{Key: systems[from].ID, From: systems[from].Clock, To: systems[to-1].Clock, Stub: true,
				Page:    EntryPage{Count: to - from, Runs: []EntryRun{{Systems: systems[from:to:to]}}},
				Members: row.Members[from:to:to]}
			if from == 0 {
				part.Inputs = row.Inputs
			}
			out = append(out, part)
			from = to
		}
	}
	return out
}

// foldMembersHTML renders an expansion: the eager fold's own children, with no
// row, details or owner-input wrapper. It refuses a view that does not hold
// exactly the validated members.
func (p *pageData) foldMembersHTML(t TopicView, members []string) (template.HTML, error) {
	var rows []timelineRow
	for _, part := range t.Timeline {
		rows = append(rows, part.Rows...)
	}
	if len(rows) != 1 || len(rows[0].Members) != len(members) ||
		!slices.EqualFunc(rows[0].Page.Runs[0].Systems, members, func(e EntryView, id string) bool { return e.ID == id }) {
		return "", fmt.Errorf("whiteboard fold %s..%s changed while rendering", members[0], members[len(members)-1])
	}
	return p.nodeTemplate("children-fold", p.TimelineOf(rows[0]).FoldRow())
}

// StubFirst and StubLast are the stub's end entry IDs; StubTo is the last
// member's clock.
func (r rowData) StubFirst() string { return r.Systems[0].ID }
func (r rowData) StubLast() string  { return r.Systems[len(r.Systems)-1].ID }
func (r rowData) StubTo() string    { return r.Systems[len(r.Systems)-1].Clock }

// StubEntries lists the member entry IDs in order, space separated.
func (r rowData) StubEntries() string {
	ids := make([]string, len(r.Systems))
	for i, e := range r.Systems {
		ids[i] = e.ID
	}
	return strings.Join(ids, " ")
}

// StubItems lists the item-N anchors the members own once rendered.
func (r rowData) StubItems() string {
	var ids []string
	for _, member := range r.Members {
		for _, id := range member.settledAnchors() {
			ids = append(ids, "item-"+strconv.Itoa(id))
		}
	}
	return strings.Join(ids, " ")
}

// StubRoutes gives the client what an exact partial cut needs, one token per
// StubEntries ID: <unix ms>@<UTC offset minutes>[l][:<item>[,<item>...]].
// l marks a log; the items are the member's StubItems. An undated member has 0
// in place of the time and offset.
func (r rowData) StubRoutes() string {
	var out strings.Builder
	for i, e := range r.Systems {
		if i > 0 {
			out.WriteByte(' ')
		}
		if shown, err := time.Parse("2006-01-02 15:04", e.Stamp); err == nil && e.Ms > 0 {
			fmt.Fprintf(&out, "%d@%d", e.Ms, shown.Unix()/60-e.Ms/60000)
		} else {
			out.WriteByte('0')
		}
		if e.IsLog() {
			out.WriteByte('l')
		}
		if i >= len(r.Members) {
			continue
		}
		for n, id := range r.Members[i].settledAnchors() {
			out.WriteByte(":,"[min(n, 1)])
			out.WriteString(strconv.Itoa(id))
		}
	}
	return out.String()
}

// settledAnchors lists the items whose item-N anchor this row renders: those
// it asked that are settled. An open ask's anchor belongs to its card.
func (r timelineRow) settledAnchors() []int {
	if !r.Ask {
		return nil
	}
	asked := r.Created
	if len(asked) == 0 {
		asked = []timelineRow{r}
	}
	var out []int
	for _, ask := range asked {
		if ask.Item != nil && ask.Item.Status != StatusOpen {
			out = append(out, ask.Item.ID)
		}
	}
	return out
}
