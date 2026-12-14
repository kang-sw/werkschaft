package mcp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// session_lineage_db.go owns session-lineage.db, the lineage index's
// persistent side-index (session_lineage.go): a dedicated, non-exclusive WAL
// SQLite file at the cache root (lineageDBPath), never wsmeta, never inside
// sessions/ or keys/. It is a self-healing cache of key -> parent/scope/root
// rows; key.json stays authoritative. Older binaries never open it.
//
// Schema v2 (meta.schema_version = "2"):
//
//	CREATE TABLE meta  (key TEXT PRIMARY KEY, value TEXT NOT NULL)
//	CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL,
//	                    scope TEXT NOT NULL, root TEXT NOT NULL,
//	                    legacy INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID
//
// meta also holds "last_compact" (Unix nanoseconds of the last compaction
// pass, set at creation).
//
// Open outcomes (openLineageDB):
//
//   - Missing or empty file: create with PRAGMA auto_vacuum=INCREMENTAL
//     before the first table, then WAL and the v2 schema.
//   - Current schema: open without writing anything (journal_mode=WAL on a
//     WAL file is a no-op).
//   - Newer schema: errLineageNewerSchema, decided by read-only statements
//     before any pragma or statement that could write; the file is left
//     byte-identical (reject-newer precedent: wsdostate).
//   - Older or foreign schema that opens cleanly: drop its tables, run
//     PRAGMA auto_vacuum=INCREMENTAL; VACUUM in place under SQLite's own
//     locking, then create v2.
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
	if opts.now == nil {
		opts.now = time.Now
	}
	if opts.openBusy <= 0 {
		opts.openBusy = lineageOpenBusyTimeout
	}
	if opts.writeBusy <= 0 {
		opts.writeBusy = lineageWriteBusyTimeout
	}
	for attempt := 0; ; attempt++ {
		db, err := openLineageDBOnce(path, opts)
		if err == nil {
			db.opens.Add(1)
			return db, nil
		}
		if !errors.Is(err, errLineageCorrupt) {
			return nil, err
		}
		if attempt > 0 {
			return nil, fmt.Errorf("%w: reopened index still corrupt: %w", errLineageUnavailable, err)
		}
		// The failed open closed every handle, so the remove does not
		// depend on unlinking a file this process holds open.
		if err := discardLineageDB(path, opts.remove); err != nil {
			return nil, err
		}
	}
}

// errLineageClosed is returned by operations on a closed handle.
var errLineageClosed = errors.New("session lineage index is closed")

// lineageSchemaKind is classifyLineageSchema's verdict on an existing file.
type lineageSchemaKind int

const (
	lineageSchemaEmpty   lineageSchemaKind = iota // no user tables: create
	lineageSchemaCurrent                          // v2: use as is
	lineageSchemaRebuild                          // older or foreign: drop and recreate
	lineageSchemaNewer                            // a newer binary's file: never touch
)

// lineageSQLiteCode is err's primary SQLite result code (extended codes
// masked off), or 0 when err carries none.
func lineageSQLiteCode(err error) int {
	var se *sqlite.Error
	if errors.As(err, &se) {
		return se.Code() & 0xff
	}
	return 0
}

func lineageIsCorrupt(err error) bool {
	c := lineageSQLiteCode(err)
	return c == sqlite3.SQLITE_CORRUPT || c == sqlite3.SQLITE_NOTADB
}

func lineageIsBusy(err error) bool {
	c := lineageSQLiteCode(err)
	return c == sqlite3.SQLITE_BUSY || c == sqlite3.SQLITE_LOCKED
}

// lineageClassifyErr wraps a corrupt-file error with errLineageCorrupt and
// leaves every other error as is.
func lineageClassifyErr(err error) error {
	if err == nil || errors.Is(err, errLineageCorrupt) || !lineageIsCorrupt(err) {
		return err
	}
	return fmt.Errorf("%w: %w", errLineageCorrupt, err)
}

