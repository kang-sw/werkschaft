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

// enforce evicts oldest closed admissions first, then oldest active
// admissions, until this set fits every hard per-board budget. Each
// eviction is a queue-front pop.
func (s *timelineCacheSet) enforce() {
	for s.usage.over() {
		evicted := false
		if len(s.closed) > 0 {
			evicted = s.popFront(&s.closed)
		}
		if !evicted && len(s.active) > 0 {
			evicted = s.popFront(&s.active)
		}
		if !evicted {
			break
		}
	}
}

// popFront removes the oldest live entry, zeroing and reslicing past each
// consumed slot so dead slots/keys stay unretained; a drained queue is nil.
func (s *timelineCacheSet) popFront(queue *[]timelineQueueItem) bool {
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

// setTimelineBase seeds s (and optional locs) directly into p.warm.warmSnap
// at projection construction so steady-state retention stays strictly bounded
// to 1x (no separate base map pinned after warmSnap is replaced).
func (p *BoardDisplayProjection) setTimelineBase(s *timelineCacheSet, locs ...*time.Location) {
	if (s == nil || len(s.entries) == 0) && len(locs) == 0 {
		if p.warm != nil {
			p.warm.warmSnap.Store(nil)
		}
		return
	}
	if p.warm == nil {
		p.warm = &timelineWarmCache{}
	}
	snap := &timelineWarmSnapshot{locs: slices.Clone(locs)}
	if s != nil && len(s.entries) > 0 {
		snap.entries = s.entries
		snap.usage = s.usage
		snap.activeQ, snap.closedQ = s.publishQueues()
		if len(snap.locs) == 0 {
			s.forEachInAdmitOrder(func(k timelineTopicLocKey, _ *cachedTimelineView) {
				if !slices.Contains(snap.locs, k.loc) {
					snap.locs = append(snap.locs, k.loc)
				}
			})
		}
	}
	p.warm.warmSnap.Store(snap)
}

// timelineAdmission is one freshly computed cache entry offered to
// storeWarmedTimeline, in admission order.
type timelineAdmission struct {
	topic string
	view  *cachedTimelineView
}

// timelineAdmissionTracker buffers only this pass's new candidates up to
// the per-board hard budgets, evicting oldest local queue fronts as it
// goes, so resident clones never exceed the budgets plus one entry.
// It tracks the resident active floor so closedIdle entries that cannot
// survive alongside resident active entries skip cloning immediately.
// Survivors are merged and bounded against the live snapshot under warmMu
// in storeWarmedTimeline, which assigns their final admission sequence.
type timelineAdmissionTracker struct {
	set          *timelineCacheSet // nil until the first buffered candidate
	loc          *time.Location
	seq          uint64 // local encounter order for the temporary set
	floorEntries int    // resident active entries that closedIdle cannot evict
	floorBytes   int    // resident active bytes that closedIdle cannot evict
}

// newTimelineAdmissionTracker returns a per-pass buffer bounded by the
// combined hard ceilings, aware of the resident active floor so un-admittable
// closedIdle entries are rejected before cloning.
func newTimelineAdmissionTracker(loc *time.Location, activeEntries, activeBytes int) *timelineAdmissionTracker {
	return &timelineAdmissionTracker{
		loc:          loc,
		floorEntries: max(activeEntries, 0),
		floorBytes:   max(activeBytes, 0),
	}
}

func (t *timelineAdmissionTracker) activeFloor() (entries, bytes int) {
	entries, bytes = t.floorEntries, t.floorBytes
	if t.set != nil {
		entries += t.set.usage.activeEntries()
		bytes += t.set.usage.activeBytes()
	}
	return entries, bytes
}

// fits reports whether a single entry of the given estimate can survive
// alongside the current active floor under the per-board hard budgets.
// Active entries may evict older entries; closed-idle entries can never
// evict active entries and are skipped when active usage leaves no room.
func (t *timelineAdmissionTracker) fits(est int, closedIdle bool) bool {
	if est > maxCachedTimelineBytes {
		return false
	}
	if !closedIdle {
		return maxCachedTimelineEntries > 0
	}
	if maxCachedClosedTimelineEntries <= 0 {
		return false
	}
	activeEntries, activeBytes := t.activeFloor()
	return activeEntries+1 <= maxCachedTimelineEntries && activeBytes+est <= maxCachedTimelineBytes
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
	t.set.enforce()
	// Drop buffered closedIdle entries that cannot survive the resident active
	// floor alongside this pass's buffered active entries.
	for len(t.set.closed) > 0 &&
		(t.floorEntries+t.set.usage.entries > maxCachedTimelineEntries ||
			t.floorBytes+t.set.usage.bytes > maxCachedTimelineBytes) {
		if !t.set.popFront(&t.set.closed) {
			break
		}
	}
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
