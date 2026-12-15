package wsmeta

import (
	"context"
	"database/sql"
	"errors"
)

// Type 2 runtime state is additive to schema 1 and survives legacy reimports.
const generatedPathGrantsSchema = `CREATE TABLE IF NOT EXISTS generated_path_grants (
 session_key TEXT NOT NULL,
 path TEXT NOT NULL,
 kind TEXT NOT NULL CHECK(kind IN ('review','report','prompt')),
 file_volume INTEGER NOT NULL,
 file_index INTEGER NOT NULL,
 created_at INTEGER NOT NULL,
 expires_at INTEGER NOT NULL,
 consumed INTEGER NOT NULL DEFAULT 0 CHECK(consumed IN (0,1)),
 consumed_at INTEGER NOT NULL DEFAULT 0,
 PRIMARY KEY(session_key, path)
)`
const generatedPathGrantsSessionIndex = `CREATE INDEX IF NOT EXISTS generated_path_grants_session ON generated_path_grants(session_key, consumed DESC, created_at, path)`
const generatedPathGrantsExpiryIndex = `CREATE INDEX IF NOT EXISTS generated_path_grants_expiry ON generated_path_grants(expires_at, session_key, path)`

// GrantGeneratedPaths retains the newest eligible reservations in input order.
// Eviction keys are published only after the transaction commits.
func (s *Store) GrantGeneratedPaths(ctx context.Context, sessionKey string, grants []GeneratedPathGrant) ([]GeneratedPathKey, error) {
	// Select backward so duplicate paths keep their last reservation, with memory
	// bounded by the session cap even for an oversized legacy batch.
	selected := make([]GeneratedPathGrant, 0, MaxGeneratedPathGrantsPerSession)
	seen := make(map[string]bool, MaxGeneratedPathGrantsPerSession)
	for i := len(grants) - 1; i >= 0 && len(selected) < MaxGeneratedPathGrantsPerSession; i-- {
		g := grants[i]
		if g.Valid() && !seen[g.Path] {
			seen[g.Path] = true
			selected = append(selected, g)
		}
	}
	var evicted []GeneratedPathKey
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		evicted = nil // Reset captured results whenever write retries the callback.
		now := s.opts.Now()
		nowNano := now.UnixNano()
		for i := len(selected) - 1; i >= 0; i-- {
			g := selected[i]
			// Nanoseconds preserve batch order even when the injected clock is fixed.
			created := nowNano + int64(len(selected)-1-i)
			_, err := tx.ExecContext(driverCtx(ctx), `INSERT INTO generated_path_grants
    (session_key, path, kind, file_volume, file_index, created_at, expires_at, consumed, consumed_at)
    VALUES (?, ?, ?, ?, ?, ?, ?, 0, 0)
    ON CONFLICT(session_key, path) DO UPDATE SET kind=excluded.kind,
    file_volume=excluded.file_volume, file_index=excluded.file_index,
    created_at=excluded.created_at, expires_at=excluded.expires_at, consumed=0, consumed_at=0`,
				sessionKey, g.Path, g.Kind, int64(g.ID.Volume), int64(g.ID.Index), created, now.Add(GeneratedPathGrantTTL).UnixNano())
			if err != nil {
				return err
			}
		}
		var count int
		if err := tx.QueryRowContext(driverCtx(ctx), `SELECT count(*) FROM generated_path_grants WHERE session_key=?`, sessionKey).Scan(&count); err != nil {
			return err
		}
		expiredEvicted := 0
		if excess := count - MaxGeneratedPathGrantsPerSession; excess > 0 {
			var err error
			expiredEvicted, err = collectGeneratedPathDeletes(ctx, tx, &evicted, nowNano, `DELETE FROM generated_path_grants WHERE (session_key, path) IN (
    SELECT session_key, path FROM generated_path_grants WHERE session_key=?
    ORDER BY consumed DESC, created_at ASC, path ASC LIMIT ?
   ) RETURNING session_key, path, expires_at`, sessionKey, excess)
			if err != nil {
				return err
			}
		}
		// Share the per-grant expiry ceiling across cap eviction and TTL pruning;
		// guard against <= 0 because SQLite treats a negative LIMIT as unbounded.
		pruneBudget := GeneratedPathGrantPruneBatch - expiredEvicted
		if pruneBudget <= 0 {
			return nil
		}
		_, err := collectGeneratedPathDeletes(ctx, tx, &evicted, nowNano, `DELETE FROM generated_path_grants WHERE (session_key, path) IN (
   SELECT session_key, path FROM generated_path_grants WHERE expires_at<=?
   ORDER BY expires_at, session_key, path LIMIT ?
  ) RETURNING session_key, path, expires_at`, nowNano, pruneBudget)
		return err
	})
	if err != nil {
		return nil, err
	}
	return evicted, nil
}

func collectGeneratedPathDeletes(ctx context.Context, tx *sql.Tx, keys *[]GeneratedPathKey, nowNano int64, query string, args ...any) (int, error) {
	rows, err := tx.QueryContext(driverCtx(ctx), query, args...)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	expired := 0
	for rows.Next() {
		var key GeneratedPathKey
		var expiresAt int64
		if err := rows.Scan(&key.SessionKey, &key.Path, &expiresAt); err != nil {
			return 0, err
		}
		*keys = append(*keys, key)
		if expiresAt <= nowNano {
			expired++
		}
	}
	return expired, rows.Err()
}

// ConsumeGeneratedPath claims the capability atomically before target I/O.
func (s *Store) ConsumeGeneratedPath(ctx context.Context, key GeneratedPathKey) (GeneratedPathGrant, error) {
	var grant GeneratedPathGrant
	err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
		grant = GeneratedPathGrant{}
		now := s.opts.Now().UnixNano()
		var volume, index int64
		err := tx.QueryRowContext(driverCtx(ctx), `UPDATE generated_path_grants SET consumed=1, consumed_at=?
   WHERE session_key=? AND path=? AND consumed=0 AND expires_at>?
   RETURNING path, kind, file_volume, file_index`, now, key.SessionKey, key.Path, now).Scan(&grant.Path, &grant.Kind, &volume, &index)
		if err == nil {
			grant.ID.Volume, grant.ID.Index = uint64(volume), uint64(index)
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		var consumed int
		var expires int64
		err = tx.QueryRowContext(driverCtx(ctx), `SELECT consumed, expires_at FROM generated_path_grants WHERE session_key=? AND path=?`, key.SessionKey, key.Path).Scan(&consumed, &expires)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrGeneratedPathMissing
		}
		if err != nil {
			return err
		}
		if expires <= now {
			return ErrGeneratedPathMissing
		}
		if consumed != 0 {
			return ErrGeneratedPathConsumed
		}
		return ErrGeneratedPathMissing
	})
	if err != nil {
		return GeneratedPathGrant{}, err
	}
	return grant, nil
}
