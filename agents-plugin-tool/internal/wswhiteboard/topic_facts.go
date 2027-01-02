package wswhiteboard

import (
	"maps"
	"slices"
	"time"
)

// topicFacts contains history-derived values only. Entries handed to the view
// builder can be a selection; none of these folds run against that selection.
// Exported fields make the disposable facts JSON serializable.
type topicFacts struct {
	Stream    streamFacts
	Timeline  timelineFacts
	State     TopicStateView
	Waiting   waitingDeclaration
	Agents    map[string]string
	Relations []TopicRelation
	Head      *Entry
	UpdatedAt string
	// OrderSeq and OrderAt identify the first retained entry or latest reopen.
	// They use durable eN IDs and the winning entry's immutable raw time.
	OrderSeq int
	OrderAt  string
	// ActivityAt is the time of the newest entry that records lead or user
	// work on the topic (topicActivityEntry); "" when none has a valid time.
	// Item, body and recap change times live in the board metadata instead.
	ActivityAt    string
	LegacyContent bool
	Inputs        map[int][]inputHeader
	ImagePaths    []string
}

type entryIdentity struct{ ID, At string }
type panelVersionFact struct {
	Version int
	Prior   entryIdentity
}
type panelFact struct {
	Count  int
	Name   string
	Latest entryIdentity
	Prior  entryIdentity
}
type streamFacts struct {
	Panels      map[string]panelFact
	Versions    map[string]panelVersionFact
	Transitions map[int]string
	LatestAgent *Entry
	// LatestMessageEntry is the whole-history conversation target, including
	// paired replies by their own eN; falls back to the newest renderable entry.
	LatestMessageEntry          string
	Total, Lines, PanelVersions int
	// Replies maps every reply entry carrying a panel selector to its pairing,
	// resolved over the topic's complete history (display-time binding of a
	// dangling stem included), so tail, range and query reads agree.
	Replies map[string]replyPairFact `json:",omitempty"`
	// Embeds maps a panel version eN to the one reply eN its paired card
	// embeds (the earliest same-batch or adjacent reply pinned to it).
	Embeds map[string]string `json:",omitempty"`
}

// replyPairFact is one reply's pairing target. Panel is the canonical pN, or
// the raw selector while it is still dangling (Entry empty). Entry is the
// pinned panel version eN. Paired reports that the reply renders inside that
// version's paired card (same topic, same non-zero Seq or adjacent renderable
// rows, earliest such reply); otherwise it renders standalone with a chip.
type replyPairFact struct {
	Panel  string `json:"p,omitempty"`
	Entry  string `json:"e,omitempty"`
	Paired bool   `json:"b,omitempty"`
}

// timelineSpan summarizes a contiguous gap or live run. At values are raw
// immutable event times, formatted in the reader's location by the builder.
type timelineSpan struct {
	Gap           bool
	Count         int
	First, Last   int
	After, Before int
	FromAt, ToAt  string
}
type commentFact struct{ ID, At, Quote string }

type timelineFacts struct {
	Anchors              map[string]bool
	Spans                []timelineSpan
	FirstBatch           map[int]string
	FirstAsk, LastAnswer map[int]string
	Comments             map[int]commentFact
	CreatedAt            map[string][]int
	Changed              map[int]bool
}

func cloneTopicRun(run *TopicRun) *TopicRun {
	if run == nil {
		return nil
	}
	cp := *run
	return &cp
}

func cloneTopicState(state *TopicState) *TopicState {
	if state == nil {
		return nil
	}
	cp := *state
	cp.Run = cloneTopicRun(state.Run)
	return &cp
}

func cloneStateDiagnostic(d *StateDiagnostic) *StateDiagnostic {
	if d == nil {
		return nil
	}
	cp := *d
	return &cp
}

// cloneTopicStateView deep-copies the nested State/Run and Diagnostic so a
// facts graph built from a cached fold stays detached from that fold.
func cloneTopicStateView(v TopicStateView) TopicStateView {
	return TopicStateView{State: cloneTopicState(v.State), Diagnostic: cloneStateDiagnostic(v.Diagnostic)}
}

func cloneWaitingDeclaration(d waitingDeclaration) waitingDeclaration {
	return waitingDeclaration{Entry: d.Entry, Targets: slices.Clone(d.Targets)}
}

func cloneEntryPtr(e *Entry) *Entry {
	if e == nil {
		return nil
	}
	cp := cloneEntryExact(*e)
	return &cp
}

