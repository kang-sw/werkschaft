package wswhiteboard

import (
	"slices"
	"sort"
	"time"
)

// ViewInput is what BuildView needs beyond the State.
type ViewInput struct {
	// Observe receives optional per-request render work counters.
	Observe func(stage string)
	Layout  Layout
	ReplyID string
	Panels  []Panel
	// FileText, ImageSrc, DocImageSrc, FileActions, and OutsideImage are
	// copied to the View.
	FileText     func(path string) string
	ImageSrc     func(path string) string
	DocImageSrc  func(path string) string
	FileActions  func(path string) FileAction
	OutsideImage func(path string) FileAction
	MockupSrc    func(entryID, sha256 string) string
	// Tickets resolves each topic's linked ticket stems to their status;
	// nil shows every linked ticket as unknown.
	Tickets TicketResolver
	Agents  AgentResolver
	// Closed, when set, builds the view of the capped closed topics alone,
	// the served page's show-more fetch; nil builds the whole board with the
	// first ClosedCap of them.
	Closed *ClosedWindow
	// LazyHistory is copied to the View.
	LazyHistory bool
	// Location is the time zone of UpdatedClock; nil is the local zone.
	Location *time.Location
	// Held lists item IDs currently held on the daemon board DB.
	Held []int
	// RubberStamps lists the topics stored as on rubber-stamp, sorted
	// (BoardDB.RubberStampTopics): what the user set, not what the lead may
	// currently act on.
	RubberStamps []string
}

// ClosedWindow selects capped closed topics by index in close order, the
// most recently closed first: N of them from From.
type ClosedWindow struct {
	From, N int
}

// BuildView derives a page view from state.
func BuildView(state *State, in ViewInput) View {
	observeView(in, "build-view/full")
	return buildViewTail(state, in, DisplayTail)
}

func buildViewTail(state *State, in ViewInput, tail int) View {
	return buildViewFacts(state, in, collectTopicFactsTail(state, tail), NewReferenceLookup(state))
}

// buildViewFacts consumes board metadata, selected entries, and complete-history
// facts. Only the full-state adapter above performs history folds.
func buildViewFacts(state *State, in ViewInput, facts map[string]topicFacts, references ReferenceLookup, context ...*State) View {
	return buildViewFactsWithTimelineCache(state, in, facts, references, nil, context...)
}

