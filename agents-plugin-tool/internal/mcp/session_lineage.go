package mcp

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// session_lineage.go owns the key store's lineage index: a key -> parent edge
// for every key in the store, resident in RAM per key-store root, which
// session.children walks instead of listing the store and reading every
// key.json on each call.
//
// Sources of truth and repair:
//
//   - key.json (or a legacy keys/<key>.json) stays authoritative. Parent is
//     written only at claim (claimKeyWithPolicyParent), so a key's edge never
//     changes while the key exists; legacy->split migration keeps it.
//   - Key-set membership is revalidated against the root stamps of sessions/
//     and keys/ (keyStoreMods). Claim, prune and migration each add or remove
//     a root entry, so a changed stamp triggers one re-listing (listKeys, two
//     ReadDir) and a diff: only newly listed keys have their key.json read,
//     and vanished keys drop out. A stamp taken inside
//     wsdashboard.FileCacheRacyWindow of its mtime counts as changed on the
//     next validation, because a later change in the same mtime tick would not
//     move it.
//   - A listed key whose record is not readable yet (a claim in progress, a
//     crash-cut directory) stays pending and is re-read on every validation:
//     its later key.json write moves no root stamp.
//   - Mutable child fields (Root, Scope, Note) are not indexed: children reads
//     them for visited subtree members only, through the normal record reader.
//
// Persistence: session-lineage.db (session_lineage_db.go) at the cache root
// caches the edges across processes, so a cold process reads the index plus
// one listing diff instead of every key.json. It is a best-effort cache: RAM
// plus the listing is always sufficient, and every DB failure degrades to
// listing plus key.json reads without surfacing an error.
//
// Ownership: the daemon holds one sessionLineage per key-store root in the
// shared SessionRecordCaches (persistent: its DB handle stays open and it runs
// compaction); a store without shared records owns one itself (not
// persistent: it opens the DB only for a refresh that needs it and closes it
// before the refresh returns, and never compacts).
//
// Locking: l.mu is a leaf lock. It is never held across filesystem or
// database I/O, and s.mu is never taken while holding it (mint holds s.mu and
// then takes l.mu briefly for its write-through). session.children takes no
// s.mu at all.

const (
	// lineageDBName is the side-index file, a sibling of sessions/ and keys/
	// in the cache root, never inside either, so its own and its -wal/-shm
	// churn never moves a root stamp.
	lineageDBName = "session-lineage.db"
	// lineageSchemaVersion is the side-index schema this binary reads and
	// writes (meta.schema_version).
	lineageSchemaVersion = 1

	// lineageReadBatch bounds how many discovered keys a refresh reads before
	// applying them to RAM and committing them to the index, so a cold
	// rebuild a caller abandons keeps its committed work.
	lineageReadBatch = 256
	// lineageRetryAfter is how long an unavailable index (newer schema,
	// failed rebuild, failed remove, busy open) stays unused before a later
	// refresh tries it again; never once per call.
	lineageRetryAfter = 5 * time.Minute

	// lineageOpenBusyTimeout bounds the wait for SQLite locks while opening,
	// creating or rebuilding the index.
	lineageOpenBusyTimeout = 2 * time.Second
	// lineageWriteBusyTimeout bounds each steady-state index write: a write
	// that meets a busy lock (another process's write, a checkpoint) fails
	// fast and its ops stay queued for the next flush.
	lineageWriteBusyTimeout = 250 * time.Millisecond

	// Compaction triggers (session_lineage_db.go compact): a free-page ratio
	// at or above lineageCompactFreeRatio with at least
	// lineageCompactMinFreePages free pages, or lineageCompactMaxAge since
	// the last pass, whichever comes first.
	lineageCompactFreeRatio    = 0.25
	lineageCompactMinFreePages = 16
	lineageCompactMaxAge       = 30 * 24 * time.Hour
)

// lineageRow is one persisted edge: key's parent ("" for a parentless key)
// and whether the key was last read from the legacy layout. legacy is
// informational; membership comes from listKeys' union of both layouts.
type lineageRow struct {
	key    string
	parent string
	legacy bool
}

// lineageOp is one queued index write: an upsert of row, or, when del, a
// delete of row.key.
type lineageOp struct {
	row lineageRow
	del bool
}

// lineageStamp is the key store's membership stamp: keyStoreMods' root
// mtimes, and racy when either mtime lies inside FileCacheRacyWindow of the
// moment the stamp was taken (such a stamp never validates a later call).
type lineageStamp struct {
	mods [2]time.Time
	racy bool
}