// cloneTopicInputs deep-copies the batch-header map and every header slice.
func cloneTopicInputs(inputs map[int][]inputHeader) map[int][]inputHeader {
	if inputs == nil {
		return nil
	}
	out := make(map[int][]inputHeader, len(inputs))
	for seq, headers := range inputs {
		out[seq] = cloneInputHeaders(headers)
	}
	return out
}

// cloneRetainedTopicFacts deep-copies the fields selectTopicFacts does not
// reset (per-entry maps/slices below are the caller's responsibility).
func cloneRetainedTopicFacts(f *topicFacts) {
	f.Stream.Panels = maps.Clone(f.Stream.Panels)
	f.Stream.Transitions = maps.Clone(f.Stream.Transitions)
	f.Stream.LatestAgent = cloneEntryPtr(f.Stream.LatestAgent)
	f.Timeline.Anchors = maps.Clone(f.Timeline.Anchors)
	f.Timeline.Spans = slices.Clone(f.Timeline.Spans)
	f.Timeline.FirstAsk = maps.Clone(f.Timeline.FirstAsk)
	f.Timeline.LastAnswer = maps.Clone(f.Timeline.LastAnswer)
	f.Timeline.Comments = maps.Clone(f.Timeline.Comments)
	f.State = cloneTopicStateView(f.State)
	f.Waiting = cloneWaitingDeclaration(f.Waiting)
	f.Agents = maps.Clone(f.Agents)
	f.Relations = slices.Clone(f.Relations)
	f.Head = cloneEntryPtr(f.Head)
	f.ImagePaths = slices.Clone(f.ImagePaths)
}

// cloneTopicFacts deep-copies every nested graph in f.
func cloneTopicFacts(f topicFacts) topicFacts {
	out := f
	cloneRetainedTopicFacts(&out)
	out.Stream.Versions = maps.Clone(f.Stream.Versions)
	out.Stream.Replies = maps.Clone(f.Stream.Replies)
	out.Stream.Embeds = maps.Clone(f.Stream.Embeds)
	if f.Timeline.CreatedAt != nil {
		created := make(map[string][]int, len(f.Timeline.CreatedAt))
		for id, ids := range f.Timeline.CreatedAt {
			created[id] = slices.Clone(ids)
		}
		out.Timeline.CreatedAt = created
	}
	out.Timeline.FirstBatch = maps.Clone(f.Timeline.FirstBatch)
	out.Timeline.Changed = maps.Clone(f.Timeline.Changed)
	out.Inputs = cloneTopicInputs(f.Inputs)
	return out
}

// detachSelectedTopicFacts copies the graphs a selected fact retains.
// It must run immediately after selectTopicFacts: that selection's fresh
// per-entry maps still alias slice values (CreatedAt, Inputs).
func detachSelectedTopicFacts(f topicFacts) topicFacts {
	cloneRetainedTopicFacts(&f)
	for id, ids := range f.Timeline.CreatedAt {
		f.Timeline.CreatedAt[id] = slices.Clone(ids)
	}
	for seq, headers := range f.Inputs {
		f.Inputs[seq] = cloneInputHeaders(headers)
	}
	return f
}
func displayClock(at string, loc *time.Location) string {
	if loc == nil {
		loc = time.Local
	}
	v, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return ""
	}
	return v.In(loc).Format("15:04")
}

func versionRef(e entryIdentity, version int, loc *time.Location) VersionRef {
	if e.ID == "" {
		return VersionRef{}
	}
	r := VersionRef{ID: e.ID, Clock: displayClock(e.At, loc), Version: version}
	if c := timestampClock(e.At, loc); c != nil {
		r.At, r.Ms, r.Stamp = c.At, c.Ms, c.Stamp
	}
	return r
}

func renderableEntry(e Entry) bool {
	return !panelEvent(e) && !staleReceipt(e) && !internalRevisionMarker(e)
}

// topicActivityEntry reports whether e records lead or user work on its topic:
// every authored entry, a declared state or wait, and a reopen. Receipts,
// answer markers and other bookkeeping are not activity; edits they accompany
// carry their own change time in the board metadata.
func topicActivityEntry(e Entry) bool {
	return e.Kind != EntrySystem || len(e.TopicState) > 0 || len(e.WaitingOn) > 0 || e.Text == topicReopenedText
}