func buildViewFactsWithTimelineCache(state *State, in ViewInput, facts map[string]topicFacts, references ReferenceLookup, tlCache *BoardDisplayProjection, context ...*State) View {
	view := View{
		observe:      in.Observe,
		References:   references,
		Layout:       in.Layout,
		ReplyID:      in.ReplyID,
		Seq:          state.Seq,
		Panels:       in.Panels,
		Stored:       map[int]bool{},
		StoredPanels: map[string]bool{},
		FileText:     in.FileText,
		ImageSrc:     in.ImageSrc,
		DocImageSrc:  in.DocImageSrc,
		FileActions:  in.FileActions,
		OutsideImage: in.OutsideImage,
		MockupSrc:    in.MockupSrc,
		LazyHistory:  in.LazyHistory,
	}
	global := state
	if len(context) > 0 {
		global = context[0]
	}
	for _, ref := range references {
		if ref.Kind == "p" {
			view.StoredPanels[ref.ID] = true
		}
	}
	for _, f := range facts {
		for id := range f.Stream.Panels {
			view.StoredPanels[id] = true
		}
	}
	if in.FileActions != nil && in.FileText != nil {
		view.Panels = withActions(in.Panels, in.FileActions)
	}
	for _, item := range global.Items {
		view.Stored[item.ID] = true
	}
	expanded := map[int]bool{}
	for _, id := range recentSettled(global) {
		expanded[id] = true
	}

	topicStates := map[string]TopicStateView{}
	declarations := map[string]waitingDeclaration{}
	for name, f := range facts {
		// Returned blocks must never alias cached fact graphs: clone the
		// nested state/run/diagnostic and waiting targets for this build.
		topicStates[name] = cloneTopicStateView(f.State)
		declarations[name] = cloneWaitingDeclaration(f.Waiting)
	}
	var order []string
	blocks := map[string]*TopicView{}
	itemsChanged := map[string]int{}        // newest Item.Changed per topic
	historyItems := map[string][]ItemView{} // stable State.Items order, never settle-counter order
	blockOf := func(topic string) *TopicView {
		block, ok := blocks[topic]
		if !ok {
			current := topicStates[topic]
			block = &TopicView{
				Name: topic, Label: state.TopicLabel(topic), Closed: state.topicClosed(topic),
				State: current.State, StateDiagnostic: current.Diagnostic,
			}
			if !block.Closed {
				_, block.RubberStamp = slices.BinarySearch(in.RubberStamps, topic)
			}
			blocks[topic] = block
			order = append(order, topic)
		}
		return block
	}
	heldSet := map[int]bool{}
	for _, id := range in.Held {
		heldSet[id] = true
	}
	for _, item := range state.Items {
		block := blockOf(item.Topic)
		iv := timedItemView(item, in.Location)
		if item.Status == StatusOpen && heldSet[item.ID] {
			iv.Held = true
		}
		itemsChanged[item.Topic] = max(itemsChanged[item.Topic], item.Changed)
		if item.Status != StatusOpen {
			historyItems[item.Topic] = append(historyItems[item.Topic], iv)
		}
		switch {
		case inCheckList(item):
			block.Checks = append(block.Checks, iv)
		case item.Status == StatusOpen && item.Class == ClassPolicy:
			block.Policy = append(block.Policy, iv)
		case item.Status == StatusOpen:
			block.Acks = append(block.Acks, iv)
		default:
			if expanded[item.ID] {
				block.Expanded = append(block.Expanded, iv)
			} else {
				block.Collapsed = append(block.Collapsed, iv)
			}
		}
	}

	ticketStatus := map[string]string{}
	for _, doc := range state.Topics {
		block := blockOf(doc.Name)
		f := facts[doc.Name]
		block.Agents = agentBadgesFor(f.Agents, in.Agents)
		block.RelatedTopics = slices.Clone(f.Relations)
		for i := range block.RelatedTopics {
			block.RelatedTopics[i].Label = state.TopicLabel(block.RelatedTopics[i].Topic)
		}
		block.Tickets = ticketBadges(doc.Tickets, in.Tickets, ticketStatus)
		block.Live = slices.ContainsFunc(block.Tickets, TicketBadge.live)
		block.HasOpenTickets = slices.ContainsFunc(block.Tickets, TicketBadge.isOpenNonResearch)
		block.Doc = doc.Body
		if f.LegacyContent {
			// Body is retained for old callers, not a duplicate rendering surface.
			block.Doc = ""
		}
		block.DocMarks = doc.Marks
		block.BodyUpdatedAt = doc.validatedBodyTime()
		block.DocStale = itemsChanged[doc.Name] > doc.Changed
		block.Recap = doc.Recap
		block.Head = cloneEntryPtr(f.Head)
		block.LatestAgent = cloneEntryPtr(f.Stream.LatestAgent)
		block.LatestMessageEntry = f.Stream.LatestMessageEntry
		block.counts = &streamCounts{f.Stream.Total, f.Stream.Lines, f.Stream.PanelVersions}
		block.PanelRecaps, block.Stream, block.Older = streamViewFactsCached(tlCache, doc, block.Closed, in.Location, historyItems[doc.Name], f.Stream)
	}
	// Legacy item-only topics have no TopicDoc/event ledger. They still get
	// the same history component, with explicitly unknown event times.
	for name, items := range historyItems {
		block := blocks[name]
		if block.Stream.Count == 0 {
			block.PanelRecaps, block.Stream, block.Older = streamView(TopicDoc{Name: name}, block.Closed, in.Location, items)
		}
	}
	inputs := map[int][]inputHeader{}
	// Preserve topic order when two records stamp the same batch.
	for _, doc := range state.Topics {
		for seq, headers := range facts[doc.Name].Inputs {
			inputs[seq] = cloneInputHeaders(headers)
		}
	}
	stampUpdatedFacts(state, blocks, in.Location, facts)

	settledOrder := map[int]int{}
	for _, item := range state.Items {
		settledOrder[item.ID] = state.settleOrder(item)
	}
	newestFirst := func(list []ItemView) {
		sort.SliceStable(list, func(i, j int) bool { return settledOrder[list[i].ID] > settledOrder[list[j].ID] })
	}
	// Quiet follows what the page shows, so a topic with nothing visible collapses.
	quiet := func(t *TopicView) bool {
		if t.StreamTotal() > 0 {
			return false
		}
		return !t.waiting() && len(t.Expanded) == 0 && !t.ChecksShown() && !t.DocOpen() && !t.RecapOpen() && (t.Closed || len(t.PanelRecaps) == 0)
	}
	for _, name := range order {
		block := blocks[name]
		newestFirst(block.Expanded)
		newestFirst(block.Collapsed)
		block.Quiet = quiet(block)
		if len(block.Acks) > 0 {
			view.BulkAck = true
		}
		if block.waiting() {
			view.Answerable = true
		}
	}
	// The topic touched most recently rises, whatever waits on the user;
	// topics that rose in the same update order by why they rose (bumpRank),
	// and equal ranks keep first-appearance order (the stable sort).
	activity := map[string]int{}
	for _, item := range state.Items {
		activity[item.Topic] = max(activity[item.Topic], item.Changed)
	}
	for _, doc := range state.Topics {
		activity[doc.Name] = max(activity[doc.Name], doc.Recency())
	}
	rank := bumpRank(state, activity)
	sort.SliceStable(order, func(i, j int) bool {
		a, b := order[i], order[j]
		if blocks[a].UpdatedMs != blocks[b].UpdatedMs {
			return blocks[a].UpdatedMs > blocks[b].UpdatedMs
		}
		if activity[a] != activity[b] {
			return activity[a] > activity[b]
		}
		return rank[a] < rank[b]
	})
	// A closed topic with nothing waiting goes last, the most recently
	// closed first, and only a window of them renders (ClosedCap).
	closedAt := map[string]int{}
	for i, topic := range state.ClosedTopics {
		closedAt[topic] = i
	}
	var shown, capped []string
	for _, name := range order {
		if blocks[name].Closed && !blocks[name].waiting() {
			capped = append(capped, name)
		} else {
			shown = append(shown, name)
		}
	}
	sort.SliceStable(capped, func(i, j int) bool { return closedAt[capped[i]] > closedAt[capped[j]] })
	from, n := 0, ClosedCap
	if in.Closed != nil {
		shown = nil
		from, n = max(in.Closed.From, 0), max(in.Closed.N, 0)
	}
	from = min(from, len(capped))
	end := min(from+n, len(capped))
	shown = append(shown, capped[from:end]...)
	view.ClosedNext, view.ClosedMore = end, len(capped)-end
	// Nothing above reads Timeline or Asks, so only returned topics compute
	// them, and only the shown window is admitted to the timeline cache.
	var deferred []string
	if in.Closed == nil {
		deferred = capped[end:]
	}
	buildTimelines(blocks, shown, deferred, state.Items, inputs, in, heldSet, facts, tlCache)
	waiting := state.waitingTopicsFrom(in.Tickets, topicStates, declarations)
	loaded := map[string]bool{}
	for _, name := range shown {
		loaded[name] = true
	}
	for _, name := range order {
		block := blocks[name]
		block.Anchor = topicAnchor(name)
		w := waiting[name]
		block.WaitingReady = w.Ready
		block.WaitingDropped = w.HasDropped
		block.Dependencies = w.Targets
		for i := range block.Dependencies {
			dep := &block.Dependencies[i]
			if dep.Topic == "" {
				continue
			}
			if loaded[dep.Topic] {
				dep.Anchor = topicAnchor(dep.Topic)
			}
			if target := blocks[dep.Topic]; target != nil {
				waiter := DependencyView{Label: block.Label}
				if loaded[name] || in.Closed != nil && !block.Closed {
					waiter.Anchor = topicAnchor(name)
				}
				target.Waiters = append(target.Waiters, waiter)
			}
		}
	}
	for _, name := range shown {
		view.Topics = append(view.Topics, *blocks[name])
	}
	if in.Closed == nil {
		for _, name := range capped[end:] {
			view.DeferredTopics = append(view.DeferredTopics, *blocks[name])
		}
	}
	return view
}

