package wsdostate

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

// LocalSessionAge is one local scope from a bounded maintenance page.
// Use the newest row for eligibility and recheck it in the delete transaction.
type LocalSessionAge struct {
	Key       string
	UpdatedMS int64
}

// LocalSessionPage samples at most 64 local scopes after the supplied ID in ID order.
// Eligibility is decided by the caller; SQL never filters by age.
func (r *DoStateStores) LocalSessionPage(ctx context.Context, projectDir, after string, limit int) ([]LocalSessionAge, error) {
	if limit <= 0 || limit > 64 {
		limit = 64
	}
	s, release, err := r.localMaintenanceStore(ctx, projectDir, false)
	if err != nil || s == nil {
		return nil, err
	}
	defer release()
	if !s.hasKVState {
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
		page = append(page, age)
	}
	return page, rows.Err()
}

// PruneLocalSessions deletes only approved local rows whose newest timestamp
// still matches the sample in the write transaction. Empty approvals open nothing.
func (r *DoStateStores) PruneLocalSessions(ctx context.Context, projectDir string, approved []LocalSessionAge) (int64, error) {
	if len(approved) == 0 {
		return 0, nil
	}
	s, release, err := r.localMaintenanceStore(ctx, projectDir, true)
	if err != nil || s == nil {
		return 0, err
	}
	defer release()
	if !s.hasKVState {
		return 0, nil
	}
	if err := checkExistingSchemaWithRetry(ctx, s.db, singleAttempt); err != nil {
		return 0, err
	}
	var removed int64
	err = s.writeWithRetry(ctx, func(conn *sql.Conn) error {
		// Recheck under the write lock in case another process upgraded the file.
		var version string
		if err := conn.QueryRowContext(ctx, "SELECT value FROM meta WHERE key = 'schema_version'").Scan(&version); err != nil {
			return err
		}
		if err := checkSchemaVersion(version); err != nil {
			return err
		}
		for _, age := range approved {
			result, err := conn.ExecContext(ctx, "DELETE FROM kv_state WHERE scope = ? AND scope_id = ? AND (SELECT MAX(updated_at) FROM kv_state WHERE scope = ? AND scope_id = ?) = ?", ScopeLocal, age.Key, ScopeLocal, age.Key, age.UpdatedMS)
			if err != nil {
				return err
			}
			n, err := result.RowsAffected()
			if err != nil {
				return err
			}
			removed += n
		}
		return nil
	}, singleAttempt)
	if err != nil {
		return 0, err
	}
	return removed, nil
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
	// Inspect only the supplied project and database; platform temp roots may
	// legitimately contain symlink ancestors.
	for _, p := range []string{dir, filepath.Join(dir, DBName)} {
		info, err := os.Lstat(p)
		if err != nil {
			releaseReservation()
			if errors.Is(err, os.ErrNotExist) {
				return nil, nil, nil
			}
			return nil, nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || (p != dir && !info.Mode().IsRegular()) {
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
