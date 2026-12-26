package wsrationale

import (
	"container/list"
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/wsprovenance"
)

// Default bounds for a CorpusCache built with zero limits. The byte bound is
// deliberately generous enough to retain one useful large repository corpus
// (this repository alone carries ~43 MiB of ticket files plus a comparable
// commit stream) while staying a hard ceiling on retained memory.
const (
	defaultCorpusCacheMaxEntries = 4
	defaultCorpusCacheMaxBytes   = 256 << 20
	defaultCorpusCacheIdleTTL    = 5 * time.Minute
)

// CorpusCacheLimits bounds a CorpusCache. A zero (or negative) field selects
// the documented default: MaxEntries defaults to 4 and MaxBytes to 256 MiB
// (256<<20). MaxBytes bounds the total accounted retained bytes across all
// entries (validation snapshots, records, and BM25 statistics); an entry
// whose accounted size alone exceeds MaxBytes is never retained. IdleTTL
// (default 5 minutes) is how long an entry is retained without being looked
// up or stored again.
type CorpusCacheLimits struct {
	MaxEntries int
	MaxBytes   int64
	IdleTTL    time.Duration
}

// CorpusCache is a bounded process-local LRU over queryScan corpora: built
// records plus, once a text query has needed them, BM25 statistics. The
// candidate key is (root, scanSince, effective sinceUnix, scanPathspecs,
// scanCap); a hit additionally requires the freshly acquired commits
// (order, every field, paths), truncation, and the exact live ticket
// listing and bytes to match the retained validation snapshot. Pickaxe and
// site scans never consult it, and a nil *CorpusCache disables caching
// entirely (the legacy uncached path).
//
// The mutex is held only for brief map/LRU/counter work — never across
// commit acquisition, ticket reads, validation compares, or scoring.
// Retained snapshots are immutable after store (the optional stats pointer
// is guarded by mu), so hit validation and assembly run lock-free on them.
//
// Concurrent misses on one key share a single build (see acquire in
// corpus_flight.go), and at most one build runs at a time across all keys
// (see withBuildSlot).
//
// Counters reports current entries and accounted bytes. Clear preserves
// the cumulative counters. Evictions count capacity removals only and
// idle_evictions count idle expiry only. Each caller reaching a build
// counts one miss, including waiters even if they build again. Only a
// waiter that validates and reuses a shared result counts toward
// singleflight_shared. A successful entry recheck before joining counts
// as a hit. Cancellation during warm validation counts neither. Bypasses
// count once per refused shared build, not per waiter that then builds
// for itself.
type CorpusCache struct {
	mu sync.Mutex

	maxEntries int
	maxBytes   int64
	idleTTL    time.Duration

	// afterFunc arms idle timers; tests replace it with a fake clock. It is
	// called with mu held, so it must not run the callback synchronously.
	afterFunc func(time.Duration, func()) interface{ Stop() bool }
	// generation identifies each timer arming across the whole cache and is
	// never reset, so a late callback cannot expire a newer entry.
	generation uint64

	entries map[corpusCacheKey]*list.Element // every element Value is *corpusCacheEntry
	order   *list.List                       // front = most recently used, back = LRU

	inflight map[corpusCacheKey]*corpusFlight // builds a miss may still join

	// buildSlot holds one token while a corpus build runs. It is created once
	// and never replaced, not even by Clear: a build that outlives Clear still
	// holds the slot.
	buildSlot chan struct{}

	accountedBytes int64
	hits           uint64
	misses         uint64
	stores         uint64
	bypasses       uint64 // entries never retained because they alone exceed MaxBytes
	evictions      uint64
	idleEvictions  uint64
	shared         uint64
	// buildWaits counts builds that found buildSlot taken: once per build, when
	// it starts to wait, and also if its context ends before it gets the slot.
	// Hits and callers that only join a flight never count. Clear keeps it.
	buildWaits uint64
}