func collectStreamFacts(doc TopicDoc) streamFacts {
	f := streamFacts{Panels: map[string]panelFact{}, Versions: map[string]panelVersionFact{}, Transitions: map[int]string{}}
	if e, ok := doc.LatestAgent(); ok {
		f.LatestAgent = cloneEntryPtr(&e)
	}
	// Count every panel as the original stream projection does, including any
	// record the presentation filters out.
	for _, e := range doc.Entries {
		if e.Kind == EntryPanel {
			p := f.Panels[e.PanelID]
			p.Count++
			p.Latest = entryIdentity{e.ID, e.At}
			if e.PanelName != "" {
				p.Name = e.PanelName
			}
			f.Panels[e.PanelID] = p
		}
	}
	f.Replies, f.Embeds = collectReplyPairFacts(doc)
	hidden := pairedReplies(f)
	prior := map[string]Entry{}
	versions := map[string]int{}
	var latestAt, fallbackAt time.Time
	fallback := ""
	for _, e := range doc.Entries {
		if !renderableEntry(e) {
			continue
		}
		at, _ := time.Parse(time.RFC3339Nano, e.At)
		if fallback == "" || at.After(fallbackAt) || (at.Equal(fallbackAt) && folderNumber(e.ID, "e") > folderNumber(fallback, "e")) {
			fallback, fallbackAt = e.ID, at
		}
		// Select before paired replies are hidden from top-level stream rows.
		if e.IsReply() || e.Kind == EntryPanel || e.IsLog() {
			if f.LatestMessageEntry == "" || at.After(latestAt) || (at.Equal(latestAt) && folderNumber(e.ID, "e") > folderNumber(f.LatestMessageEntry, "e")) {
				f.LatestMessageEntry, latestAt = e.ID, at
			}
		}
		if hidden[e.ID] {
			continue
		}
		f.Total++
		if e.Kind != EntryPanel {
			f.Lines++
			continue
		}
		f.PanelVersions++
		old := prior[e.PanelID]
		versions[e.PanelID]++
		f.Versions[e.ID] = panelVersionFact{versions[e.PanelID], entryIdentity{old.ID, old.At}}
		p := f.Panels[e.PanelID]
		if p.Latest.ID == e.ID {
			p.Prior = entryIdentity{old.ID, old.At}
			f.Panels[e.PanelID] = p
		}
		prior[e.PanelID] = e
	}
	if f.LatestMessageEntry == "" {
		f.LatestMessageEntry = fallback
	}
	return f
}

func collectTimelineFacts(all []EntryView, items map[int]Item) timelineFacts {
	f := timelineFacts{FirstAsk: map[int]string{}, LastAnswer: map[int]string{}, Comments: map[int]commentFact{}, CreatedAt: map[string][]int{}, Changed: map[int]bool{}}
	for _, e := range all {
		ids := timelineCreated(e, items)
		if len(ids) > 0 {
			f.CreatedAt[e.ID] = ids
		}
		for _, id := range ids {
			if f.FirstAsk[id] == "" {
				f.FirstAsk[id] = e.ID
			}
		}
		if f.FirstBatch == nil {
			f.FirstBatch = map[int]string{}
		}
		if e.Kind != "item" && e.Seq > 0 && f.FirstBatch[e.Seq] == "" {
			f.FirstBatch[e.Seq] = e.ID
		}
		if e.OwnerAnswer() {
			delete(f.Comments, e.ItemID)
			if e.CommentQuote() != "" {
				f.Comments[e.ItemID] = commentFact{e.ID, e.At, e.CommentQuote()}
			}
			f.LastAnswer[e.ItemID] = e.ID
		}
		if e.Kind == EntryAgent || e.Kind == EntryPanel || e.ItemID > 0 || len(ids) > 0 {
			f.Changed[e.Seq] = true
		}
	}
	return f
}

func collectTopicFacts(state *State) map[string]topicFacts {
	return collectTopicFactsTail(state, DisplayTail)
}

// collectTopicFactsTail folds the state's system events in a single pass
// (no notice-receipt folding, no hourly epoch) and collects per-topic
// facts from them.
func collectTopicFactsTail(state *State, tail int) map[string]topicFacts {
	fold := foldTopicStateEventsMode(state.stateEvents(), true, false)
	return collectTopicFactsFromFold(state, tail, fold.states, fold.waiting, nil)
}

func collectTopicFactsWithInputs(state *State, inputs map[int][]inputHeader) map[string]topicFacts {
	fold := foldTopicStateEventsMode(state.stateEvents(), true, false)
	return collectTopicFactsFromFold(state, DisplayTail, fold.states, fold.waiting, inputs)
}

