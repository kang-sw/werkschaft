package wswhiteboard

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Display-only metadata never supplies item state or changes append ordering.
type inputHeader struct {
	InboxID string      `json:"inbox_id"`
	SentAt  int64       `json:"sent_at"`
	Excerpt string      `json:"excerpt"`
	ChipIDs []string    `json:"chip_ids"`
	Clock   string      `json:"-"`
	Stamp   string      `json:"-"`
	Chips   []inputChip `json:"-"`
}

// inputChip is one answered/asked item an owner message referenced, with the
// answer to show inline when the message carried no text of its own.
type inputChip struct{ ID, Answer string }

// timelineRow is one history row. A fold row (one 1-line run row, (8405))
// carries its events in Page.Runs[0].Systems, which give the run its
// system:<first entry> identity, counts and preview, and Members: the
// unfolded rows behind those events, in order, each still rendering its own
// ask, answer or entry template inside the fold.
type timelineRow struct {
	Key, From, To, Reasked, AnswerTarget string
	Page                                 EntryPage
	Item                                 *ItemView
	Created                              []timelineRow
	Members                              []timelineRow
	Ask, Answer, LatestAnswer            bool
	Stub                                 bool // a fold row whose members load on demand
	Clock, At                            string
	Ms                                   int64
	Stamp                                string
	Inputs                               []inputHeader
}

func (r timelineRow) Count() int { return max(1, r.Page.Count) }

type timelinePart struct {
	RangeTime     rangeTimeView
	Rows          []timelineRow
	Gap, Above    bool
	Count         int
	From, To      string
	After, Before int
}

// openAsk is one item still waiting on the owner. Its card stacks at the
// bottom of the topic, after the history; Entry names the history event
// that asked it (empty for an eventless converted item), where the card's
// jump lands.
type openAsk struct {
	Item                                     ItemView
	Entry, Clock, Reasked                    string
	At, Stamp                                string
	PreviousID, PreviousQuote, PreviousClock string
	Ms                                       int64
}

// askGroup is a run of consecutive open asks of one card kind (policy,
// check, or ack), so each run shares its kind's list frame.
type askGroup struct {
	Kind string
	Asks []openAsk
}

func askKind(item Item) string {
	switch {
	case inCheckList(item):
		return "check"
	case item.Class == ClassPolicy:
		return "policy"
	default:
		return "ack"
	}
}

// cloneTimelineParts deep-copies parts so no slice, map or pointer is shared
// with the source; nil and empty collections keep their nil-ness.
func cloneTimelineParts(parts []timelinePart) []timelinePart {
	if parts == nil {
		return nil
	}
	out := make([]timelinePart, len(parts))
	for i, p := range parts {
		p.Rows = cloneTimelineRows(p.Rows)
		out[i] = p
	}
	return out
}

func cloneTimelineRows(rows []timelineRow) []timelineRow {
	if rows == nil {
		return nil
	}
	out := make([]timelineRow, len(rows))
	for i, r := range rows {
		r.Page = cloneEntryPage(r.Page)
		r.Item = cloneItemViewPtr(r.Item)
		r.Created = cloneTimelineRows(r.Created)
		r.Members = cloneTimelineRows(r.Members)
		r.Inputs = cloneInputHeaders(r.Inputs)
		out[i] = r
	}
	return out
}

func cloneInputHeaders(in []inputHeader) []inputHeader {
	if in == nil {
		return nil
	}
	out := make([]inputHeader, len(in))
	for i, h := range in {
		h.ChipIDs = slices.Clone(h.ChipIDs)
		h.Chips = slices.Clone(h.Chips)
		out[i] = h
	}
	return out
}

func cloneEntryPage(p EntryPage) EntryPage {
	if p.Runs != nil {
		runs := make([]EntryRun, len(p.Runs))
		for i, r := range p.Runs {
			r.Entry = cloneEntryView(r.Entry)
			if r.Systems != nil {
				systems := make([]EntryView, len(r.Systems))
				for j := range r.Systems {
					systems[j] = cloneEntryView(r.Systems[j])
				}
				r.Systems = systems
			}
			runs[i] = r
		}
		p.Runs = runs
	}
	return p
}

