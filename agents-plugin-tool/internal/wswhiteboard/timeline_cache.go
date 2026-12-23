package wswhiteboard

import (
	"maps"
	"slices"
	"time"
)

// timelineQueueItem is one admission in a FIFO eviction queue. seq is the
// entry's admitSeq at admission; a queue slot whose seq no longer matches
// the live entry for its key is stale (the key was replaced) and is skipped
// when popped.
type timelineQueueItem struct {
	key timelineTopicLocKey
	seq uint64
}

// timelineCacheSet is a bounded timeline-cache collection with maintained
// counters and per-class FIFO eviction queues ordered by admitSeq. It is
// the construction builder for inherited and warm snapshots: callers add
// entries in admission order, then enforce once. No operation rescans or
// sorts the collection to decide evictions.
type timelineCacheSet struct {
	entries map[timelineTopicLocKey]*cachedTimelineView
	usage   timelineCacheUsage
	active  []timelineQueueItem
	closed  []timelineQueueItem
}

func newTimelineCacheSet() *timelineCacheSet {
	return &timelineCacheSet{entries: map[timelineTopicLocKey]*cachedTimelineView{}}
}

// timelineCacheSetFrom clones a published snapshot (entries map plus its
// maintained usage and queues) into a mutable builder set.
func timelineCacheSetFrom(entries map[timelineTopicLocKey]*cachedTimelineView, usage timelineCacheUsage, active, closed []timelineQueueItem) *timelineCacheSet {
	return &timelineCacheSet{
		entries: maps.Clone(entries),
		usage:   usage,
		active:  slices.Clone(active),
		closed:  slices.Clone(closed),
	}
}

func (s *timelineCacheSet) get(key timelineTopicLocKey) *cachedTimelineView {
	if s == nil {
		return nil
	}
	return s.entries[key]
}

// add inserts v under key, appended to its class queue. Callers add in
// admitSeq order, so each queue stays admission-ordered.
func (s *timelineCacheSet) add(key timelineTopicLocKey, v *cachedTimelineView) {
	if v == nil {
		return
	}
	if s.entries == nil {
		s.entries = map[timelineTopicLocKey]*cachedTimelineView{}
	}
	if old := s.entries[key]; old != nil {
		s.usage.add(old, -1)
	}
	s.entries[key] = v
	s.usage.add(v, 1)
	item := timelineQueueItem{key: key, seq: v.admitSeq}
	if v.closedIdle {
		s.closed = append(s.closed, item)
	} else {
		s.active = append(s.active, item)
	}
}

// enforce evicts until base plus this set fits every budget, oldest closed
// admission first, then oldest active. Base entries are counted, never
// evicted. Each eviction is a queue-front pop.
func (s *timelineCacheSet) enforce(base timelineCacheUsage) {
	total := base
	total.addUsage(s.usage)
	for total.over() {
		evicted := false
		if len(s.closed) > 0 {
			evicted = s.popFront(&s.closed, &total)
		}
		if !evicted && len(s.active) > 0 {
			evicted = s.popFront(&s.active, &total)
		}
		if !evicted {
			break
		}
	}
}

// popFront removes the oldest live entry, zeroing and reslicing past each
// consumed slot so dead slots/keys stay unretained; a drained queue is nil.
func (s *timelineCacheSet) popFront(queue *[]timelineQueueItem, total *timelineCacheUsage) bool {
	for len(*queue) > 0 {
		item := (*queue)[0]
		(*queue)[0] = timelineQueueItem{}
		*queue = (*queue)[1:]
		if len(*queue) == 0 {
			*queue = nil
		}
		v := s.entries[item.key]
		if v == nil || v.admitSeq != item.seq {
			continue // stale slot from a replaced key
		}
		delete(s.entries, item.key)
		s.usage.add(v, -1)
		total.add(v, -1)
		return true
	}
	return false
}

// publishQueues returns the live queue items (stale slots dropped) for a
// snapshot being published from this set.
func (s *timelineCacheSet) publishQueues() (active, closed []timelineQueueItem) {
	live := func(queue []timelineQueueItem) []timelineQueueItem {
		var out []timelineQueueItem
		for _, item := range queue {
			if v := s.entries[item.key]; v != nil && v.admitSeq == item.seq {
				out = append(out, item)
			}
		}
		return out
	}
	return live(s.active), live(s.closed)
}