// takeLineageStamp stats both roots (two wsstate.Stat calls via
// keyStoreMods). An unreadable sessions root is an error; a missing legacy
// root is a zero mtime.
func takeLineageStamp(d sessionDirs, now time.Time) (lineageStamp, error) {
	mods, err := keyStoreMods(d)
	if err != nil {
		return lineageStamp{}, err
	}
	stamp := lineageStamp{mods: mods}
	for _, m := range mods {
		if m.IsZero() {
			continue
		}
		if now.Sub(m) < wsdashboard.FileCacheRacyWindow {
			stamp.racy = true
		}
	}
	return stamp, nil
}

// matches reports whether a stored stamp still validates current: equal
// mtimes and the stored one taken outside the racy window.
func (st lineageStamp) matches(current lineageStamp) bool {
	return !st.racy && st.mods == current.mods
}

// lineageStats are the index seam's counters, cumulative per lineage. Tests
// diff two snapshots around one call.
type lineageStats struct {
	validations   int64 // validate calls
	listings      int64 // listing diffs (listKeys calls)
	discoverReads int64 // key records read by refreshes (new + pending keys)
	pendingReads  int64 // the subset of discoverReads that retried a pending key
	dbOpens       int64 // successful index opens (rebuilds included)
	dbLoads       int64 // full-table reads (loadAll)
	dbRowsRead    int64 // rows returned by full-table reads
	dbWrites      int64 // committed index write transactions
	dbWriteSkips  int64 // flushes that failed (busy or other) and stayed queued
	dbUnavailable int64 // refreshes that found the index unavailable
}

// lineageCounters is the atomic form of lineageStats.
type lineageCounters struct {
	validations, listings, discoverReads, pendingReads              atomic.Int64
	dbOpens, dbLoads, dbRowsRead, dbWrites, dbWriteSkips, dbUnavail atomic.Int64
}

func (c *lineageCounters) snapshot() lineageStats {
	return lineageStats{
		validations:   c.validations.Load(),
		listings:      c.listings.Load(),
		discoverReads: c.discoverReads.Load(),
		pendingReads:  c.pendingReads.Load(),
		dbOpens:       c.dbOpens.Load(),
		dbLoads:       c.dbLoads.Load(),
		dbRowsRead:    c.dbRowsRead.Load(),
		dbWrites:      c.dbWrites.Load(),
		dbWriteSkips:  c.dbWriteSkips.Load(),
		dbUnavailable: c.dbUnavail.Load(),
	}
}

// sessionLineage is one key-store root's lineage index. Its zero value is not
// ready; use newSessionLineage. Implementations may add private fields; the
// method contracts below are the seam other files and tests rely on.
type sessionLineage struct {
	dirs       sessionDirs
	persistent bool
	// now is the clock for stamp raciness and index timestamps (test seam;
	// nil means time.Now). It is the wall clock, not sessionStore.now: the
	// stamps it judges are real filesystem mtimes.
	now func() time.Time
	// beforeRead, when set, runs before each discovery read of key (test seam
	// for blocking or counting a refresh mid-flight).
	beforeRead func(key string)

	mu sync.Mutex
	// loaded reports that edges reflect a completed listing (stamp).
	loaded bool
	// dbLoaded reports that the index's rows were merged once.
	dbLoaded bool
	stamp    lineageStamp
	// dirty forces the next validation to re-list (invalidate).
	dirty bool
	// edges holds every known key with a readable record: key -> row.
	edges map[string]lineageRow
	// kids is parent -> child-key set for non-empty parents (derived from
	// edges, maintained incrementally).
	kids map[string]map[string]struct{}
	// pending is listed keys whose record was not readable yet.
	pending map[string]struct{}
	// unsynced is index writes not yet committed, newest op per key.
	unsynced map[string]lineageOp
	// refreshing is closed when the in-flight refresh lands (single-flight).
	refreshing chan struct{}
	// racing is keys written through (noteClaimed, repairEdge) while a
	// refresh is in flight; that refresh's diff leaves them alone.
	racing map[string]struct{}

	// db is the persistent handle (persistent lineages only); nil when not
	// open. dbRetryAt defers reopening an unavailable index.
	db        *lineageIndexDB
	dbRetryAt time.Time

	counters lineageCounters
}

