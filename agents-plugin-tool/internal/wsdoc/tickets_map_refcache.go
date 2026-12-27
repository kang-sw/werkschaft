package wsdoc

import (
	"container/list"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// Residency bounds of ticketRefCache: one process-global LRU across every map
// root, bounded by entries, by estimated retained bytes, and by idle time.
// ticketMapRootCap already bounds the roots, so no per-root cap exists: under
// these global caps a per-root one could never bind. A real closed ref
// estimates near 95 KiB (its Terms map dominates), so the byte cap holds the
// refs of a few worktree roots of one large board (~144 refs, ~13.6 MiB each).
const (
	ticketRefCacheMaxEntries = 512
	ticketRefCacheMaxBytes   = 48 << 20
	ticketRefCacheIdleTTL    = 15 * time.Minute
)

// ticketRefCacheNow is the idle clock and ticketRefCacheAfterFunc arms the
// idle sweep; variables so a test can drive idle expiry with a fake clock.
// ticketRefCacheAfterFunc is called with the cache lock held, so it must
// schedule f, never run it inline.
var (
	ticketRefCacheNow       = time.Now
	ticketRefCacheAfterFunc = func(d time.Duration, f func()) { time.AfterFunc(d, f) }
)

// ticketRefEviction names why an entry left ticketRefCache, indexing
// ticketRefCacheStats.Evictions. A replaced entry is no eviction.
type ticketRefEviction int

const (
	ticketRefEvictEntries ticketRefEviction = iota // past ticketRefCacheMaxEntries
	ticketRefEvictBytes                            // past ticketRefCacheMaxBytes, or one entry larger than it
	ticketRefEvictIdle                             // unused for ticketRefCacheIdleTTL
	ticketRefEvictStale                            // its path vanished, became non-regular, or changed
	ticketRefEvictRoot                             // its map root left the root LRU
	ticketRefEvictCauses
)

// ticketRefCacheStats is the cache's only diagnostic surface: residency,
// eviction counts by cause, and entries declined admission, for tests and
// before/after measurement.
type ticketRefCacheStats struct {
	Entries   int
	Bytes     int64
	Evictions [ticketRefEvictCauses]uint64
	Declined  uint64
}

type ticketRefItem struct {
	path  string
	entry ticketCacheEntry
	bytes int64
	used  time.Time
	// build is the map build that last stored or looked the item up.
	build uint64
}

// ticketRefCacheState holds parsed closed refs keyed by absolute file path,
// revalidated by the size and mtime of the targeted lstat. Every eviction
// fails open: a missing entry only costs a reread on the next build.
//
// lru orders items by last use (front newest), so with a non-decreasing clock
// the back is the idlest item: cap and idle checks read counters and pop from
// the back, never scanning files.
//
// A map build probes its refs in the same sorted order every time, a cyclic
// scan that plain LRU turns into zero hits once the scan outgrows the caps.
// So a store never evicts an item the current build already used: when the
// idlest item belongs to this build, every item does, and the new entry is
// declined instead. An oversized board then keeps a stable cached subset.
type ticketRefCacheState struct {
	sync.Mutex
	files     map[string]*list.Element // Value is *ticketRefItem
	lru       *list.List
	bytes     int64
	build     uint64
	declined  uint64
	evictions [ticketRefEvictCauses]uint64
	// sweepGen identifies the one armed idle sweep; a sweep whose generation
	// no longer matches (re-armed or reset since) does nothing.
	sweepGen   uint64
	sweepArmed bool
}

var ticketRefCache = ticketRefCacheState{files: map[string]*list.Element{}, lru: list.New()}

// beginBuild starts a map build's ref pass: items it looks up or stores from
// now on are protected from cap eviction until the next pass begins. Map
// builds are serialized by ticketMapState.mu.
func (c *ticketRefCacheState) beginBuild() {
	c.Lock()
	c.build++
	c.Unlock()
}

// lookup returns path's entry and marks it used.
func (c *ticketRefCacheState) lookup(path string) (ticketCacheEntry, bool) {
	c.Lock()
	defer c.Unlock()
	now := ticketRefCacheNow()
	c.expireLocked(now)
	el, ok := c.files[path]
	if !ok {
		return ticketCacheEntry{}, false
	}
	item := el.Value.(*ticketRefItem)
	item.used, item.build = now, c.build
	c.lru.MoveToFront(el)
	return item.entry, true
}

// store caches entry under path as the most recently used item, replacing an
// older entry, after evicting from the idle end until it fits both caps. An
// entry that fits only by evicting an item of the current build, or that is
// estimated above the whole byte cap, is not cached.
func (c *ticketRefCacheState) store(path string, entry ticketCacheEntry) {
	size := estimateTicketRefBytes(path, entry)
	c.Lock()
	defer c.Unlock()
	now := ticketRefCacheNow()
	c.expireLocked(now)
	if el, ok := c.files[path]; ok {
		c.removeLocked(el)
	}
	if size > ticketRefCacheMaxBytes {
		c.evictions[ticketRefEvictBytes]++
		return
	}
	for c.lru.Len() > 0 && (c.lru.Len() >= ticketRefCacheMaxEntries || c.bytes+size > ticketRefCacheMaxBytes) {
		back := c.lru.Back()
		if back.Value.(*ticketRefItem).build == c.build {
			c.declined++
			return
		}
		cause := ticketRefEvictBytes
		if c.lru.Len() >= ticketRefCacheMaxEntries {
			cause = ticketRefEvictEntries
		}
		c.evictLocked(back, cause)
	}
	c.files[path] = c.lru.PushFront(&ticketRefItem{path: path, entry: entry, bytes: size, used: now, build: c.build})
	c.bytes += size
	c.armSweepLocked(now)
}

// forget drops path's entry, if any, as stale.
func (c *ticketRefCacheState) forget(path string) {
	c.Lock()
	defer c.Unlock()
	if el, ok := c.files[path]; ok {
		c.evictLocked(el, ticketRefEvictStale)
	}
}

// dropPrefix drops every entry whose path starts with prefix (an evicted map
// root). It walks at most ticketRefCacheMaxEntries items, once per root
// eviction, never on a lookup or store.
func (c *ticketRefCacheState) dropPrefix(prefix string) {
	c.Lock()
	defer c.Unlock()
	for path, el := range c.files {
		if strings.HasPrefix(path, prefix) {
			c.evictLocked(el, ticketRefEvictRoot)
		}
	}
}

func (c *ticketRefCacheState) stats() ticketRefCacheStats {
	c.Lock()
	defer c.Unlock()
	return ticketRefCacheStats{Entries: c.lru.Len(), Bytes: c.bytes, Evictions: c.evictions, Declined: c.declined}
}

// reset empties the cache and its counters and disarms any pending sweep.
func (c *ticketRefCacheState) reset() {
	c.Lock()
	defer c.Unlock()
	c.files = map[string]*list.Element{}
	c.lru = list.New()
	c.bytes = 0
	c.evictions = [ticketRefEvictCauses]uint64{}
	c.declined = 0
	c.sweepArmed = false
	c.sweepGen++
}

// expireLocked pops idle items from the back; each popped item was inserted
// once, so the work is amortized O(1) per store.
func (c *ticketRefCacheState) expireLocked(now time.Time) {
	for back := c.lru.Back(); back != nil; back = c.lru.Back() {
		if now.Sub(back.Value.(*ticketRefItem).used) < ticketRefCacheIdleTTL {
			return
		}
		c.evictLocked(back, ticketRefEvictIdle)
	}
}

func (c *ticketRefCacheState) evictLocked(el *list.Element, cause ticketRefEviction) {
	c.removeLocked(el)
	c.evictions[cause]++
}

func (c *ticketRefCacheState) removeLocked(el *list.Element) {
	item := c.lru.Remove(el).(*ticketRefItem)
	delete(c.files, item.path)
	c.bytes -= item.bytes
}

// armSweepLocked schedules one sweep for when the idlest item expires, so an
// idle daemon releases the cache without another map build. At most one sweep
// is armed; a sweep that fires early only re-arms.
func (c *ticketRefCacheState) armSweepLocked(now time.Time) {
	if c.sweepArmed || c.lru.Len() == 0 {
		return
	}
	wait := c.lru.Back().Value.(*ticketRefItem).used.Add(ticketRefCacheIdleTTL).Sub(now)
	wait = max(wait, time.Second)
	c.sweepArmed = true
	c.sweepGen++
	gen := c.sweepGen
	ticketRefCacheAfterFunc(wait, func() { c.sweep(gen) })
}

func (c *ticketRefCacheState) sweep(gen uint64) {
	c.Lock()
	defer c.Unlock()
	if !c.sweepArmed || gen != c.sweepGen {
		return
	}
	c.sweepArmed = false
	now := ticketRefCacheNow()
	c.expireLocked(now)
	c.armSweepLocked(now)
}

// Heap-retention estimate constants: a string or slice header, one map slot
// (key, value and bucket overhead at Go's load factor), and the Terms map's
// preallocated slots (buildTicketDoc makes it with capacity 256).
const (
	refEstStringHeader = int64(unsafe.Sizeof(""))
	refEstMapSlot      = 48
	refEstTermsMinCap  = 256
)

// estimateTicketRefBytes estimates the heap one cached entry retains: the
// item and its list and map slots, every TicketInfo string and collection,
// and the ticketDoc including Terms and its slab-allocated termStats. It
// counts what parsing retains, not the file size.
func estimateTicketRefBytes(path string, entry ticketCacheEntry) int64 {
	n := int64(unsafe.Sizeof(ticketRefItem{})+unsafe.Sizeof(list.Element{})) + refEstMapSlot + int64(len(path))
	n += estimateTicketInfoBytes(entry.info)
	if entry.doc != nil {
		n += estimateTicketDocBytes(entry.doc)
	}
	return n
}

func estimateTicketInfoBytes(info TicketInfo) int64 {
	n := int64(len(info.Stem) + len(info.Path) + len(info.Status) + len(info.Title) + len(info.Parent) +
		len(info.Completed) + len(info.Dropped) + len(info.Promoted))
	for _, m := range []map[string]string{info.Related, info.RouteFacts} {
		for k, v := range m {
			n += refEstMapSlot + int64(len(k)+len(v))
		}
	}
	for _, strs := range [][]string{info.Plans, info.Skeletons, info.UnresolvedPhases, info.MatchingSnippets,
		info.BlockedBy, info.BlockedHeadings, info.Assignee} {
		n += int64(cap(strs)) * refEstStringHeader
		for _, s := range strs {
			n += int64(len(s))
		}
	}
	n += int64(cap(info.Phases)) * int64(unsafe.Sizeof(TicketPhase{}))
	for _, phase := range info.Phases {
		n += int64(len(phase.Heading))
	}
	if info.DispatchBlocked != nil {
		n += int64(unsafe.Sizeof(DispatchBlock{}))
	}
	if info.AssigneeGate != nil {
		n += int64(unsafe.Sizeof(AssigneeGate{}))
	}
	if info.Ownership != nil {
		n += int64(unsafe.Sizeof(TicketOwnership{}))
	}
	return n
}

func estimateTicketDocBytes(doc *ticketDoc) int64 {
	n := int64(unsafe.Sizeof(ticketDoc{})) + int64(len(doc.Title)+len(doc.Preview))
	n += int64(cap(doc.Headings)) * int64(unsafe.Sizeof(mapHeading{}))
	for _, h := range doc.Headings {
		n += int64(len(h.Text))
	}
	n += int64(cap(doc.Mentions)) * refEstStringHeader
	for _, s := range doc.Mentions {
		n += int64(len(s))
	}
	terms := len(doc.Terms)
	n += int64(max(terms, refEstTermsMinCap)) * refEstMapSlot
	for term := range doc.Terms {
		n += int64(len(term))
	}
	// termStats live in slab chunks of tmSlabChunk; a partial chunk is
	// retained whole.
	chunks := (terms + tmSlabChunk - 1) / tmSlabChunk
	n += int64(chunks*tmSlabChunk) * int64(unsafe.Sizeof(termStat{}))
	return n
}
