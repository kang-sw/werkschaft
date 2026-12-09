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
		f.LatestAgent = &e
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

func collectTopicFactsTail(state *State, tail int) map[string]topicFacts {
	states, waiting := state.TopicStates(), state.waitingDeclarations()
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
		f := topicFacts{Stream: collectStreamFacts(doc), State: states[doc.Name], Waiting: waiting[doc.Name],
			Agents: topicAgentRelations(doc), Relations: topicRelations(doc), Head: doc.LatestSummary(), Inputs: map[int][]inputHeader{}}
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
		f.Inputs = inputs
		out[name] = f
	}
	return out
}