// buildTimelines fills Timeline and Asks for the shown window, through the
// projection's timeline cache when one is supplied, and for deferred topics
// without admitting them. Cached views are private deep clones, and every hit
// returns a fresh deep clone, so callers may edit a returned View freely.
func buildTimelines(blocks map[string]*TopicView, shown, deferred []string, items []Item, inputs map[int][]inputHeader, in ViewInput, heldSet map[int]bool, facts map[string]topicFacts, tlCache *BoardDisplayProjection) {
	loc := in.Location
	if loc == nil {
		loc = time.Local
	}
	var warm *timelineWarmSnapshot
	var tracker *timelineAdmissionTracker
	if tlCache != nil {
		warm = tlCache.loadWarmSnapshot()
		if in.Closed == nil && tlCache.warm != nil {
			tlCache.warm.rendered.Store(true)
		}
		locs := tlCache.timelineLocs
		if warm != nil {
			locs = warm.locs
		}
		if slices.Contains(locs, loc) || len(locs) < maxCachedTimelineLocs {
			tracker = newTimelineAdmissionTracker(tlCache.timelineUsage, loc)
		}
	}
	for _, name := range shown {
		block := blocks[name]
		if tlCache != nil {
			if rev, hasRev := tlCache.topicRevs[name]; hasRev {
				if cached, ok := tlCache.lookupTimelineCached(warm, name, loc, rev); ok {
					cached.touch(tlCache.epoch)
					block.Timeline, block.Asks = cloneTimelineParts(cached.parts), cloneAskGroups(cached.asks)
					continue
				}
				parts, asks := timelineViewFacts(*block, items, inputs, in.Location, heldSet, facts[name].Timeline)
				if tlCache.onTimelineCompute != nil {
					tlCache.onTimelineCompute()
				}
				block.Timeline, block.Asks = parts, asks
				if tracker == nil {
					continue
				}
				// Estimates first: entries that cannot fit the immutable
				// base alone skip every clone.
				tlEst := estimateTimelineBytes(parts, asks)
				closedIdle := block.Closed && !block.waiting()
				if !tracker.fits(tlEst, closedIdle) {
					continue
				}
				streamEst := estimateStreamBytes(block.PanelRecaps, block.Stream, block.Older)
				retainStream := tlEst+streamEst <= maxCachedTimelineBytes && tracker.fits(tlEst+streamEst, closedIdle)
				v := &cachedTimelineView{
					entryRev:   rev.entryRev,
					itemsRev:   rev.itemsRev,
					holdRev:    tlCache.holdRev,
					parts:      cloneTimelineParts(parts),
					asks:       cloneAskGroups(asks),
					estBytes:   tlEst,
					closedIdle: closedIdle,
				}
				// Retain the stream master only when timeline+stream fits
				// the base; storeWarmedTimeline re-bounds against warm.
				if retainStream {
					if cs := newCachedStreamView(block.PanelRecaps, block.Stream, block.Older, block.Closed, streamEst); cs != nil {
						v.stream = cs
						v.estBytes += cs.estBytes
					}
				}
				v.lastUse.Store(tlCache.epoch)
				tracker.admit(name, v)
				continue
			}
		}
		block.Timeline, block.Asks = timelineViewFacts(*block, items, inputs, in.Location, heldSet, facts[name].Timeline)
	}
	// Deferred topics still render under LazyHistory (tail hydration and link
	// targets read their TopicHTML), so they are computed but never admitted.
	for _, name := range deferred {
		block := blocks[name]
		block.Timeline, block.Asks = timelineViewFacts(*block, items, inputs, in.Location, heldSet, facts[name].Timeline)
	}
	if tracker != nil {
		if missed := tracker.survivors(); len(missed) > 0 {
			tlCache.storeWarmedTimeline(loc, missed)
		}
	}
}

