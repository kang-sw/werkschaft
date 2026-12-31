package wsdashboard

import (
	"bytes"
	"encoding/json"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// snapshotClosedIdleTTL bounds how long an unviewed, inactive/closed
	// snapshot stays cached in SnapshotCache.files without a Load access.
	snapshotClosedIdleTTL = 15 * time.Minute

	// snapshotClosedMaxEntries caps how many unviewed, inactive/closed
	// snapshots SnapshotCache.files retains in memory (LRU eviction).
	snapshotClosedMaxEntries = 128

	// snapshotClosedSweepInterval throttles opportunistic TTL sweeps on reads.
	snapshotClosedSweepInterval = time.Minute
)

// SnapshotCache holds the parsed live snapshots of sessions (FileCache): a
// page render, its refresh stamp, and a session re-read (HashLiveStores)
// each read the snapshot of every session they name. File validation is shared
// across those readers at most once per fileCacheValidationInterval (5 s), even
// for recent files, with explicit store-change signals invalidating immediately. A hosted
// session's in-memory copy (publishLive, or SetLiveParsed from another cache's
// publish) is served in place of its file, with no stat, until ClearLive. The zero value is
// ready; a nil cache reads every time.
//
// Retained model evidence (observed) overlays every snapshot Snapshot reads,
// except a hosted copy whose writer folded the evidence store into its
// own state (publishLive with folded): that copy already holds the fold the
// overlay would build, so its reads touch no evidence file. Another writer
// adding evidence beside the copy's (shareObserved) returns the session to
// the overlay until ClearLive.
type SnapshotCache struct {
	files         FileCache[*parsedSnapshot]
	observed      wslive.ObservedCache
	observedPrint observedFingerprintCache
	outputRates   wslive.OutputRateCache
	// load is an instance-local snapshot opener/decoder seam for tests.
	load func(string) (parsedSnapshot, error)
	// parse is an instance-local decode counter seam, configured before use.
	parse func([]byte) (parsedSnapshot, error)
	// liveMarshals optionally counts full live-snapshot encode attempts, including
	// failures, but not canonical-document encoding inside parseSnapshot.
	// This instance-local test seam is configured before use; nil adds no counter.
	liveMarshals *atomic.Int64
	// now, closedIdleTTL, closedMaxEntries, and viewedPaths are optional
	// instance-local seams; zero values use production defaults. viewedPaths is
	// always invoked outside liveMu and files.mu so callers can read broker
	// subscriptions without lock inversion.
	now              func() time.Time
	closedIdleTTL    time.Duration
	closedMaxEntries int
	viewedPaths      func() map[string]bool

	liveMu sync.Mutex
	live   map[string]*parsedSnapshot // by snapshot path
	// shared names the hosted sessions, by snapshot path, whose evidence
	// store another writer may add to; under liveMu, cleared by ClearLive.
	shared map[string]bool
	// protected names snapshot paths retained across closed TTL/LRU sweeps
	// (e.g., active index sessions and viewed broker streams); under liveMu.
	protected map[string]bool
	// usageSeq tracks storeLive/ClearLive/Invalidate transitions per snapshot path
	// (under liveMu, deleted by Forget) so closed-usage callers never reuse a
	// stale skip across direct cache updates.
	usageSeq map[string]uint64

	sweepMu         sync.Mutex
	lastSweepAt     time.Time
	lastSweepMisses int64
	lastSweepChecks int
	evictions       atomic.Int64
	// liveHits counts reads served from live (LiveHits).
	liveHits atomic.Int64
}