// topicInputsForTopic deep-copies only board-resolved headers whose Seq
// appears in entries. Presence in the output is the dedup marker: a Seq
// with no board header stays absent and is merely rechecked.
func topicInputsForTopic(entries []Entry, board map[int][]inputHeader) map[int][]inputHeader {
	out := map[int][]inputHeader{}
	if len(board) == 0 {
		return out
	}
	for _, e := range entries {
		if e.Seq <= 0 {
			continue
		}
		if _, done := out[e.Seq]; done {
			continue
		}
		if headers, ok := board[e.Seq]; ok {
			out[e.Seq] = cloneInputHeaders(headers)
		}
	}
	return out
}

// collectTopicFactsFromParsed collects facts for a full committed state
// from its cached parsed events. The nested state and waiting graphs are
// deep-copied into each fact, so facts never alias the cached fold.
func collectTopicFactsFromParsed(state *State, parsed *parsedStateEvents) map[string]topicFacts {
	if parsed == nil {
		return collectTopicFacts(state)
	}
	return collectTopicFactsFromFold(state, DisplayTail, parsed.topicStates, parsed.waitingDecls, nil)
}

func collectTopicFactsFromFold(state *State, tail int, states map[string]TopicStateView, waiting map[string]waitingDeclaration, boardIn map[int][]inputHeader) map[string]topicFacts {
	out := map[string]topicFacts{}
	docs := state.Topics
	known := map[string]bool{}
	for _, doc := range docs {
		known[doc.Name] = true
	}
	for _, item := range state.Items {
		if !known[item.Topic] {
			if len(docs) == len(state.Topics) {
				docs = append([]TopicDoc(nil), docs...)
			}
			docs = append(docs, TopicDoc{Name: item.Topic})
			known[item.Topic] = true
		}
	}
	// Input headers belong to an update, even when their only stamped row
	// lives in another topic. Resolve precedence once across the board,
	// then give each topic only the headers its own entries reference.
	if boardIn == nil {
		boardIn = boardInputs(state)
	}
	for _, doc := range docs {
		f := topicFacts{Stream: collectStreamFacts(doc), State: cloneTopicStateView(states[doc.Name]), Waiting: cloneWaitingDeclaration(waiting[doc.Name]),
			Agents: topicAgentRelations(doc), Relations: topicRelations(doc), Head: cloneEntryPtr(doc.LatestSummary()), Inputs: topicInputsForTopic(doc.Entries, boardIn)}
		_, f.LegacyContent = doc.legacyContentPanel()
		byID := map[int]Item{}
		for _, item := range state.Items {
			if item.Topic == doc.Name {
				byID[item.ID] = item
			}
		}
		hidden := pairedReplies(f.Stream)
		var all []EntryView
		var latest, active time.Time
		var firstSeq int
		var firstAt string
		for _, e := range doc.Entries {
			if seq := folderNumber(e.ID, "e"); seq > 0 {
				if firstSeq == 0 || seq < firstSeq {
					firstSeq, firstAt = seq, e.At
				}
				if e.Kind == EntrySystem && e.Text == topicReopenedText && seq > f.OrderSeq {
					f.OrderSeq, f.OrderAt = seq, e.At
				}
			}
			if !staleReceipt(e) && !internalRevisionMarker(e) {
				if at, err := time.Parse(time.RFC3339, e.At); err == nil && at.After(latest) {
					latest = at
					f.UpdatedAt = e.At
				}
			}
			if topicActivityEntry(e) {
				if at, err := time.Parse(time.RFC3339, e.At); err == nil && at.After(active) {
					active = at
					f.ActivityAt = e.At
				}
			}
			if !renderableEntry(e) || hidden[e.ID] {
				continue
			}
			v := EntryView{Entry: e}
			all = append(all, v)
			for _, item := range byID {
				if item.Status != StatusOpen && historyTransition(v, itemView(item)) {
					f.Stream.Transitions[item.ID] = e.ID
				}
			}
		}
		if firstSeq > f.OrderSeq {
			f.OrderSeq, f.OrderAt = firstSeq, firstAt
		}
		for id, item := range byID {
			if item.Status != StatusOpen && f.Stream.Transitions[id] == "" {
				f.Stream.Total++
				f.Stream.Lines++
			}
		}
		f.Timeline = collectTimelineFacts(all, byID)
		f.Timeline.Anchors = liveAnchors(doc, f.Stream, f.Timeline, f.Inputs, byID, tail)
		f.Timeline.Spans = timelineSpans(all, byID, f.Timeline)
		f.ImagePaths = FileImagePaths(&State{Topics: []TopicDoc{doc}})
		out[doc.Name] = f
	}
	return out
}
