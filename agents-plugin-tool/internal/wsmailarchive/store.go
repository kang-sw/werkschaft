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
// and handed to the read-only snapshot fallback as its exclusive-WAL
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
//  1. Bounded metadata preflight. The main file (which must be a regular
//     file, never a symlink - sidecars likewise) is probed read-only and
//     immutable via wssqlite.FileURI (mode=ro&immutable=1): SQLite reads
//     the main file alone, overlays no WAL, creates no sidecars and mutates
//     nothing, and only existence probes (mail_archive_meta, schema_version,
//     the required table/index/trigger inventory) run - no row scans, no
//     integrity_check, and no full scan of a potentially huge WAL. A main
//     file that already identifies a valid version-1 archive (the normal
//     case) is a known archive and preflight stops there. Only when the
//     main file does not identify the archive but a WAL sidecar carries
//     content does preflight fall back to the strict read-only WAL snapshot
//     (wssqlite.OpenReadOnlySnapshot) for a valid WAL-only initialization
//     whose schema lives solely in committed WAL frames. An absent file is
//     fresh; a pre-existing zero-byte file (with no WAL content), a
//     non-SQLite file, an unrelated empty SQLite file, a file whose
//     mail_archive_meta lacks a valid version, and a version-1 file missing
//     required objects are all refused before anything is chmodded or
//     opened read-write. All preflight SQL runs on a shielded context.
//  2. The accepted file (or a fresh absent path) is made owner-only along
//     with its -wal/-journal sidecars (created owner-only when missing, so
//     SQLite-created sidecars never carry a broader ACL than the database).
//  3. One read-write connection takes PRAGMA locking_mode=EXCLUSIVE before
//     journal_mode=WAL is touched, so WAL recovery runs under the exclusive
//     lock: SQLite itself replays committed WAL frames and discards an
//     uncommitted tail left by a crash, with no upper bound on transaction
//     size. A fresh database gets auto_vacuum=INCREMENTAL plus the schema;
//     a known version-1 archive is revalidated live inside the transaction
//     (version plus required objects, against recovery output and any file
//     swapped in after preflight) and adopted without meta writes or DDL.
//     A fresh or WAL-only-initialized archive is checkpointed into the
//     main file before Open returns, so the main file always identifies
//     the archive even while later writes spill into the WAL.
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
	if class == archiveFresh || class == archiveValidV1WALOnly {
		// Fold the schema into the main file before accepting writes, so the
		// main file alone always identifies the archive - even while a later
		// large transaction spills uncommitted frames into the WAL and the
		// daemon crashes before any checkpoint.
		if err := s.checkpointWAL(ctx); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("wsmailarchive: checkpoint schema into %s: %w", path, err)
		}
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
	// archiveValidV1WALOnly is a valid version-1 archive whose schema exists
	// only in committed WAL frames (main file does not yet identify it).
	// Open checkpoints it into the main file before accepting writes.
	archiveValidV1WALOnly
)

// errMissingRequiredObject marks a required-object existence probe failure
// (as opposed to a query failure) so the main-file probe can distinguish an
// incomplete archive - which may be completed only in the WAL - from a
// corrupt or non-SQLite file.
var errMissingRequiredObject = errors.New("wsmailarchive: missing required object")

// preflightArchive classifies the path without modifying anything. A source
// changed mid-probe (a draining predecessor still checkpointing) retries
// until OpenRetryBound, like SQLITE_BUSY contention elsewhere in Open.
func preflightArchive(ctx context.Context, path string) (archiveClass, error) {
	retry := wssqlite.RetryPolicy{
		BusyUntil: time.Now().Add(OpenRetryBound),
		IsBusy: func(err error) bool {
			return isSQLiteBusy(err) || errors.Is(err, wssqlite.ErrSourceChanged)
		},
	}
	var class archiveClass
	// SQL always runs on the shielded context RetryPolicy hands down. The
	// admission ctx is passed separately only to bound the snapshot
	// fallback's WAL scan (wssqlite file reads honour ctx.Err) in the rare
	// WAL-only-initialization case; it never reaches a SQL driver call.
	err := retry.Do(ctx, func(shielded context.Context) error {
		var onceErr error
		class, onceErr = preflightOnce(ctx, shielded, path)
		return onceErr
	})
	return class, err
}

