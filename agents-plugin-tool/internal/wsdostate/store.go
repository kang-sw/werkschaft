// Package wsdostate persists scoped JSON state in a dedicated shared SQLite WAL.
package wsdostate

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const (
	DBName          = "do-state.db"
	SchemaVersion   = 1
	ScopeLocal      = "local"
	ScopeGlobal     = "global"
	MaxKeyBytes     = 256
	MaxValueBytes   = 262144
	MaxKeysPerScope = 1024
)

var (
	ErrCASConflict      = errors.New("wsdostate: cas conflict")
	ErrInvalidKey       = errors.New("wsdostate: invalid key")
	ErrInvalidScope     = errors.New("wsdostate: invalid scope")
	ErrInvalidValue     = errors.New("wsdostate: invalid json value")
	ErrValueTooLarge    = errors.New("wsdostate: value exceeds size limit")
	ErrKeyLimitExceeded = errors.New("wsdostate: key limit exceeded")
	ErrNewerSchema      = errors.New("wsdostate: database has a newer schema")
	ErrClosed           = errors.New("wsdostate: store is closed")
	ErrReadOnly         = errors.New("wsdostate: store is read-only")
)

// Options supplies the clock used for retention timestamps.
type Options struct{ Now func() time.Time }

// Store holds one connection per project directory. SQLite coordinates writers
// across handles and processes; writeMu only serializes this handle's writers.
type Store struct {
	dir, path  string
	db         *sql.DB
	now        func() time.Time
	readOnly   bool
	hasKVState bool
	mu         sync.RWMutex
	closed     bool
	writeMu    sync.Mutex
}

func ValidateKey(key string) error {
	if len(key) == 0 || len(key) > MaxKeyBytes || !utf8.ValidString(key) {
		return fmt.Errorf("%w: expected 1..%d UTF-8 bytes", ErrInvalidKey, MaxKeyBytes)
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] == 0x7f {
			return fmt.Errorf("%w: ASCII control character", ErrInvalidKey)
		}
	}
	return nil
}

func validateScope(scope, scopeID string) error {
	if (scope != ScopeLocal && scope != ScopeGlobal) || scopeID == "" {
		return fmt.Errorf("%w: expected local or global and a non-empty scope ID", ErrInvalidScope)
	}
	return nil
}

func Open(projectDir string, opts Options) (*Store, error) {
	return openStore(context.Background(), projectDir, opts, defaultBusyTimeout, withSQLiteRetry)
}

type retryPolicy func(context.Context, func() error) error

func singleAttempt(ctx context.Context, fn func() error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return fn()
}

func openStore(ctx context.Context, projectDir string, opts Options, busyTimeout time.Duration, retry retryPolicy) (*Store, error) {
	if projectDir == "" {
		return nil, fmt.Errorf("wsdostate: empty project directory")
	}
	dir, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DBName)
	// Set the creation mode before SQLite opens the file. Do not pre-create WAL
	// sidecars: Windows must permit SQLite's concurrent shared handles.
	if runtime.GOOS != "windows" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			return nil, err
		}
		chmodErr := f.Chmod(0o600)
		closeErr := f.Close()
		if err := errors.Join(chmodErr, closeErr); err != nil {
			return nil, err
		}
	}
	db, err := sql.Open("sqlite", sqliteURI(path))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	if opts.Now == nil {
		opts.Now = time.Now
	}
	s := &Store{dir: dir, path: path, db: db, now: opts.Now, hasKVState: true}
	if _, err := db.ExecContext(ctx, busyTimeoutPragma(busyTimeout)); err != nil {
		_ = db.Close()
		return nil, err
	}
	// journal_mode=WAL changes a DELETE-mode database header. Reject a newer
	// schema before that write, then recheck under migration's write transaction.
	if err := checkExistingSchemaWithRetry(ctx, db, retry); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsdostate: schema check: %w", err)
	}
	for _, stmt := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA synchronous=NORMAL",
		"PRAGMA foreign_keys=ON",
	} {
		if err := retry(ctx, func() error { _, err := db.ExecContext(ctx, stmt); return err }); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("wsdostate: configure: %w", err)
		}
	}
	if err := s.migrateWithRetry(ctx, retry); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsdostate: migrate: %w", err)
	}
	if busyTimeout != defaultBusyTimeout {
		if _, err := db.ExecContext(ctx, busyTimeoutPragma(defaultBusyTimeout)); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	return s, nil
}

