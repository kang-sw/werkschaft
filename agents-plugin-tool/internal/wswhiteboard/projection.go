package wswhiteboard

import (
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Tail-bound display projection: the contract shared by the live dashboard
// read path, the board DB, and the /topic history route.
//
// A BoardDisplayProjection is an immutable, concurrency-safe read model of
// one board generation. It is never a truncated State handed to BuildView:
// it carries every non-entry field of the board (topic metadata, order,
// labels, close state, every item and hold) and, per topic, only a bounded
// entry selection plus exact facts derived from the topic's complete
// history:
//
//   - entries: at most DisplayTail most recent entries by entry_seq, plus
//     the extra entries the visible render needs regardless of age (the
//     current agent line, newest renderable entry, every current named panel
//     version and the predecessor a current-panel diff compares against,
//     the ask or comment events open items point at, and both payloads of
//     every selected paired reply/version);
//   - facts: exact renderable/log/panel-version counts, panel version
//     numbering, gap counts and clocks, item ask/answer/comment links,
//     topic state, waiting declaration, agent and topic relations, latest
//     agent/summary selections, update stamps, image paths and the stored
//     panel set, so that nothing visible depends on omitted entries.
//
// Equality contract: for every State s and tail t >= 1, the LazyHistory
// render of BuildProjectedView(ProjectState(s, t), in) equals the
// LazyHistory render of BuildView(s, in) byte for byte (every topic unit,
// data-th hash, and the board shell). BuildView keeps its signature and
// derives the same facts from the complete State, so both paths share one
// view builder. Internal reuse revisions (topicRevision) may differ.
//
// Visible rule (both paths): a topic's live timeline rows are the current
// agent line plus the latest Entry.Seq batch restricted to the topic's last
// DisplayTail entries by entry_seq, plus the newest renderable entry even
// when hidden raw entries push it outside the tail. The newest version of a
// named panel in that latest batch also stays live if the cap pushed it
// before the tail; a current panel from an older batch keeps its existing gap
// placement.
// Everything else is a gap whose count and clocks are exact.
// A lazy gap carries its exclusive entry_seq bounds as data-after (the
// live row before it, 0 when leading) and data-before (the live row after
// it).
//
// Cursor key: entry_seq, the numeric part of an entry ID ("e123" -> 123),
// which is globally unique per board (board_db.go entries.entry_seq). The
// per-update Entry.Seq batch number is never a cursor.
//
// <ws:wref> targets outside the selection resolve through a lookup backed
// by entries.entry_id point reads (memory when the board is fully loaded),
// cached per generation, never by scanning all entries.

// DisplayTail is N: the most recent history entries a projection keeps per
// topic, the visible cap of an oversized latest batch, the default /topic
// range page size, and the default tail-mode size.
const DisplayTail = 50

// RangeLimitMax is the hard maximum rows per topic of one /topic range page
// or tail-mode answer.
const RangeLimitMax = 200

// ClampDisplayLimit clamps an explicitly requested range limit or tail size
// into [1, RangeLimitMax]. An absent parameter selects DisplayTail before
// clamping applies.
func ClampDisplayLimit(n int) int {
	return min(max(n, 1), RangeLimitMax)
}

// maxCachedTimelineLocs bounds the number of distinct *time.Location entries
// retained in a published projection's per-topic timeline cache.
const maxCachedTimelineLocs = 4

// Hard per-board budgets on a projection's atomic timeline-cache snapshot.
// Closed idle topics (closed, nothing waiting) retire first, oldest
// admission first; then active topics, oldest first.
const (
	maxCachedTimelineEntries       = 128
	maxCachedClosedTimelineEntries = ClosedCap
	maxCachedTimelineBytes         = 4 << 20
)

// timelineAdmitSeq orders cache admissions; projectionEpochSeq orders
// published projections. Both are process-wide and monotonic.
var timelineAdmitSeq, projectionEpochSeq atomic.Uint64

type topicRevision struct {
	entryRev uint64
	itemsRev uint64
}

type timelineTopicLocKey struct {
	topic string
	loc   *time.Location
}

// cachedTimelineView is immutable once admitted except lastUse. parts and
// asks are private deep clones; readers always receive a fresh deep clone.
// stream, when retained, is the per-topic streamViewFacts master sharing
// this entry's revisions, budgets and retirement (see stream_cache.go);
// its bytes are included in estBytes. Entries admitted without a stream
// (oversized, or hand-built) keep serving timelines exactly as before.
type cachedTimelineView struct {
	entryRev   uint64
	itemsRev   uint64
	holdRev    uint64
	parts      []timelinePart
	asks       []askGroup
	stream     *cachedStreamView
	estBytes   int
	closedIdle bool
	admitSeq   uint64
	// lastUse is the newest projection epoch that admitted or hit the entry.
	lastUse atomic.Uint64
}

func (v *cachedTimelineView) touch(epoch uint64) {
	for {
		cur := v.lastUse.Load()
		if cur >= epoch || v.lastUse.CompareAndSwap(cur, epoch) {
			return
		}
	}
}

func (v *cachedTimelineView) withClosedIdle(idle bool) *cachedTimelineView {
	cp := &cachedTimelineView{
		entryRev: v.entryRev, itemsRev: v.itemsRev, holdRev: v.holdRev,
		parts: v.parts, asks: v.asks, stream: v.stream, estBytes: v.estBytes,
		closedIdle: idle, admitSeq: v.admitSeq,
	}
	cp.lastUse.Store(v.lastUse.Load())
	return cp
}

type timelineCacheUsage struct {
	entries     int
	closed      int
	bytes       int
	closedBytes int
}

func (u *timelineCacheUsage) add(v *cachedTimelineView, sign int) {
	u.entries += sign
	u.bytes += sign * v.estBytes
	if v.closedIdle {
		u.closed += sign
		u.closedBytes += sign * v.estBytes
	}
}

func (u timelineCacheUsage) activeEntries() int { return u.entries - u.closed }
func (u timelineCacheUsage) activeBytes() int   { return u.bytes - u.closedBytes }

func (u timelineCacheUsage) over() bool {
	return u.entries > maxCachedTimelineEntries || u.closed > maxCachedClosedTimelineEntries || u.bytes > maxCachedTimelineBytes
}

// timelineUsageOf recounts a map from scratch; production paths use the
// maintained counters on timelineCacheSet instead. Tests use it as an
// independent residency check.
func timelineUsageOf(m map[timelineTopicLocKey]*cachedTimelineView) timelineCacheUsage {
	var u timelineCacheUsage
	for _, v := range m {
		u.add(v, 1)
	}
	return u
}

// closedIdleTopics mirrors TopicView's Closed && !waiting(): closed topics
// with no open item. It only orders eviction, never decides validity.
func closedIdleTopics(meta *State) map[string]bool {
	if meta == nil || len(meta.ClosedTopics) == 0 {
		return nil
	}
	idle := make(map[string]bool, len(meta.ClosedTopics))
	for _, name := range meta.ClosedTopics {
		idle[name] = true
	}
	for _, item := range meta.Items {
		if item.Status == StatusOpen {
			delete(idle, item.Topic)
		}
	}
	return idle
}

type timelineWarmSnapshot struct {
	entries map[timelineTopicLocKey]*cachedTimelineView
	locs    []*time.Location
	usage   timelineCacheUsage
	activeQ []timelineQueueItem
	closedQ []timelineQueueItem
}

// timelineWarmCache holds the leaf mutex and atomic warm snapshot pointer on
// the heap so BoardDisplayProjection stays safely shallow-copyable (e.g.
// entry_body.go and range_rows.go copy *BoardDisplayProjection by value).
type timelineWarmCache struct {
	warmMu   sync.Mutex // leaf lock; never acquires BoardDB.mu
	warmSnap atomic.Pointer[timelineWarmSnapshot]
	// rendered records a default-window (in.Closed == nil) view build.
	rendered atomic.Bool
}

// BoardDisplayProjection owns board metadata and a bounded entry selection for
// one generation. Its fields are private: constructors publish it once and
// callers may build views concurrently. Entry payloads are immutable values;
// ProjectState shares those payloads rather than cloning the complete ledger.
type BoardDisplayProjection struct {
	board           State
	topics          []displayTopic
	references      ReferenceLookup
	lookup          EntryLookup
	priorLookup     PanelPriorLookup
	priorMetaLookup PanelPriorLookup
	held            []int
	tail            int
	imagePaths      []string
	history         *historyContext

	topicRevs         map[string]topicRevision
	holdRev           uint64
	epoch             uint64
	warm              *timelineWarmCache
	onTimelineCompute func()
}

type displayTopic struct {
	Metadata TopicDoc
	Entries  []Entry
	Facts    topicFacts
}

// EntryTarget is a point-read result, including the owning topic for reference
// navigation. Entry and its nested payloads must remain immutable.
type EntryTarget struct {
	Topic string
	Entry Entry
}

// EntryLookup resolves only requested durable entry IDs. Implementations must
// permit concurrent reads and remain bound to the projection's generation.
type EntryLookup func(ids []string) map[string]EntryTarget

// ProjectState constructs an immutable display projection from a fully loaded
// board. tail >= 1 selects both the retained tail and the visible batch cap;
// nonpositive values use DisplayTail. This oracle/warm constructor computes
// facts once from complete history. DB constructors can supply the same topic
// facts and selections without loading that history.
func ProjectState(s State, tail int) *BoardDisplayProjection {
	if tail < 1 {
		tail = DisplayTail
	}
	return projectState(s, tail, collectTopicFactsTail(&s, tail))
}

// projectState is ProjectState with pre-collected facts for s. Facts must
// be derived from s itself, never another state. Each topic's facts are
// selected first and only retained graphs deep-copied
// (detachSelectedTopicFacts), so the projection never aliases them.
func projectState(s State, tail int, facts map[string]topicFacts) *BoardDisplayProjection {
	if tail < 1 {
		tail = DisplayTail
	}
	index := map[string]projectionEntryLocation{}
	topics, metadata := selectDisplayTopics(s, tail, facts, index)
	lookup := func(ids []string) map[string]EntryTarget {
		out := make(map[string]EntryTarget, len(ids))
		for _, id := range ids {
			if at, ok := index[id]; ok {
				out[id] = EntryTarget{at.topic, *at.entry}
			}
		}
		return out
	}
	stateCopy := s
	priorLookup := func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
		if len(reqs) == 0 {
			return nil
		}
		out := make(map[PanelPriorRequest]PanelPriorRevision, len(reqs))
		for _, req := range reqs {
			if _, done := out[req]; done {
				continue
			}
			out[req] = findPanelPriorInState(&stateCopy, req)
		}
		return out
	}
	priorMetaLookup := func(reqs []PanelPriorRequest) map[PanelPriorRequest]PanelPriorRevision {
		if len(reqs) == 0 {
			return nil
		}
		out := make(map[PanelPriorRequest]PanelPriorRevision, len(reqs))
		for _, req := range reqs {
			if _, done := out[req]; done {
				continue
			}
			rev := findPanelPriorInState(&stateCopy, req)
			out[req] = PanelPriorRevision{EntryID: rev.EntryID, HasPrior: rev.HasPrior, Mockup: rev.Mockup}
		}
		return out
	}
	p := newDisplayProjection(metadata, topics, newNonEntryReferenceLookup(&s), lookup, nil, tail, FileImagePaths(&s))
	p.priorLookup = priorLookup
	p.priorMetaLookup = priorMetaLookup
	return p
}