// Counters returns an independent snapshot for the daemon's self metrics.
// A nil cache has no counters.
func (c *CorpusCache) Counters() map[string]int64 {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]int64{
		"entries":             int64(len(c.entries)),
		"bytes":               c.accountedBytes,
		"stores":              int64(c.stores),
		"evictions":           int64(c.evictions),
		"idle_evictions":      int64(c.idleEvictions),
		"hits":                int64(c.hits),
		"misses":              int64(c.misses),
		"bypasses":            int64(c.bypasses),
		"singleflight_shared": int64(c.shared),
		"build_waits":         int64(c.buildWaits),
	}
}

// NewCorpusCache returns a cache honoring limits; zero limits select the
// defaults documented on CorpusCacheLimits.
func NewCorpusCache(limits CorpusCacheLimits) *CorpusCache {
	c := &CorpusCache{maxEntries: limits.MaxEntries, maxBytes: limits.MaxBytes, idleTTL: limits.IdleTTL}
	c.mu.Lock()
	c.ensureInitLocked()
	c.mu.Unlock()
	return c
}

// Clear drops every retained entry and resets accounted bytes. Cumulative
// counters are preserved. Builds already in flight still serve their own
// callers but are detached: they retain nothing, and later misses start a
// new build.
func (c *CorpusCache) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	for c.order.Len() > 0 {
		c.removeLocked(c.order.Front())
	}
	clear(c.inflight)
}

func (c *CorpusCache) ensureInitLocked() {
	if c.maxEntries <= 0 {
		c.maxEntries = defaultCorpusCacheMaxEntries
	}
	if c.maxBytes <= 0 {
		c.maxBytes = defaultCorpusCacheMaxBytes
	}
	if c.idleTTL <= 0 {
		c.idleTTL = defaultCorpusCacheIdleTTL
	}
	if c.afterFunc == nil {
		c.afterFunc = func(d time.Duration, f func()) interface{ Stop() bool } {
			return time.AfterFunc(d, f)
		}
	}
	if c.entries == nil {
		c.entries = map[corpusCacheKey]*list.Element{}
	}
	if c.order == nil {
		c.order = list.New()
	}
	if c.inflight == nil {
		c.inflight = map[corpusCacheKey]*corpusFlight{}
	}
	if c.buildSlot == nil {
		c.buildSlot = make(chan struct{}, 1)
	}
}

// corpusCacheKey is the candidate index for one acquired corpus. Post-corpus
// assemble filters (kinds, stems, paths globs, before, limit) are excluded
// on purpose: they flow into the key only through scanSince/scanPathspecs.
type corpusCacheKey struct {
	root      string
	scanSince string
	sinceUnix int64
	// pathspecs is the length-prefixed encoding of the scan pathspecs, so
	// distinct spec lists can never collide ("a:b" vs "a","b").
	pathspecs string
	scanCap   int
}

func encodeScanPathspecs(specs []string) string {
	if len(specs) == 0 {
		return ""
	}
	var b strings.Builder
	for _, s := range specs {
		b.WriteString(strconv.Itoa(len(s)))
		b.WriteByte(':')
		b.WriteString(s)
		b.WriteByte(';')
	}
	return b.String()
}

// corpusCacheEntry is one retained corpus. commits is an owned snapshot
// detached from caller/git backing, tickets are the owned live-read files,
// and records are built once over those two, so slices shared by a commit's
// or ticket's records (Paths, Stems) stay shared. Records are immutable
// after store and never carry Provenance (the caller attaches it after
// Query returns), so provenance is neither cloned nor charged beyond its
// nil size. stats is guarded by CorpusCache.mu and, once set, its map is
// read-only. timer and generation are also guarded by CorpusCache.mu.
type corpusCacheEntry struct {
	key         corpusCacheKey
	commits     []rawCommit
	truncatedAt int
	tickets     []liveTicketFile
	records     []Record
	stats       *bm25
	size        int64 // accounted bytes, including stats once present

	timer      interface{ Stop() bool } // armed idle timer while retained
	generation uint64                   // arming that timer belongs to
}

// lookup returns the candidate entry for key (promoted to MRU with a fresh
// idle deadline), or nil.
func (c *CorpusCache) lookup(key corpusCacheKey) *corpusCacheEntry {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	el, ok := c.entries[key]
	if !ok {
		return nil
	}
	return c.touchLocked(el)
}