// newSessionLineage returns an empty, unloaded lineage for d. persistent
// lineages keep their index handle open between refreshes and run
// compaction; others open the index only inside a refresh that needs it.
func newSessionLineage(d sessionDirs, persistent bool) *sessionLineage {
	return &sessionLineage{
		dirs:       d,
		persistent: persistent,
		edges:      map[string]lineageRow{},
		kids:       map[string]map[string]struct{}{},
		pending:    map[string]struct{}{},
		unsynced:   map[string]lineageOp{},
	}
}

// validate brings the edges up to date with the key store, reading only what
// changed, and returns only a key-store error (an unreadable sessions root or
// a failed listing); index failures never surface. Protocol:
//
//  1. Take the stamp (takeLineageStamp) outside l.mu.
//  2. Under l.mu: when loaded, not dirty, stamp matches and pending is
//     empty, return (no listing, no read, no DB access). When a refresh is in
//     flight, wait for it to land and start over at 1.
//  3. Otherwise claim the refresh (refreshing, fresh racing set, dirty
//     cleared) and run it outside l.mu:
//     a. When the index's rows were never merged, load them (one full-table
//     read; persistent: open/keep the handle; otherwise a per-refresh open)
//     and merge each row whose key RAM does not know yet. RAM wins.
//     b. When not loaded, dirty, or the stamp does not match: listKeys once,
//     then diff against edges+pending: vanished keys (not racing) drop
//     from edges/kids/pending with a queued delete; newly listed keys are
//     read. Pending keys are re-read either way.
//     c. Discovery reads go through the store's readFile seam when set,
//     otherwise readRecordFile directly (never the shared record LRU, so a
//     cold rebuild does not evict hot entries), key.json then the legacy
//     file (loadRecordWith). Read in batches of lineageReadBatch; after
//     each batch, apply results under l.mu (skipping racing keys): readable
//     -> edge + queued upsert, pending removed; unreadable -> pending. Then
//     flush the queue outside l.mu.
//     d. Store the stamp taken in 1 and mark loaded; clear racing; close
//     refreshing.
//
// A flush (persistent or per-refresh handle) commits the queued ops in one
// transaction with lineageWriteBusyTimeout; a failed flush re-queues ops
// whose key was not superseded meanwhile. After a flush that deleted rows,
// and once after a persistent open, a persistent lineage triggers the
// index's asynchronous compaction check (never on the caller's goroutine).
func (l *sessionLineage) validate(s *sessionStore) error {
	panic("session lineage: validate not implemented")
}

// childrenOf returns parent's known child keys, sorted, as a fresh slice
// (a snapshot under l.mu; no I/O). An empty parent has no children.
func (l *sessionLineage) childrenOf(parent string) []string {
	panic("session lineage: childrenOf not implemented")
}

// noteClaimed writes a freshly claimed key's edge through to RAM and queues
// its upsert (mint and AgentKeyStore.ensure, via claimKeyWithPolicyParent).
// RAM only: no I/O, safe under s.mu. During a refresh the key joins racing.
// It never opens the index: a store that never refreshes never creates it.
func (l *sessionLineage) noteClaimed(key, parent string) {
	panic("session lineage: noteClaimed not implemented")
}

// repairEdge replaces key's edge with parent after a children walk read a
// record whose Parent disagrees with the index, and queues the upsert. RAM
// only; during a refresh the key joins racing.
func (l *sessionLineage) repairEdge(key, parent string) {
	panic("session lineage: repairEdge not implemented")
}

// invalidate forces the next validation to re-list (prune calls it after
// removing keys; the listing diff then drops them and queues their deletes).
// RAM only.
func (l *sessionLineage) invalidate() {
	panic("session lineage: invalidate not implemented")
}

// stats returns the seam counters.
func (l *sessionLineage) stats() lineageStats { return l.counters.snapshot() }

// close flushes queued ops best-effort, then closes a persistent handle and
// joins its compaction. Idempotent; a later validate reopens on demand.
func (l *sessionLineage) close() error {
	panic("session lineage: close not implemented")
}

// lineage returns d's lineage: the daemon-shared one held by the record
// cache when the store shares records, otherwise the store's own
// (re-created when the store's key-store root changes).
func (s *sessionStore) lineage(d sessionDirs) *sessionLineage {
	if c := s.recordCache(d); c != nil {
		return c.lineageIndex()
	}
	if own := s.ownLineage.Load(); own != nil && own.dirs == d {
		return own
	}
	fresh := newSessionLineage(d, false)
	for {
		own := s.ownLineage.Load()
		if own != nil && own.dirs == d {
			return own
		}
		if s.ownLineage.CompareAndSwap(own, fresh) {
			return fresh
		}
	}
}