type projectionEntryLocation struct {
	topic string
	entry *Entry
}

// Display rebuilds need only the selected topics. They maintain their own
// references and point reads, so they can omit the entry index entirely.
func selectDisplayTopics(s State, tail int, facts map[string]topicFacts, index map[string]projectionEntryLocation) ([]displayTopic, State) {
	metadata := boardMetadata(&s)
	var topics []displayTopic
	for _, doc := range s.Topics {
		src := facts[doc.Name]
		keep := map[string]bool{}
		lastRenderable := ""
		ids := make([]int, 0, len(doc.Entries))
		for i := range doc.Entries {
			e := &doc.Entries[i]
			if index != nil {
				index[e.ID] = projectionEntryLocation{doc.Name, e}
			}
			if renderableEntry(*e) {
				lastRenderable = e.ID
			}
			ids = append(ids, folderNumber(e.ID, "e"))
		}
		slices.Sort(ids)
		cutoff := 0
		if len(ids) > tail {
			cutoff = ids[len(ids)-tail]
		}
		for _, e := range doc.Entries {
			if folderNumber(e.ID, "e") >= cutoff {
				keep[e.ID] = true
			}
		}
		if lastRenderable != "" {
			keep[lastRenderable] = true
		}
		if src.Stream.LatestMessageEntry != "" {
			keep[src.Stream.LatestMessageEntry] = true
		}
		if src.Stream.LatestAgent != nil {
			keep[src.Stream.LatestAgent.ID] = true
		}
		if src.Head != nil {
			keep[src.Head.ID] = true
		}
		for _, panel := range src.Stream.Panels {
			keep[panel.Latest.ID] = true
			keep[panel.Prior.ID] = true
		}
		for _, item := range s.Items {
			if item.Topic == doc.Name && item.Status == StatusOpen {
				keep[src.Timeline.FirstAsk[item.ID]] = true
				if e, ok := src.Timeline.Comments[item.ID]; ok {
					keep[e.ID] = true
				}
			}
		}
		for id := range src.Timeline.Anchors {
			keep[id] = true
		}
		extendPairSelection(keep, src.Stream)
		var entries []Entry
		for _, e := range doc.Entries {
			if keep[e.ID] {
				entries = append(entries, e)
			}
		}
		f := detachSelectedTopicFacts(selectTopicFacts(src, entries))
		meta := metadata.Topics[len(topics)]
		topics = append(topics, displayTopic{Metadata: meta, Entries: entries, Facts: f})
	}
	// Keep facts for legacy item-only topics too.
	for name, f := range facts {
		if !slices.ContainsFunc(s.Topics, func(d TopicDoc) bool { return d.Name == name }) {
			topics = append(topics, displayTopic{Metadata: TopicDoc{Name: name}, Facts: cloneTopicFacts(f)})
		}
	}
	return topics, metadata
}