// OpenReadOnly opens an existing do-state.db without creating directories,
// modifying file permissions, migrating schema, or starting write transactions.
// When no WAL/SHM sidecar exists it uses immutable=1 so reading a cleanly
// closed WAL database creates no -shm/-wal files and succeeds on read-only paths.
func OpenReadOnly(projectDir string) (*Store, error) {
	return openReadOnly(context.Background(), projectDir, defaultBusyTimeout, withSQLiteRetry)
}

func openReadOnly(ctx context.Context, projectDir string, busyTimeout time.Duration, retry retryPolicy) (*Store, error) {
	if projectDir == "" {
		return nil, fmt.Errorf("wsdostate: empty project directory")
	}
	dir, err := filepath.Abs(projectDir)
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, DBName)
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	uri := sqliteURI(path) + "?mode=ro"
	if !hasWALSidecars(path) {
		uri += "&immutable=1"
	}
	db, err := sql.Open("sqlite", uri)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)
	for _, stmt := range []string{
		busyTimeoutPragma(busyTimeout),
		"PRAGMA query_only=ON",
	} {
		if _, err := db.ExecContext(ctx, stmt); err != nil {
			_ = db.Close()
			return nil, fmt.Errorf("wsdostate: configure read-only: %w", err)
		}
	}
	if err := checkExistingSchemaWithRetry(ctx, db, retry); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsdostate: schema check: %w", err)
	}
	var hasKVState bool
	if err := retry(ctx, func() error {
		return db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'kv_state')").Scan(&hasKVState)
	}); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("wsdostate: read-only inspect: %w", err)
	}
	return &Store{dir: dir, path: path, db: db, now: time.Now, readOnly: true, hasKVState: hasKVState}, nil
}

func hasWALSidecars(path string) bool {
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(path + suffix); err == nil || !errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}

func checkExistingSchema(ctx context.Context, db *sql.DB) error {
	return checkExistingSchemaWithRetry(ctx, db, withSQLiteRetry)
}

func checkExistingSchemaWithRetry(ctx context.Context, db *sql.DB, retry retryPolicy) error {
	return retry(ctx, func() error {
		var exists bool
		if err := db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'meta')").Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return nil
		}
		var raw string
		err := db.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'schema_version'").Scan(&raw)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		return checkSchemaVersion(raw)
	})
}

// sqliteURI preserves literal query/fragment/percent characters in file paths.
func sqliteURI(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	} else if strings.HasPrefix(p, "//") {
		p = "//" + p
	}
	var b strings.Builder
	b.WriteString("file:")
	for i := 0; i < len(p); i++ {
		c := p[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-._~/:", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func (s *Store) Path() string { return s.path }
func (s *Store) Dir() string  { return s.dir }

func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	return s.db.Close()
}

// write runs each attempt on a pinned connection. Rollback uses a fresh context
// before returning the connection, including when the caller cancels mid-tx.
func (s *Store) write(ctx context.Context, fn func(*sql.Conn) error) error {
	return s.writeWithRetry(ctx, fn, withSQLiteRetry)
}

func (s *Store) writeWithRetry(ctx context.Context, fn func(*sql.Conn) error, retry retryPolicy) error {
	if s.readOnly {
		return ErrReadOnly
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return retry(ctx, func() error {
		conn, err := s.db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		committed := false
		defer func() {
			if !committed {
				_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
			}
		}()
		if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
			return err
		}
		if err := fn(conn); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
			return err
		}
		committed = true
		return nil
	})
}

func checkSchemaVersion(raw string) error {
	version, err := strconv.Atoi(raw)
	if err != nil {
		return fmt.Errorf("invalid schema_version %q: %w", raw, err)
	}
	if version > SchemaVersion {
		return fmt.Errorf("%w (%d, this binary reads %d)", ErrNewerSchema, version, SchemaVersion)
	}
	return nil
}

func (s *Store) migrate(ctx context.Context) error {
	return s.migrateWithRetry(ctx, withSQLiteRetry)
}

