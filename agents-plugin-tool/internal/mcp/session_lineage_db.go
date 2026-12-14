package mcp

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

// session_lineage_db.go owns session-lineage.db, the lineage index's
// persistent side-index (session_lineage.go): a dedicated, non-exclusive WAL
// SQLite file at the cache root (lineageDBPath), never wsmeta, never inside
// sessions/ or keys/. It is a self-healing cache of key -> parent rows;
// key.json stays authoritative. Older binaries never open it.
//
// Schema v1 (meta.schema_version = "1"):
//
//	CREATE TABLE meta  (key TEXT PRIMARY KEY, value TEXT NOT NULL)
//	CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL,
//	                    legacy INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID
//
// meta also holds "last_compact" (Unix nanoseconds of the last compaction
// pass, set at creation).
//
// Open outcomes (openLineageDB):
//
//   - Missing or empty file: create with PRAGMA auto_vacuum=INCREMENTAL
//     before the first table, then WAL and the v1 schema.
//   - Current schema: open without writing anything (journal_mode=WAL on a
//     WAL file is a no-op).
//   - Newer schema: errLineageNewerSchema, decided by read-only statements
//     before any pragma or statement that could write; the file is left
//     byte-identical (reject-newer precedent: wsdostate).
//   - Older or foreign schema that opens cleanly: drop its tables, run
//     PRAGMA auto_vacuum=INCREMENTAL; VACUUM in place under SQLite's own
//     locking, then create v1.
//   - Corrupt (SQLITE_NOTADB / SQLITE_CORRUPT, or an unparsable meta): close,
//     remove the file and its -wal/-shm, and reopen fresh once. A failed
//     remove (Windows refuses one another process holds open) is
//     errLineageUnavailable: the caller falls back and retries later.
//   - Busy or other failures while creating/rebuilding:
//     errLineageUnavailable.
//
// After a create or rebuild PRAGMA auto_vacuum reads 2 (INCREMENTAL).
//
// Dead space (compact): rows are deleted on prune via the listing diff. A
// pass runs PRAGMA incremental_vacuum then PRAGMA wal_checkpoint(TRUNCATE)
// (the execjob output-store precedent) when the free-page ratio crosses
// lineageCompactFreeRatio (with at least lineageCompactMinFreePages free
// pages) or lineageCompactMaxAge passed since meta.last_compact. It runs on
// its own connection with busy_timeout=0, off the children path and outside
// s.mu: a busy lock or an incomplete checkpoint skips the pass without error
// and the next trigger retries it.

var (
	// errLineageUnavailable marks an index this process must not use now;
	// callers fall back to listing plus key.json reads and retry after
	// lineageRetryAfter.
	errLineageUnavailable = errors.New("session lineage index unavailable")
	// errLineageNewerSchema is errLineageUnavailable for a file a newer
	// binary wrote; it is never modified.
	errLineageNewerSchema = errors.New("session lineage index has a newer schema")
	// errLineageCorrupt classifies a read that found the file corrupt; the
	// caller discards the file (discardLineageDB) and reopens.
	errLineageCorrupt = errors.New("session lineage index is corrupt")
)

// lineageDBPath is d's side-index path: the cache root (sessions/'s parent),
// sibling of sessions/ and keys/.
func lineageDBPath(d sessionDirs) string {
	return filepath.Join(filepath.Dir(d.sessions), lineageDBName)
}

// lineageDBOptions are openLineageDB's seams; zero values take defaults.
type lineageDBOptions struct {
	// now stamps meta.last_compact at creation (nil: time.Now).
	now func() time.Time
	// openBusy / writeBusy override lineageOpenBusyTimeout /
	// lineageWriteBusyTimeout (zero: the constants).
	openBusy, writeBusy time.Duration
	// remove deletes one file of a corrupt index (nil: os.Remove); a test
	// seam for the failed-remove path.
	remove func(path string) error
}

// lineageIndexDB is one open handle on session-lineage.db: a single pooled
// connection (MaxOpenConns 1) whose busy timeout is lineageWriteBusyTimeout
// after open. Safe for concurrent use; mu serializes its writers and close.
type lineageIndexDB struct {
	path string
	db   *sql.DB
	now  func() time.Time

	mu     sync.Mutex
	closed bool

	// compacting single-flights the asynchronous compaction; compactWG
	// joins it on close.
	compacting atomic.Bool
	compactWG  sync.WaitGroup

	queries, rowsRead, writes        atomic.Int64
	compactRuns, compactSkips, opens atomic.Int64
}

// openLineageDB opens path per the outcomes above. Its errors wrap
// errLineageUnavailable (errLineageNewerSchema included) whenever the caller
// should fall back.
func openLineageDB(path string, opts lineageDBOptions) (*lineageIndexDB, error) {
	panic("session lineage db: openLineageDB not implemented")
}

// loadAll returns every row in one full-table read. A corrupt read returns an
// error wrapping errLineageCorrupt.
func (db *lineageIndexDB) loadAll(ctx context.Context) ([]lineageRow, error) {
	panic("session lineage db: loadAll not implemented")
}

// apply commits ops in one BEGIN IMMEDIATE transaction, in order (an upsert
// replaces parent and legacy; a delete of an absent key is a no-op). It makes
// one attempt: a busy lock fails within the write busy timeout and the caller
// keeps the ops queued. A corrupt write returns an error wrapping
// errLineageCorrupt.
func (db *lineageIndexDB) apply(ctx context.Context, ops []lineageOp) error {
	panic("session lineage db: apply not implemented")
}

// lineageCompactResult reports one compaction pass.
type lineageCompactResult struct {
	due     bool // a trigger (free-page ratio or age) fired
	ran     bool // incremental_vacuum and the checkpoint completed
	skipped bool // a busy lock or incomplete checkpoint ended the pass early
	// freeBefore / freeAfter are PRAGMA freelist_count around the pass.
	freeBefore, freeAfter int64
}

// compact runs one best-effort pass at now on its own connection with
// busy_timeout=0: it reads freelist_count, page_count and meta.last_compact,
// returns early when no trigger is due, else runs incremental_vacuum (rows
// consumed), wal_checkpoint(TRUNCATE) (a nonzero busy column is a skip) and
// records meta.last_compact = now. SQLITE_BUSY/LOCKED anywhere is skipped,
// not an error.
func (db *lineageIndexDB) compact(ctx context.Context, now time.Time) (lineageCompactResult, error) {
	panic("session lineage db: compact not implemented")
}

// compactAsync starts compact(now) on its own goroutine unless one is
// already running; close joins it. Never blocks the caller.
func (db *lineageIndexDB) compactAsync(now time.Time) {
	panic("session lineage db: compactAsync not implemented")
}

// close joins any compaction, then closes the handle. Idempotent.
func (db *lineageIndexDB) close() error {
	panic("session lineage db: close not implemented")
}

// discardLineageDB removes a corrupt index's file and its -wal/-shm sidecars
// (absent files are fine). The first failed remove is returned wrapping
// errLineageUnavailable.
func discardLineageDB(path string, remove func(string) error) error {
	panic("session lineage db: discardLineageDB not implemented")
}
