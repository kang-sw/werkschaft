// Package wsmeta is the dashboard daemon's shared metadata store: one SQLite
// database per dashboard state directory that takes over the bundled
// daemon-only metadata files (ticket 261121-refactor-ws-daemon-metadata-sqlite).
//
// This package is deliberately not wired to any caller yet (Phase 1). It owns
//
//   - the held SQLite handle and its schema (store.go),
//   - the durable legacy capture journal and its fence bookkeeping (capture.go),
//   - the one-time transactional import with its completion marker (import.go),
//   - the startup snapshot read (snapshot.go), and
//   - the conversation record delta and holder cursor writes (records.go).
//
// The package reads and writes JSON at the member level and never imports the
// packages that own the legacy formats (wsagent, wsdashboard, wstrackerhook),
// so those packages can depend on it when Phase 2 switches authority. Every
// stored document keeps its unknown members as raw JSON.
//
// Only one daemon may hold the database: it opens in locking_mode=EXCLUSIVE,
// so a successor waits (bounded) until its predecessor closes the handle.
package wsmeta

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const (
	// DBName is the store's database file in the dashboard state directory.
	DBName = "metadata.sqlite"

	// SchemaVersion is the store schema this binary reads and writes. A
	// database carrying a newer version is refused before any write.
	SchemaVersion = 1

	// OpenInitializationBound allows cold DDL and filesystem scanning to finish.
	OpenInitializationBound = 30 * time.Second

	// CheckpointIdle is how long the store must see no write before its
	// background checkpoint folds the WAL into the database, away from any
	// interactive action. wal_autocheckpoint is off.
	CheckpointIdle = 30 * time.Second

	// JournalSizeLimit caps retained WAL capacity after checkpoint reuse.
	JournalSizeLimit = 16 << 20
)

var (
	// ErrNewerSchema reports a database written by a newer store schema.
	ErrNewerSchema = errors.New("wsmeta: database has a newer schema")
	// ErrClosed reports a call on a closed store.
	ErrClosed = errors.New("wsmeta: store is closed")
)

// Options supplies the clock, logging and deterministic test seams.
type Options struct {
	Now  func() time.Time
	Logf func(format string, args ...any)
	// Fault, when set, is consulted at named stages; a non-nil error aborts
	// the operation there, as a crash at that point would (tests only).
	Fault func(stage string) error
	// Observe, when set, receives every named stage reached.
	Observe func(stage string)
	// ReadFile, when set, replaces the legacy file read (tests only: it
	// injects a transient read failure such as a Windows sharing violation).
	ReadFile func(path string) ([]byte, error)
	// CheckpointIdle overrides CheckpointIdle; a negative value disables the
	// background checkpoint (Close still checkpoints).
	CheckpointIdle time.Duration
	// CheckpointMaxDirtyAge defaults to five minutes; negative disables it.
	CheckpointMaxDirtyAge time.Duration
	// CheckpointMaxWrites defaults to 500 commits; negative disables it.
	CheckpointMaxWrites int
}

// Store is the held metadata database of one dashboard state directory.
type Store struct {
	dir  string
	path string
	db   *sql.DB
	opts Options

	// cutover serializes the legacy cutover calls (Stage, ApplyFence,
	// ApplyRemovalFence, Commit) end to end. A fence's journal record and its
	// file-system publication are one transition, so no other call may plan,
	// stage or commit between them. Taken before mu.
	cutover sync.Mutex
	// mu serializes every write transaction and the synchronous level the
	// single connection runs it at.
	mu              sync.Mutex
	closed          bool
	imported        bool // the import marker is known to have committed
	checkpointTimer *time.Timer
	checkpointDue   time.Time
	dirtyWrites     int
	firstDirtyAt    time.Time
}