func (s *Store) migrateWithRetry(ctx context.Context, retry retryPolicy) error {
	return s.writeWithRetry(ctx, func(conn *sql.Conn) error {
		if _, err := conn.ExecContext(ctx, "CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)"); err != nil {
			return err
		}
		var raw string
		err := conn.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'schema_version'").Scan(&raw)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err == nil {
			if err := checkSchemaVersion(raw); err != nil {
				return err
			}
		}
		for _, stmt := range []string{
			commitProvenanceDDL,
			reviewReceiptsDDL,
			reviewGateOverridesDDL,
			"CREATE TABLE IF NOT EXISTS kv_state (scope TEXT NOT NULL, scope_id TEXT NOT NULL, key TEXT NOT NULL, value_json TEXT NOT NULL, rev INTEGER NOT NULL, updated_at INTEGER NOT NULL, PRIMARY KEY(scope, scope_id, key))",
			"CREATE INDEX IF NOT EXISTS idx_kv_state_scope_updated ON kv_state(scope, scope_id, updated_at)",
			"CREATE TABLE IF NOT EXISTS kv_meta (name TEXT PRIMARY KEY, next_rev INTEGER NOT NULL)",
			"INSERT OR IGNORE INTO kv_meta(name, next_rev) VALUES('rev', 0)",
			"INSERT INTO meta(key, value) VALUES('schema_version', '1') ON CONFLICT(key) DO UPDATE SET value = excluded.value",
		} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		if err := ensureReviewReceiptColumns(ctx, conn); err != nil {
			return err
		}
		return nil
	}, retry)
}

func (s *Store) Get(ctx context.Context, scope, scopeID, key string) (valueJSON string, rev int64, found bool, err error) {
	if err = validateScope(scope, scopeID); err != nil {
		return
	}
	if err = ValidateKey(key); err != nil {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		err = ErrClosed
		return
	}
	if !s.hasKVState {
		return "", 0, false, ctx.Err()
	}
	err = withSQLiteRetry(ctx, func() error {
		return s.db.QueryRowContext(ctx, "SELECT value_json, rev FROM kv_state WHERE scope = ? AND scope_id = ? AND key = ?", scope, scopeID, key).Scan(&valueJSON, &rev)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return "", 0, false, nil
	}
	return valueJSON, rev, err == nil, err
}

func (s *Store) Set(ctx context.Context, scope, scopeID, key, valueJSON string, expectedRev *int64) (int64, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return 0, err
	}
	if err := ValidateKey(key); err != nil {
		return 0, err
	}
	if len(valueJSON) == 0 || !json.Valid([]byte(valueJSON)) {
		return 0, ErrInvalidValue
	}
	if len(valueJSON) > MaxValueBytes {
		return 0, ErrValueTooLarge
	}
	if expectedRev != nil && *expectedRev < 0 {
		return 0, ErrCASConflict
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return 0, ErrClosed
	}
	if s.readOnly {
		return 0, ErrReadOnly
	}
	var newRev int64
	err := s.write(ctx, func(conn *sql.Conn) error {
		if expectedRev == nil || *expectedRev == 0 {
			var exists bool
			if err := conn.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kv_state WHERE scope = ? AND scope_id = ? AND key = ?)", scope, scopeID, key).Scan(&exists); err != nil {
				return err
			}
			if exists && expectedRev != nil {
				return ErrCASConflict
			}
			if !exists {
				var count int
				if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM kv_state WHERE scope = ? AND scope_id = ?", scope, scopeID).Scan(&count); err != nil {
					return err
				}
				if count >= MaxKeysPerScope {
					return ErrKeyLimitExceeded
				}
			}
		}
		if _, err := conn.ExecContext(ctx, "UPDATE kv_meta SET next_rev = next_rev + 1 WHERE name = 'rev'"); err != nil {
			return err
		}
		if err := conn.QueryRowContext(ctx, "SELECT next_rev FROM kv_meta WHERE name = 'rev'").Scan(&newRev); err != nil {
			return err
		}
		if expectedRev != nil && *expectedRev >= 1 {
			result, err := conn.ExecContext(ctx, "UPDATE kv_state SET value_json = ?, rev = ?, updated_at = ? WHERE scope = ? AND scope_id = ? AND key = ? AND rev = ?", valueJSON, newRev, s.now().UnixMilli(), scope, scopeID, key, *expectedRev)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrCASConflict
			}
			return nil
		}
		_, err := conn.ExecContext(ctx, "INSERT INTO kv_state(scope, scope_id, key, value_json, rev, updated_at) VALUES(?, ?, ?, ?, ?, ?) ON CONFLICT(scope, scope_id, key) DO UPDATE SET value_json = excluded.value_json, rev = excluded.rev, updated_at = excluded.updated_at", scope, scopeID, key, valueJSON, newRev, s.now().UnixMilli())
		return err
	})
	if err != nil {
		return 0, err
	}
	return newRev, nil
}