// openLineageDBOnce makes one open attempt. A corrupt file returns an error
// wrapping errLineageCorrupt (the caller discards and retries); every other
// failure wraps errLineageUnavailable.
func openLineageDBOnce(path string, opts lineageDBOptions) (_ *lineageIndexDB, err error) {
	defer func() {
		if err == nil || errors.Is(err, errLineageUnavailable) {
			return
		}
		if err = lineageClassifyErr(err); !errors.Is(err, errLineageCorrupt) {
			err = fmt.Errorf("%w: %w", errLineageUnavailable, err)
		}
	}()
	ctx := context.Background()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	// Rows name session keys: create the file owner-only before SQLite opens
	// it (its sidecars inherit the mode). Windows keeps SQLite's own create
	// so its shared handles stay permitted (wsdostate precedent).
	if runtime.GOOS != "windows" {
		f, cerr := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
		if cerr == nil {
			if cerr = f.Close(); cerr != nil {
				return nil, cerr
			}
		} else if !errors.Is(cerr, fs.ErrExist) {
			return nil, cerr
		}
	}
	sdb, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, err
	}
	sdb.SetMaxOpenConns(1)
	sdb.SetMaxIdleConns(1)
	sdb.SetConnMaxLifetime(0)
	sdb.SetConnMaxIdleTime(0)
	defer func() {
		if err != nil {
			_ = sdb.Close()
		}
	}()
	conn, err := sdb.Conn(ctx)
	if err != nil {
		return nil, err
	}
	// Return the pinned connection to the pool (or let sdb.Close close it)
	// before this function's other deferred close runs.
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, lineageBusyPragma(opts.openBusy)); err != nil {
		return nil, err
	}
	// Only read-only statements may run before the newer-schema verdict:
	// journal_mode=WAL rewrites a rollback-mode header and auto_vacuum or
	// any DDL writes, and a newer binary's file must stay byte-identical.
	kind, err := classifyLineageSchema(ctx, conn)
	if err != nil {
		return nil, err
	}
	switch kind {
	case lineageSchemaNewer:
		return nil, lineageNewerErr()
	case lineageSchemaEmpty, lineageSchemaRebuild:
		if err := createLineageSchema(ctx, conn, kind == lineageSchemaRebuild, opts.now()); err != nil {
			return nil, err
		}
	case lineageSchemaCurrent:
		// A no-op on a WAL file; it converts a v2 file some tool switched
		// back to rollback mode.
		if err := lineageEnsureWAL(ctx, conn); err != nil {
			return nil, err
		}
	}
	for _, stmt := range []string{`PRAGMA synchronous=NORMAL`, lineageBusyPragma(opts.writeBusy)} {
		if _, err := conn.ExecContext(ctx, stmt); err != nil {
			return nil, err
		}
	}
	return &lineageIndexDB{path: path, db: sdb, now: opts.now}, nil
}

func lineageNewerErr() error {
	return fmt.Errorf("%w: %w", errLineageUnavailable, errLineageNewerSchema)
}

func lineageBusyPragma(d time.Duration) string {
	return fmt.Sprintf("PRAGMA busy_timeout=%d", d.Milliseconds())
}

func lineageEnsureWAL(ctx context.Context, conn *sql.Conn) error {
	var mode string
	if err := conn.QueryRowContext(ctx, `PRAGMA journal_mode=WAL`).Scan(&mode); err != nil {
		return err
	}
	if !strings.EqualFold(mode, "wal") {
		return fmt.Errorf("journal_mode is %q, not wal", mode)
	}
	return nil
}

// classifyLineageSchema decides an existing file's kind with read-only
// statements only. An unparsable meta.schema_version is errLineageCorrupt; a
// meta table of a foreign shape (the query fails with a plain SQL error) is
// foreign, so rebuilt.
func classifyLineageSchema(ctx context.Context, conn *sql.Conn) (lineageSchemaKind, error) {
	objects, err := lineageUserObjects(ctx, conn)
	if err != nil {
		return 0, err
	}
	if len(objects) == 0 {
		return lineageSchemaEmpty, nil
	}
	if objects["meta"] != "table" {
		return lineageSchemaRebuild, nil
	}
	var v sql.NullString
	err = conn.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return lineageSchemaRebuild, nil
	case err != nil && lineageSQLiteCode(err) == sqlite3.SQLITE_ERROR:
		return lineageSchemaRebuild, nil
	case err != nil:
		return 0, err
	}
	version, perr := strconv.Atoi(v.String)
	if !v.Valid || perr != nil {
		return 0, fmt.Errorf("%w: unparsable schema_version %q", errLineageCorrupt, v.String)
	}
	switch {
	case version > lineageSchemaVersion:
		return lineageSchemaNewer, nil
	case version < lineageSchemaVersion || objects["edges"] != "table":
		return lineageSchemaRebuild, nil
	}
	return lineageSchemaCurrent, nil
}

