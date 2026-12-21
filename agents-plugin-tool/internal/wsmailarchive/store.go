package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wssqlite"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// DefaultDBName is the archive file inside the daemon state directory when no
// override path is configured.
const DefaultDBName = "mail-archive.sqlite"

// OpenRetryBound bounds waiting for a draining predecessor to release the
// EXCLUSIVE lock during startup. It is independent of the startup admission
// deadline (wssqlite.OpenInitializationBound): the deadline gates admitting
// new SQL, the retry bound gates replay after SQLITE_BUSY.
const OpenRetryBound = 5 * time.Second

const busyRetryBound = 2 * time.Second
const busyRetryAttempts = 8

// archiveJournalSizeLimit is the WAL size cap set via PRAGMA journal_size_limit
// and handed to the read-only snapshot preflight as its exclusive-WAL
// retained-bytes witness.
const archiveJournalSizeLimit = 67108864

var (
	// ErrStoreClosed is returned by operations on a closed Store.
	ErrStoreClosed = errors.New("wsmailarchive: store is closed")
	// ErrNewerSchema refuses a database written by a newer binary, before DDL.
	ErrNewerSchema = errors.New("wsmailarchive: database was written by a newer ws version")
	// ErrForeignDatabase refuses a SQLite file that is not a mail archive.
	ErrForeignDatabase = errors.New("wsmailarchive: file is not a mail archive database")
	// ErrCorruptArchive refuses a non-SQLite or corrupt file at the archive path.
	ErrCorruptArchive = errors.New("wsmailarchive: archive file is corrupt or not a SQLite database")
	// ErrCheckpointBusy reports a WAL checkpoint that could not fold the log
	// because a reader/writer still holds it. The store stays open.
	ErrCheckpointBusy = errors.New("wsmailarchive: WAL checkpoint busy")
	// ErrCheckpointFailed reports a WAL checkpoint that failed outright. The
	// store stays open so the caller can retry Close before copying the file.
	ErrCheckpointFailed = errors.New("wsmailarchive: WAL checkpoint failed")
)

// Store is the single daemon-held handle on mail-archive.sqlite: one
// EXCLUSIVE WAL connection, 128 KiB chunked blobs, drafts, and backfill
// state in one file. All SQL runs on a shielded context (admission checked
// against the caller's context, then cancellation stripped) via wssqlite,
// mirroring wsext.CacheStore.
type Store struct {
	path string
	db   *sql.DB

	mu     sync.Mutex
	closed bool
	now    func() time.Time

	// checkpointFn folds the WAL; replaceable in-package by tests to force a
	// busy/failed checkpoint without holding real SQLite locks.
	checkpointFn func(ctx context.Context) error
}