// Why a topic rose at its latest activity mark, strongest first.
const (
	bumpPolicy = iota // a policy or check item asked (added or re-asked) and still open
	bumpAck           // a technical or announced item asked and still open
	bumpDoc           // the topic body or recap changed
	bumpOther         // anything else: an answer, a close, an edit that asks nothing
)

// bumpRank maps each topic to the strongest reason it rose at its activity
// mark (the latest update that touched it). A topic with no reason recorded
// at that mark ranks bumpOther.
func bumpRank(state *State, activity map[string]int) map[string]int {
	rank := map[string]int{}
	bump := func(topic string, r int) {
		if cur, ok := rank[topic]; !ok || r < cur {
			rank[topic] = r
		}
	}
	for _, item := range state.Items {
		if item.Changed != activity[item.Topic] {
			continue
		}
		switch {
		case item.Asked == 0 || item.Asked != item.Changed || item.Status != StatusOpen:
			bump(item.Topic, bumpOther)
		case item.Class == ClassPolicy || item.Class == ClassCheck:
			bump(item.Topic, bumpPolicy)
		default:
			bump(item.Topic, bumpAck)
		}
	}
	for _, doc := range state.Topics {
		if at := activity[doc.Name]; at > 0 && (doc.Changed == at || doc.RecapChanged == at) {
			bump(doc.Name, bumpDoc)
		}
	}
	for topic := range activity {
		if _, ok := rank[topic]; !ok {
			rank[topic] = bumpOther
		}
	}
	return rank
}

