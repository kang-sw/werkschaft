package wsauditstore

import (
	"container/list"
	"context"
	"sync"
)

const (
	pageCacheBytes      = 8 << 20
	pageCacheEntries    = 32
	segmentCacheBytes   = 64 << 20
	segmentCacheEntries = 512
)

type pageFence struct {
	info                     *sessionInfo
	ring                     *ring
	gen, revision, inventory uint64
}
type pageKey struct {
	pageFence
	query string
}
type pageCaches struct {
	mu                      sync.Mutex
	pages                   map[pageKey]cachedPage
	segments                map[pageSegmentKey]cachedSegment
	pageUse, segmentUse     list.List // keys, most recently used first
	pageBytes, segmentBytes int
	calls                   callIndex
}

func (s *Store) pageFence(info *sessionInfo, inventory uint64) pageFence {
	f := pageFence{info: info, gen: info.gen.Load(), inventory: inventory, ring: info.view.Load()}
	if f.ring != nil {
		f.ring.view.RLock()
		f.revision = f.ring.revision
		f.ring.view.RUnlock()
	}
	return f
}

// The same revision used by View fences publication. In particular a decoder
// that finishes after an append or retirement cannot populate the new revision.
func (s *Store) pageCurrent(f pageFence) bool {
	exact, _ := s.pageConsistency(f)
	return exact
}

// pageConsistency distinguishes an exact fence match (safe to cache under
// pageKey) from a structurally consistent snapshot where only live ring
// appends advanced ring.revision while older segments/archives were scanned
// (safe to return without caching, avoiding retry storms on active sessions).
func (s *Store) pageConsistency(f pageFence) (exact, consistent bool) {
	sessionRev, _ := s.segments.sessionFence(f.info.dir)
	if f.info.busy.Load() != 0 || f.info.gen.Load() != f.gen || f.info.view.Load() != f.ring || sessionRev != f.inventory {
		return false, false
	}
	if f.ring != nil {
		f.ring.view.RLock()
		unloaded := f.ring.unloaded
		rev := f.ring.revision
		f.ring.view.RUnlock()
		if unloaded {
			return false, false
		}
		return rev == f.revision, true
	}
	return true, true
}

func clonePage(p EventPage) EventPage {
	p.View = cloneView(p.View)
	p.Context = cloneView(View{Events: p.Context}).Events
	p.ContextOrigins = append([]EventOrigin(nil), p.ContextOrigins...)
	return p
}

func (s *Store) cachedPage(key pageKey) (EventPage, bool) {
	s.reads.mu.Lock()
	p, ok := s.reads.touchPage(key)
	s.reads.mu.Unlock()
	if !ok {
		return EventPage{}, false
	}
	return clonePage(p), true
}

func (s *Store) cachePage(key pageKey, p EventPage) {
	n, ok := pageFootprint(p, key.query)
	if !ok {
		return
	}
	copy := clonePage(p)
	if key.ring != nil {
		key.ring.view.RLock()
		defer key.ring.view.RUnlock()
		if key.ring.unloaded || key.ring.revision != key.revision {
			return
		}
	}
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	sessionRev, _ := s.segments.sessionFence(key.info.dir)
	if key.info.busy.Load() != 0 || key.info.gen.Load() != key.gen || key.info.view.Load() != key.ring || sessionRev != key.inventory || s.isClosed() {
		return
	}
	// Drop obsolete results for this incarnation synchronously at publication.
	for k := range s.reads.pages {
		if k.info == key.info && k.pageFence != key.pageFence {
			s.reads.dropPage(k)
		}
	}
	s.reads.putPage(key, copy, n)
}

// Encoded bytes already cover strings. Budget decoded containers separately so
// a body-heavy page remains cacheable without undercounting tiny nested maps.
func jsonContainerBytes(v any) int {
	switch x := v.(type) {
	case map[string]any:
		n := 256 + 96*len(x)
		for key, value := range x {
			n += len(key) + jsonContainerBytes(value)
		}
		return n
	case string:
		return 16 + len(x)
	case []any:
		n := 64 + 32*len(x)
		for _, value := range x {
			n += jsonContainerBytes(value)
		}
		return n
	default:
		return 16
	}
}

// Idle unload releases decoded pages; immutable compact metadata remains under
// its independent byte/entry cap and idle TTL. Deletion and recovery also drop RAW metadata.
func (s *Store) clearPageReads(info *sessionInfo, raw bool) {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	for k := range s.reads.pages {
		if info == nil || k.info == info {
			s.reads.dropPage(k)
		}
	}
	if info != nil && !raw {
		return
	}
	for k := range s.reads.segments {
		if info == nil || (raw && k.info == info && k.raw) {
			s.reads.dropSegment(k)
		}
	}
	if info == nil {
		s.reads.calls.dropAll()
		return
	}
	s.reads.calls.dropSegments(info.dir, func(k pageSegmentKey) bool { return k.info == info && k.raw })
}

// pageSegmentReuse belongs to one page attempt, never to the Store. Its charge
// includes shared-cache hits so eviction during context cannot grow the map.
type pageSegmentReuse struct {
	segments     map[pageSegmentKey]*pageSegment
	bytes, limit int
	calls        map[pageSegmentKey]*indexedCalls // shared index entries, uncharged
	slot         *archiveSlot                     // nil is unlimited
}

func (r *pageSegmentReuse) acquireSlot(ctx context.Context) error {
	if r == nil {
		return nil
	}
	return r.slot.acquire(ctx)
}

func (r *pageSegmentReuse) get(key pageSegmentKey) *pageSegment {
	if r == nil {
		return nil
	}
	return r.segments[key]
}
func (r *pageSegmentReuse) add(key pageSegmentKey, c *pageSegment) {
	if r == nil || r.get(key) != nil || c.bytes > r.limit-r.bytes {
		return
	}
	if r.segments == nil {
		r.segments = make(map[pageSegmentKey]*pageSegment)
	}
	r.segments[key] = c
	r.bytes += c.bytes
}
func (s *Store) segmentBudgets() (total, admission int) {
	total, admission = segmentCacheBytes, segmentCacheBytes/4
	if s.opts.pageSegmentBytes > 0 {
		total = s.opts.pageSegmentBytes
	}
	if s.opts.pageSegmentAdmission > 0 {
		admission = s.opts.pageSegmentAdmission
	}
	return total, min(total, admission)
}
func (s *Store) pageSegment(key pageSegmentKey, reuse *pageSegmentReuse) *pageSegment {
	if c := reuse.get(key); c != nil {
		return c
	}
	c := s.cachedSegment(key)
	if c != nil {
		reuse.add(key, c)
	}
	return c
}