func cloneEntryView(v EntryView) EntryView {
	v.Entry = cloneEntryExact(v.Entry)
	v.Diff = clonePanelDiff(v.Diff)
	if v.PairedReply != nil {
		pr := cloneEntryView(*v.PairedReply)
		v.PairedReply = &pr
	}
	v.Item = cloneItemViewPtr(v.Item)
	return v
}

// cloneEntryExact is Entry.clone that also keeps empty-but-present payloads
// non-nil, so a cloned view stays reflect.DeepEqual to its source.
func cloneEntryExact(e Entry) Entry {
	c := e.clone()
	keep := func(src json.RawMessage, dst *json.RawMessage) {
		if src != nil && *dst == nil {
			*dst = json.RawMessage{}
		}
	}
	keep(e.TopicState, &c.TopicState)
	keep(e.BoardNotice, &c.BoardNotice)
	keep(e.AgentEvent, &c.AgentEvent)
	keep(e.TopicRelation, &c.TopicRelation)
	keep(e.WaitingOn, &c.WaitingOn)
	keep(e.UnblockedReceipt, &c.UnblockedReceipt)
	keep(e.Inputs, &c.Inputs)
	if e.unknown != nil && c.unknown == nil {
		c.unknown = map[string]json.RawMessage{}
	}
	return c
}

func cloneItemView(iv ItemView) ItemView {
	iv.Options = slices.Clone(iv.Options)
	iv.Links = slices.Clone(iv.Links)
	if iv.AnswerClock != nil {
		c := *iv.AnswerClock
		iv.AnswerClock = &c
	}
	if iv.ReaskClock != nil {
		c := *iv.ReaskClock
		iv.ReaskClock = &c
	}
	return iv
}

func cloneItemViewPtr(p *ItemView) *ItemView {
	if p == nil {
		return nil
	}
	c := cloneItemView(*p)
	return &c
}

func cloneAskGroups(groups []askGroup) []askGroup {
	if groups == nil {
		return nil
	}
	out := make([]askGroup, len(groups))
	for i, g := range groups {
		if g.Asks != nil {
			asks := make([]openAsk, len(g.Asks))
			for j, a := range g.Asks {
				a.Item = cloneItemView(a.Item)
				asks[j] = a
			}
			g.Asks = asks
		}
		out[i] = g
	}
	return out
}

// estimateTimelineBytes approximates a cached view's residency: fixed
// per-node overheads plus the variable text and payload bytes it holds.
func estimateTimelineBytes(parts []timelinePart, asks []askGroup) int {
	n := 128
	for i := range parts {
		n += 128 + estimateRowsBytes(parts[i].Rows)
	}
	for _, g := range asks {
		n += 64
		for j := range g.Asks {
			a := &g.Asks[j]
			n += 256 + estimateItemBytes(&a.Item) + len(a.PreviousQuote) + len(a.Entry) + len(a.Reasked)
		}
	}
	return n
}

func estimateRowsBytes(rows []timelineRow) int {
	n := 0
	for i := range rows {
		r := &rows[i]
		n += 256 + len(r.Key) + estimateItemBytes(r.Item) + estimateRowsBytes(r.Created) + estimateRowsBytes(r.Members)
		for _, h := range r.Inputs {
			n += 128 + len(h.InboxID) + len(h.Excerpt)
			for _, id := range h.ChipIDs {
				n += 16 + len(id)
			}
			for _, c := range h.Chips {
				n += 32 + len(c.ID) + len(c.Answer)
			}
		}
		for _, run := range r.Page.Runs {
			n += estimateEntryViewBytes(&run.Entry)
			for j := range run.Systems {
				n += estimateEntryViewBytes(&run.Systems[j])
			}
		}
	}
	return n
}

