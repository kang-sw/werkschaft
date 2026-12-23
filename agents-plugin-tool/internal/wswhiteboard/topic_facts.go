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
	Stream        streamFacts
	Timeline      timelineFacts
	State         TopicStateView
	Waiting       waitingDeclaration
	Agents        map[string]string
	Relations     []TopicRelation
	Head          *Entry
	UpdatedAt     string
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
	Panels                      map[string]panelFact
	Versions                    map[string]panelVersionFact
	Transitions                 map[int]string
	LatestAgent                 *Entry
	Total, Lines, PanelVersions int
	// LatestLogs names the topic's last keptLogs actual log entries in
	// durable order over its complete history, so every history page, range
	// answer and projection folds the same older logs.
	LatestLogs []string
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

// keptLogs is how many of a topic's latest logs Fold Bar B leaves expanded.
const keptLogs = 3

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

// cloneTopicFacts deep-copies every nested graph in f (stream and timeline
// maps and slices, state/run/diagnostic, waiting targets, entry pointers,
// input headers) so the copy can be handed to a caller without aliasing
// the cached or supplied source facts.
func cloneTopicFacts(f topicFacts) topicFacts {
	out := f
	out.Stream.Panels = maps.Clone(f.Stream.Panels)
	out.Stream.Versions = maps.Clone(f.Stream.Versions)
	out.Stream.Transitions = maps.Clone(f.Stream.Transitions)
	out.Stream.LatestAgent = cloneEntryPtr(f.Stream.LatestAgent)
	out.Stream.LatestLogs = slices.Clone(f.Stream.LatestLogs)
	out.Stream.Replies = maps.Clone(f.Stream.Replies)
	out.Stream.Embeds = maps.Clone(f.Stream.Embeds)
	out.Timeline.Anchors = maps.Clone(f.Timeline.Anchors)
	out.Timeline.Spans = slices.Clone(f.Timeline.Spans)
	out.Timeline.FirstBatch = maps.Clone(f.Timeline.FirstBatch)
	out.Timeline.FirstAsk = maps.Clone(f.Timeline.FirstAsk)
	out.Timeline.LastAnswer = maps.Clone(f.Timeline.LastAnswer)
	out.Timeline.Comments = maps.Clone(f.Timeline.Comments)
	if f.Timeline.CreatedAt != nil {
		created := make(map[string][]int, len(f.Timeline.CreatedAt))
		for id, ids := range f.Timeline.CreatedAt {
			created[id] = slices.Clone(ids)
		}
		out.Timeline.CreatedAt = created
	}
	out.Timeline.Changed = maps.Clone(f.Timeline.Changed)
	out.State = cloneTopicStateView(f.State)
	out.Waiting = cloneWaitingDeclaration(f.Waiting)
	out.Agents = maps.Clone(f.Agents)
	out.Relations = slices.Clone(f.Relations)
	out.Head = cloneEntryPtr(f.Head)
	out.Inputs = cloneTopicInputs(f.Inputs)
	out.ImagePaths = slices.Clone(f.ImagePaths)
	return out
}

// detachSelectedTopicFacts deep-copies only the graphs a selected fact
// retains. It must run immediately after selectTopicFacts on the same
// value: that selection already replaced the per-entry maps (Versions,
// Replies, Embeds, CreatedAt, FirstBatch, Changed, Inputs) with fresh
// restricted maps holding only value-type entries plus slice-valued
// CreatedAt/Inputs entries that still alias the source. Cloning those
// slices and every retained (non-restricted) graph here detaches the
// result without first copying complete-history fields the selection
// discards. The source facts are never mutated.
func detachSelectedTopicFacts(f topicFacts) topicFacts {
	for id, ids := range f.Timeline.CreatedAt {
		f.Timeline.CreatedAt[id] = slices.Clone(ids)
	}
	for seq, headers := range f.Inputs {
		f.Inputs[seq] = cloneInputHeaders(headers)
	}
	f.Stream.Panels = maps.Clone(f.Stream.Panels)
	f.Stream.Transitions = maps.Clone(f.Stream.Transitions)
	f.Stream.LatestAgent = cloneEntryPtr(f.Stream.LatestAgent)
	f.Stream.LatestLogs = slices.Clone(f.Stream.LatestLogs)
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
	for _, e := range doc.Entries {
		if !renderableEntry(e) || hidden[e.ID] {
			continue
		}
		f.Total++
		if e.IsLog() {
			if f.LatestLogs = append(f.LatestLogs, e.ID); len(f.LatestLogs) > keptLogs {
				f.LatestLogs = f.LatestLogs[1:]
			}
		}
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
	return collectTopicFactsFromFold(state, tail, fold.states, fold.waiting)
}

// topicInputsForTopic deep-copies only the board-resolved headers whose
// Seq appears in entries. Header precedence is resolved once across the
// whole board (boardInputs), so a header stamped only by a row in another
// topic still reaches every topic whose entries carry that Seq, while
// unrelated batches are never copied per topic. Each topic owns its
// copied graph: concurrent view builds must never share a mutable header
// map or slice.
func topicInputsForTopic(entries []Entry, board map[int][]inputHeader) map[int][]inputHeader {
	out := map[int][]inputHeader{}
	seen := map[int]bool{}
	for _, e := range entries {
		if e.Seq <= 0 || seen[e.Seq] {
			continue
		}
		seen[e.Seq] = true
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
	return collectTopicFactsFromFold(state, DisplayTail, parsed.topicStates, parsed.waitingDecls)
}

func collectTopicFactsFromFold(state *State, tail int, states map[string]TopicStateView, waiting map[string]waitingDeclaration) map[string]topicFacts {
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
	boardIn := boardInputs(state)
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
		var latest time.Time
		for _, e := range doc.Entries {
			if !staleReceipt(e) && !internalRevisionMarker(e) {
				if at, err := time.Parse(time.RFC3339, e.At); err == nil && at.After(latest) {
					latest = at
					f.UpdatedAt = e.At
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
		for id, item := range byID {
			if item.Status != StatusOpen && f.Stream.Transitions[id] == "" {
				f.Stream.Total++
				f.Stream.Lines++
			}
		}
		f.Timeline = collectTimelineFacts(all, byID)
		f.Timeline.Anchors = liveAnchors(doc, f.Stream, tail)
		f.Timeline.Spans = timelineSpans(all, byID, f.Timeline)
		f.ImagePaths = FileImagePaths(&State{Topics: []TopicDoc{doc}})
		out[doc.Name] = f
	}
	return out
}
