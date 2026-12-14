package mcp

import (
	"context"
	"errors"
	"io/fs"
	"maps"
	"path/filepath"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsstate"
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
//     a root entry, so a changed stamp triggers one re-listing
//     (listKeysWithSplit, two ReadDir) and a diff: newly listed keys and
//     cached keys whose layout changed (legacy vs split membership) have their
//     record read, and vanished keys drop out. A stamp taken inside
//     wsdashboard.FileCacheRacyWindow of its mtime counts as changed on the
//     next validation, because a later change in the same mtime tick would not
//     move it.
//   - A listed key whose record is not readable yet (a claim in progress, a
//     crash-cut directory, a malformed key.json) stays pending: its later
//     key.json write moves no root stamp, so the key is re-read without a
//     re-listing. Within lineagePendingGrace of when a refresh first found it
//     unreadable (a claim in progress) it is re-read on every validation;
//     after that at most once per lineagePendingRetryAfter, so a permanently
//     unreadable key never costs steady-state calls a refresh. A key that
//     becomes readable is picked up at its next due retry (an in-process
//     claim is written through at once by noteClaimed).
//   - Scope and root are claim-time identity for lead discovery. Children
//     still reads the actual record for every visited subtree member,
//     including mutable fields such as Note.
//
// Persistence: session-lineage.db (session_lineage_db.go) at the cache root
// caches the edges across processes, so a cold process reads the index plus
// one listing diff instead of every key.json. It is a best-effort cache: RAM
// plus the listing is always sufficient, and every DB failure degrades to
// listing plus key.json reads without surfacing an error. A refresh stops
// using the index at its first failure, so it waits at most one busy timeout;
// a failed (non-corrupt) write also defers further flushes for
// lineageWriteRetryAfter, keeping its ops queued until a later refresh's
// flush commits them. After close (daemon shutdown) the lineage never opens
// the index again: later refreshes run on RAM plus the listing.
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
	lineageSchemaVersion = 2

	// lineageReadBatch bounds how many discovered keys a refresh reads before
	// applying them to RAM and committing them to the index, so a cold
	// rebuild a caller abandons keeps its committed work.
	lineageReadBatch = 256
	// lineageRetryAfter is how long an unavailable index (newer schema,
	// failed rebuild, failed remove, busy open) stays unused before a later
	// refresh tries it again; never once per call.
	lineageRetryAfter = 5 * time.Minute
	// lineageWriteRetryAfter is how long flushes stay deferred after a failed
	// (busy or other non-corrupt) index write; the ops stay queued, so a busy
	// index costs at most one write busy timeout per this interval rather than
	// one per refresh.
	lineageWriteRetryAfter = 30 * time.Second
	// lineagePendingRetryAfter is how often a pending key (listed, record not
	// readable) is re-read once lineagePendingGrace has passed since a
	// refresh first found it unreadable.
	lineagePendingRetryAfter = 30 * time.Second
	// lineagePendingGrace is how long after first finding a pending key a
	// refresh re-reads it on every validation: a claim in progress writes
	// key.json right after creating its directory.
	lineagePendingGrace = wsdashboard.FileCacheRacyWindow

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

// lineageRow is one persisted edge: key's parent ("" for a parentless key),
// claim-time scope and root, and whether the key was last read from the legacy
// layout. On a listing diff, a cached row whose legacy flag disagrees with split
// membership (split added over legacy, or split removed leaving legacy) is
// dropped and reread.
type lineageRow struct {
	key    string
	parent string
	scope  string
	root   string
	legacy bool
}

// lineageOp is one queued index write: an upsert of row, or, when del, a
// delete of row.key.
type lineageOp struct {
	row lineageRow
	del bool
}

// lineagePending is one pending key's retry schedule (lineage clock): when a
// refresh first found it unreadable, and when it is next due for a re-read.
type lineagePending struct {
	firstSeen time.Time
	due       time.Time
}

// lineageStamp is the key store's membership stamp: keyStoreMods' root
// mtimes, and racy when either mtime lies inside FileCacheRacyWindow of the
// moment the stamp was taken (such a stamp never validates a later call).
type lineageStamp struct {
	mods [2]time.Time
	racy bool
}

// takeLineageStamp stats both roots (two wsstate.Stat calls via
// keyStoreMods). An unreadable sessions root is an error unless
// allowMissingSessions tolerates fs.ErrNotExist, in which case legacy is
// stat-ed for a legacy-only stamp or bothMissing is reported when both roots
// are absent; a missing legacy root is a zero mtime.
func takeLineageStamp(d sessionDirs, now time.Time, allowMissingSessions bool) (lineageStamp, bool, error) {
	mods, err := keyStoreMods(d)
	if err != nil {
		if !allowMissingSessions || !errors.Is(err, fs.ErrNotExist) {
			return lineageStamp{}, false, err
		}
		info, lerr := wsstate.Stat(d.legacy)
		if lerr != nil {
			if errors.Is(lerr, fs.ErrNotExist) {
				return lineageStamp{}, true, nil
			}
			return lineageStamp{}, false, lerr
		}
		mods = [2]time.Time{{}, info.ModTime()}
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
	return stamp, false, nil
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
	listings      int64 // listing diffs (listKeysWithSplit calls)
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
	// dbLoaded reports that the index's rows were merged once, or that a
	// completed listing made them unnecessary (RAM then knows every key, and
	// a late merge could only reintroduce rows of keys pruned meanwhile).
	dbLoaded bool
	stamp    lineageStamp
	// dirty forces the next validation to re-list (invalidate).
	dirty bool
	// edges holds every known key with a readable record: key -> row.
	edges map[string]lineageRow
	// kids is parent -> child-key set for non-empty parents (derived from
	// edges, maintained incrementally).
	kids map[string]map[string]struct{}
	// leads holds parentless roleLead records with an absolute root (derived
	// from edges, maintained incrementally).
	leads map[string]nudgeKeyIdentity
	// pending is listed keys whose record was not readable yet, with their
	// retry schedule. pendingDue is the earliest due time among them as of
	// the last refresh (conservative: a key resolved since may have set it).
	pending    map[string]lineagePending
	pendingDue time.Time
	// unsynced is index writes not yet committed, newest op per key.
	unsynced map[string]lineageOp
	// refreshing is closed when the in-flight refresh lands (single-flight).
	refreshing chan struct{}
	// racing is keys written through (noteClaimed, repairEdge) while a
	// refresh is in flight; that refresh's diff leaves them alone.
	racing map[string]struct{}

	// db is the persistent handle (persistent lineages only); nil when not
	// open. dbRetryAt defers reopening an unavailable index; writeRetryAt
	// defers flushes after a failed write. closed (set by close) ends index
	// use for good.
	db           *lineageIndexDB
	dbRetryAt    time.Time
	writeRetryAt time.Time
	closed       bool
	// dbOptions are the index open seams (session_lineage_db.go); a nil now
	// takes the lineage clock.
	dbOptions lineageDBOptions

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
		leads:      map[string]nudgeKeyIdentity{},
		pending:    map[string]lineagePending{},
		unsynced:   map[string]lineageOp{},
	}
}

// validate brings the edges up to date with the key store, reading only what
// changed, and returns only a key-store error (an unreadable sessions root or
// a failed listing); index failures never surface. Protocol:
//
//  1. Take the stamp (takeLineageStamp) outside l.mu.
//  2. Under l.mu: when loaded, not dirty, stamp matches and no pending key
//     is due, return (no listing, no read, no DB access). When a refresh is
//     in flight, wait for it to land and start over at 1.
//  3. Otherwise claim the refresh (refreshing, fresh racing set, dirty
//     cleared) and run it outside l.mu:
//     a. When the index's rows were never merged, load them (one full-table
//     read; persistent: open/keep the handle; otherwise a per-refresh open)
//     and merge each row whose key RAM does not know yet. RAM wins.
//     b. When not loaded, dirty, or the stamp does not match: listKeysWithSplit
//     once (tolerating a missing sessions/ root when the stamp's sessions mtime
//     is zero), then diff against edges+pending: vanished keys and cached
//     edges whose legacy flag disagrees with split membership (not racing) drop
//     from edges/kids (and vanished keys drop from pending) with a queued
//     delete; newly listed keys and dropped layout-transition keys are read. Due
//     pending keys are re-read either way; pending keys not due yet are not.
//     c. Discovery reads go through the store's readFile seam when set,
//     otherwise readRecordFile directly (never the shared record LRU, so a
//     cold rebuild does not evict hot entries), key.json then the legacy
//     file (loadRecordWith). Read in batches of lineageReadBatch; after
//     each batch, apply results under l.mu (skipping racing keys): readable
//     -> edge + queued upsert, pending removed; unreadable -> pending with
//     its next due time. Then flush the queue outside l.mu.
//     d. Store the stamp taken in 1 and mark loaded; clear racing; close
//     refreshing. The slot is released even when the refresh panics (it
//     then counts as failed: the next validation re-lists).
//
// A flush (persistent or per-refresh handle) commits the queued ops in one
// transaction with lineageWriteBusyTimeout; a failed flush re-queues ops
// whose key was not superseded meanwhile, ends index use for the refresh and
// (unless the file was corrupt) defers flushes for lineageWriteRetryAfter,
// so a refresh waits at most one busy timeout. After a flush that deleted rows,
// and once after a persistent open, a persistent lineage triggers the
// index's asynchronous compaction check (never on the caller's goroutine).
func (l *sessionLineage) validate(s *sessionStore) error {
	return l.validateWith(s, false)
}

func (l *sessionLineage) validateWith(s *sessionStore, allowMissingSessions bool) error {
	l.counters.validations.Add(1)
	for {
		now := l.clock()
		stamp, bothMissing, err := takeLineageStamp(l.dirs, now, allowMissingSessions)
		if err != nil {
			return err
		}
		l.mu.Lock()
		if wait := l.refreshing; wait != nil {
			l.mu.Unlock()
			<-wait
			continue
		}
		if bothMissing {
			l.clearMissingRootsLocked()
			l.mu.Unlock()
			return nil
		}
		pendingDue := len(l.pending) > 0 && !now.Before(l.pendingDue)
		if l.loaded && !l.dirty && l.stamp.matches(stamp) && !pendingDue {
			l.mu.Unlock()
			return nil
		}
		relist := !l.loaded || l.dirty || !l.stamp.matches(stamp)
		mergeDB := !l.loaded && !l.dbLoaded
		done := make(chan struct{})
		l.refreshing = done
		l.racing = map[string]struct{}{}
		l.dirty = false
		l.mu.Unlock()

		return l.refresh(s, stamp, relist, mergeDB, done)
	}
}

// clearMissingRootsLocked clears cached lineage state when both sessions/ and
// keys/ are absent so subsequent passes never return stale projections.
// The caller holds l.mu.
func (l *sessionLineage) clearMissingRootsLocked() {
	for key, row := range l.edges {
		l.dropEdgeLocked(row)
		l.unsynced[key] = lineageOp{row: lineageRow{key: key}, del: true}
	}
	clear(l.pending)
	clear(l.leads)
	l.pendingDue = time.Time{}
	l.stamp = lineageStamp{}
	l.loaded = false
	l.dirty = false
}

// nudgeLeads validates the key store (tolerating an absent sessions/ root) and
// returns a fresh snapshot of parentless lead records with absolute roots. No
// I/O runs under l.mu; if a concurrent refresh starts before the snapshot is
// copied, it waits and re-validates so a partial refresh is never observed.
func (l *sessionLineage) nudgeLeads(s *sessionStore) (map[string]nudgeKeyIdentity, error) {
	for {
		if err := l.validateWith(s, true); err != nil {
			return nil, err
		}
		l.mu.Lock()
		if wait := l.refreshing; wait != nil {
			l.mu.Unlock()
			<-wait
			continue
		}
		out := maps.Clone(l.leads)
		l.mu.Unlock()
		return out, nil
	}
}

// refresh runs a claimed refresh (validate's steps 3a-3d) and always lands
// it: the deferred landing releases the slot even when a discovery read
// panics, so later validate and close callers never wait forever.
func (l *sessionLineage) refresh(s *sessionStore, stamp lineageStamp, relist, mergeDB bool, done chan struct{}) (err error) {
	r := &lineageRefresh{l: l, allowMissingSessions: stamp.mods[0].IsZero()}
	completed := false
	defer func() {
		r.finish()
		l.mu.Lock()
		if completed && err == nil {
			l.stamp = stamp
			l.loaded = true
			l.dbLoaded = true
		} else {
			// A failed listing (or a panic) leaves membership unknown:
			// re-list next time.
			l.dirty = true
		}
		l.pendingDue = time.Time{}
		for _, p := range l.pending {
			if l.pendingDue.IsZero() || p.due.Before(l.pendingDue) {
				l.pendingDue = p.due
			}
		}
		l.racing = nil
		l.refreshing = nil
		close(done)
		l.mu.Unlock()
	}()
	err = r.run(s, relist, mergeDB)
	completed = true
	return err
}

func (l *sessionLineage) clock() time.Time {
	if l.now != nil {
		return l.now()
	}
	return time.Now()
}

func (l *sessionLineage) openOptions() lineageDBOptions {
	opts := l.dbOptions
	if opts.now == nil {
		opts.now = l.clock
	}
	return opts
}

// lineageRefresh is one claimed refresh's index state: the handle it uses
// (the persistent one, or its own per-refresh handle) and whether the index
// already failed it, so one refresh never retries a failed index.
type lineageRefresh struct {
	l                    *sessionLineage
	db                   *lineageIndexDB
	owned                bool // db is a per-refresh handle finish closes
	allowMissingSessions bool // discovery stamp had zero sessions/ mtime
	// unavailable: the index is not used for the rest of this refresh.
	unavailable bool
	// corrupted: one corrupt file was already discarded in this refresh.
	corrupted bool
}

// lineageRead is one discovery read's outcome.
type lineageRead struct {
	key string
	row lineageRow
	ok  bool
}

// run performs steps 3a-3c of validate's protocol outside l.mu.
func (r *lineageRefresh) run(s *sessionStore, relist, mergeDB bool) error {
	l := r.l
	if mergeDB {
		r.merge()
	}
	var toRead []string
	pendingSet := map[string]struct{}{}
	now := l.clock()
	if relist {
		l.counters.listings.Add(1)
		keys, split, err := s.listKeysWithSplit(l.dirs, r.allowMissingSessions)
		if err != nil {
			return err
		}
		l.mu.Lock()
		for key, row := range l.edges {
			inSplit, ok := split[key]
			if ok && row.legacy != inSplit {
				continue
			}
			if _, race := l.racing[key]; race {
				continue
			}
			l.dropEdgeLocked(row)
			l.unsynced[key] = lineageOp{row: lineageRow{key: key}, del: true}
		}
		for key := range l.pending {
			if _, ok := split[key]; !ok {
				delete(l.pending, key)
			}
		}
		for _, key := range keys {
			if _, known := l.edges[key]; known {
				continue
			}
			if _, race := l.racing[key]; race {
				continue
			}
			if p, wasPending := l.pending[key]; wasPending {
				if now.Before(p.due) {
					continue
				}
				pendingSet[key] = struct{}{}
			}
			toRead = append(toRead, key)
		}
		l.mu.Unlock()
	} else {
		l.mu.Lock()
		for key, p := range l.pending {
			if now.Before(p.due) {
				continue
			}
			pendingSet[key] = struct{}{}
			toRead = append(toRead, key)
		}
		l.mu.Unlock()
		sort.Strings(toRead)
	}

	read := s.readFile
	if read == nil {
		read = readRecordFile
	}
	for start := 0; start < len(toRead); start += lineageReadBatch {
		batch := toRead[start:min(start+lineageReadBatch, len(toRead))]
		results := make([]lineageRead, 0, len(batch))
		for _, key := range batch {
			if l.beforeRead != nil {
				l.beforeRead(key)
			}
			l.counters.discoverReads.Add(1)
			if _, ok := pendingSet[key]; ok {
				l.counters.pendingReads.Add(1)
			}
			record, legacy, err := loadRecordWith(l.dirs, key, partKey, nil, read)
			results = append(results, lineageRead{
				key: key,
				row: lineageRow{key: key, parent: record.Parent, scope: record.Scope, root: record.Root, legacy: legacy},
				ok:  err == nil,
			})
		}
		readAt := l.clock()
		l.mu.Lock()
		for _, res := range results {
			if _, race := l.racing[res.key]; race {
				continue
			}
			if !res.ok {
				l.notePendingLocked(res.key, readAt)
				continue
			}
			delete(l.pending, res.key)
			if l.setEdgeLocked(res.row) {
				l.unsynced[res.key] = lineageOp{row: res.row}
			}
		}
		l.mu.Unlock()
		r.flush()
	}
	// Deletes from the diff, and ops written through since the last flush.
	r.flush()
	return nil
}

// notePendingLocked schedules key's next re-read after a failed read at now:
// due again at once within lineagePendingGrace of when it was first found
// unreadable, otherwise after lineagePendingRetryAfter. The caller holds l.mu.
func (l *sessionLineage) notePendingLocked(key string, now time.Time) {
	p, seen := l.pending[key]
	if !seen {
		p.firstSeen = now
	}
	if now.Sub(p.firstSeen) < lineagePendingGrace {
		p.due = now
	} else {
		p.due = now.Add(lineagePendingRetryAfter)
	}
	l.pending[key] = p
}

// merge is step 3a: one full-table read, merging each row whose key RAM does
// not know yet (RAM wins).
func (r *lineageRefresh) merge() {
	l := r.l
	for {
		db := r.index()
		if db == nil {
			return
		}
		rows, err := db.loadAll(context.Background())
		if err != nil {
			if r.fail(db, err) {
				continue
			}
			return
		}
		l.counters.dbLoads.Add(1)
		l.counters.dbRowsRead.Add(int64(len(rows)))
		l.mu.Lock()
		for _, row := range rows {
			// Incomplete cache rows must go through the listing diff and
			// key.json read before they can exclude a lead.
			if row.scope == "" {
				continue
			}
			if _, known := l.edges[row.key]; known {
				continue
			}
			if _, wait := l.pending[row.key]; wait {
				continue
			}
			if _, race := l.racing[row.key]; race {
				continue
			}
			l.setEdgeLocked(row)
		}
		l.mu.Unlock()
		return
	}
}

// index returns the handle this refresh uses, opening one when the index is
// not deferred (dbRetryAt), the lineage is not closed, and nothing failed it
// yet in this refresh (a failure ends index use even while a handle is
// kept); nil means fall back.
func (r *lineageRefresh) index() *lineageIndexDB {
	if r.unavailable {
		return nil
	}
	if r.db != nil {
		return r.db
	}
	l := r.l
	now := l.clock()
	l.mu.Lock()
	if l.closed {
		l.mu.Unlock()
		r.markUnavailable()
		return nil
	}
	if l.persistent && l.db != nil {
		r.db = l.db
		l.mu.Unlock()
		return r.db
	}
	retryAt := l.dbRetryAt
	l.mu.Unlock()
	if now.Before(retryAt) {
		r.markUnavailable()
		return nil
	}
	db, err := openLineageDB(lineageDBPath(l.dirs), l.openOptions())
	if err != nil {
		l.deferIndex(now)
		r.markUnavailable()
		return nil
	}
	l.counters.dbOpens.Add(1)
	r.db = db
	if !l.persistent {
		r.owned = true
		return db
	}
	l.mu.Lock()
	l.db = db
	l.dbRetryAt = time.Time{}
	l.mu.Unlock()
	db.compactAsync(now)
	return db
}

func (r *lineageRefresh) markUnavailable() {
	if !r.unavailable {
		r.unavailable = true
		r.l.counters.dbUnavail.Add(1)
	}
}

func (l *sessionLineage) deferIndex(now time.Time) {
	l.mu.Lock()
	l.dbRetryAt = now.Add(lineageRetryAfter)
	l.mu.Unlock()
}

// fail handles a failed index statement on db and reports whether the
// caller may retry on a fresh handle: a corrupt file is closed, discarded and
// (once per refresh) reopened fresh, with every known edge queued again so
// the new file catches up; any other failure ends index use for this
// refresh and keeps the handle for the next one.
func (r *lineageRefresh) fail(db *lineageIndexDB, err error) bool {
	l := r.l
	if !errors.Is(err, errLineageCorrupt) {
		r.unavailable = true
		return false
	}
	r.dropHandle(db)
	now := l.clock()
	if r.corrupted {
		l.deferIndex(now)
		r.markUnavailable()
		return false
	}
	r.corrupted = true
	if derr := discardLineageDB(db.path, l.dbOptions.remove); derr != nil {
		l.deferIndex(now)
		r.markUnavailable()
		return false
	}
	l.mu.Lock()
	for key, row := range l.edges {
		if _, queued := l.unsynced[key]; !queued {
			l.unsynced[key] = lineageOp{row: row}
		}
	}
	l.mu.Unlock()
	return true
}

// dropHandle closes db and forgets it (this refresh's and, when it is the
// persistent one, the lineage's).
func (r *lineageRefresh) dropHandle(db *lineageIndexDB) {
	l := r.l
	if r.db == db {
		r.db, r.owned = nil, false
	}
	l.mu.Lock()
	if l.db == db {
		l.db = nil
	}
	l.mu.Unlock()
	_ = db.close()
}

// flush commits the queued ops in one transaction (validate's flush rule).
// A failed write re-queues ops not superseded meanwhile and ends index use
// for this refresh, so a busy index costs one write busy timeout per
// refresh, not one per batch; a non-corrupt failure also defers flushes for
// lineageWriteRetryAfter (writeRetryAt), so not every refresh waits again.
func (r *lineageRefresh) flush() {
	l := r.l
	for {
		now := l.clock()
		l.mu.Lock()
		queued := len(l.unsynced)
		deferred := now.Before(l.writeRetryAt)
		l.mu.Unlock()
		if queued == 0 || deferred {
			return
		}
		db := r.index()
		if db == nil {
			return
		}
		ops, deletes := l.takeUnsynced()
		err := db.apply(context.Background(), ops)
		if err == nil {
			l.counters.dbWrites.Add(1)
			l.mu.Lock()
			l.writeRetryAt = time.Time{}
			l.mu.Unlock()
			if deletes && l.persistent {
				db.compactAsync(l.clock())
			}
			return
		}
		l.counters.dbWriteSkips.Add(1)
		l.requeue(ops)
		if !errors.Is(err, errLineageCorrupt) {
			l.mu.Lock()
			l.writeRetryAt = l.clock().Add(lineageWriteRetryAfter)
			l.mu.Unlock()
		}
		if !r.fail(db, err) {
			return
		}
	}
}

// takeUnsynced drains the queue, sorted by key, and reports whether it holds
// a delete.
func (l *sessionLineage) takeUnsynced() ([]lineageOp, bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	ops := make([]lineageOp, 0, len(l.unsynced))
	deletes := false
	for _, op := range l.unsynced {
		ops = append(ops, op)
		deletes = deletes || op.del
	}
	clear(l.unsynced)
	sort.Slice(ops, func(i, j int) bool { return ops[i].row.key < ops[j].row.key })
	return ops, deletes
}

// requeue puts back the ops of a failed flush whose key no newer op replaced.
func (l *sessionLineage) requeue(ops []lineageOp) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, op := range ops {
		if _, newer := l.unsynced[op.row.key]; !newer {
			l.unsynced[op.row.key] = op
		}
	}
}