func estimateEntryViewBytes(v *EntryView) int {
	e := &v.Entry
	// 1024B fixed covers the Entry and EntryView structs (VersionRefs
	// included) conservatively; every retained string below counts too.
	n := 1024 + len(e.ID) + len(e.Kind) + len(e.PanelID) + len(e.PanelName) + len(e.Recap) +
		len(e.Text) + len(e.Role) + len(e.About) + len(e.ForPanel) + len(e.ForEntry) +
		len(e.At) + len(e.InputsFloor) + len(e.TopicState) + len(e.BoardNotice) + len(e.AgentEvent) +
		len(e.TopicRelation) + len(e.WaitingOn) + len(e.UnblockedReceipt) + len(e.Inputs)
	if e.Mockup != nil {
		n += 64 + len(e.Mockup.Root) + len(e.Mockup.SHA256)
	}
	for key, raw := range e.unknown {
		n += 48 + len(key) + len(raw)
	}
	n += len(v.Clock) + len(v.Stamp) + len(v.Newest.ID) + len(v.Newest.Clock) + len(v.Newest.At) +
		len(v.Newest.Stamp) + len(v.Prior.ID) + len(v.Prior.Clock) + len(v.Prior.At) + len(v.Prior.Stamp) +
		len(v.BoundName) + len(v.ReplyPanel) + len(v.ReplyEntry)
	if v.Diff != nil {
		// Retained old text and the edits backing array both count.
		n += 96 + len(v.Diff.old) + 96*len(v.Diff.edits)
	}
	if v.PairedReply != nil {
		n += estimateEntryViewBytes(v.PairedReply)
	}
	return n + estimateItemBytes(v.Item)
}

func estimateItemBytes(iv *ItemView) int {
	if iv == nil {
		return 0
	}
	n := 384 + len(iv.Label) + len(iv.Class) + len(iv.Status) + len(iv.Title) + len(iv.RecLetter) +
		len(iv.Rationale) + len(iv.Answer) + len(iv.AnswerLetter) + len(iv.AnswerQuote) + len(iv.RecText) +
		len(iv.AnswerText) + len(iv.AnsweredAt) + len(iv.CommentReasked)
	for _, o := range iv.Options {
		n += 48 + len(o.Letter) + len(o.Text)
	}
	for _, l := range iv.Links {
		n += 16 + len(l)
	}
	for _, c := range [2]*clockView{iv.AnswerClock, iv.ReaskClock} {
		if c != nil {
			n += 64 + len(c.At) + len(c.Stamp) + len(c.Clock) + len(c.Class)
		}
	}
	return n
}

func boardInputs(st *State) map[int][]inputHeader {
	out := map[int][]inputHeader{}
	for _, doc := range st.Topics {
		for _, e := range doc.Entries {
			if e.Seq > 0 && len(e.Inputs) > 0 {
				var inputs []inputHeader
				if json.Unmarshal(e.Inputs, &inputs) == nil {
					out[e.Seq] = inputs
				}
			}
		}
	}
	return out
}

// timelineView projects a topic's history into live rows and inert gaps,
// and lists its open asks in creation order (eventless items first). Open
// asks render only as their ask-time line in the history; they never anchor
// the history or pull rows out of its folds.
func topicItemMap(topic string, items []Item) map[int]Item {
	count := 0
	for i := range items {
		if items[i].Topic == topic {
			count++
		}
	}
	if count == 0 {
		return nil
	}
	byID := make(map[int]Item, count)
	for i := range items {
		if items[i].Topic == topic {
			byID[items[i].ID] = items[i]
		}
	}
	return byID
}

func topicEntryCount(t TopicView) int {
	n := t.Stream.Count
	for i := range t.Older {
		n += t.Older[i].Count
	}
	return n
}

func timelineView(t TopicView, items []Item, inputs map[int][]inputHeader, loc *time.Location, held map[int]bool) ([]timelinePart, []askGroup) {
	if loc == nil {
		loc = time.Local
	}
	byID := topicItemMap(t.Name, items)
	all := make([]EntryView, 0, topicEntryCount(t))
	forEachTimelineEntry(t, func(e EntryView) {
		all = append(all, e)
	})
	facts := collectTimelineFacts(all, byID)
	doc := TopicDoc{Name: t.Name, Entries: make([]Entry, 0, len(all))}
	for i := range all {
		if all[i].Kind != "item" {
			doc.Entries = append(doc.Entries, all[i].Entry)
		}
	}
	facts.Anchors = liveAnchors(doc, collectStreamFacts(doc), facts, inputs, byID, DisplayTail)
	facts.Spans = timelineSpans(all, byID, facts)
	return timelineViewFacts(t, items, inputs, loc, held, facts)
}