// Open resolves the archive path (override when non-empty, otherwise
// dir/mail-archive.sqlite) and adopts or initializes the database in three
// phases, so a malformed or foreign pre-existing file is refused untouched
// (bytes, mode/ACL and sidecar set unchanged):
//
//  1. Bounded metadata preflight over a read-only WAL snapshot
//     (wssqlite.OpenReadOnlySnapshot): committed WAL pages are overlaid
//     without creating or modifying any sidecar, and only existence probes
//     (mail_archive_meta, schema_version, the required table/index/trigger
//     inventory) run - no row scans, no integrity_check. An absent file is
//     fresh; a pre-existing zero-byte file (with no WAL content), a
//     non-SQLite file, an unrelated empty SQLite file, a file whose
//     mail_archive_meta lacks a valid version, and a version-1 file missing
//     required objects are all refused before anything is chmodded or
//     opened read-write.
//  2. The accepted file (or a fresh absent path) is made owner-only along
//     with its -wal/-journal sidecars (created owner-only when missing, so
//     SQLite-created sidecars never carry a broader ACL than the database).
//  3. One read-write connection takes PRAGMA locking_mode=EXCLUSIVE before
//     journal_mode=WAL is touched, so WAL recovery runs under the exclusive
//     lock. A fresh database gets auto_vacuum=INCREMENTAL plus the schema;
//     a valid version-1 database is revalidated inside the transaction and
//     adopted without redundant meta writes or DDL (the one exception is
//     repairing a pre-UPDATE-OF FTS trigger definition).
//
// A contended predecessor is retried until OpenRetryBound under an
// independent OpenInitializationBound admission deadline.
func Open(dir, override string) (*Store, error) {
	path, err := resolvePath(dir, override)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("wsmailarchive: create archive directory: %w", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), wssqlite.OpenInitializationBound)
	defer cancel()

	class, err := preflightArchive(ctx, path)
	if err != nil {
		return nil, fmt.Errorf("wsmailarchive: adopt %s: %w", path, err)
	}
	if err := makePrivate(path); err != nil {
		return nil, fmt.Errorf("wsmailarchive: secure archive file: %w", err)
	}
	db, err := sql.Open("sqlite", wssqlite.FileURI(path))
	if err != nil {
		return nil, fmt.Errorf("wsmailarchive: open %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	s := &Store{path: path, db: db, now: time.Now}
	s.checkpointFn = s.checkpointWAL

	retry := wssqlite.RetryPolicy{BusyUntil: time.Now().Add(OpenRetryBound), IsBusy: isSQLiteBusy}
	pragmas := []string{`PRAGMA busy_timeout=5000`}
	if class == archiveFresh {
		pragmas = append(pragmas, `PRAGMA auto_vacuum=INCREMENTAL`)
	}
	// EXCLUSIVE locking is requested before WAL mode is set or any database
	// page is read through this connection, so WAL recovery and every later
	// access run under the exclusive lock.
	pragmas = append(pragmas,
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA wal_autocheckpoint=1000`,
		fmt.Sprintf(`PRAGMA journal_size_limit=%d`, archiveJournalSizeLimit),
		`PRAGMA foreign_keys=ON`,
		`PRAGMA temp_store=MEMORY`,
		`PRAGMA cache_size=-16384`,
	)
	for _, stmt := range pragmas {
		if err := retry.Do(ctx, func(shielded context.Context) error {
			_, err := db.ExecContext(shielded, stmt)
			return err
		}); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("wsmailarchive: %s on %s: %w", stmt, path, err)
		}
	}
	if err := retry.Do(ctx, func(shielded context.Context) error {
		return s.migrate(shielded, class == archiveFresh)
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsmailarchive: migrate %s: %w", path, err)
	}
	return s, nil
}

func resolvePath(dir, override string) (string, error) {
	raw := strings.TrimSpace(override)
	if raw == "" {
		if strings.TrimSpace(dir) == "" {
			return "", errors.New("wsmailarchive: empty state directory and no archive path override")
		}
		raw = filepath.Join(dir, DefaultDBName)
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", fmt.Errorf("wsmailarchive: resolve archive path: %w", err)
	}
	return abs, nil
}

// archiveClass is the preflight verdict for the file at the archive path.
type archiveClass int

const (
	archiveFresh archiveClass = iota
	archiveValidV1
)

// preflightArchive classifies the path without modifying anything. A source
// changed mid-snapshot (a draining predecessor still writing) retries until
// OpenRetryBound, like SQLITE_BUSY contention elsewhere in Open.
func preflightArchive(ctx context.Context, path string) (archiveClass, error) {
	retry := wssqlite.RetryPolicy{
		BusyUntil: time.Now().Add(OpenRetryBound),
		IsBusy: func(err error) bool {
			return isSQLiteBusy(err) || errors.Is(err, wssqlite.ErrSourceChanged)
		},
	}
	var class archiveClass
	// The snapshot reads with the caller's timed ctx (not the shielded one)
	// so a huge foreign WAL scan stays bounded by the admission deadline;
	// RetryPolicy.Do still gates each attempt on ctx cancellation.
	err := retry.Do(ctx, func(_ context.Context) error {
		var onceErr error
		class, onceErr = preflightOnce(ctx, path)
		return onceErr
	})
	return class, err
}

func preflightOnce(ctx context.Context, path string) (archiveClass, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if walInfo, walErr := os.Lstat(path + "-wal"); walErr == nil {
			if walInfo.Mode().IsRegular() && walInfo.Size() > 0 {
				return 0, fmt.Errorf("%w: WAL sidecar without database file", ErrCorruptArchive)
			}
		} else if !errors.Is(walErr, fs.ErrNotExist) {
			return 0, walErr
		}
		return archiveFresh, nil
	}
	if err != nil {
		return 0, err
	}
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%w: archive path is not a regular file", ErrCorruptArchive)
	}
	// A zero-byte main file is refused, except when a WAL carries content:
	// after a crash during first creation the header and schema may exist
	// only as WAL pages, which the snapshot overlay below recovers.
	walHasContent := false
	if walInfo, walErr := os.Lstat(path + "-wal"); walErr == nil {
		walHasContent = walInfo.Mode().IsRegular() && walInfo.Size() > 0
	} else if !errors.Is(walErr, fs.ErrNotExist) {
		return 0, walErr
	}
	if info.Size() == 0 && !walHasContent {
		return 0, fmt.Errorf("%w: pre-existing empty archive file (remove it to create a fresh archive)", ErrCorruptArchive)
	}
	snap, err := wssqlite.OpenReadOnlySnapshot(ctx, path,
		wssqlite.SnapshotOptions{ExclusiveWALRetainedBytes: archiveJournalSizeLimit})
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return 0, err
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return 0, ctxErr
		}
		return 0, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	class, qerr := classifySnapshot(ctx, snap.DB(), info.Size())
	cerr := snap.Close()
	if cerr != nil && errors.Is(cerr, wssqlite.ErrSourceChanged) {
		return 0, cerr
	}
	if qerr != nil {
		return 0, qerr
	}
	return class, nil
}

// classifySnapshot runs the bounded existence probes against a read-only
// snapshot database: version-1 meta plus the full required-object inventory.
func classifySnapshot(ctx context.Context, db *sql.DB, mainSize int64) (archiveClass, error) {
	var hasMeta int
	if err := db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_archive_meta')`).Scan(&hasMeta); err != nil {
		return 0, corruptWrap(err)
	}
	if hasMeta == 0 {
		if mainSize == 0 {
			return 0, fmt.Errorf("%w: empty archive file whose WAL carries no mail_archive_meta", ErrCorruptArchive)
		}
		return 0, fmt.Errorf("%w: no mail_archive_meta", ErrForeignDatabase)
	}
	s := &Store{}
	if err := s.readSchemaVersion(ctx, db); err != nil {
		return 0, corruptWrap(err)
	}
	if err := requiredObjectsExist(ctx, db); err != nil {
		return 0, err
	}
	return archiveValidV1, nil
}

// requiredObjectsExist probes every table/index/trigger this package owns.
// q may be a *sql.DB or *sql.Tx.
func requiredObjectsExist(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	probes := []struct {
		kind  string
		names []string
	}{
		{"table", archiveTableNames},
		{"index", archiveIndexNames},
		{"trigger", archiveTriggerNames},
	}
	for _, probe := range probes {
		for _, name := range probe.names {
			var exists int
			if err := q.QueryRowContext(ctx,
				`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = ? AND name = ?)`,
				probe.kind, name).Scan(&exists); err != nil {
				return corruptWrap(err)
			}
			if exists == 0 {
				return fmt.Errorf("%w: missing required %s %q", ErrCorruptArchive, probe.kind, name)
			}
		}
	}
	return nil
}

// corruptWrap maps an unexpected probe failure to ErrCorruptArchive while
// preserving the newer-schema/corrupt sentinels already classified.
func corruptWrap(err error) error {
	if errors.Is(err, ErrCorruptArchive) || errors.Is(err, ErrNewerSchema) || errors.Is(err, ErrForeignDatabase) {
		return err
	}
	if mapped := classifyNotDB(err); errors.Is(mapped, ErrCorruptArchive) {
		return mapped
	}
	return fmt.Errorf("%w: %v", ErrCorruptArchive, err)
}

// readSchemaVersion validates mail_archive_meta.schema_version. q may be the
// *sql.DB or a *sql.Tx (via the querier scan shim in migrate).
func (s *Store) readSchemaVersion(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) error {
	raw, err := scanVersionRow(ctx, q)
	if err != nil {
		return err
	}
	version, parseErr := strconv.Atoi(strings.TrimSpace(raw))
	if parseErr != nil || version < 1 {
		return fmt.Errorf("%w: invalid mail archive schema_version %q", ErrCorruptArchive, raw)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w (%d, this binary reads %d)", ErrNewerSchema, version, SchemaVersion)
	}
	return nil
}

func scanVersionRow(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (string, error) {
	var raw string
	err := q.QueryRowContext(ctx, `SELECT value FROM mail_archive_meta WHERE key = ? LIMIT 1`, metaKeySchemaVersion).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("%w: mail_archive_meta has no schema_version", ErrCorruptArchive)
	}
	if err != nil {
		return "", classifyNotDB(err)
	}
	return raw, nil
}

func classifyNotDB(err error) error {
	if err == nil {
		return nil
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		switch se.Code() & 0xff {
		case sqlite3.SQLITE_NOTADB, sqlite3.SQLITE_CORRUPT:
			return fmt.Errorf("%w: %v", ErrCorruptArchive, err)
		}
	}
	return err
}

// migrate runs inside one transaction on open. Fresh databases get the full
// schema and version row. A valid version-1 database is revalidated (version
// plus required objects, against a file swapped in after preflight) and
// adopted without meta writes or DDL, except for repairing a pre-UPDATE-OF
// FTS trigger definition.
func (s *Store) migrate(ctx context.Context, fresh bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if fresh {
		var hasMeta int
		if err := tx.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_archive_meta')`).Scan(&hasMeta); err != nil {
			return classifyNotDB(err)
		}
		if hasMeta != 0 {
			if err := s.readSchemaVersion(ctx, tx); err != nil {
				return err
			}
		}
		for _, stmt := range archiveSchema {
			if _, err := tx.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO mail_archive_meta(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
			metaKeySchemaVersion, strconv.Itoa(SchemaVersion)); err != nil {
			return err
		}
		return tx.Commit()
	}
	if err := s.readSchemaVersion(ctx, tx); err != nil {
		return err
	}
	if err := requiredObjectsExist(ctx, tx); err != nil {
		return err
	}
	if err := repairFTSTriggerTx(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

// repairFTSTriggerTx replaces the FTS after-update trigger only when its
// stored definition predates UPDATE OF; a current definition is left alone
// (no DDL on the adopting open).
func repairFTSTriggerTx(ctx context.Context, tx *sql.Tx) error {
	var sqlText string
	err := tx.QueryRowContext(ctx,
		`SELECT sql FROM sqlite_master WHERE type='trigger' AND name='mail_archive_fts_au'`).Scan(&sqlText)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: missing required trigger %q", ErrCorruptArchive, "mail_archive_fts_au")
	}
	if err != nil {
		return classifyNotDB(err)
	}
	if strings.Contains(strings.ToUpper(sqlText), "UPDATE OF") {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `DROP TRIGGER mail_archive_fts_au`); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, ftsAfterUpdateTrigger)
	return err
}

// Path returns the resolved mail-archive.sqlite path.
func (s *Store) Path() string { return s.path }

// Close checkpoints the WAL and only then releases the handle. On a busy or
// failed checkpoint Close fails closed: it returns the diagnostic and leaves
// the store open, so the caller must not guide a single-file copy of the
// main file (uncheckpointed WAL may hold committed history) and may retry
// Close. A successful Close is idempotent.
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	if err := s.checkpointFn(context.Background()); err != nil {
		return err
	}
	s.closed = true
	return s.db.Close()
}