// parsedSnapshot is one snapshot file read: the snapshot, and the document
// without updatedAt that HashLiveStores folds (docOK false when the file is
// no JSON object).
type parsedSnapshot struct {
	snap      wslive.Snapshot
	canonical []byte
	docOK     bool
	// folded marks a hosted copy whose writer seeded its state from the
	// evidence store before its slot opened (ObservedFoldSlot); never set
	// on a file read.
	folded bool
	// beat is a hosted copy's document with updatedAt 0 (newLiveSnapshot): a publish
	// with the same one is a heartbeat and reuses this parse. Nil on a file
	// read.
	beat []byte
	// beatExact proves snap still represents beat, excluding UpdatedAt and
	// InProcessLive. Set only after comparing the input to its owned parse;
	// decoding and RecoverEndUnknown can otherwise change the representation.
	beatExact bool
}

// LiveSnapshot is one publish of a hosted session's snapshot, parsed once and
// handed to every cache that serves it (SetLiveParsed). parsed is immutable and
// shared between caches and their readers; each cache copies it into a wrapper
// of its own before stamping the per-publish fields below or its fold marker.
// The zero value holds no copy.
type LiveSnapshot struct {
	parsed        *parsedSnapshot
	updatedAt     int64
	inProcessLive bool
}

// NewLiveSnapshot parses snap for SetLiveParsed. It keeps no reference to
// snap's data: the caller may reuse snap.
func NewLiveSnapshot(snap wslive.Snapshot) (LiveSnapshot, error) {
	return newLiveSnapshot(snap, nil, nil)
}

// newLiveSnapshot is NewLiveSnapshot; it reuses held when snap differs from it
// in updatedAt or InProcessLive alone. A nil parse is parseSnapshot.
func newLiveSnapshot(snap wslive.Snapshot, held *parsedSnapshot, parse func([]byte) (parsedSnapshot, error)) (LiveSnapshot, error) {
	return newLiveSnapshotCounted(snap, held, parse, nil)
}

func newLiveSnapshotCounted(snap wslive.Snapshot, held *parsedSnapshot, parse func([]byte) (parsedSnapshot, error), marshals *atomic.Int64) (LiveSnapshot, error) {
	// The document is marshaled with updatedAt 0, the one field a heartbeat
	// moves, and each wrapper takes snap's back: the same parse as of snap's
	// own document, since no other field reads updatedAt and the canonical
	// document drops it. An unchanged document reuses the held parse (only
	// read by its readers) instead of parsing again.
	live := LiveSnapshot{parsed: held, updatedAt: snap.UpdatedAt, inProcessLive: snap.InProcessLive}
	// A normalized parse alone is not a proof of the original beat's bytes.
	// Compare only against an owned parse previously proven to match its input.
	if held != nil && held.beatExact && sameSnapshotBeat(snap, held.snap) {
		return live, nil
	}
	snap.UpdatedAt = 0
	if marshals != nil {
		marshals.Add(1)
	}
	raw, err := json.Marshal(snap)
	if err != nil {
		return LiveSnapshot{}, err
	}
	if held != nil && bytes.Equal(held.beat, raw) {
		return live, nil
	}
	if parse == nil {
		parse = parseSnapshot
	}
	p, err := parse(raw)
	if err != nil {
		return LiveSnapshot{}, err
	}
	p.beat = raw
	p.beatExact = sameSnapshotBeat(snap, p.snap)
	live.parsed = &p
	return live, nil
}

func (l LiveSnapshot) valid() bool { return l.parsed != nil }

// loadSnapshot reads and parses a snapshot file; an error when it does not
// read or its snapshot does not parse.
func loadSnapshot(path string) (parsedSnapshot, error) {
	raw, err := wsstate.ReadFileOnce(path)
	if err != nil {
		return parsedSnapshot{}, err
	}
	return parseSnapshot(raw)
}

// parseSnapshot parses a snapshot document.
func parseSnapshot(raw []byte) (parsedSnapshot, error) {
	var p parsedSnapshot
	if err := json.Unmarshal(raw, &p.snap); err != nil {
		return parsedSnapshot{}, err
	}
	p.snap.RecoverEndUnknown()
	var doc map[string]any
	if json.Unmarshal(raw, &doc) == nil {
		delete(doc, "updatedAt")
		// The covered holder record only moves with the writer's input.
		delete(doc, "holderId")
		delete(doc, "holderSeq")
		p.canonical, _ = json.Marshal(doc)
		p.docOK = true
	}
	return p, nil
}