func timelineViewFacts(t TopicView, items []Item, inputs map[int][]inputHeader, loc *time.Location, held map[int]bool, facts timelineFacts) ([]timelinePart, []askGroup) {
	if loc == nil {
		loc = time.Local
	}
	clock := func(at string) string { return displayClock(at, loc) }
	byID := topicItemMap(t.Name, items)
	firstAsk, lastAnswer, comments, createdAt := facts.FirstAsk, facts.LastAnswer, facts.Comments, facts.CreatedAt
	eventlessSettled := 0
	for i := range items {
		if items[i].Topic == t.Name && firstAsk[items[i].ID] == "" && items[i].Status != StatusOpen {
			eventlessSettled++
		}
	}
	var rows []timelineRow
	if capRows := topicEntryCount(t) + eventlessSettled; capRows > 0 {
		rows = make([]timelineRow, 0, capRows)
	}
	var asks []openAsk
	// Converted items deliberately have no synthetic add event or clock; an
	// open one has no ask-time line and shows only in the bottom stack.
	for _, item := range items {
		id := item.ID
		if item.Topic != t.Name || firstAsk[id] != "" {
			continue
		}
		iv := timedItemView(item, loc)
		if item.Status == StatusOpen && held[item.ID] {
			iv.Held = true
		}
		if item.Status == StatusOpen {
			asks = append(asks, openAsk{Item: iv, Reasked: clock(item.ReaskedAt)})
			continue
		}
		rows = append(rows, timelineRow{Key: "item-" + strconv.Itoa(id), Item: &iv, Ask: true, AnswerTarget: lastAnswer[id]})
	}
	forEachTimelineEntry(t, func(e EntryView) {
		// The unified stream already carries undated settled-item prefixes;
		// the head rows above hold them (open items stack at the bottom).
		if e.Kind == "item" {
			return
		}
		r := timelineRow{Key: e.ID, From: e.Clock, To: e.Clock, Page: EntryPage{Count: 1, Runs: []EntryRun{{Entry: e}}}}
		r.Inputs = visibleInputs(e.Entry, inputs[e.Seq], facts, byID, loc)
		for _, id := range createdAt[e.ID] {
			if firstAsk[id] == e.ID {
				iv := timedItemView(byID[id], loc)
				if iv.Status == StatusOpen && held[id] {
					iv.Held = true
				}
				r.Created = append(r.Created, timelineRow{Item: &iv, Ask: true, AnswerTarget: lastAnswer[id], Reasked: clock(byID[id].ReaskedAt)})
				if iv.Status == StatusOpen {
					asks = append(asks, openAsk{Item: iv, Entry: e.ID, Clock: e.Clock, At: e.At, Stamp: e.Stamp, Ms: e.Ms, Reasked: clock(byID[id].ReaskedAt)})
				}
			}
		}
		if len(r.Created) > 0 && e.ItemID == 0 {
			r.Ask = true
			r.Clock, r.At = e.Clock, e.At
		}
		if firstAsk[e.ItemID] == e.ID || e.OwnerAnswer() {
			if item, ok := byID[e.ItemID]; ok {
				iv := timedItemView(item, loc)
				if quote := e.CommentQuote(); quote != "" {
					iv.Status, iv.Answer, iv.AnswerQuote = StatusCommented, "", quote
					iv.AnswerLetter, iv.AnswerText = "", ""
					if item.Status == StatusOpen {
						iv.CommentReasked = clock(item.ReaskedAt)
					}
					for i := range iv.Options {
						iv.Options[i].Picked = false
					}
					r.Page.Runs[0].Entry.Item = &iv
				}
				r.Item, r.Ask, r.Answer = &iv, firstAsk[e.ItemID] == e.ID, e.OwnerAnswer()
				r.Clock, r.At, r.Reasked = e.Clock, e.At, clock(item.ReaskedAt)
				r.Ms, r.Stamp = e.Ms, e.Stamp
				r.AnswerTarget = lastAnswer[e.ItemID]
				if r.Answer {
					currentAnswer := e.ID == lastAnswer[e.ItemID] && (item.Answer != "" || item.Status == StatusCommented) && item.Status != StatusAssumed
					at := e.At
					if currentAnswer && item.AnsweredAt != "" {
						at = item.AnsweredAt
					}
					if e.AnswerSentAt > 0 {
						at = time.UnixMilli(e.AnswerSentAt).UTC().Format(time.RFC3339Nano)
					}
					r.Clock, r.At = clock(at), at
					r.Page.Runs[0].Entry.Clock, r.Page.Runs[0].Entry.At = r.Clock, at
					if displayAt, err := time.Parse(time.RFC3339Nano, at); err == nil {
						r.Page.Runs[0].Entry.Ms = displayAt.UnixMilli()
						r.Page.Runs[0].Entry.Stamp = displayAt.In(loc).Format("2006-01-02 15:04")
					}
					// Earlier answers use their immutable event text, never
					// the mutable latest answer/quote on the item.
					r.LatestAnswer = currentAnswer
				}
			}
		}
		// 1-line event folding ((7595)=a, (8401), (8405)): every log and
		// system event row, asks and owner answers included, becomes a member
		// of a fold row that joins its neighbours' fold (appendTimelineRow).
		// The owner-input headers stay on the outer row, above the fold.
		if foldEligible(e) {
			// The run's clock range uses the displayed clock (an owner
			// answer shows its send time), matching any range slice of it.
			member := r
			member.Inputs = nil
			shown := member.Page.Runs[0].Entry
			r = timelineRow{Key: r.Key, From: shown.Clock, To: shown.Clock, Inputs: r.Inputs,
				Page:    EntryPage{Count: 1, Runs: []EntryRun{{Systems: []EntryView{shown}}}},
				Members: []timelineRow{member}}
		}
		rows = append(rows, r)
	})
	out := assembleTimeline(rows, facts, clock, loc)
	var groups []askGroup
	for _, a := range asks {
		kind := askKind(byID[a.Item.ID])
		if len(groups) == 0 || groups[len(groups)-1].Kind != kind || kind == "policy" {
			groups = append(groups, askGroup{Kind: kind})
		}
		if e, ok := comments[a.Item.ID]; ok && a.Reasked != "" {
			a.PreviousID, a.PreviousQuote, a.PreviousClock = e.ID, e.Quote, clock(e.At)
		}
		g := &groups[len(groups)-1]
		g.Asks = append(g.Asks, a)
	}
	return out, groups
}

