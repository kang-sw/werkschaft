package wswhiteboard

import "time"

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

// cloneMapPreserve and cloneSlicePreserve copy nil and empty-but-present
// containers distinctly, unlike cloneMap/cloneSlice, so a cloned facts
// graph stays DeepEqual (and JSON-equal) to its source.
func cloneMapPreserve[K comparable, V any](m map[K]V) map[K]V {
	if m == nil {
		return nil
	}
	out := make(map[K]V, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneSlicePreserve[T any](s []T) []T {
	if s == nil {
		return nil
	}
	out := make([]T, len(s))
	copy(out, s)
	return out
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
	return waitingDeclaration{Entry: d.Entry, Targets: cloneSlicePreserve(d.Targets)}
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
	out.Stream.Panels = cloneMapPreserve(f.Stream.Panels)
	out.Stream.Versions = cloneMapPreserve(f.Stream.Versions)
	out.Stream.Transitions = cloneMapPreserve(f.Stream.Transitions)
	out.Stream.LatestAgent = cloneEntryPtr(f.Stream.LatestAgent)
	out.Stream.LatestLogs = cloneSlicePreserve(f.Stream.LatestLogs)
	out.Stream.Replies = cloneMapPreserve(f.Stream.Replies)
	out.Stream.Embeds = cloneMapPreserve(f.Stream.Embeds)
	out.Timeline.Anchors = cloneMapPreserve(f.Timeline.Anchors)
	out.Timeline.Spans = cloneSlicePreserve(f.Timeline.Spans)
	out.Timeline.FirstBatch = cloneMapPreserve(f.Timeline.FirstBatch)
	out.Timeline.FirstAsk = cloneMapPreserve(f.Timeline.FirstAsk)
	out.Timeline.LastAnswer = cloneMapPreserve(f.Timeline.LastAnswer)
	out.Timeline.Comments = cloneMapPreserve(f.Timeline.Comments)
	if f.Timeline.CreatedAt != nil {
		created := make(map[string][]int, len(f.Timeline.CreatedAt))
		for id, ids := range f.Timeline.CreatedAt {
			created[id] = cloneSlicePreserve(ids)
		}
		out.Timeline.CreatedAt = created
	}
	out.Timeline.Changed = cloneMapPreserve(f.Timeline.Changed)
	out.State = cloneTopicStateView(f.State)
	out.Waiting = cloneWaitingDeclaration(f.Waiting)
	out.Agents = cloneMapPreserve(f.Agents)
	out.Relations = cloneSlicePreserve(f.Relations)
	out.Head = cloneEntryPtr(f.Head)
	out.Inputs = cloneTopicInputs(f.Inputs)
	out.ImagePaths = cloneSlicePreserve(f.ImagePaths)
	return out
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
// (no notice-receipt folding) and collects per-topic facts from them.
func collectTopicFactsTail(state *State, tail int) map[string]topicFacts {
	fold := foldTopicStateEvents(state.stateEvents())
	return collectTopicFactsFromFold(state, tail, fold.states, fold.waiting)
}

// collectTopicFactsFromEvents is collectTopicFactsTail for a caller that
// already derived the actual events of state (for example a work or
// subset state whose events must not be replaced by committed ones).
func collectTopicFactsFromEvents(state *State, tail int, events []stateEvent) map[string]topicFacts {
	fold := foldTopicStateEvents(events)
	return collectTopicFactsFromFold(state, tail, fold.states, fold.waiting)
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
	for _, doc := range docs {
		f := topicFacts{Stream: collectStreamFacts(doc), State: cloneTopicStateView(states[doc.Name]), Waiting: cloneWaitingDeclaration(waiting[doc.Name]),
			Agents: topicAgentRelations(doc), Relations: topicRelations(doc), Head: cloneEntryPtr(doc.LatestSummary()), Inputs: map[int][]inputHeader{}}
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
	// Input headers belong to an update, even when their only stamped row
	// lives in another topic. Resolve once before selecting rows.
	inputs := boardInputs(state)
	for name, f := range out {
		// Each topic owns its Inputs graph: concurrent view builds over
		// cached facts must never share a mutable header map or slice.
		f.Inputs = cloneTopicInputs(inputs)
		out[name] = f
	}
	return out
}