// touchLocked promotes a retained element to MRU, restarts its idle deadline
// and returns its entry. The caller holds mu.
func (c *CorpusCache) touchLocked(el *list.Element) *corpusCacheEntry {
	entry := el.Value.(*corpusCacheEntry)
	c.order.MoveToFront(el)
	c.armIdleLocked(entry)
	return entry
}

// armIdleLocked replaces entry's idle timer. The callback captures only the
// key and generation, so a pending timer never pins a removed corpus.
func (c *CorpusCache) armIdleLocked(entry *corpusCacheEntry) {
	entry.stopIdleLocked()
	c.generation++
	key, generation := entry.key, c.generation
	entry.generation = generation
	entry.timer = c.afterFunc(c.idleTTL, func() { c.expireIdle(key, generation) })
}

func (e *corpusCacheEntry) stopIdleLocked() {
	if e.timer != nil {
		e.timer.Stop()
		e.timer = nil
	}
}

func (c *CorpusCache) expireIdle(key corpusCacheKey, generation uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[key]
	if !ok || el.Value.(*corpusCacheEntry).generation != generation {
		return
	}
	c.removeLocked(el)
	c.idleEvictions++
}

// removeLocked is the only way an entry leaves the cache: it disarms the idle
// timer and releases the accounted bytes. The caller holds mu and counts the
// removal.
func (c *CorpusCache) removeLocked(el *list.Element) {
	entry := el.Value.(*corpusCacheEntry)
	entry.stopIdleLocked()
	c.order.Remove(el)
	delete(c.entries, entry.key)
	c.accountedBytes -= entry.size
}

func (c *CorpusCache) recordHit() {
	c.mu.Lock()
	c.hits++
	c.mu.Unlock()
}

func (c *CorpusCache) recordShared() {
	c.mu.Lock()
	c.shared++
	c.mu.Unlock()
}

func (c *CorpusCache) recordBypass() {
	c.mu.Lock()
	c.bypasses++
	c.mu.Unlock()
}

func (c *CorpusCache) recordBuildWait() {
	c.mu.Lock()
	c.buildWaits++
	c.mu.Unlock()
}

func (c *CorpusCache) byteLimit() int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ensureInitLocked()
	return c.maxBytes
}

// preflight reports whether a corpus acquired from commits/tickets can
// possibly be retained within the byte bound, sizing from lengths alone
// (no clones, no record build) with an early cutoff once the running total
// passes the limit. The estimate charges the key, both snapshots, and a
// body-length allowance per source for the record texts built from it;
// shared Paths/Stems slices are charged once, as the retained records
// share them. Admission is an estimate only: corpusEntrySize at store
// time (enforced by put) is authoritative. Cancellation checkpoints use
// the commit/ticket scan strides.
func (c *CorpusCache) preflight(ctx context.Context, key corpusCacheKey, commits []rawCommit, tickets []liveTicketFile) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	limit := c.byteLimit()
	size := corpusKeySize(key)
	if size > limit {
		return false, nil
	}
	for i, cm := range commits {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		size += rawCommitSize(cm) + int64(len(cm.body))
		if size > limit {
			return false, nil
		}
	}
	for i, t := range tickets {
		if i%ticketScanCtxStride == 0 {
			if err := ctx.Err(); err != nil {
				return false, err
			}
		}
		size += liveTicketSize(t) + int64(len(t.body))
		if size > limit {
			return false, nil
		}
	}
	return true, nil
}

// put retains entry as most-recently-used, replacing any same-key entry and
// evicting LRU entries until both bounds hold. Accounting is O(1): sizes
// are precomputed at store time and maintained incrementally.
func (c *CorpusCache) put(entry *corpusCacheEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.putLocked(entry)
}

// putLocked is put for a caller already holding mu. It reports whether the
// entry was admitted.
func (c *CorpusCache) putLocked(entry *corpusCacheEntry) bool {
	c.ensureInitLocked()
	if entry.size > c.maxBytes {
		c.bypasses++
		return false
	}
	if el, ok := c.entries[entry.key]; ok {
		c.removeLocked(el)
	}
	c.entries[entry.key] = c.order.PushFront(entry)
	c.accountedBytes += entry.size
	c.stores++
	c.armIdleLocked(entry)
	c.evictLocked()
	return true
}