// read returns the parsed snapshot file at path.
func (c *SnapshotCache) read(path string) (*parsedSnapshot, error) {
	if c == nil {
		p, err := loadSnapshot(path)
		return &p, err
	}
	c.liveMu.Lock()
	p, ok := c.live[path]
	c.liveMu.Unlock()
	if ok {
		c.liveHits.Add(1)
		return p, nil
	}
	load := c.load
	if load == nil {
		load = loadSnapshot
	}
	v, err := c.files.LoadIdentity(path, func(path string) (*parsedSnapshot, error) {
		p, err := load(path)
		return &p, err
	})
	c.maybeSweepAt(c.clock())
	return v, err
}

// FreshSnapshot reads current admission/capability evidence without trusting
// the presentation cache or loading retained history. Hosted RAM still takes
// precedence over disk. A disk read is not published to the presentation cache.
func (c *SnapshotCache) FreshSnapshot(stateDir, replyID string) *wslive.Snapshot {
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	load := loadSnapshot
	if c != nil {
		c.liveMu.Lock()
		p, ok := c.live[path]
		c.liveMu.Unlock()
		if ok {
			c.liveHits.Add(1)
			return &p.snap
		}
		if c.load != nil {
			load = c.load
		}
	}
	p, err := load(path)
	if err != nil {
		return nil
	}
	return &p.snap
}