// newDisplayProjection is the decomposable DB construction seam. Metadata has
// no entries. Topic facts are complete-history facts with Versions/CreatedAt/
// FirstBatch/Changed/Inputs/Replies/Embeds restricted to selected rows. Spans
// retain every exact gap shell. Inputs are owned or immutable after publication.
func newDisplayProjection(metadata State, topics []displayTopic, references ReferenceLookup, lookup EntryLookup, held []int, tail int, imagePaths []string) *BoardDisplayProjection {
	return &BoardDisplayProjection{board: metadata, topics: topics, references: references, lookup: lookup, held: held, tail: tail, imagePaths: imagePaths}
}

// harvestTimelineCache carries prev's still-valid timeline entries into the
// next projection under the per-board budgets. closedIdle is re-evaluated
// from nextMeta. When prev rendered a default window, closed idle entries it
// neither hit nor admitted have rotated out of that window and retire.
func harvestTimelineCache(prev *BoardDisplayProjection, nextMeta *State, topicRevs map[string]topicRevision, holdRev uint64) (*timelineCacheSet, []*time.Location) {
	if prev == nil || prev.holdRev != holdRev {
		return nil, nil
	}
	idleTopics := closedIdleTopics(nextMeta)
	rendered := prev.warm != nil && prev.warm.rendered.Load()
	out := newTimelineCacheSet()
	var locs []*time.Location
	add := func(src *timelineCacheSet) {
		if src == nil {
			return
		}
		src.forEachInAdmitOrder(func(k timelineTopicLocKey, v *cachedTimelineView) {
			if v == nil || v.holdRev != holdRev {
				return
			}
			rev, ok := topicRevs[k.topic]
			if !ok || v.entryRev != rev.entryRev || v.itemsRev != rev.itemsRev {
				return
			}
			idle := idleTopics[k.topic]
			if idle && rendered && v.lastUse.Load() < prev.epoch {
				return
			}
			if idle != v.closedIdle {
				v = v.withClosedIdle(idle)
			}
			if !slices.Contains(locs, k.loc) {
				if len(locs) >= maxCachedTimelineLocs {
					return
				}
				locs = append(locs, k.loc)
			}
			out.add(k, v)
		})
	}
	if warm := prev.loadWarmSnapshot(); warm != nil {
		add(&timelineCacheSet{entries: warm.entries, usage: warm.usage, active: warm.activeQ, closed: warm.closedQ})
	}
	out.enforce()
	return out, locs
}