// lineageUserObjects lists the file's tables and views (name -> type),
// excluding SQLite's internal sqlite_* tables.
func lineageUserObjects(ctx context.Context, conn *sql.Conn) (map[string]string, error) {
	rows, err := conn.QueryContext(ctx, `SELECT type, name FROM sqlite_master WHERE type IN ('table', 'view') AND name NOT LIKE 'sqlite!_%' ESCAPE '!'`)
	if err != nil {
		return nil, err
	}
	objects := map[string]string{}
	for rows.Next() {
		var typ, name string
		if err := rows.Scan(&typ, &name); err != nil {
			rows.Close()
			return nil, err
		}
		objects[name] = typ
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, err
	}
	return objects, nil
}

// createLineageSchema turns an empty file (or, when rebuild, an older or
// foreign one) into v2. Each write step rechecks the schema under its own
// write lock, so a newer binary's concurrent write is never dropped. The
// drops commit before PRAGMA auto_vacuum=INCREMENTAL; VACUUM because VACUUM
// cannot run inside a transaction; the create tolerates another process
// having created v2 meanwhile.
func createLineageSchema(ctx context.Context, conn *sql.Conn, rebuild bool, now time.Time) error {
	if rebuild {
		err := lineageImmediate(ctx, conn, func() error {
			kind, err := classifyLineageSchema(ctx, conn)
			switch {
			case err != nil:
				return err
			case kind == lineageSchemaNewer:
				return lineageNewerErr()
			case kind != lineageSchemaRebuild:
				return nil // another process rebuilt it first
			}
			return lineageDropUserObjects(ctx, conn)
		})
		if err != nil {
			return err
		}
	}
	// auto_vacuum takes effect on a file with no tables yet, else only
	// through VACUUM.
	if _, err := conn.ExecContext(ctx, `PRAGMA auto_vacuum=INCREMENTAL`); err != nil {
		return err
	}
	mode, err := lineageAutoVacuum(ctx, conn)
	if err != nil {
		return err
	}
	if mode != 2 {
		if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
			return err
		}
		if mode, err = lineageAutoVacuum(ctx, conn); err != nil {
			return err
		}
		if mode != 2 {
			return fmt.Errorf("auto_vacuum is %d after VACUUM, want 2", mode)
		}
	}
	if err := lineageEnsureWAL(ctx, conn); err != nil {
		return err
	}
	return lineageImmediate(ctx, conn, func() error {
		kind, err := classifyLineageSchema(ctx, conn)
		switch {
		case err != nil:
			return err
		case kind == lineageSchemaNewer:
			return lineageNewerErr()
		case kind == lineageSchemaCurrent:
			return nil
		case kind == lineageSchemaRebuild:
			return errors.New("index schema changed concurrently during rebuild")
		}
		for _, stmt := range []string{
			`CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
			`CREATE TABLE edges (key TEXT PRIMARY KEY, parent TEXT NOT NULL, scope TEXT NOT NULL, root TEXT NOT NULL, legacy INTEGER NOT NULL DEFAULT 0) WITHOUT ROWID`,
		} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		_, err = conn.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('schema_version', ?), ('last_compact', ?)`,
			strconv.Itoa(lineageSchemaVersion), strconv.FormatInt(now.UnixNano(), 10))
		return err
	})
}

func lineageAutoVacuum(ctx context.Context, conn *sql.Conn) (int, error) {
	var mode int
	err := conn.QueryRowContext(ctx, `PRAGMA auto_vacuum`).Scan(&mode)
	return mode, err
}