// forEachInAdmitOrder merges the two admission-ordered queues by admitSeq
// without sorting. It only reads the set.
func (s *timelineCacheSet) forEachInAdmitOrder(fn func(key timelineTopicLocKey, v *cachedTimelineView)) {
	if s == nil {
		return
	}
	i, j := 0, 0
	for i < len(s.active) || j < len(s.closed) {
		var item timelineQueueItem
		switch {
		case j >= len(s.closed):
			item = s.active[i]
			i++
		case i >= len(s.active):
			item = s.closed[j]
			j++
		case s.active[i].seq <= s.closed[j].seq:
			item = s.active[i]
			i++
		default:
			item = s.closed[j]
			j++
		}
		if v := s.entries[item.key]; v != nil && v.admitSeq == item.seq {
			fn(item.key, v)
		}
	}
}

func (u *timelineCacheUsage) addUsage(o timelineCacheUsage) {
	u.entries += o.entries
	u.closed += o.closed
	u.bytes += o.bytes
}

// setTimelineBase publishes set as p's inherited base cache: the entries
// map tests and lookups read, plus its maintained counters and queues.
func (p *BoardDisplayProjection) setTimelineBase(s *timelineCacheSet) {
	if s == nil {
		p.timelineCache = nil
		p.timelineUsage = timelineCacheUsage{}
		p.timelineActiveQ = nil
		p.timelineClosedQ = nil
		return
	}
	p.timelineCache = s.entries
	p.timelineUsage = s.usage
	p.timelineActiveQ, p.timelineClosedQ = s.publishQueues()
}

// baseCacheSet views p's inherited base fields as a read-only set.
func (p *BoardDisplayProjection) baseCacheSet() *timelineCacheSet {
	return &timelineCacheSet{
		entries: p.timelineCache,
		usage:   p.timelineUsage,
		active:  p.timelineActiveQ,
		closed:  p.timelineClosedQ,
	}
}

// timelineAdmission is one freshly computed cache entry offered to
// storeWarmedTimeline, in admission order.
type timelineAdmission struct {
	topic string
	view  *cachedTimelineView
}

// timelineAdmissionTracker buffers only this pass's new candidates
// against the immutable published-base usage, evicting queue fronts as
// it goes, so resident clones never exceed the budgets plus one entry.
// It never copies the warm snapshot: survivors are merged against the
// latest warm set under warmMu in storeWarmedTimeline, which assigns
// their final admission sequence there.
type timelineAdmissionTracker struct {
	set  *timelineCacheSet // nil until the first buffered candidate
	base timelineCacheUsage
	loc  *time.Location
	seq  uint64 // local encounter order for the temporary set
}

// newTimelineAdmissionTracker returns nil when the base alone already
// fills the entry or byte budget, so callers skip all cloning.
func newTimelineAdmissionTracker(base timelineCacheUsage, loc *time.Location) *timelineAdmissionTracker {
	if base.entries >= maxCachedTimelineEntries || base.bytes >= maxCachedTimelineBytes {
		return nil
	}
	return &timelineAdmissionTracker{base: base, loc: loc}
}

// fits reports whether an entry of the given estimate could fit against
// the immutable base alone; buffered candidates may still be evicted to
// make room, but base entries never are.
func (t *timelineAdmissionTracker) fits(est int, closedIdle bool) bool {
	if t.base.entries >= maxCachedTimelineEntries || t.base.bytes+est > maxCachedTimelineBytes {
		return false
	}
	return !closedIdle || t.base.closed < maxCachedClosedTimelineEntries
}

func (t *timelineAdmissionTracker) admit(topic string, v *cachedTimelineView) {
	if v == nil || !t.fits(v.estBytes, v.closedIdle) {
		return
	}
	if t.set == nil {
		t.set = newTimelineCacheSet()
	}
	key := timelineTopicLocKey{topic: topic, loc: t.loc}
	if t.set.get(key) != nil {
		return // duplicate key in this pass
	}
	t.seq++
	v.admitSeq = t.seq
	t.set.add(key, v)
	t.set.enforce(t.base)
}

// survivors derives the still-buffered candidates in admission order
// from the remaining set alone.
func (t *timelineAdmissionTracker) survivors() []timelineAdmission {
	if t == nil || t.set == nil || len(t.set.entries) == 0 {
		return nil
	}
	var out []timelineAdmission
	t.set.forEachInAdmitOrder(func(key timelineTopicLocKey, v *cachedTimelineView) {
		out = append(out, timelineAdmission{topic: key.topic, view: v})
	})
	return out
}