// visibleInputs lists the owner-input headers shown above e: those of its
// update, on that update's first row only. items holds the topic's items.
func visibleInputs(e Entry, inputs []inputHeader, facts timelineFacts, items map[int]Item, loc *time.Location) []inputHeader {
	if e.Seq <= 0 || facts.FirstBatch[e.Seq] != e.ID {
		return nil
	}
	var out []inputHeader
	for _, input := range inputs {
		h := input
		if !facts.Changed[e.Seq] {
			h.Excerpt = ""
		}
		h.ChipIDs = nil
		for _, id := range input.ChipIDs {
			n, _ := strconv.Atoi(id)
			if it, ok := items[n]; ok {
				h.ChipIDs = append(h.ChipIDs, id)
				c := inputChip{ID: id}
				if it.Status == StatusAnswered {
					c.Answer = strings.TrimSpace(it.Answer)
					if r := []rune(c.Answer); len(r) > 40 {
						c.Answer = string(r[:40]) + "…"
					}
				}
				h.Chips = append(h.Chips, c)
			}
		}
		if h.Excerpt != "" || len(h.ChipIDs) > 0 {
			if h.SentAt > 0 {
				sent := time.UnixMilli(h.SentAt).In(loc)
				h.Clock, h.Stamp = sent.Format("15:04"), sent.Format("2006-01-02 15:04")
			}
			out = append(out, h)
		}
	}
	return out
}

func forEachPageEntry(p EntryPage, fn func(EntryView)) {
	for i := range p.Runs {
		run := &p.Runs[i]
		if len(run.Systems) > 0 {
			for j := range run.Systems {
				fn(run.Systems[j])
			}
		} else {
			fn(run.Entry)
		}
	}
}