// lastKnown returns snapshot evidence already read by the index or a page,
// without probing disk. The index polling backstop/nudges keep file evidence
// current; the clock still ages it on every stamp. Live copies take priority.
// The returned snapshot and all reachable data are immutable; callers only read.
func (c *SnapshotCache) lastKnown(stateDir, replyID string) *wslive.Snapshot {
	if c == nil {
		// Uncached standalone readers retain their existing read-through behavior.
		return c.snapshotWithoutObserved(stateDir, replyID)
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	p, ok := c.live[path]
	c.liveMu.Unlock()
	if ok {
		return &p.snap
	}
	c.files.mu.Lock()
	e, ok := c.files.entries[path]
	c.files.mu.Unlock()
	if !ok {
		return nil
	}
	return &e.val.snap
}

func snapshotStaleAt(snap *wslive.Snapshot) time.Time {
	if snap == nil || snap.InProcessLive {
		return time.Time{}
	}
	beat := snap.HeartbeatMs
	if beat <= 0 {
		beat = wslive.HeartbeatInterval.Milliseconds()
	}
	// Snapshot.Stale uses a strict greater-than millisecond comparison.
	return time.UnixMilli(snap.UpdatedAt + wslive.StaleAfterBeats*beat + 1)
}

// SetLive serves snap as session replyID's snapshot under stateDir in place
// of its file, until ClearLive, and reports whether it differs from the
// copy it replaces beyond updatedAt (a first copy always does). The cache
// keeps a copy of its own: the caller may reuse snap. Tests seed a cache with
// it; the daemon publishes through publishLive and SetLiveParsed.
func (c *SnapshotCache) SetLive(stateDir, replyID string, snap wslive.Snapshot) bool {
	return c.setLive(stateDir, replyID, snap, false)
}

// setLive is SetLive; folded reports that snap's writer folded the session's
// evidence store into its state, so reads take the fold from snap.
func (c *SnapshotCache) setLive(stateDir, replyID string, snap wslive.Snapshot, folded bool) bool {
	_, changed := c.publishLive(stateDir, replyID, snap, folded)
	return changed
}

// publishLive is setLive that also returns the parsed copy, for a second cache
// to store without parsing again (SetLiveParsed). A snapshot that does not
// marshal or parse returns the zero LiveSnapshot and keeps the held copy. A nil
// cache stores nothing, reports a change, and still parses.
func (c *SnapshotCache) publishLive(stateDir, replyID string, snap wslive.Snapshot, folded bool) (LiveSnapshot, bool) {
	if c == nil {
		live, _ := NewLiveSnapshot(snap)
		return live, true
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	held := c.live[path]
	c.liveMu.Unlock()
	live, err := newLiveSnapshotCounted(snap, held, c.parse, c.liveMarshals)
	if err != nil {
		return LiveSnapshot{}, false
	}
	return live, c.storeLive(stateDir, replyID, live, folded)
}

// SetLiveParsed is SetLive of a snapshot another cache's publish already
// parsed. The cache shares live's parse and never writes to it. The zero
// LiveSnapshot changes nothing.
func (c *SnapshotCache) SetLiveParsed(stateDir, replyID string, live LiveSnapshot) bool {
	if c == nil {
		return true
	}
	if !live.valid() {
		return false
	}
	return c.storeLive(stateDir, replyID, live, false)
}

// storeLive publishes a wrapper of live's parse as the session's copy and
// reports whether it differs from the one it replaces (SetLive).
func (c *SnapshotCache) storeLive(stateDir, replyID string, live LiveSnapshot, folded bool) bool {
	dir := SessionDir(stateDir, replyID)
	path := wslive.SnapshotPath(dir)
	// Readers of any cache may retain live.parsed across publication, so the
	// stamps go on a copy. Nested data is immutable: a shallow copy is enough.
	next := *live.parsed
	p := &next
	p.snap.UpdatedAt = live.updatedAt
	p.snap.InProcessLive = live.inProcessLive
	p.folded = folded
	c.outputRates.Remember(dir, p.snap.Lead.OutputRate)
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	prev, had := c.live[path]
	if c.live == nil {
		c.live = map[string]*parsedSnapshot{}
	}
	c.live[path] = p
	if c.usageSeq == nil {
		c.usageSeq = map[string]uint64{}
	}
	c.usageSeq[path]++
	return !had || !prev.docOK || !p.docOK || !bytes.Equal(prev.canonical, p.canonical) || prev.snap.InProcessLive != p.snap.InProcessLive
}

// ClearLive drops session replyID's in-memory copy under stateDir, so its
// file is read again.
func (c *SnapshotCache) ClearLive(stateDir, replyID string) {
	if c == nil {
		return
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	delete(c.live, path)
	delete(c.shared, path)
	c.files.forget(path)
	if c.usageSeq == nil {
		c.usageSeq = map[string]uint64{}
	}
	c.usageSeq[path]++
	c.liveMu.Unlock()
}

// shareObserved records that a writer other than the hosted copy's may add
// evidence for session replyID under stateDir: until ClearLive, its reads
// overlay the evidence store again, as a file-only session's do.
func (c *SnapshotCache) shareObserved(stateDir, replyID string) {
	if c == nil {
		return
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	if c.shared == nil {
		c.shared = map[string]bool{}
	}
	c.shared[path] = true
	c.liveMu.Unlock()
}

func (c *SnapshotCache) hasLive(stateDir, replyID string) bool {
	if c == nil {
		return false
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	_, ok := c.live[path]
	c.liveMu.Unlock()
	return ok
}

func (c *SnapshotCache) usageSeqFor(stateDir, replyID string) uint64 {
	if c == nil {
		return 0
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	seq := c.usageSeq[path]
	c.liveMu.Unlock()
	return seq
}

// snapshotWithoutObserved reads the shared live snapshot without loading
// retained history. Use Snapshot only when rendered output consumes history.
func (c *SnapshotCache) snapshotWithoutObserved(stateDir, replyID string) *wslive.Snapshot {
	snap, _ := c.snapshotWithoutObservedResult(stateDir, replyID)
	return snap
}

func (c *SnapshotCache) snapshotWithoutObservedResult(stateDir, replyID string) (*wslive.Snapshot, error) {
	p, err := c.read(wslive.SnapshotPath(SessionDir(stateDir, replyID)))
	if err != nil {
		return nil, err
	}
	if c != nil {
		c.outputRates.Remember(SessionDir(stateDir, replyID), p.snap.Lead.OutputRate)
	}
	return &p.snap, nil
}

// warmOutputRate restores a legacy-stripped rate once during authoritative
// session indexing. Presentation reads use only the warmed in-memory value.
func (c *SnapshotCache) warmOutputRate(stateDir, replyID string) {
	if c == nil {
		return
	}
	c.outputRates.Warm(SessionDir(stateDir, replyID))
}

// Snapshot reads the live snapshot of session replyID under stateDir; nil
// when it has none. The snapshot is shared: the caller only reads it.
func (c *SnapshotCache) Snapshot(stateDir, replyID string) *wslive.Snapshot {
	snap, _ := c.snapshotResult(stateDir, replyID)
	return snap
}

// snapshotResult preserves read failures for incremental consumers that must
// retry transient errors rather than cache them as an authoritative absence.
func (c *SnapshotCache) snapshotResult(stateDir, replyID string) (*wslive.Snapshot, error) {
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	if p, ok := c.foldedCopy(path); ok {
		return &p.snap, nil
	}
	cached, err := c.read(path)
	if err != nil {
		return nil, err
	}
	// Overlays replace fields on a private wrapper and clone any changed containers.
	p := *cached
	dir := SessionDir(stateDir, replyID)
	var observed *wslive.ObservedCache
	var outputRates *wslive.OutputRateCache
	if c != nil {
		observed = &c.observed
		outputRates = &c.outputRates
	}
	observed.Load(dir).Overlay(&p.snap)
	// New writers fold OutputRate into snapshot/RAM. A legacy-stripped snapshot
	// overlays only the value warmed during authoritative session indexing;
	// presentation reads never touch the recovery sidecar.
	outputRates.Remember(dir, p.snap.Lead.OutputRate)
	if p.snap.Lead.Observed == nil && p.snap.Lead.OutputRate == nil {
		wslive.OverlayOutputRate(&p.snap, outputRates.Cached(dir))
	}
	return &p.snap, nil
}

// foldedCopy is the hosted copy at snapshot path when it stands for its
// session's evidence store (both segments and the legacy directory). Its writer
// seeded from the whole store and applies each record it writes, so it holds no
// record the copy lacks, and the overlay would rebuild the copy's own fold:
// the same Current and History per producer. No copy, an undeclared one, or a
// shared one (another writer) is overlaid instead.
func (c *SnapshotCache) foldedCopy(path string) (*parsedSnapshot, bool) {
	if c == nil {
		return nil, false
	}
	c.liveMu.Lock()
	defer c.liveMu.Unlock()
	p, ok := c.live[path]
	served := ok && p.folded && !c.shared[path]
	if served {
		// A declined copy is counted by the read that follows.
		c.liveHits.Add(1)
	}
	return p, served
}

// Invalidate expires disk snapshot and observed-evidence validation after a
// change signal without discarding last-known evidence, hosted RAM, or history.
// The evidence metadata print retains its independent fallback TTL.
func (c *SnapshotCache) Invalidate(stateDir, replyID string) {
	if c == nil {
		return
	}
	path := wslive.SnapshotPath(SessionDir(stateDir, replyID))
	c.liveMu.Lock()
	c.files.InvalidateUnder(path)
	if c.usageSeq == nil {
		c.usageSeq = map[string]uint64{}
	}
	c.usageSeq[path]++
	c.liveMu.Unlock()
	c.observed.Invalidate(SessionDir(stateDir, replyID))
}

// Forget drops the cached snapshot file of session replyID under stateDir;
// an in-memory copy stays until ClearLive (its slot owns it).
func (c *SnapshotCache) Forget(stateDir, replyID string) {
	if c == nil {
		return
	}
	dir := SessionDir(stateDir, replyID)
	path := wslive.SnapshotPath(dir)
	c.liveMu.Lock()
	delete(c.usageSeq, path)
	c.files.ForgetUnder(dir)
	c.liveMu.Unlock()
	c.observed.Forget(dir)
	c.invalidateObserved(dir)
	c.outputRates.Forget(dir)
}

// Counts reports the snapshot reads served from the cache and the ones that
// read the file.
func (c *SnapshotCache) Counts() (hits, misses int64) {
	if c == nil {
		return 0, 0
	}
	return c.files.Counts()
}

// LiveHits reports the snapshot reads served from a hosted in-memory copy,
// which Counts does not include.
func (c *SnapshotCache) LiveHits() int64 {
	if c == nil {
		return 0
	}
	return c.liveHits.Load()
}

// SetProtected replaces the set of snapshot paths protected from closed idle
// TTL and closed LRU eviction (such as active or currently viewed sessions).
// Callers build paths before calling SetProtected/Sweep so SnapshotCache never
// acquires index or broker locks.
func (c *SnapshotCache) SetProtected(paths map[string]bool) {
	if c == nil {
		return
	}
	var next map[string]bool
	if len(paths) > 0 {
		next = make(map[string]bool, len(paths))
		for p, on := range paths {
			if on {
				next[p] = true
			}
		}
		if len(next) == 0 {
			next = nil
		}
	}
	c.liveMu.Lock()
	c.protected = next
	c.liveMu.Unlock()
}

// Sweep evicts closed, unprotected entries from SnapshotCache.files that have
// exceeded the idle TTL or the bounded closed LRU cap, using memory-only state
// with zero disk I/O. It returns the number of cached snapshot entries evicted.
func (c *SnapshotCache) Sweep() int {
	if c == nil {
		return 0
	}
	return c.sweepAt(c.clock())
}

// Evictions reports how many cached snapshot entries were evicted by Sweep or
// opportunistic closed-cache cleanup (a test seam).
func (c *SnapshotCache) Evictions() int64 {
	if c == nil {
		return 0
	}
	return c.evictions.Load()
}

func (c *SnapshotCache) clock() time.Time {
	if c != nil && c.now != nil {
		return c.now()
	}
	return c.files.clock()
}

func (c *SnapshotCache) effectiveClosedIdleTTL() time.Duration {
	if c != nil && c.closedIdleTTL > 0 {
		return c.closedIdleTTL
	}
	return snapshotClosedIdleTTL
}

func (c *SnapshotCache) effectiveClosedMaxEntries() int {
	if c != nil && c.closedMaxEntries > 0 {
		return c.closedMaxEntries
	}
	return snapshotClosedMaxEntries
}

func (c *SnapshotCache) effectiveSweepInterval() time.Duration {
	ttl := c.effectiveClosedIdleTTL()
	if ttl > 0 && ttl < snapshotClosedSweepInterval {
		return ttl
	}
	return snapshotClosedSweepInterval
}

func (c *SnapshotCache) maybeSweepAt(now time.Time) {
	if c == nil {
		return
	}
	c.sweepMu.Lock()
	lastAt := c.lastSweepAt
	lastMisses := c.lastSweepMisses
	lastChecks := c.lastSweepChecks
	c.sweepMu.Unlock()

	_, misses := c.files.Counts()
	entriesLen, checksLen := c.files.entryAndCheckCounts()
	maxClosed := c.effectiveClosedMaxEntries()
	capTrigger := (misses != lastMisses && entriesLen > maxClosed) || (checksLen > maxClosed && checksLen != lastChecks)
	interval := c.effectiveSweepInterval()
	ttlTrigger := lastAt.IsZero() || now.Sub(lastAt) >= interval || now.Before(lastAt)
	if !capTrigger && !ttlTrigger {
		return
	}
	c.sweepAt(now)
}

func (c *SnapshotCache) sweepAt(now time.Time) int {
	if c == nil {
		return 0
	}
	c.sweepMu.Lock()
	defer c.sweepMu.Unlock()

	ttl := c.effectiveClosedIdleTTL()
	maxClosed := c.effectiveClosedMaxEntries()
	entries, checks := c.files.snapshotForEviction()

	c.liveMu.Lock()
	protected := make(map[string]bool, len(c.live)+len(c.protected))
	for p := range c.live {
		protected[p] = true
	}
	for p, on := range c.protected {
		if on {
			protected[p] = true
		}
	}
	viewedFn := c.viewedPaths
	c.liveMu.Unlock()
	if viewedFn != nil {
		for p, on := range viewedFn() {
			if on {
				protected[p] = true
			}
		}
	}

	var evictEntries map[string]uint64
	var survivingClosed []fileCacheEntrySnapshot[*parsedSnapshot]
	for _, e := range entries {
		if protected[e.path] || !e.val.snap.Stale(now) {
			continue
		}
		if ttl > 0 && now.Sub(e.lastUsedAt) >= ttl {
			if evictEntries == nil {
				evictEntries = map[string]uint64{}
			}
			evictEntries[e.path] = e.seq
			continue
		}
		survivingClosed = append(survivingClosed, e)
	}
	if maxClosed > 0 && len(survivingClosed) > maxClosed {
		sort.Slice(survivingClosed, func(i, j int) bool {
			if survivingClosed[i].seq != survivingClosed[j].seq {
				return survivingClosed[i].seq < survivingClosed[j].seq
			}
			return survivingClosed[i].path < survivingClosed[j].path
		})
		excess := len(survivingClosed) - maxClosed
		if evictEntries == nil {
			evictEntries = make(map[string]uint64, excess)
		}
		for i := 0; i < excess; i++ {
			e := survivingClosed[i]
			evictEntries[e.path] = e.seq
		}
	}

	checkTTL := max(ttl, fileCacheValidationInterval)
	var evictChecks map[string]uint64
	var survivingChecks []fileCacheCheckSnapshot
	for _, chk := range checks {
		if protected[chk.path] {
			continue
		}
		if now.Sub(chk.at) >= checkTTL {
			if evictChecks == nil {
				evictChecks = map[string]uint64{}
			}
			evictChecks[chk.path] = chk.seq
			continue
		}
		survivingChecks = append(survivingChecks, chk)
	}
	if maxClosed > 0 && len(survivingChecks) > maxClosed {
		sort.Slice(survivingChecks, func(i, j int) bool {
			if survivingChecks[i].seq != survivingChecks[j].seq {
				return survivingChecks[i].seq < survivingChecks[j].seq
			}
			return survivingChecks[i].path < survivingChecks[j].path
		})
		excess := len(survivingChecks) - maxClosed
		if evictChecks == nil {
			evictChecks = make(map[string]uint64, excess)
		}
		for i := 0; i < excess; i++ {
			chk := survivingChecks[i]
			evictChecks[chk.path] = chk.seq
		}
	}

	evicted := 0
	if len(evictEntries) > 0 || len(evictChecks) > 0 {
		c.liveMu.Lock()
		evicted = c.files.evictIfUnchanged(evictEntries, evictChecks, func(path string) bool {
			_, isLive := c.live[path]
			return isLive || c.protected[path]
		})
		c.liveMu.Unlock()
		if evicted > 0 {
			c.evictions.Add(int64(evicted))
		}
	}
	c.lastSweepAt = now
	_, misses := c.files.Counts()
	c.lastSweepMisses = misses
	_, c.lastSweepChecks = c.files.entryAndCheckCounts()
	return evicted
}
