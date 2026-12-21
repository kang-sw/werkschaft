package wsmailarchive

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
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
// dir/mail-archive.sqlite), creates its parent directory owner-only, and
// adopts or initializes the database:
//
//   - absent/empty file: fresh schema-1 archive (auto_vacuum set first);
//   - valid schema-1 archive: adopted as-is, missing objects filled in;
//   - newer schema, foreign SQLite, or non-SQLite/corrupt file: refused with
//     a diagnostic before any DDL mutates it. Inspection is existence-only
//     (LIMIT-style EXISTS probes); adoption never scans message rows.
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

	ctx, cancel := context.WithTimeout(context.Background(), wssqlite.OpenInitializationBound)
	defer cancel()
	retry := wssqlite.RetryPolicy{BusyUntil: time.Now().Add(OpenRetryBound), IsBusy: isSQLiteBusy}

	fresh, err := s.inspect(ctx, retry)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsmailarchive: adopt %s: %w", path, err)
	}
	pragmas := []string{}
	if fresh {
		// auto_vacuum only takes effect before the first table is created.
		pragmas = append(pragmas, `PRAGMA auto_vacuum=INCREMENTAL`)
	}
	pragmas = append(pragmas,
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA wal_autocheckpoint=1000`,
		`PRAGMA busy_timeout=5000`,
		`PRAGMA journal_size_limit=67108864`,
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
	if err := retry.Do(ctx, s.migrate); err != nil {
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

// inspect classifies the file before any pragma/DDL can mutate it. It returns
// fresh=true only for an empty or object-free SQLite file.
func (s *Store) inspect(ctx context.Context, retry wssqlite.RetryPolicy) (fresh bool, err error) {
	err = retry.Do(ctx, func(shielded context.Context) error {
		fresh, err = s.inspectOnce(shielded)
		return err
	})
	return fresh, err
}

func (s *Store) inspectOnce(ctx context.Context) (bool, error) {
	var hasMeta int
	if err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_archive_meta')`).Scan(&hasMeta); err != nil {
		return false, classifyNotDB(err)
	}
	if hasMeta == 0 {
		var hasAny int
		if err := s.db.QueryRowContext(ctx,
			`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type IN ('table','view') AND name NOT LIKE 'sqlite_%')`).Scan(&hasAny); err != nil {
			return false, classifyNotDB(err)
		}
		if hasAny != 0 {
			return false, fmt.Errorf("%w: user tables present but no mail_archive_meta", ErrForeignDatabase)
		}
		return true, nil
	}
	if err := s.readSchemaVersion(ctx, s.db); err != nil {
		return false, err
	}
	return false, nil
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

func (s *Store) migrate(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var hasMeta int
	if err := tx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_archive_meta')`).Scan(&hasMeta); err != nil {
		return classifyNotDB(err)
	}
	if hasMeta != 0 {
		// Re-check inside the transaction: refusal must precede DDL even if
		// the file changed between inspection and migration.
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
	if busy != 0 {
		return fmt.Errorf("%w: busy=%d log=%d checkpointed=%d", ErrCheckpointBusy, busy, logPages, checkpointed)
	}
	return nil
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