// Checkpoint folds the WAL into the main file now. Busy/failed checkpoints
// fail closed with ErrCheckpointBusy/ErrCheckpointFailed wrapping the
// busy/log/checkpointed counts for diagnostics; the store remains usable.
func (s *Store) Checkpoint(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrStoreClosed
	}
	return s.checkpointFn(ctx)
}

func (s *Store) checkpointWAL(ctx context.Context) error {
	shielded, err := wssqlite.DriverContext(ctx)
	if err != nil {
		return err
	}
	var busy, logPages, checkpointed int64
	err = s.db.QueryRowContext(shielded, `PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &logPages, &checkpointed)
	if err != nil {
		if isSQLiteBusy(err) {
			return fmt.Errorf("%w: %v", ErrCheckpointBusy, err)
		}
		return fmt.Errorf("%w: %v", ErrCheckpointFailed, err)
	}
	return checkpointResultError(busy, logPages, checkpointed)
}

// checkpointResultError judges one wal_checkpoint(TRUNCATE) result row. The
// truncate only fully succeeded when every count came back zero; a busy or
// partially checkpointed row is reported with all three counts so the caller
// never treats an un-folded WAL as copyable history.
func checkpointResultError(busy, logPages, checkpointed int64) error {
	if busy == 0 && logPages == 0 && checkpointed == 0 {
		return nil
	}
	return fmt.Errorf("%w: busy=%d log=%d checkpointed=%d", ErrCheckpointBusy, busy, logPages, checkpointed)
}

// --- shielded helpers for in-package siblings -------------------------------

// withTx runs fn inside one transaction on the single connection, under s.mu.
// ctx is the admission gate: cancellation before an attempt aborts, but the
// SQL itself runs on a shielded context so cancellation cannot interrupt the
// driver mid-statement. On SQLITE_BUSY the whole transaction is replayed from
// admission, so fn MUST be replay-safe (fresh transaction, no consumed
// external streams, no externally visible side effects). Sibling writers
// (message ingest, trim, backfill state) should use withTx; streaming blob
// ingest must not, because its reader cannot be replayed (see PutBlob).
func (s *Store) withTx(ctx context.Context, fn func(ctx context.Context, tx *sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withTxLocked(ctx, fn)
}

func (s *Store) withTxLocked(ctx context.Context, fn func(ctx context.Context, tx *sql.Tx) error) error {
	if s.closed {
		return ErrStoreClosed
	}
	return busyRetry(ctx, func(shielded context.Context) error {
		tx, err := s.db.BeginTx(shielded, nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(shielded, tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// busyRetry admits fn under ctx and replays it on SQLITE_BUSY/LOCKED until
// the bounded retry window closes. fn receives the shielded context.
func busyRetry(ctx context.Context, fn func(ctx context.Context) error) error {
	return wssqlite.RetryPolicy{
		BusyUntil:   time.Now().Add(busyRetryBound),
		IsBusy:      isSQLiteBusy,
		MaxAttempts: busyRetryAttempts,
	}.Do(ctx, fn)
}

// shield admits ctx and returns the cancellation-stripped driver context.
func shield(ctx context.Context) (context.Context, error) {
	return wssqlite.DriverContext(ctx)
}

func isSQLiteBusy(err error) bool {
	if err == nil {
		return false
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		primary := se.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}

func (s *Store) nowUTC() time.Time { return s.now().UTC() }

// formatArchiveTime renders a fixed-width UTC timestamp so lexical order
// matches chronological order (draft listing, blob created_at).
func formatArchiveTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000000000Z")
}