// statsSnapshot returns a copy of the entry stats struct (the idf map is
// shared read-only), or false when the entry has none yet.
func (c *CorpusCache) statsSnapshot(entry *corpusCacheEntry) (*bm25, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if entry.stats == nil {
		return nil, false
	}
	s := *entry.stats
	return &s, true
}

// putStats attaches freshly built stats to a still-retained entry, grows
// its accounted size by the stats cost, and re-applies eviction. It is a
// no-op when the entry was evicted/replaced or already carries stats.
func (c *CorpusCache) putStats(entry *corpusCacheEntry, stats bm25) {
	delta := bm25Size(stats) // walks the IDF map; measured before taking mu
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.entries[entry.key]
	if !ok || el.Value.(*corpusCacheEntry) != entry || entry.stats != nil {
		return
	}
	s := stats
	entry.stats = &s
	entry.size += delta
	c.accountedBytes += delta
	c.evictLocked()
}

func (c *CorpusCache) evictLocked() {
	for c.order.Len() > c.maxEntries || c.accountedBytes > c.maxBytes {
		back := c.order.Back()
		if back == nil {
			return
		}
		c.removeLocked(back)
		c.evictions++
	}
}

// validateCorpus reports whether the freshly acquired commits/truncation/
// tickets exactly match the retained snapshot: commit order and every
// field (including body and paths) plus the ticket listing and bytes.
// Cancellation checkpoints mirror the scans they replace.
func validateCorpus(ctx context.Context, entry *corpusCacheEntry, commits []rawCommit, truncatedAt int, tickets []liveTicketFile) bool {
	if ctx.Err() != nil {
		return false
	}
	if entry.truncatedAt != truncatedAt || len(entry.commits) != len(commits) || len(entry.tickets) != len(tickets) {
		return false
	}
	for i := range commits {
		if i%ctxCheckStride == 0 && ctx.Err() != nil {
			return false
		}
		if !equalRawCommit(entry.commits[i], commits[i]) {
			return false
		}
	}
	for i := range tickets {
		if i%ticketScanCtxStride == 0 && ctx.Err() != nil {
			return false
		}
		a, b := entry.tickets[i], tickets[i]
		if a.stem != b.stem || a.status != b.status || a.body != b.body {
			return false
		}
	}
	return true
}

func equalRawCommit(a, b rawCommit) bool {
	return a.hash == b.hash && a.date == b.date && a.committerUnix == b.committerUnix &&
		a.parentCount == b.parentCount && a.subject == b.subject && a.body == b.body &&
		equalStrings(a.paths, b.paths)
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// --- deep clones: cache-owned copies, detached from caller/git backing ---

func cloneStrings(in []string) []string {
	if in == nil {
		return nil
	}
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = strings.Clone(s)
	}
	return out
}

// snapshotRawCommits returns an owned copy of the acquired commits:
// every string detached from caller/git backing and every paths slice
// rebuilt once per commit, so records built over the snapshot share the
// snapshot's slices instead of aliasing the caller's. Cancellation
// checkpoints use the commit scan stride.
func snapshotRawCommits(ctx context.Context, in []rawCommit) ([]rawCommit, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if in == nil {
		return nil, nil
	}
	out := make([]rawCommit, len(in))
	for i, c := range in {
		if i%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		out[i] = rawCommit{
			hash:          strings.Clone(c.hash),
			date:          strings.Clone(c.date),
			committerUnix: c.committerUnix,
			parentCount:   c.parentCount,
			subject:       strings.Clone(c.subject),
			body:          strings.Clone(c.body),
			paths:         cloneStrings(c.paths),
		}
	}
	return out, nil
}