// finish closes a per-refresh handle (validate's step 3, before it returns).
func (r *lineageRefresh) finish() {
	if r.owned && r.db != nil {
		_ = r.db.close()
	}
	r.db, r.owned = nil, false
}

func isParentlessLead(row lineageRow) bool {
	return row.scope == string(roleLead) && row.parent == "" && filepath.IsAbs(row.root)
}

// setEdgeLocked records row, keeping kids and leads in step, and reports
// whether the stored edge changed. The caller holds l.mu.
func (l *sessionLineage) setEdgeLocked(row lineageRow) bool {
	old, had := l.edges[row.key]
	if had && old == row {
		return false
	}
	if had && old.parent != row.parent {
		l.unlinkLocked(old)
	}
	l.edges[row.key] = row
	if row.parent != "" && (!had || old.parent != row.parent) {
		set := l.kids[row.parent]
		if set == nil {
			set = map[string]struct{}{}
			l.kids[row.parent] = set
		}
		set[row.key] = struct{}{}
	}
	if isParentlessLead(row) {
		l.leads[row.key] = nudgeKeyIdentity{Root: row.root, Scope: row.scope, Parent: row.parent}
	} else {
		delete(l.leads, row.key)
	}
	return true
}

// dropEdgeLocked removes row's key from edges, kids, and leads. The caller
// holds l.mu.
func (l *sessionLineage) dropEdgeLocked(row lineageRow) {
	delete(l.edges, row.key)
	delete(l.leads, row.key)
	l.unlinkLocked(row)
}

