package wswhiteboard

import "time"

// cachedStreamView is the immutable per-topic master of one
// streamViewFacts result (PanelRecaps/latest, Stream and Older pages) for
// one (entryRev, itemsRev, holdRev, loc) revision. It rides inside
// cachedTimelineView so the stream shares the timeline cache's published
// base map, atomic warm snapshot, harvest across generations, filtered
// projections, retirement, and the shared 128-entry / 4 MiB / 30-closed /
// 4-loc budgets. Readers always receive a fresh deep clone (cloneOut);
// nothing here aliases a returned View, and the master never aliases the
// view it was captured from: admission clones on the way in, hits clone on
// the way out, both through cloneEntryView (Entry payloads, Item,
// PairedReply and Diff, edits included).
//
// closed is tracked independently of the timeline entry's closedIdle
// eviction class because streamViewFacts derives EntryView.Open for the
// latest panels from it; a closed flip with unchanged revisions must miss.
type cachedStreamView struct {
	latest   []EntryView
	stream   EntryPage
	older    []EntryPage
	closed   bool
	estBytes int
}

// newCachedStreamView deep-clones a freshly computed stream result into an
// immutable cache master for the caller's precomputed estimate. It returns
// nil without cloning when the estimate alone exceeds the shared byte
// budget: oversized streams are simply never retained.
func newCachedStreamView(latest []EntryView, stream EntryPage, older []EntryPage, closed bool, est int) *cachedStreamView {
	if est > maxCachedTimelineBytes {
		return nil
	}
	return &cachedStreamView{
		latest:   cloneEntryViews(latest),
		stream:   cloneEntryPage(stream),
		older:    cloneEntryPages(older),
		closed:   closed,
		estBytes: est,
	}
}

// cloneOut returns a fresh deep clone of the master for one returned View,
// so caller mutation can never reach the cached master or a later hit.
func (s *cachedStreamView) cloneOut() ([]EntryView, EntryPage, []EntryPage) {
	return cloneEntryViews(s.latest), cloneEntryPage(s.stream), cloneEntryPages(s.older)
}

// lookupStreamCached resolves the stream master for one topic through the
// same published-base plus warm-snapshot lookup as the timeline cache,
// additionally requiring a retained stream whose closed flag matches.
// A nil loc normalizes to time.Local, exactly as the timeline key does.
func (p *BoardDisplayProjection) lookupStreamCached(warm *timelineWarmSnapshot, topic string, loc *time.Location, rev topicRevision, closed bool) *cachedStreamView {
	if loc == nil {
		loc = time.Local
	}
	v, ok := p.lookupTimelineCached(warm, topic, loc, rev)
	if !ok || v.stream == nil || v.stream.closed != closed {
		return nil
	}
	return v.stream
}

// streamViewFactsCached is streamViewFacts through the projection's
// per-topic stream cache: on a hit it returns a deep clone of the master,
// on a miss it computes exactly as streamViewFacts does (Historical and
// Mockup guards inside streamViewFacts still precede any diff). Caching
// is active only when tlCache is supplied — BuildProjectedView supplies
// it only for topicRevs != nil projections whose held set matches — and
// the topic carries a revision. Admission does not happen here: only
// shown topics are retained, later in buildTimelines, so deferred rows
// are never cloned just for the cache.
func streamViewFactsCached(tlCache *BoardDisplayProjection, doc TopicDoc, closed bool, loc *time.Location, items []ItemView, facts streamFacts) ([]EntryView, EntryPage, []EntryPage) {
	if loc == nil {
		loc = time.Local
	}
	if tlCache != nil {
		if rev, ok := tlCache.topicRevs[doc.Name]; ok {
			if cs := tlCache.lookupStreamCached(tlCache.loadWarmSnapshot(), doc.Name, loc, rev, closed); cs != nil {
				return cs.cloneOut()
			}
		}
	}
	return streamViewFacts(doc, closed, loc, items, facts)
}

func cloneEntryViews(in []EntryView) []EntryView {
	if in == nil {
		return nil
	}
	out := make([]EntryView, len(in))
	for i := range in {
		out[i] = cloneEntryView(in[i])
	}
	return out
}

func cloneEntryPages(in []EntryPage) []EntryPage {
	if in == nil {
		return nil
	}
	out := make([]EntryPage, len(in))
	for i := range in {
		out[i] = cloneEntryPage(in[i])
	}
	return out
}

// estimateStreamBytes conservatively accounts one stream master's
// residency: fixed per-page overhead plus, per entry in stream and older,
// estimateEntryViewBytes (which counts the entry text and payloads, the
// retained diff old text, its edit storage, the paired reply and the
// projected item). Every entry in latest (PanelRecaps) also appears in
// stream or older sharing its immutable string payloads, so latest charges
// only fixed per-element struct/slice overhead rather than double-counting
// entry payloads.
func estimateStreamBytes(latest []EntryView, stream EntryPage, older []EntryPage) int {
	n := 128 + len(latest)*256
	n += estimateEntryPageBytes(stream)
	for i := range older {
		n += estimateEntryPageBytes(older[i])
	}
	return n
}

func estimateEntryPageBytes(p EntryPage) int {
	n := 128
	for i := range p.Runs {
		n += 128 + estimateEntryViewBytes(&p.Runs[i].Entry)
		for j := range p.Runs[i].Systems {
			n += estimateEntryViewBytes(&p.Runs[i].Systems[j])
		}
	}
	return n
}
