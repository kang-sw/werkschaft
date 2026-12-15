package wsdostate

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

// LocalSessionAge is one local scope from a bounded maintenance page.
// Use the newest row for eligibility and recheck it in the delete transaction.
type LocalSessionAge struct {
	Key       string
	UpdatedMS int64
	identity  *localSessionIdentity
}

// localSessionIdentity is immutable and shared by the ages from one sample.
// Only these three components are checked: platform temp ancestors may be symlinks.
type localSessionIdentity struct {
	paths [3]string
	files [3]os.FileInfo
}

func sampleLocalSessionIdentity(projectDir string) *localSessionIdentity {
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return nil
	}
	id := &localSessionIdentity{paths: [3]string{filepath.Dir(dir), dir, filepath.Join(dir, DBName)}}
	for i, p := range id.paths {
		info, err := os.Lstat(p)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return nil
		}
		if (i < 2 && !info.IsDir()) || (i == 2 && !info.Mode().IsRegular()) {
			return nil
		}
		id.files[i] = info
		if runtime.GOOS == "windows" {
			// File.Stat eagerly captures Windows file IDs; Lstat loads them
			// lazily. Never open/close another DB descriptor on POSIX: closing
			// any descriptor can release SQLite's process-owned fcntl locks.
			f, err := os.Open(p)
			if err != nil {
				return nil
			}
			pinned, statErr := f.Stat()
			closeErr := f.Close()
			after, lstatErr := os.Lstat(p)
			if statErr != nil || closeErr != nil || lstatErr != nil || after.Mode()&os.ModeSymlink != 0 {
				return nil
			}
			if (i < 2 && !pinned.IsDir()) || (i == 2 && !pinned.Mode().IsRegular()) {
				return nil
			}
			id.files[i] = pinned
		}
	}
	return id
}

func (id *localSessionIdentity) matches(projectDir string) bool {
	if id == nil {
		return false
	}
	current := sampleLocalSessionIdentity(projectDir)
	if current == nil || current.paths != id.paths {
		return false
	}
	for i := range id.files {
		if !os.SameFile(id.files[i], current.files[i]) {
			return false
		}
	}
	return true
}

// LocalSessionPage samples at most 64 local scopes after the supplied ID in ID order.
// Eligibility is decided by the caller; SQL never filters by age.
func (r *DoStateStores) LocalSessionPage(ctx context.Context, projectDir, after string, limit int) ([]LocalSessionAge, error) {
	if limit <= 0 || limit > 64 {
		limit = 64
	}
	identity := sampleLocalSessionIdentity(projectDir)
	s, release, err := r.localMaintenanceStore(ctx, projectDir, false)
	if err != nil || s == nil {
		return nil, err
	}
	defer release()
	if !identity.matches(projectDir) || !s.hasKVState {
		return nil, nil
	}
	rows, err := s.db.QueryContext(ctx, "SELECT scope_id, MAX(updated_at) FROM kv_state WHERE scope = ? AND scope_id > ? GROUP BY scope_id ORDER BY scope_id LIMIT ?", ScopeLocal, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]LocalSessionAge, 0, limit)
	for rows.Next() {
		var age LocalSessionAge
		if err := rows.Scan(&age.Key, &age.UpdatedMS); err != nil {
			return nil, err
		}
		age.identity = identity
		page = append(page, age)
	}
	if !identity.matches(projectDir) {
		return nil, nil
	}
	return page, rows.Err()
}

// PruneLocalSessions deletes only approved local rows whose newest timestamp
// still matches the sample in the write transaction. Empty approvals open nothing.
func (r *DoStateStores) PruneLocalSessions(ctx context.Context, projectDir string, approved []LocalSessionAge) (int64, error) {
	return r.pruneLocalSessions(ctx, projectDir, approved, nil)
}

// between runs only after all chunk resources have been released.
func (r *DoStateStores) pruneLocalSessions(ctx context.Context, projectDir string, approved []LocalSessionAge, between func()) (int64, error) {
	if len(approved) == 0 {
		return 0, nil
	}
	if len(approved) > 64 {
		approved = approved[:64]
	}
	var identity *localSessionIdentity
	for _, age := range approved {
		if age.identity != nil {
			if identity != nil && identity != age.identity {
				return 0, nil
			}
			identity = age.identity
		}
	}
	// Explicit keyed approvals used by internal callers capture once, never per chunk.
	if identity == nil {
		identity = sampleLocalSessionIdentity(projectDir)
	}
	var removed int64
	for len(approved) > 0 && removed < 256 {
		if err := ctx.Err(); err != nil {
			return removed, err
		}
		n, advanced, skipped, err := r.pruneLocalSessionChunk(ctx, projectDir, approved, min(32, int(256-removed)), identity)
		removed += n
		if err != nil || skipped {
			return removed, err
		}
		approved = approved[advanced:]
		if between != nil {
			between()
		}
	}
	return removed, nil
}