// lineageDropUserObjects drops every user view and table (their indexes and
// triggers go with them).
func lineageDropUserObjects(ctx context.Context, conn *sql.Conn) error {
	objects, err := lineageUserObjects(ctx, conn)
	if err != nil {
		return err
	}
	for _, typ := range []string{"view", "table"} {
		for name, t := range objects {
			if t != typ {
				continue
			}
			quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
			if _, err := conn.ExecContext(ctx, "DROP "+strings.ToUpper(typ)+" IF EXISTS "+quoted); err != nil {
				return err
			}
		}
	}
	return nil
}

// lineageImmediate runs fn inside BEGIN IMMEDIATE on conn and commits it;
// any failure rolls back (on a fresh context, so a cancelled caller still
// releases the write lock).
func lineageImmediate(ctx context.Context, conn *sql.Conn, fn func() error) error {
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		return err
	}
	err := fn()
	if err == nil {
		if _, err = conn.ExecContext(ctx, `COMMIT`); err == nil {
			return nil
		}
	}
	_, _ = conn.ExecContext(context.Background(), `ROLLBACK`)
	return err
}

// loadAll returns every row in one full-table read. A corrupt read returns an
// error wrapping errLineageCorrupt.
func (db *lineageIndexDB) loadAll(ctx context.Context) ([]lineageRow, error) {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return nil, errLineageClosed
	}
	db.queries.Add(1)
	rows, err := db.db.QueryContext(ctx, `SELECT key, parent, scope, root, legacy FROM edges`)
	if err != nil {
		return nil, lineageClassifyErr(err)
	}
	var out []lineageRow
	for rows.Next() {
		var r lineageRow
		var legacy int64
		if err := rows.Scan(&r.key, &r.parent, &r.scope, &r.root, &legacy); err != nil {
			rows.Close()
			return nil, lineageClassifyErr(err)
		}
		r.legacy = legacy != 0
		out = append(out, r)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, lineageClassifyErr(err)
	}
	db.rowsRead.Add(int64(len(out)))
	return out, nil
}