// Open opens or creates dir's metadata database, configures the held
// connection and applies the schema. It never reads or writes a legacy
// metadata file.
func Open(dir string, opts Options) (*Store, error) {
	if dir == "" {
		return nil, fmt.Errorf("wsmeta: empty dashboard directory")
	}
	// One absolute root for the owner-only hardening, the database URI (a
	// file: URI path is absolute) and legacy capture.
	dir, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ReadFile == nil {
		// Regular files only; retries a Windows sharing violation
		// (antivirus, indexer) before failing.
		opts.ReadFile = readRegularFile
	}
	if opts.CheckpointMaxDirtyAge == 0 {
		opts.CheckpointMaxDirtyAge = 5 * time.Minute
	}
	if opts.CheckpointMaxWrites == 0 {
		opts.CheckpointMaxWrites = 500
	}
	if opts.CheckpointIdle == 0 {
		opts.CheckpointIdle = CheckpointIdle
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DBName)
	// Owner-only before SQLite opens it, on every open (private_*.go).
	if err := makePrivate(path); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	s := &Store{dir: dir, path: path, db: db, opts: opts}
	ctx, cancel := context.WithTimeout(context.Background(), OpenInitializationBound)
	defer cancel()
	// Initialization has headroom independent of the bounded busy retries.
	// busy_timeout precedes any operation that can encounter another daemon.
	// locking_mode precedes WAL: WAL then keeps its index in heap memory and
	// never creates the -shm file, and no other process can open the
	// database while this daemon holds it.
	for _, stmt := range []string{
		`PRAGMA busy_timeout=100`,
		`PRAGMA locking_mode=EXCLUSIVE`,
		`PRAGMA journal_mode=WAL`,
		`PRAGMA synchronous=NORMAL`,
		`PRAGMA wal_autocheckpoint=0`,
		fmt.Sprintf("PRAGMA journal_size_limit=%d", JournalSizeLimit),
		`PRAGMA foreign_keys=ON`,
	} {
		if err := retry(ctx, func() error { _, err := db.ExecContext(driverCtx(ctx), stmt); return err }); err != nil {
			_ = db.Close()
			return nil, s.openError(stmt, err)
		}
	}
	if err := s.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, s.openError("migrate", err)
	}
	return s, nil
}