func (l *sessionLineage) unlinkLocked(row lineageRow) {
	if row.parent == "" {
		return
	}
	set := l.kids[row.parent]
	delete(set, row.key)
	if len(set) == 0 {
		delete(l.kids, row.parent)
	}
}

// writeThroughLocked records a written-through edge: RAM, a queued upsert,
// no longer pending, and racing while a refresh is in flight. The caller
// holds l.mu.
func (l *sessionLineage) writeThroughLocked(row lineageRow) {
	if l.refreshing != nil && l.racing != nil {
		l.racing[row.key] = struct{}{}
	}
	delete(l.pending, row.key)
	if l.setEdgeLocked(row) {
		l.unsynced[row.key] = lineageOp{row: row}
	}
}

// childrenOf returns parent's known child keys, sorted, as a fresh slice
// (a snapshot under l.mu; no I/O). An empty parent has no children.
func (l *sessionLineage) childrenOf(parent string) []string {
	if parent == "" {
		return nil
	}
	l.mu.Lock()
	set := l.kids[parent]
	out := make([]string, 0, len(set))
	for key := range set {
		out = append(out, key)
	}
	l.mu.Unlock()
	sort.Strings(out)
	return out
}

// noteClaimed writes a freshly claimed key's edge through to RAM and queues
// its upsert (mint and AgentKeyStore.ensure, via claimKeyWithPolicyParent).
// RAM only: no I/O, safe under s.mu. During a refresh the key joins racing.
// It never opens the index: a store that never refreshes never creates it.
func (l *sessionLineage) noteClaimed(key, parent, scope, root string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.writeThroughLocked(lineageRow{key: key, parent: parent, scope: scope, root: root})
}