// apply commits ops in one BEGIN IMMEDIATE transaction, in order (an upsert
// replaces parent, scope, root, and legacy; a delete of an absent key is a
// no-op). It makes
// one attempt: a busy lock fails within the write busy timeout and the caller
// keeps the ops queued. A corrupt write returns an error wrapping
// errLineageCorrupt.
func (db *lineageIndexDB) apply(ctx context.Context, ops []lineageOp) error {
	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed {
		return errLineageClosed
	}
	if len(ops) == 0 {
		return nil
	}
	conn, err := db.db.Conn(ctx)
	if err != nil {
		return lineageClassifyErr(err)
	}
	defer conn.Close()
	// The pooled connection's busy_timeout is the write busy timeout, so a
	// held write lock fails BEGIN IMMEDIATE within it: one attempt only.
	err = lineageImmediate(ctx, conn, func() error {
		upsert, err := conn.PrepareContext(ctx, `INSERT INTO edges (key, parent, scope, root, legacy) VALUES (?, ?, ?, ?, ?) ON CONFLICT(key) DO UPDATE SET parent = excluded.parent, scope = excluded.scope, root = excluded.root, legacy = excluded.legacy`)
		if err != nil {
			return err
		}
		defer upsert.Close()
		del, err := conn.PrepareContext(ctx, `DELETE FROM edges WHERE key = ?`)
		if err != nil {
			return err
		}
		defer del.Close()
		for _, op := range ops {
			if op.del {
				_, err = del.ExecContext(ctx, op.row.key)
			} else {
				legacy := 0
				if op.row.legacy {
					legacy = 1
				}
				_, err = upsert.ExecContext(ctx, op.row.key, op.row.parent, op.row.scope, op.row.root, legacy)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return lineageClassifyErr(err)
	}
	db.writes.Add(1)
	return nil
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
func (db *lineageIndexDB) compact(ctx context.Context, now time.Time) (res lineageCompactResult, err error) {
	db.mu.Lock()
	closed := db.closed
	db.mu.Unlock()
	if closed {
		return res, errLineageClosed
	}
	defer func() {
		if err != nil && lineageIsBusy(err) {
			res.skipped, res.ran, err = true, false, nil
		}
		if res.skipped {
			db.compactSkips.Add(1)
		}
		if res.ran {
			db.compactRuns.Add(1)
		}
		err = lineageClassifyErr(err)
	}()
	cdb, err := sql.Open("sqlite", wssqlite.FileURI(db.path))
	if err != nil {
		return res, err
	}
	cdb.SetMaxOpenConns(1)
	defer cdb.Close()
	conn, err := cdb.Conn(ctx)
	if err != nil {
		return res, err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `PRAGMA busy_timeout=0`); err != nil {
		return res, err
	}
	var pages int64
	if err := conn.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&res.freeBefore); err != nil {
		return res, err
	}
	res.freeAfter = res.freeBefore
	if err := conn.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return res, err
	}
	var last sql.NullString
	err = conn.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'last_compact'`).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return res, err
	}
	// A missing or unparsable stamp counts as never compacted.
	lastNanos, _ := strconv.ParseInt(last.String, 10, 64)
	ratioDue := res.freeBefore >= lineageCompactMinFreePages && pages > 0 &&
		float64(res.freeBefore)/float64(pages) >= lineageCompactFreeRatio
	ageDue := lastNanos <= 0 || now.Sub(time.Unix(0, lastNanos)) >= lineageCompactMaxAge
	if res.due = ratioDue || ageDue; !res.due {
		return res, nil
	}
	// incremental_vacuum yields one row per freed page: consume them all.
	rows, err := conn.QueryContext(ctx, `PRAGMA incremental_vacuum`)
	if err != nil {
		return res, err
	}
	for rows.Next() {
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return res, err
	}
	if err := conn.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&res.freeAfter); err != nil {
		return res, err
	}
	var busy, logFrames, checkpointed int64
	if err := conn.QueryRowContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logFrames, &checkpointed); err != nil {
		return res, err
	}
	if busy != 0 {
		res.skipped = true
		return res, nil
	}
	if _, err := conn.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('last_compact', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		strconv.FormatInt(now.UnixNano(), 10)); err != nil {
		return res, err
	}
	res.ran = true
	return res, nil
}

// compactAsync starts compact(now) on its own goroutine unless one is
// already running; close joins it. Never blocks the caller.
func (db *lineageIndexDB) compactAsync(now time.Time) {
	if !db.compacting.CompareAndSwap(false, true) {
		return
	}
	// The closed check and compactWG.Add share mu with close, so close's Wait
	// never races an Add. mu is held only by a bounded index statement
	// (apply fails within the write busy timeout), never by compaction.
	db.mu.Lock()
	if db.closed {
		db.mu.Unlock()
		db.compacting.Store(false)
		return
	}
	db.compactWG.Add(1)
	db.mu.Unlock()
	go func() {
		defer db.compactWG.Done()
		defer db.compacting.Store(false)
		_, _ = db.compact(context.Background(), now)
	}()
}

// close joins any compaction, then closes the handle. Idempotent.
func (db *lineageIndexDB) close() error {
	db.mu.Lock()
	if db.closed {
		db.mu.Unlock()
		return nil
	}
	db.closed = true
	db.mu.Unlock()
	db.compactWG.Wait()
	return db.db.Close()
}

// discardLineageDB removes a corrupt index's file and its -wal/-shm sidecars
// (absent files are fine). The first failed remove is returned wrapping
// errLineageUnavailable.
func discardLineageDB(path string, remove func(string) error) error {
	if remove == nil {
		remove = os.Remove
	}
	// Sidecars first: a fresh file must never meet a stale WAL or a hot
	// rollback journal (a corrupt foreign file may be in rollback mode).
	for _, suffix := range []string{"-wal", "-shm", "-journal", ""} {
		if err := remove(path + suffix); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%w: remove %s: %w", errLineageUnavailable, path+suffix, err)
		}
	}
	return nil
}
