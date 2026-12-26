package wsauditstore

import (
	"container/list"
	"encoding/json"
	"hash/maphash"
	"slices"
	"strings"
)

const (
	// callIndexBytes caps the call index of the whole store. It is charged apart
	// from the segment metadata cache.
	callIndexBytes = 16 << 20
	// Fixed charges for the structs, map slots and list element of a session and
	// of one segment in it.
	callIndexSessionBytes = 512
	callIndexSegmentBytes = 1280
)

// callIndex lets a call lookup pass over segments whose metadata is not cached.
// For each segment scanned to its end it holds seeded hashes of the call,
// parent, request and previous-request IDs found there. It only ever proves absence: a
// hash collision costs an open, and a segment without an entry must be read.
//
// Whole sessions are evicted by last use. Every method runs under pageCaches.mu,
// except that hash is fixed when the store opens; entries are immutable.
type callIndex struct {
	hash     func(string) uint64
	sessions map[string]*callIndexSession // by ring directory name
	use      list.List                    // of *callIndexSession, most recently used first
	bytes    int
}

type callIndexSession struct {
	dir      string
	segments map[callIndexID]*indexedCalls
	bytes    int
	use      *list.Element
}

type callIndexID struct {
	id  segmentIdentity
	raw bool
}

type indexedCalls struct {
	key pageSegmentKey
	// bounds stands in for the metadata of a segment that is passed over: its
	// header, and only the addresses and offsets of its first and last events.
	// It must never be cached as the segment's metadata.
	bounds *pageSegment
	hashes []uint64 // sorted, without duplicates
	bytes  int
}

func newCallHash() func(string) uint64 {
	seed := maphash.MakeSeed()
	return func(id string) uint64 { return maphash.String(seed, id) }
}

func (c *indexedCalls) mayHold(hash uint64) bool {
	_, ok := slices.BinarySearch(c.hashes, hash)
	return ok
}

func (x *callIndex) lookup(key pageSegmentKey) *indexedCalls {
	ses := x.sessions[key.id.dir]
	if ses == nil {
		return nil
	}
	x.use.MoveToFront(ses.use)
	if c := ses.segments[callIndexID{key.id, key.raw}]; c != nil && c.key == key {
		return c
	}
	return nil
}

// put replaces any entry of the same segment. A session that alone outgrows
// limit is dropped and excluded, or each read would rebuild it at the expense
// of every other session.
func (x *callIndex) put(c *indexedCalls, limit int) {
	dir := c.key.id.dir
	ses := x.sessions[dir]
	if ses == nil {
		ses = &callIndexSession{dir: dir, segments: map[callIndexID]*indexedCalls{}}
		ses.use = x.use.PushFront(ses)
		if x.sessions == nil {
			x.sessions = map[string]*callIndexSession{}
		}
		x.sessions[dir] = ses
		x.charge(ses, callIndexSessionBytes+len(dir))
	}
	x.use.MoveToFront(ses.use)
	id := callIndexID{c.key.id, c.key.raw}
	if old := ses.segments[id]; old != nil {
		x.charge(ses, -old.bytes)
	}
	ses.segments[id] = c
	x.charge(ses, c.bytes)
	if ses.bytes > limit {
		x.exclude(c.key.info)
		return
	}
	for x.bytes > limit {
		x.dropSession(x.use.Back().Value.(*callIndexSession).dir)
	}
}

func (x *callIndex) charge(ses *callIndexSession, n int) {
	ses.bytes += n
	x.bytes += n
}

func (x *callIndex) exclude(info *sessionInfo) {
	info.callIndexOff = true
	x.dropSession(info.dir)
}

func (x *callIndex) dropSession(dir string) {
	if ses := x.sessions[dir]; ses != nil {
		delete(x.sessions, dir)
		x.use.Remove(ses.use)
		x.bytes -= ses.bytes
	}
}

func (x *callIndex) dropAll() {
	for dir := range x.sessions {
		x.dropSession(dir)
	}
}

// dropSegments drops the entries of one session that match.
func (x *callIndex) dropSegments(dir string, match func(pageSegmentKey) bool) {
	ses := x.sessions[dir]
	if ses == nil {
		return
	}
	for id, c := range ses.segments {
		if match(c.key) {
			delete(ses.segments, id)
			x.charge(ses, -c.bytes)
		}
	}
	if len(ses.segments) == 0 {
		x.dropSession(dir)
	}
}