// repairEdge replaces key's edge with parent after a children walk read a
// record whose Parent disagrees with the index, and queues the upsert. RAM
// only; during a refresh the key joins racing.
func (l *sessionLineage) repairEdge(key, parent, scope, root string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	row := lineageRow{key: key, parent: parent, scope: scope, root: root}
	if old, ok := l.edges[key]; ok {
		row.legacy = old.legacy
		if row.scope == "" {
			row.scope = old.scope
		}
		if row.root == "" {
			row.root = old.root
		}
	}
	l.writeThroughLocked(row)
}

// invalidate forces the next validation to re-list (prune calls it after
// removing keys; the listing diff then drops them and queues their deletes).
// RAM only.
func (l *sessionLineage) invalidate() {
	l.mu.Lock()
	l.dirty = true
	l.mu.Unlock()
}

// stats returns the seam counters.
func (l *sessionLineage) stats() lineageStats { return l.counters.snapshot() }

// close flushes queued ops best-effort, then closes a persistent handle and
// joins its compaction. Idempotent. Afterwards the lineage never opens the
// index again (nothing would close it): a late validate still refreshes on
// RAM plus the listing.
//
// close holds the refresh slot for its duration, so no refresh uses or
// reopens the handle while it closes. It never opens the index itself: ops
// queued while the handle was not open are not persisted (the index is a
// cache; the next process re-reads those keys).
func (l *sessionLineage) close() error {
	l.mu.Lock()
	for l.refreshing != nil {
		wait := l.refreshing
		l.mu.Unlock()
		<-wait
		l.mu.Lock()
	}
	l.closed = true
	db := l.db
	if db == nil {
		l.mu.Unlock()
		return nil
	}
	done := make(chan struct{})
	l.refreshing = done
	l.racing = map[string]struct{}{}
	l.mu.Unlock()

	if ops, _ := l.takeUnsynced(); len(ops) > 0 {
		if err := db.apply(context.Background(), ops); err != nil {
			l.counters.dbWriteSkips.Add(1)
			l.requeue(ops)
		} else {
			l.counters.dbWrites.Add(1)
		}
	}
	err := db.close()

	l.mu.Lock()
	if l.db == db {
		l.db = nil
	}
	l.racing = nil
	l.refreshing = nil
	close(done)
	l.mu.Unlock()
	return err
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