// stampUpdated sets each block's latest change from the change times of its
// items, body, recap, and stream entries, and its recap's own update time
// (the latest agent log or panel recap, else the legacy recap); a time that does
// not parse (a store written before change times) counts as none.
func stampUpdated(state *State, blocks map[string]*TopicView, loc *time.Location) {
	stampUpdatedFacts(state, blocks, loc, collectTopicFacts(state))
}

func stampUpdatedFacts(state *State, blocks map[string]*TopicView, loc *time.Location, facts map[string]topicFacts) {
	if loc == nil {
		loc = time.Local
	}
	latest := map[string]time.Time{}
	touch := func(topic, at string) {
		if t, err := time.Parse(time.RFC3339, at); err == nil && t.After(latest[topic]) {
			latest[topic] = t
		}
	}
	for _, item := range state.Items {
		touch(item.Topic, item.ChangedAt)
	}
	for _, doc := range state.Topics {
		touch(doc.Name, doc.ChangedAt)
		touch(doc.Name, doc.RecapAt)
		touch(doc.Name, facts[doc.Name].UpdatedAt)
		// A stored topic recap wins over the head entry (TopicView.Summary).
		at, summary := doc.RecapAt, doc.Recap
		if head := facts[doc.Name].Head; head != nil && doc.Recap == "" {
			at, summary = head.At, head.Summary()
		}
		if t, err := time.Parse(time.RFC3339Nano, at); err == nil && summary != "" {
			block := blocks[doc.Name]
			block.RecapAt = t.UTC().Format(time.RFC3339)
			block.RecapMs = t.UnixMilli()
			block.RecapClock = t.In(loc).Format("15:04")
			block.RecapStamp = t.In(loc).Format("2006-01-02 15:04")
		}
	}
	for topic, t := range latest {
		block := blocks[topic]
		block.UpdatedAt = t.UTC().Format(time.RFC3339)
		block.UpdatedStamp = t.In(loc).Format("2006-01-02 15:04")
		block.UpdatedMs = t.UnixMilli()
		block.UpdatedClock = t.In(loc).Format("15:04")
	}
}

// recentSettled returns the IDs of the ExpandedSettled most recently settled
// items outside closed topics, counted board-wide. An assumed item rotates
// with them: the page shows it as a settled row. A check that stays in its
// topic's check list (inCheckList) takes no place among them.
func recentSettled(state *State) []int {
	type entry struct{ id, order int }
	var settled []entry
	for _, item := range state.Items {
		if (IsSettled(item.Status) || item.Status == StatusAssumed || item.Status == StatusCommented) && !inCheckList(item) && !state.topicClosed(item.Topic) {
			settled = append(settled, entry{item.ID, state.settleOrder(item)})
		}
	}
	sort.Slice(settled, func(i, j int) bool { return settled[i].order > settled[j].order })
	if len(settled) > ExpandedSettled {
		settled = settled[:ExpandedSettled]
	}
	ids := make([]int, len(settled))
	for i, e := range settled {
		ids[i] = e.id
	}
	return ids
}

// inCheckList reports whether item belongs to its topic's check list
// (TopicView.Checks): a check that is open, answered, or assumed.
func inCheckList(item Item) bool {
	if item.Class != ClassCheck {
		return false
	}
	switch item.Status {
	case StatusOpen, StatusAnswered, StatusAssumed:
		return true
	}
	return false
}

func itemView(item Item) ItemView {
	iv := ItemView{
		ID:          item.ID,
		Label:       FormatID(item.ID),
		Class:       item.Class,
		Status:      item.Status,
		Title:       item.Title,
		Rationale:   item.Rationale,
		Answer:      item.Answer,
		AnswerQuote: item.AnswerQuote,
		AnsweredAt:  item.AnsweredAt,
		Links:       item.Links,
	}
	// Older writers may have stored choices on other classes. Hide them in
	// every rendering without changing the authoritative item or its answer.
	if item.Class != ClassPolicy {
		return iv
	}
	count := len(item.Options)
	if item.Recommendation != "" {
		iv.RecLetter, iv.RecText = SplitLetter(item.Recommendation, count)
	}
	if item.Answer != "" && count > 0 {
		iv.AnswerLetter, iv.AnswerText = SplitLetter(item.Answer, count)
	}
	for i, option := range item.Options {
		letter := OptionLetterFor(i)
		iv.Options = append(iv.Options, OptionView{
			Letter:      letter,
			Text:        option,
			Recommended: letter == iv.RecLetter,
			Picked:      item.Status != StatusOpen && letter == iv.AnswerLetter,
		})
	}
	return iv
}