func (p *BoardDisplayProjection) filterTopics(names []string) *BoardDisplayProjection {
	wanted := make(map[string]bool, len(names))
	for _, name := range names {
		wanted[name] = true
	}
	var topics []displayTopic
	for _, t := range p.topics {
		if wanted[t.Metadata.Name] {
			topics = append(topics, t)
		}
	}
	var filteredRevs map[string]topicRevision
	if p.topicRevs != nil {
		filteredRevs = make(map[string]topicRevision, len(topics))
		for _, t := range topics {
			if rev, ok := p.topicRevs[t.Metadata.Name]; ok {
				filteredRevs[t.Metadata.Name] = rev
			}
		}
	}
	out := newTimelineCacheSet()
	var tlLocs []*time.Location
	copyFrom := func(src *timelineCacheSet) {
		if src == nil {
			return
		}
		src.forEachInAdmitOrder(func(k timelineTopicLocKey, v *cachedTimelineView) {
			if !wanted[k.topic] || v == nil {
				return
			}
			if !slices.Contains(tlLocs, k.loc) {
				if len(tlLocs) >= maxCachedTimelineLocs {
					return
				}
				tlLocs = append(tlLocs, k.loc)
			}
			out.add(k, v)
		})
	}
	if warm := p.loadWarmSnapshot(); warm != nil {
		copyFrom(&timelineCacheSet{entries: warm.entries, usage: warm.usage, active: warm.activeQ, closed: warm.closedQ})
	}
	out.enforce()
	filtered := &BoardDisplayProjection{
		board:             p.board,
		topics:            topics,
		references:        p.references,
		lookup:            p.lookup,
		priorLookup:       p.priorLookup,
		priorMetaLookup:   p.priorMetaLookup,
		held:              p.held,
		tail:              p.tail,
		imagePaths:        p.imagePaths,
		topicRevs:         filteredRevs,
		holdRev:           p.holdRev,
		epoch:             projectionEpochSeq.Add(1),
		warm:              &timelineWarmCache{},
		onTimelineCompute: p.onTimelineCompute,
	}
	filtered.setTimelineBase(out, tlLocs...)
	return filtered
}