// detachPageRecords clones the mutable slices of the records actually
// returned in res so a caller can never mutate retained cache records (or
// caller-owned slices on a bypassed miss) through them. A slice shared by
// several returned records is cloned once and stays shared within the
// page. slices.Clone preserves nil. Strings and Provenance pointers are
// left alone: strings are immutable, and provenance is attached by the
// caller only after Query returns.
func detachPageRecords(res *Result) {
	seen := map[stringSlice][]string{}
	clone := func(in []string) []string {
		if len(in) == 0 {
			return slices.Clone(in)
		}
		id := sliceID(in)
		if cp, ok := seen[id]; ok {
			return cp
		}
		cp := slices.Clone(in)
		seen[id] = cp
		return cp
	}
	for i := range res.Threads {
		for j := range res.Threads[i].Records {
			rec := &res.Threads[i].Records[j]
			rec.Paths = clone(rec.Paths)
			rec.Stems = clone(rec.Stems)
			rec.OtherStems = clone(rec.OtherStems)
		}
	}
}

// --- accounted sizes (computed once at store; maintained incrementally) ---

func stringsSize(in []string) int64 {
	n := int64(len(in)) * int64(unsafe.Sizeof(""))
	for _, s := range in {
		n += int64(len(s))
	}
	return n
}

func rawCommitSize(c rawCommit) int64 {
	return int64(unsafe.Sizeof(rawCommit{})) + int64(len(c.hash)+len(c.date)+len(c.subject)+len(c.body)) + stringsSize(c.paths)
}

func liveTicketSize(t liveTicketFile) int64 {
	return int64(unsafe.Sizeof(liveTicketFile{})) + int64(len(t.stem)+len(t.status)+len(t.body))
}

func provenanceSize(p *wsprovenance.Provenance) int64 {
	if p == nil {
		return 0
	}
	return int64(unsafe.Sizeof(wsprovenance.Provenance{})) +
		int64(len(p.Harness)+len(p.Model)+len(p.Provider)+len(p.Effort)+len(p.Tier)+
			len(p.Playbook)+len(p.WT)+len(p.ReplyID)+len(p.Branch)+len(p.Kind)+len(p.CreatedAt))
}

func recordSize(r Record) int64 {
	return int64(unsafe.Sizeof(Record{})) +
		int64(len(r.Kind)+len(r.Hash)+len(r.Stem)+len(r.Section)+len(r.Status)+len(r.Date)+len(r.Subject)+len(r.Text)) +
		stringsSize(r.Paths) + stringsSize(r.Stems) + stringsSize(r.OtherStems) +
		provenanceSize(r.Provenance)
}

// bm25Size accounts the idf map: each term's key bytes plus a per-entry
// map overhead allowance, and the avgdl field.
func bm25Size(b bm25) int64 {
	n := int64(unsafe.Sizeof(bm25{})) + int64(len(b.idf))*48
	for term := range b.idf {
		n += int64(len(term))
	}
	return n
}

func corpusKeySize(key corpusCacheKey) int64 {
	return int64(len(key.root)+len(key.scanSince)+len(key.pathspecs)) + int64(unsafe.Sizeof(corpusCacheKey{}))
}

// corpusEntrySize is the exact accounted cost of a retained entry. Slice
// fields shared by several records (a commit's or ticket's Paths/Stems)
// are charged once via sliceID, matching the shared retention; scalar
// strings are charged per record exactly as recordSize charges them.
func corpusEntrySize(key corpusCacheKey, commits []rawCommit, tickets []liveTicketFile, records []Record, stats *bm25) int64 {
	size := corpusKeySize(key)
	for _, c := range commits {
		size += rawCommitSize(c)
	}
	for _, t := range tickets {
		size += liveTicketSize(t)
	}
	seen := map[stringSlice]bool{}
	chargeSlice := func(in []string) int64 {
		if len(in) == 0 {
			return 0
		}
		id := sliceID(in)
		if seen[id] {
			return 0
		}
		seen[id] = true
		return stringsSize(in)
	}
	for _, r := range records {
		size += int64(unsafe.Sizeof(Record{})) +
			int64(len(r.Kind)+len(r.Hash)+len(r.Stem)+len(r.Section)+len(r.Status)+len(r.Date)+len(r.Subject)+len(r.Text)) +
			provenanceSize(r.Provenance) +
			chargeSlice(r.Paths) + chargeSlice(r.Stems) + chargeSlice(r.OtherStems)
	}
	if stats != nil {
		size += bm25Size(*stats)
	}
	return size
}