func (r *DoStateStores) pruneLocalSessionChunk(ctx context.Context, projectDir string, approved []LocalSessionAge, budget int, identity *localSessionIdentity) (removed int64, advanced int, skipped bool, err error) {
	// Keep registry error/cancellation behavior even when identity is unavailable.
	if identity != nil && !identity.matches(projectDir) {
		return 0, 0, true, nil
	}
	s, release, err := r.localMaintenanceStore(ctx, projectDir, true)
	if err != nil || s == nil {
		return 0, 0, true, err
	}
	defer release()
	if !identity.matches(projectDir) || !s.hasKVState || !s.writeMu.TryLock() {
		return 0, 0, true, nil
	}
	defer s.writeMu.Unlock()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, 0, false, err
	}
	defer conn.Close()
	var timeout int
	if err = conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil {
		return
	}
	begun := false
	defer func() {
		var cleanupErr error
		if begun {
			_, cleanupErr = conn.ExecContext(context.Background(), "ROLLBACK")
		}
		if _, e := conn.ExecContext(context.Background(), fmt.Sprintf("PRAGMA busy_timeout = %d", timeout)); e != nil {
			cleanupErr = errors.Join(cleanupErr, e)
		}
		if cleanupErr != nil {
			_ = conn.Raw(func(any) error { return driver.ErrBadConn })
			err = errors.Join(err, cleanupErr)
		}
	}()
	if _, err = conn.ExecContext(ctx, busyTimeoutPragma(CommitProvenanceBusyTimeout)); err != nil {
		return
	}
	if err = ctx.Err(); err != nil {
		return
	}
	// modernc can report cancellation after a successful SQL step. Keep
	// transaction boundaries unambiguous; busy_timeout bounds BEGIN contention.
	if _, err = conn.ExecContext(context.WithoutCancel(ctx), "BEGIN IMMEDIATE"); err != nil {
		return
	}
	begun = true
	if err = ctx.Err(); err != nil {
		return
	}
	err = func() error {
		// Recheck under the write lock in case another process upgraded the file.
		var version string
		if err := conn.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'schema_version'").Scan(&version); err != nil {
			return err
		}
		if err := checkSchemaVersion(version); err != nil {
			return err
		}
		for advanced < len(approved) && removed < int64(budget) {
			age := approved[advanced]
			// Preserve the newest stamp until the final chunk, including ties.
			result, err := conn.ExecContext(ctx, "DELETE FROM kv_state WHERE scope = ? AND scope_id = ? AND key IN (SELECT key FROM kv_state WHERE scope = ? AND scope_id = ? ORDER BY updated_at, key LIMIT ?) AND (SELECT MAX(updated_at) FROM kv_state WHERE scope = ? AND scope_id = ?) = ?", ScopeLocal, age.Key, ScopeLocal, age.Key, int64(budget)-removed, ScopeLocal, age.Key, age.UpdatedMS)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			removed += n
			if removed < int64(budget) {
				advanced++
			}
		}
		return nil
	}()
	if err != nil {
		return 0, 0, false, err
	}
	if err = ctx.Err(); err != nil {
		return 0, 0, false, err
	}
	if !identity.matches(projectDir) {
		return 0, 0, true, nil
	}
	if _, err = conn.ExecContext(context.WithoutCancel(ctx), "COMMIT"); err != nil {
		return 0, 0, false, err
	}
	begun = false
	return
}

// localMaintenanceStore pins active handles and reserves transient cold access
// until release. Cold handles never enter the cache; in-flight opens are skipped.
func (r *DoStateStores) localMaintenanceStore(ctx context.Context, projectDir string, writable bool) (*Store, func(), error) {
	dir, err := canonicalDir(projectDir)
	if err != nil {
		return nil, nil, err
	}
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, nil, ErrClosed
	}
	if r.opening[dir] != nil {
		r.mu.Unlock()
		return nil, nil, nil
	}
	if s := r.stores[dir]; s != nil {
		// Pin the existing handle without changing its connection busy policy.
		// Release the registry mutex before waiting for an active operation.
		r.mu.Unlock()
		s.mu.RLock()
		if !s.closed {
			return s, s.mu.RUnlock, nil
		}
		s.mu.RUnlock()
		return nil, nil, nil
	}
	call := &openCall{done: make(chan struct{})}
	r.opening[dir] = call
	r.mu.Unlock()
	releaseReservation := func() {
		r.mu.Lock()
		delete(r.opening, dir)
		close(call.done)
		r.mu.Unlock()
	}
	// Inspect the root, project and database; higher platform temp ancestors
	// may legitimately be symlinks.
	for _, p := range []string{filepath.Dir(dir), dir, filepath.Join(dir, DBName)} {
		info, err := os.Lstat(p)
		if err != nil {
			releaseReservation()
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil, nil
			}
			return nil, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (p == filepath.Join(dir, DBName) && !info.Mode().IsRegular()) || (p != filepath.Join(dir, DBName) && !info.IsDir()) {
			releaseReservation()
			return nil, nil, nil
		}
	}
	var s *Store
	if !writable {
		s, err = openReadOnly(ctx, dir, CommitProvenanceBusyTimeout, singleAttempt)
	} else {
		var db *sql.DB
		db, err = sql.Open("sqlite", sqliteURI(filepath.Join(dir, DBName))+"?mode=rw")
		if err == nil {
			db.SetMaxOpenConns(1)
			db.SetMaxIdleConns(1)
			s = &Store{dir: dir, path: filepath.Join(dir, DBName), db: db}
			_, err = db.ExecContext(ctx, busyTimeoutPragma(CommitProvenanceBusyTimeout))
			if err == nil {
				err = checkExistingSchemaWithRetry(ctx, db, singleAttempt)
			}
			if err == nil {
				err = db.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'kv_state')").Scan(&s.hasKVState)
			}
		}
	}
	if err != nil {
		if s != nil {
			_ = s.Close()
		}
		releaseReservation()
		return nil, nil, err
	}
	r.mu.Lock()
	closed := r.closed
	r.mu.Unlock()
	if closed {
		_ = s.Close()
		releaseReservation()
		return nil, nil, ErrClosed
	}
	return s, func() { _ = s.Close(); releaseReservation() }, nil
}