// sqliteURI is path as an SQLite file: URI. The driver splits a plain DSN at
// its first '?', so a cache root containing one would open another file;
// percent-encoding every byte outside the unreserved set keeps '?', '#' and
// '%' literal.
func sqliteURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/x becomes /C:/x, which SQLite's Windows VFS accepts
	} else if strings.HasPrefix(p, "//") {
		p = "//" + p // a UNC path keeps an empty URI authority
	}
	var b strings.Builder
	b.WriteString("file:")
	for i := 0; i < len(p); i++ {
		c := p[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-._~/:", c) >= 0 {
			b.WriteByte(c)
			continue
		}
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func (s *Store) openError(stage string, err error) error {
	if errors.Is(err, ErrNewerSchema) {
		return fmt.Errorf("wsmeta %s: %w", s.path, err)
	}
	if isBusy(err) {
		return fmt.Errorf("wsmeta %s is busy (another daemon may hold it); retry after it exits: %w", s.path, err)
	}
	return fmt.Errorf("wsmeta %s: %s: %w", s.path, stage, err)
}

// Path is the database file.
func (s *Store) Path() string { return s.path }

// Dir is the dashboard state directory the store belongs to.
func (s *Store) Dir() string { return s.dir }

func (s *Store) migrate(ctx context.Context) error {
	return retry(ctx, func() error {
		tx, err := s.db.BeginTx(driverCtx(ctx), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(driverCtx(ctx), `CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`); err != nil {
			return err
		}
		var raw string
		switch err := tx.QueryRowContext(driverCtx(ctx), `SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&raw); {
		case errors.Is(err, sql.ErrNoRows):
		case err != nil:
			return err
		default:
			var version int
			if _, err := fmt.Sscan(raw, &version); err != nil {
				return fmt.Errorf("invalid schema_version %q", raw)
			}
			if version > SchemaVersion {
				return fmt.Errorf("%w (%d, this binary reads %d)", ErrNewerSchema, version, SchemaVersion)
			}
		}
		for _, stmt := range schema {
			if _, err := tx.ExecContext(driverCtx(ctx), stmt); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO meta(key, value) VALUES('schema_version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprint(SchemaVersion)); err != nil {
			return err
		}
		return tx.Commit()
	})
}

// keyedTables are the imported-state tables, children before parents, which
// a (re)import clears inside its transaction.
var keyedTables = []string{
	"agent_record_deltas", "agent_holder_cursors", "agent_records",
	"permissions", "support_mappings", "support_state", "pi_probes",
	"rail_layout_workspaces", "rail_layout",
	"usage_latest", "usage_latest_docs", "usage_samples", "usage_history_docs",
	"memos", "memo_docs", "labels", "ack_checks", "hiring",
	"tracker_hook_processed", "tracker_hook_due", "tracker_hook_state",
}

// durability is a write class (2006). relaxed commits at synchronous=NORMAL:
// a process crash keeps every committed transaction and a power loss can
// roll back to an earlier, still consistent commit. durable runs one commit
// at synchronous=FULL, for writes another file's change depends on (a
// capture before its fence replaces the original, the import commit).
type durability int

const (
	relaxed durability = iota
	durable
)

// write runs fn in one write transaction at class d, with bounded busy
// retry. The background checkpoint is re-armed after a commit.
func (s *Store) write(ctx context.Context, d durability, fn func(tx *sql.Tx) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if d == durable {
		if _, err := s.db.ExecContext(driverCtx(ctx), `PRAGMA synchronous=FULL`); err != nil {
			return err
		}
		defer func() { _, _ = s.db.ExecContext(context.Background(), `PRAGMA synchronous=NORMAL`) }()
	}
	err := retry(ctx, func() error {
		tx, err := s.db.BeginTx(driverCtx(ctx), nil)
		if err != nil {
			return err
		}
		defer tx.Rollback()
		if err := fn(tx); err != nil {
			return err
		}
		if err := s.hit("before-commit"); err != nil {
			return err
		}
		return tx.Commit()
	})
	if err == nil {
		s.armCheckpointLocked()
	}
	return err
}

// read runs fn against the held connection under the store lock.
func (s *Store) read(ctx context.Context, fn func(q querier) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return retry(ctx, func() error { return fn(driverQuerier{s.db}) })
}

type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (s *Store) hit(stage string) error {
	if s.opts.Observe != nil {
		s.opts.Observe(stage)
	}
	if s.opts.Fault != nil {
		return s.opts.Fault(stage)
	}
	return nil
}

func (s *Store) logf(format string, args ...any) {
	if s.opts.Logf != nil {
		s.opts.Logf(format, args...)
	}
}

// armCheckpointLocked schedules the idle checkpoint; s.mu is held.
func (s *Store) armCheckpointLocked() {
	if s.dirtyWrites == 0 {
		s.firstDirtyAt = s.opts.Now()
	}
	s.dirtyWrites++
	if s.opts.CheckpointIdle < 0 || s.closed {
		return
	}
	now := s.opts.Now()
	due := now.Add(s.opts.CheckpointIdle)
	if s.opts.CheckpointMaxDirtyAge > 0 {
		ceiling := s.firstDirtyAt.Add(s.opts.CheckpointMaxDirtyAge)
		if ceiling.Before(due) {
			due = ceiling
		}
	}
	if s.opts.CheckpointMaxWrites > 0 && s.dirtyWrites >= s.opts.CheckpointMaxWrites {
		due = now
	}
	// Once due, leave the callback waiting for mu alone. Never revive/reset it.
	if !s.checkpointDue.IsZero() && !s.checkpointDue.After(now) {
		return
	}
	s.scheduleCheckpointLocked(due.Sub(now))
}

func (s *Store) scheduleCheckpointLocked(delay time.Duration) {
	s.checkpointDue = s.opts.Now().Add(delay)
	if s.checkpointTimer != nil {
		s.checkpointTimer.Reset(delay)
		return
	}
	s.checkpointTimer = time.AfterFunc(delay, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.checkpointDue = time.Time{}
		s.checkpointTimer = nil
		if s.closed {
			return
		}
		if err := s.checkpointModeLocked(context.Background(), "PASSIVE"); err != nil {
			s.logf("wsmeta %s: passive checkpoint: %v", s.path, err)
		}
		if s.dirtyWrites > 0 {
			// Incomplete/busy checkpoints retry without spinning on expired ceilings.
			delay := max(s.opts.CheckpointIdle, 10*time.Millisecond)
			s.scheduleCheckpointLocked(delay)
		}
	})
}

func (s *Store) checkpointLocked(ctx context.Context) error {
	return s.checkpointModeLocked(ctx, "TRUNCATE")
}

func (s *Store) checkpointModeLocked(ctx context.Context, mode string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.hit("checkpoint")
	s.hit("checkpoint_" + strings.ToLower(mode))
	var busy, logFrames, checkpointed int
	err := s.db.QueryRowContext(driverCtx(ctx), "PRAGMA wal_checkpoint("+mode+")").Scan(&busy, &logFrames, &checkpointed)
	if err != nil {
		return err
	}
	if busy != 0 || logFrames > checkpointed {
		s.logf("wsmeta %s: checkpoint %s busy=%d log=%d checkpointed=%d", s.path, strings.ToLower(mode), busy, logFrames, checkpointed)
	} else {
		s.dirtyWrites = 0
		s.firstDirtyAt = time.Time{}
	}
	return nil
}

// Checkpoint folds the WAL into the database now.
func (s *Store) Checkpoint(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return ErrClosed
	}
	return s.checkpointLocked(ctx)
}

// Close drains the store: it stops the idle checkpoint, waits for the
// running transaction, checkpoints the WAL and closes the held handle, which
// releases the exclusive lock. The caller closes the store before it
// releases dashboard.lock (2122).
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.checkpointTimer != nil {
		s.checkpointTimer.Stop()
	}
	cpErr := s.checkpointLocked(context.Background())
	if err := s.db.Close(); err != nil {
		return err
	}
	if cpErr != nil {
		s.logf("wsmeta %s: checkpoint on close: %v", s.path, cpErr)
	}
	return nil
}

const (
	retryAttempts  = 8
	retryBaseDelay = 10 * time.Millisecond
	retryMaxDelay  = 250 * time.Millisecond
)

// retry repeats fn on SQLITE_BUSY/SQLITE_LOCKED with bounded backoff, the
// wsstore precedent (wsstore/retry.go).
func retry(ctx context.Context, fn func() error) error {
	delay := retryBaseDelay
	var err error
	for attempt := 0; attempt < retryAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err = fn(); !isBusy(err) {
			return err
		}
		if attempt == retryAttempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("%w (last: %v)", ctx.Err(), err)
		case <-time.After(delay):
		}
		if delay *= 2; delay > retryMaxDelay {
			delay = retryMaxDelay
		}
	}
	return err
}

func isBusy(err error) bool {
	if err == nil {
		return false
	}
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) {
		primary := sqliteErr.Code() & 0xff
		return primary == sqlite3.SQLITE_BUSY || primary == sqlite3.SQLITE_LOCKED
	}
	return false
}

// driverCtx keeps modernc SQLite statements finalizable when callers cancel
// mid-step. The original context still gates entry and retry backoff.
func driverCtx(ctx context.Context) context.Context { return context.WithoutCancel(ctx) }

// driverQuerier also guards callbacks that retain their original caller context.
type driverQuerier struct{ querier }

func (q driverQuerier) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return q.querier.QueryContext(driverCtx(ctx), query, args...)
}
func (q driverQuerier) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return q.querier.QueryRowContext(driverCtx(ctx), query, args...)
}
func (q driverQuerier) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return q.querier.ExecContext(driverCtx(ctx), query, args...)
}