func (s *Store) Delete(ctx context.Context, scope, scopeID, key string, expectedRev *int64) (bool, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return false, err
	}
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	if expectedRev != nil && *expectedRev <= 0 {
		return false, ErrCASConflict
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return false, ErrClosed
	}
	if s.readOnly {
		return false, ErrReadOnly
	}
	var n int64
	err := s.write(ctx, func(conn *sql.Conn) error {
		query := "DELETE FROM kv_state WHERE scope = ? AND scope_id = ? AND key = ?"
		args := []any{scope, scopeID, key}
		if expectedRev != nil {
			query += " AND rev = ?"
			args = append(args, *expectedRev)
		}
		result, err := conn.ExecContext(ctx, query, args...)
		if err != nil {
			return err
		}
		n, err = result.RowsAffected()
		if err == nil && expectedRev != nil && n == 0 {
			return ErrCASConflict
		}
		return err
	})
	return err == nil && n > 0, err
}

func (s *Store) Keys(ctx context.Context, scope, scopeID, prefix string) ([]string, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return nil, ErrClosed
	}
	if !s.hasKVState {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return []string{}, nil
	}
	keys := []string{}
	err := withSQLiteRetry(ctx, func() error {
		keys = []string{}
		rows, err := s.db.QueryContext(ctx, "SELECT key FROM kv_state WHERE scope = ? AND scope_id = ? ORDER BY key ASC", scope, scopeID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			if err := rows.Scan(&key); err != nil {
				return err
			}
			if strings.HasPrefix(key, prefix) {
				keys = append(keys, key)
			}
		}
		return rows.Err()
	})
	return keys, err
}

func (s *Store) Clear(ctx context.Context, scope, scopeID string) (int64, error) {
	if err := validateScope(scope, scopeID); err != nil {
		return 0, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return 0, ErrClosed
	}
	if s.readOnly {
		return 0, ErrReadOnly
	}
	var n int64
	err := s.write(ctx, func(conn *sql.Conn) error {
		result, err := conn.ExecContext(ctx, "DELETE FROM kv_state WHERE scope = ? AND scope_id = ?", scope, scopeID)
		if err != nil {
			return err
		}
		n, err = result.RowsAffected()
		return err
	})
	if err != nil {
		return 0, err
	}
	return n, nil
}

func (s *Store) PruneSessions(ctx context.Context, prunedKeys []string, olderThan time.Time, liveCheck func(string) bool) (int64, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.closed {
		return 0, ErrClosed
	}
	if s.readOnly {
		return 0, ErrReadOnly
	}
	deletion := make(map[string]bool)
	// Discover candidates before taking writeMu or starting a write transaction.
	err := withSQLiteRetry(ctx, func() error {
		deletion = make(map[string]bool)
		for _, key := range prunedKeys {
			if key == "" || deletion[key] {
				continue
			}
			var exists bool
			if err := s.db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM kv_state WHERE scope = 'local' AND scope_id = ?)", key).Scan(&exists); err != nil {
				return err
			}
			if exists {
				deletion[key] = true
			}
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	if !olderThan.IsZero() {
		var candidates []string
		err := withSQLiteRetry(ctx, func() error {
			candidates = nil
			rows, err := s.db.QueryContext(ctx, "SELECT DISTINCT scope_id FROM kv_state WHERE scope = 'local' AND updated_at < ?", olderThan.UnixMilli())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					return err
				}
				candidates = append(candidates, id)
			}
			return rows.Err()
		})
		if err != nil {
			return 0, err
		}
		// Release the read connection before callbacks may inspect other state.
		for _, id := range candidates {
			if !deletion[id] && liveCheck != nil && !liveCheck(id) {
				deletion[id] = true
			}
		}
	}
	if len(deletion) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(deletion))
	for id := range deletion {
		ids = append(ids, id)
	}
	var total int64
	err = s.write(ctx, func(conn *sql.Conn) error {
		total = 0
		for start := 0; start < len(ids); start += 500 {
			end := start + 500
			if end > len(ids) {
				end = len(ids)
			}
			args := make([]any, end-start)
			for i, id := range ids[start:end] {
				args[i] = id
			}
			query := "DELETE FROM kv_state WHERE scope = 'local' AND scope_id IN (" + strings.TrimSuffix(strings.Repeat("?,", len(args)), ",") + ")"
			result, err := conn.ExecContext(ctx, query, args...)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			total += n
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return total, nil
}
