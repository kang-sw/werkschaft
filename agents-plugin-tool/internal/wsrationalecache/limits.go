package wsrationalecache

import (
	"context"
	"database/sql"
	"errors"
)

// pageBytes returns the database's live (allocated minus freelist) and
// freelist byte counts from one consistent WAL read snapshot.
func (s *store) pageBytes(ctx context.Context) (live, free int64, err error) {
	err = s.read(ctx, func(conn *sql.Conn) error {
		live, free, err = snapshotPageBytes(ctx, conn)
		return err
	})
	return live, free, err
}

// snapshotPageBytes uses the caller's read transaction so the page check
// covers the same WAL snapshot as the rows it protects.
func snapshotPageBytes(ctx context.Context, conn *sql.Conn) (live, free int64, err error) {
	var pageCount, freelistCount, pageSize int64
	if err := conn.QueryRowContext(ctx, "PRAGMA page_count").Scan(&pageCount); err != nil {
		return 0, 0, err
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA freelist_count").Scan(&freelistCount); err != nil {
		return 0, 0, err
	}
	if err := conn.QueryRowContext(ctx, "PRAGMA page_size").Scan(&pageSize); err != nil {
		return 0, 0, err
	}
	return (pageCount - freelistCount) * pageSize, freelistCount * pageSize, nil
}

// resetCache clears commits, paths, and complete_tips atomically after
// verifying the shallow fingerprint, then returns freed pages outside the
// write transaction.
func (s *store) resetCache(ctx context.Context, fp string) error {
	err := s.write(ctx, func(conn *sql.Conn) error {
		if ok, err := checkShallow(ctx, conn, fp); err != nil {
			return err
		} else if !ok {
			return errShallowChanged
		}
		for _, stmt := range []string{"DELETE FROM commits", "DELETE FROM paths", "DELETE FROM complete_tips"} {
			if _, err := conn.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	})
	if err == nil {
		// Best-effort reclamation runs after releasing the writer gate.
		_, _ = s.db.ExecContext(ctx, "PRAGMA incremental_vacuum")
	}
	return err
}

// boundaryTime looks up committer_ts by primary key; a missing row returns
// 0, false, nil.
func boundaryTime(ctx context.Context, conn *sql.Conn, oid string) (ts int64, found bool, err error) {
	if oid == "" {
		return 0, false, nil
	}
	err = conn.QueryRowContext(ctx, "SELECT committer_ts FROM commits WHERE oid = ?", oid).Scan(&ts)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	return ts, true, nil
}

// staleProbe reports whether at least threshold commits older than
// boundaryOID's committer_ts exist, using the indexed bounded subquery.
// A missing boundary row returns false, nil.
func (s *store) staleProbe(ctx context.Context, boundaryOID string, threshold int) (bool, error) {
	if boundaryOID == "" || threshold <= 0 {
		return false, nil
	}
	var stale bool
	err := s.read(ctx, func(conn *sql.Conn) error {
		ts, found, err := boundaryTime(ctx, conn, boundaryOID)
		if err != nil || !found {
			return err
		}
		var count int
		if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM (SELECT 1 FROM commits WHERE committer_ts < ? LIMIT ?)", ts, threshold).Scan(&count); err != nil {
			return err
		}
		stale = count >= threshold
		return nil
	})
	return stale, err
}