func forEachTimelineEntry(t TopicView, fn func(EntryView)) {
	for i := len(t.Older) - 1; i >= 0; i-- {
		forEachPageEntry(t.Older[i], fn)
	}
	forEachPageEntry(t.Stream, fn)
}

func timelineEntries(p EntryPage) []EntryView {
	var out []EntryView
	for _, run := range p.Runs {
		if len(run.Systems) > 0 {
			out = append(out, run.Systems...)
		} else {
			out = append(out, run.Entry)
		}
	}
	return out
}

// Template adapters keep the union of question, answer and entry rows private.
type timelineData struct {
	timelineRow
	Page *pageData
}

func (p *pageData) TimelineOf(r timelineRow) timelineData { return timelineData{r, p} }
func (r timelineData) EntryPage() entryPageData           { return r.Page.EntryPageOf(r.timelineRow.Page) }

// FoldRow is a fold row's details.system-run data (page-fold.tmpl node-fold).
func (r timelineData) FoldRow() rowData {
	return rowData{StreamRow: StreamRow{Systems: r.timelineRow.Page.Runs[0].Systems, Members: r.Members}, Page: r.Page, Stub: r.Stub}
}
func (r timelineData) ItemData() itemData {
	d := r.Page.ItemOf(*r.Item)
	if r.Event().ID == "" {
		d.History = &EntryView{}
	} else if r.Ask {
		d.AskClock, d.AskAt, d.AskReasked = r.Clock, r.At, r.Reasked
		d.AskMs, d.AskStamp = r.Ms, r.Stamp
	}
	switch {
	case r.Answer:
		if r.Key != "" {
			d.RationaleSurface = "answer:" + r.Key
		} else if id := r.Event().ID; id != "" {
			d.RationaleSurface = "answer:" + id
		} else {
			d.RationaleSurface = "answer"
		}
	case r.Ask:
		if id := r.Event().ID; id != "" {
			d.RationaleSurface = "ask:" + id
		} else if r.Key != "" {
			d.RationaleSurface = "ask:" + r.Key
		} else {
			d.RationaleSurface = "ask"
		}
	}
	return d
}
func (r timelineData) CreatedRows() []timelineData {
	var out []timelineData
	for i, child := range r.Created {
		row := r.timelineRow
		if i > 0 {
			row.Key = ""
		}
		row.Item, row.Created = child.Item, nil
		row.AnswerTarget, row.Reasked = child.AnswerTarget, child.Reasked
		out = append(out, timelineData{row, r.Page})
	}
	return out
}

// Creation coalescing keeps one durable event. Expand only its server-written
// class/ID list for display, retaining that event's position and clock.
func timelineCreated(e EntryView, items map[int]Item) []int {
	if e.Kind != EntrySystem {
		return nil
	}
	if _, ok := items[e.ItemID]; ok && e.ItemID > 0 && strings.HasPrefix(e.Text, fmt.Sprintf("Item {{%d}} added [", e.ItemID)) {
		return []int{e.ItemID}
	}
	if !strings.HasPrefix(e.Text, "Items added: ") {
		return nil
	}
	var ids []int
	for _, part := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(e.Text, "Items added: "), "."), ", ") {
		class, ref, ok := strings.Cut(part, " {{")
		if !ok || (class != ClassPolicy && class != ClassTechnical && class != ClassAnnounced && class != ClassCheck) || !strings.HasSuffix(ref, "}}") {
			continue
		}
		text := strings.TrimSuffix(ref, "}}")
		id, err := strconv.Atoi(text)
		if _, exists := items[id]; err == nil && exists && id > 0 && strconv.Itoa(id) == text {
			// Current class patches do not rewrite the immutable add event.
			ids = append(ids, id)
		}
	}
	return ids
}
func (r timelineData) Event() EntryView {
	if len(r.timelineRow.Page.Runs) == 0 {
		return EntryView{}
	}
	return r.timelineRow.Page.Runs[0].Entry
}

// FoldPreview returns the bounded single-line inline summary for non-.entry-text
// system rows (owner answers and timeline asks) so client rangeLabel matches
// server Preview() verbatim.
func (r timelineData) FoldPreview() string { return r.Page.entryFoldPreview(r.Event().Entry) }