func preflightOnce(admission, shielded context.Context, path string) (archiveClass, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		if walInfo, walErr := os.Lstat(path + "-wal"); walErr == nil {
			if walInfo.Size() > 0 {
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
	// Lstat mode: a symlink (or directory, device, ...) is not a regular
	// file. Refuse before any probe so a symlinked archive path is never
	// followed, let alone opened read-write.
	if !info.Mode().IsRegular() {
		return 0, fmt.Errorf("%w: archive path is not a regular file", ErrCorruptArchive)
	}
	walHasContent, err := checkSidecarsRegular(path)
	if err != nil {
		return 0, err
	}
	if info.Size() == 0 && !walHasContent {
		return 0, fmt.Errorf("%w: pre-existing empty archive file (remove it to create a fresh archive)", ErrCorruptArchive)
	}
	probe, probeErr := probeMainFile(shielded, path)
	if mainStampChanged(path, info) {
		// A draining predecessor checkpointed into the main file while the
		// immutable probe read it; the verdict may be torn. Retry whole.
		return 0, fmt.Errorf("%w: %s changed while probing", wssqlite.ErrSourceChanged, path)
	}
	switch probe {
	case mainProbeValid:
		// A fatal probe error also reports the zero verdict; only a clean
		// probe identifies a known archive.
		if probeErr != nil {
			return 0, probeErr
		}
		return archiveValidV1, nil
	case mainProbeNoMeta:
		if !walHasContent {
			if info.Size() == 0 {
				return 0, fmt.Errorf("%w: empty archive file whose WAL carries no mail_archive_meta", ErrCorruptArchive)
			}
			return 0, fmt.Errorf("%w: no mail_archive_meta", ErrForeignDatabase)
		}
	case mainProbeIncomplete:
		if !walHasContent {
			return 0, probeErr
		}
	default:
		return 0, probeErr
	}
	// The main file alone does not identify an archive but the WAL carries
	// content: this is the WAL-only initialization case (or a foreign file
	// with a WAL). Fall back to the strict read-only snapshot, which only
	// reads, to decide - a valid committed overlay is adopted, anything
	// else is refused with the file still untouched.
	return preflightSnapshotFallback(admission, shielded, path, info.Size())
}

// checkSidecarsRegular verifies every present -wal/-shm/-journal sidecar is
// a regular file (never a symlink SQLite would follow on recovery) and
// reports whether the WAL carries content.
func checkSidecarsRegular(path string) (walHasContent bool, err error) {
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		sideInfo, lerr := os.Lstat(path + suffix)
		if errors.Is(lerr, fs.ErrNotExist) {
			continue
		}
		if lerr != nil {
			return false, lerr
		}
		if !sideInfo.Mode().IsRegular() {
			return false, fmt.Errorf("%w: archive sidecar %q is not a regular file", ErrCorruptArchive, suffix)
		}
		if suffix == "-wal" && sideInfo.Size() > 0 {
			walHasContent = true
		}
	}
	return walHasContent, nil
}

// mainStampChanged reports whether the main file's size or modification
// time moved since info was taken (e.g. a predecessor checkpointed it).
func mainStampChanged(path string, info fs.FileInfo) bool {
	cur, err := os.Lstat(path)
	if err != nil {
		return true
	}
	return cur.Size() != info.Size() || !cur.ModTime().Equal(info.ModTime())
}

// mainProbe is the immutable main-file probe verdict.
type mainProbe int

const (
	// mainProbeValid: mail_archive_meta at version 1 plus the full
	// required-object inventory, all in the main file.
	mainProbeValid mainProbe = iota
	// mainProbeNoMeta: no mail_archive_meta table in the main file.
	mainProbeNoMeta
	// mainProbeIncomplete: version-1 meta in the main file but a required
	// object is missing there; it may exist only in committed WAL frames.
	mainProbeIncomplete
)

// probeMainFile classifies the main file alone through a read-only
// immutable connection (wssqlite.FileURI + mode=ro&immutable=1): SQLite
// ignores the WAL, takes no locks and creates no sidecars, so a foreign or
// corrupt file is read but never mutated. Only bounded existence probes
// run. ctx must be shielded (admitted by the caller). On mainProbeIncomplete
// the returned error is the missing-object diagnosis; a fatal error is
// returned with an undefined verdict and must be refused as-is.
func probeMainFile(ctx context.Context, path string) (mainProbe, error) {
	db, err := sql.Open("sqlite", wssqlite.FileURI(path)+"?mode=ro&immutable=1")
	if err != nil {
		return 0, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	var hasMeta int
	if err := db.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='mail_archive_meta')`).Scan(&hasMeta); err != nil {
		return 0, corruptWrap(err)
	}
	if hasMeta == 0 {
		return mainProbeNoMeta, nil
	}
	s := &Store{}
	if err := s.readSchemaVersion(ctx, db); err != nil {
		return 0, corruptWrap(err)
	}
	if err := requiredObjectsExist(ctx, db); err != nil {
		if errors.Is(err, errMissingRequiredObject) {
			return mainProbeIncomplete, err
		}
		return 0, err
	}
	return mainProbeValid, nil
}

// preflightSnapshotFallback is the strict read-only snapshot path used only
// when the main file does not identify an archive but a WAL sidecar carries
// content (valid WAL-only initialization). The snapshot scan reads bounded
// by the admission ctx; classifySnapshot SQL runs shielded.
func preflightSnapshotFallback(admission, shielded context.Context, path string, mainSize int64) (archiveClass, error) {
	snap, err := wssqlite.OpenReadOnlySnapshot(admission, path,
		wssqlite.SnapshotOptions{ExclusiveWALRetainedBytes: archiveJournalSizeLimit})
	if err != nil {
		if errors.Is(err, wssqlite.ErrSourceChanged) {
			return 0, err
		}
		if ctxErr := admission.Err(); ctxErr != nil {
			return 0, ctxErr
		}
		return 0, fmt.Errorf("%w: %v", ErrCorruptArchive, err)
	}
	_, qerr := classifySnapshot(shielded, snap.DB(), mainSize)
	cerr := snap.Close()
	if cerr != nil && errors.Is(cerr, wssqlite.ErrSourceChanged) {
		return 0, cerr
	}
	if qerr != nil {
		return 0, qerr
	}
	return archiveValidV1WALOnly, nil
}

// classifySnapshot runs the bounded existence probes against a read-only
// snapshot database: version-1 meta plus the full required-object inventory.
// ctx must be shielded (admitted by the caller).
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
				return fmt.Errorf("%w: missing required %s %q: %w", ErrCorruptArchive, probe.kind, name, errMissingRequiredObject)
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
// schema and version row. A known version-1 database is revalidated (version
// plus required objects, against the live post-recovery schema and any file
// swapped in after preflight) and adopted without meta writes or DDL. This
// branch is unshipped, so no speculative repairs of superseded object
// definitions are carried: a database is adopted exactly as written by this
// schema version or refused.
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