func (p *BoardDisplayProjection) loadWarmSnapshot() *timelineWarmSnapshot {
	if p == nil || p.warm == nil {
		return nil
	}
	return p.warm.warmSnap.Load()
}

func (p *BoardDisplayProjection) lookupTimelineCached(warm *timelineWarmSnapshot, topic string, loc *time.Location, rev topicRevision) (*cachedTimelineView, bool) {
	if warm == nil || warm.entries == nil {
		return nil, false
	}
	key := timelineTopicLocKey{topic: topic, loc: loc}
	if v := warm.entries[key]; v != nil && v.entryRev == rev.entryRev && v.itemsRev == rev.itemsRev && v.holdRev == p.holdRev {
		return v, true
	}
	return nil, false
}

func (p *BoardDisplayProjection) storeWarmedTimeline(loc *time.Location, missed []timelineAdmission) {
	if len(missed) == 0 || p.warm == nil {
		return
	}
	p.warm.warmMu.Lock()
	defer p.warm.warmMu.Unlock()

	old := p.warm.warmSnap.Load()
	var locs []*time.Location
	var oldEntries map[timelineTopicLocKey]*cachedTimelineView
	var oldUsage timelineCacheUsage
	if old != nil {
		locs = old.locs
		oldEntries = old.entries
		oldUsage = old.usage
	}

	locPresent := slices.Contains(locs, loc)
	if !locPresent && len(locs) >= maxCachedTimelineLocs {
		return
	}

	// Pre-check before cloning old's map and queues: if every candidate is
	// already resident, oversized, or a closedIdle entry that cannot fit
	// alongside resident active usage, leave the published snapshot untouched.
	hasCandidate := false
	for _, m := range missed {
		v := m.view
		if v == nil || v.estBytes > maxCachedTimelineBytes {
			continue
		}
		key := timelineTopicLocKey{topic: m.topic, loc: loc}
		existing := oldEntries[key]
		if existing != nil && existing.entryRev == v.entryRev && existing.itemsRev == v.itemsRev && existing.holdRev == v.holdRev {
			continue
		}
		if v.closedIdle {
			activeEntries, activeBytes := oldUsage.activeEntries(), oldUsage.activeBytes()
			if existing != nil && !existing.closedIdle {
				activeEntries--
				activeBytes -= existing.estBytes
			}
			if maxCachedClosedTimelineEntries <= 0 ||
				activeEntries+1 > maxCachedTimelineEntries ||
				activeBytes+v.estBytes > maxCachedTimelineBytes {
				continue
			}
		}
		hasCandidate = true
		break
	}
	if !hasCandidate {
		return
	}

	var set *timelineCacheSet
	if old != nil {
		set = timelineCacheSetFrom(old.entries, old.usage, old.activeQ, old.closedQ)
	} else {
		set = newTimelineCacheSet()
	}
	var addedKeys []timelineTopicLocKey
	var addedSeqs []uint64
	for _, m := range missed {
		v := m.view
		if v == nil || v.estBytes > maxCachedTimelineBytes {
			continue
		}
		key := timelineTopicLocKey{topic: m.topic, loc: loc}
		existing := set.get(key)
		if existing != nil && existing.entryRev == v.entryRev && existing.itemsRev == v.itemsRev && existing.holdRev == v.holdRev {
			continue
		}
		if v.closedIdle {
			activeEntries, activeBytes := set.usage.activeEntries(), set.usage.activeBytes()
			if existing != nil && !existing.closedIdle {
				activeEntries--
				activeBytes -= existing.estBytes
			}
			if maxCachedClosedTimelineEntries <= 0 ||
				activeEntries+1 > maxCachedTimelineEntries ||
				activeBytes+v.estBytes > maxCachedTimelineBytes {
				continue
			}
		}
		// Final admission sequence under warmMu: concurrent warmers then
		// publish in queue order. The entry is still private here.
		v.admitSeq = timelineAdmitSeq.Add(1)
		set.add(key, v)
		addedKeys = append(addedKeys, key)
		addedSeqs = append(addedSeqs, v.admitSeq)
	}
	if len(addedKeys) == 0 {
		return
	}

	// Combined budgets apply across the entire snapshot; the previous
	// warmSnap stays immutable for concurrent readers that loaded it before
	// this replacement is published.
	set.enforce()
	survived := false
	for i, key := range addedKeys {
		if cur := set.entries[key]; cur != nil && cur.admitSeq == addedSeqs[i] {
			survived = true
			break
		}
	}
	if !survived {
		return
	}

	nextLocs := locs
	if !locPresent {
		nextLocs = make([]*time.Location, len(locs)+1)
		copy(nextLocs, locs)
		nextLocs[len(locs)] = loc
	}
	activeQ, closedQ := set.publishQueues()
	p.warm.warmSnap.Store(&timelineWarmSnapshot{entries: set.entries, locs: nextLocs, usage: set.usage, activeQ: activeQ, closedQ: closedQ})
}

