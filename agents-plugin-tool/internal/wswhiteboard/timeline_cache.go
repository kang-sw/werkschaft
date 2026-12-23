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
	entries    map[timelineTopicLocKey]*cachedTimelineView
	usage      timelineCacheUsage
	active     []timelineQueueItem
	closed     []timelineQueueItem
	activeHead int
	closedHead int
	// onEvict, when set, fires for each live entry enforce evicts. Only the
	// admission tracker uses it; published sets never carry it.
	onEvict func(key timelineTopicLocKey, v *cachedTimelineView)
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
		if s.closedHead < len(s.closed) {
			evicted = s.popFront(&s.closed, &s.closedHead, &total)
		}
		if !evicted && s.activeHead < len(s.active) {
			evicted = s.popFront(&s.active, &s.activeHead, &total)
		}
		if !evicted {
			break
		}
	}
}

func (s *timelineCacheSet) popFront(queue *[]timelineQueueItem, head *int, total *timelineCacheUsage) bool {
	for *head < len(*queue) {
		item := (*queue)[*head]
		*head++
		v := s.entries[item.key]
		if v == nil || v.admitSeq != item.seq {
			continue // stale slot from a replaced key
		}
		delete(s.entries, item.key)
		s.usage.add(v, -1)
		total.add(v, -1)
		if s.onEvict != nil {
			s.onEvict(item.key, v)
		}
		return true
	}
	return false
}

// publishQueues returns the live queue items (stale slots dropped) for a
// snapshot being published from this set.
func (s *timelineCacheSet) publishQueues() (active, closed []timelineQueueItem) {
	live := func(queue []timelineQueueItem, head int) []timelineQueueItem {
		var out []timelineQueueItem
		for _, item := range queue[head:] {
			if v := s.entries[item.key]; v != nil && v.admitSeq == item.seq {
				out = append(out, item)
			}
		}
		return out
	}
	return live(s.active, s.activeHead), live(s.closed, s.closedHead)
}

// forEachInAdmitOrder merges the two admission-ordered queues by admitSeq
// without sorting. It only reads the set.
func (s *timelineCacheSet) forEachInAdmitOrder(fn func(key timelineTopicLocKey, v *cachedTimelineView)) {
	if s == nil {
		return
	}
	i, j := s.activeHead, s.closedHead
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

// timelineAdmissionTracker bounds pre-publication clones during one
// buildTimelines pass: each admission is cloned by the caller, then
// admitted here against the combined base + warm counters, evicting queue
// fronts immediately. Evicted clones are released as soon as they leave
// the set, so resident clones never exceed the budgets plus one entry.
type timelineAdmissionTracker struct {
	set       *timelineCacheSet
	warm      *timelineWarmSnapshot
	base      timelineCacheUsage
	loc       *time.Location
	misses    []timelineAdmission
	slotByKey map[timelineTopicLocKey]int
}

// newTimelineAdmissionTracker does not clone the warm snapshot until the
// first admission, so all-hit builds pay nothing.
func newTimelineAdmissionTracker(base timelineCacheUsage, warm *timelineWarmSnapshot, loc *time.Location) *timelineAdmissionTracker {
	return &timelineAdmissionTracker{warm: warm, base: base, loc: loc}
}

func (t *timelineAdmissionTracker) ensureSet() {
	if t.set != nil {
		return
	}
	if t.warm != nil {
		t.set = timelineCacheSetFrom(t.warm.entries, t.warm.usage, t.warm.activeQ, t.warm.closedQ)
	} else {
		t.set = newTimelineCacheSet()
	}
	t.set.onEvict = func(key timelineTopicLocKey, v *cachedTimelineView) {
		if slot, ok := t.slotByKey[key]; ok {
			if t.misses[slot].view == v {
				t.misses[slot].view = nil
			}
			delete(t.slotByKey, key)
		}
	}
}

func (t *timelineAdmissionTracker) admit(topic string, v *cachedTimelineView) {
	key := timelineTopicLocKey{topic: topic, loc: t.loc}
	if _, dup := t.slotByKey[key]; dup {
		return
	}
	t.ensureSet()
	if t.slotByKey == nil {
		t.slotByKey = map[timelineTopicLocKey]int{}
	}
	t.slotByKey[key] = len(t.misses)
	t.misses = append(t.misses, timelineAdmission{topic: topic, view: v})
	t.set.add(key, v)
	t.set.enforce(t.base)
}

// survivors returns the still-admitted misses in admission order.
func (t *timelineAdmissionTracker) survivors() []timelineAdmission {
	if len(t.misses) == 0 {
		return nil
	}
	out := make([]timelineAdmission, 0, len(t.misses))
	for _, m := range t.misses {
		if m.view != nil {
			out = append(out, m)
		}
	}
	return out
}