func (s *Store) callIndexLimit() int {
	if s.opts.callIndexBytes > 0 {
		return s.opts.callIndexBytes
	}
	return callIndexBytes
}

// indexedCalls keeps what it finds in reuse: a session evicted during the
// attempt must not make the context pass open every segment that was passed
// over.
func (s *Store) indexedCalls(key pageSegmentKey, reuse *pageSegmentReuse) *indexedCalls {
	if reuse != nil && reuse.calls[key] != nil {
		return reuse.calls[key]
	}
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	c := s.reads.calls.lookup(key)
	if c != nil && reuse != nil {
		if reuse.calls == nil {
			reuse.calls = make(map[pageSegmentKey]*indexedCalls)
		}
		reuse.calls[key] = c
	}
	return c
}

// callRuledOut returns the bounds of a segment in which no event carries callID
// as its call or parent, or nil when the index cannot tell.
func (s *Store) callRuledOut(key pageSegmentKey, callID string, reuse *pageSegmentReuse) *pageSegment {
	c := s.indexedCalls(key, reuse)
	if c == nil || c.mayHold(s.reads.calls.hash(callID)) {
		return nil
	}
	return c.bounds
}

// contextRuledOut is contextSourceMatches for a segment without cached
// metadata: it reports that the segment holds nothing the context pass wants.
func (s *Store) contextRuledOut(key pageSegmentKey, seg retainedSegment, calls, requests map[string]bool, reuse *pageSegmentReuse) bool {
	c := s.indexedCalls(key, reuse)
	if c == nil {
		return false
	}
	scope := segmentScope(seg, c.bounds) + "/"
	for _, wanted := range []map[string]bool{calls, requests} {
		for scoped := range wanted {
			if id, ok := strings.CutPrefix(scoped, scope); ok && c.mayHold(s.reads.calls.hash(id)) {
				return false
			}
		}
	}
	return true
}

// callIndexBuild collects one segment's entry during its metadata scan. A nil
// build collects nothing.
type callIndexBuild struct {
	hash        func(string) uint64
	limit       int
	hashes      []uint64
	first, last eventIndex // addresses and offsets only
	events      bool
	over        bool
}

// startCallIndex returns nil when key is already indexed or its session is
// excluded.
func (s *Store) startCallIndex(key pageSegmentKey) *callIndexBuild {
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	if key.info.callIndexOff || s.reads.calls.lookup(key) != nil {
		return nil
	}
	return &callIndexBuild{hash: s.reads.calls.hash, limit: s.callIndexLimit()}
}

func (b *callIndexBuild) add(e eventIndex) {
	if b == nil {
		return
	}
	b.last = eventIndex{ID: e.ID, Seq: e.Seq, offset: e.offset}
	if !b.events {
		b.first, b.events = b.last, true
	}
	if b.over {
		return
	}
	for _, id := range [...]string{e.CallID, e.ParentID, e.RequestID, e.RequestPrev} {
		if id != "" {
			b.hashes = append(b.hashes, b.hash(id))
		}
	}
	// Duplicates still count here, so this bounds the scan's scratch as well.
	if 8*len(b.hashes) > b.limit {
		b.over, b.hashes = true, nil
	}
}

// publishCallIndex stores what a scan to the end of the segment collected. gen
// fences RAW exactly as in cacheSegment.
func (s *Store) publishCallIndex(key pageSegmentKey, b *callIndexBuild, header readMetadata, gen uint64) {
	if b == nil {
		return
	}
	slices.Sort(b.hashes)
	c := &indexedCalls{
		key:    key,
		bounds: &pageSegment{header: header},
		hashes: append([]uint64(nil), slices.Compact(b.hashes)...),
	}
	if b.events {
		c.bounds.events = []eventIndex{b.first, b.last}
	}
	encoded, _ := json.Marshal(header)
	c.bytes = callIndexSegmentBytes + 8*cap(c.hashes) + 4*len(encoded) + len(key.name) + len(key.id.dir) + len(b.first.ID) + len(b.last.ID)
	s.reads.mu.Lock()
	defer s.reads.mu.Unlock()
	if key.info.callIndexOff || !s.segmentPublishable(key, gen) {
		return
	}
	if b.over {
		s.reads.calls.exclude(key.info)
		return
	}
	s.reads.calls.put(c, s.callIndexLimit())
}