// BuildProjectedView uses the same fact-consuming builder as BuildView.
// The selection only carries lazy history; full-topic/range constructors must
// supply their requested entries explicitly rather than treating this as State.
func BuildProjectedView(p *BoardDisplayProjection, in ViewInput) View {
	if p == nil {
		return View{}
	}
	if p.history != nil {
		return p.historyView(in)
	}
	observeView(in, "build-projected-view/full")
	board := p.board
	board.Topics = make([]TopicDoc, 0, len(p.topics))
	facts := make(map[string]topicFacts, len(p.topics))
	present := make(map[string]bool, len(p.board.Topics))
	for _, doc := range p.board.Topics {
		present[doc.Name] = true
	}
	for _, t := range p.topics {
		doc := t.Metadata
		doc.Entries = t.Entries
		// Legacy item-only topics must remain absent from the metadata list.
		if present[doc.Name] {
			board.Topics = append(board.Topics, doc)
		}
		facts[doc.Name] = t.Facts
	}
	var tlCache *BoardDisplayProjection
	if p.topicRevs != nil && (in.Held == nil || slices.Equal(in.Held, p.held)) {
		tlCache = p
	}
	if in.Held == nil {
		in.Held = p.held
	}
	return buildViewFactsWithTimelineCache(&board, in, facts, p.projectedReferences(board, in), tlCache)
}
