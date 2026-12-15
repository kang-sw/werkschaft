package wsrationalecache

import (
	"context"
	"database/sql"
	"sort"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// trim requires both backfill leases. Git runs before any write transaction.
func (m *Manager) trim(ctx context.Context, runner wsgit.StdinStreamRunner, t backfillTarget, machine machineLease) error {
	protected, boundaries, err := m.liveWindows(ctx, runner, t)
	if err != nil {
		return err
	}
	st := t.h.st
	if err := m.renewLeases(ctx, machine, st); err != nil {
		return err
	}
	times := make(map[string]int64, len(boundaries))
	var cutoff int64
	haveCutoff := false
	err = st.read(ctx, func(conn *sql.Conn) error {
		for root, oid := range boundaries {
			ts, found, err := boundaryTime(ctx, conn, oid)
			if err != nil {
				return err
			}
			if found {
				times[root] = ts
				if !haveCutoff || ts > cutoff {
					cutoff, haveCutoff = ts, true
				}
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	var protectedTimes []int64
	var cursor trimCursor
	pending := make([]string, 0, m.opts.TrimBatch)
	for haveCutoff {
		if err := m.renewLeases(ctx, machine, st); err != nil {
			return err
		}
		scanned, attempted, deleted := 0, false, int64(0)
		err := st.write(ctx, func(conn *sql.Conn) error {
			if ok, err := checkShallow(ctx, conn, t.fp); err != nil {
				return err
			} else if !ok {
				return errShallowChanged
			}
			page, err := trimPage(ctx, conn, cutoff, cursor, m.opts.TrimBatch)
			if err != nil {
				return err
			}
			scanned = len(page)
			for i, row := range page {
				if i%ctxCheckStride == 0 {
					if err := ctx.Err(); err != nil {
						return err
					}
				}
				cursor = row
				if protected[row.oid] {
					protectedTimes = append(protectedTimes, row.ts)
					continue
				}
				pending = append(pending, row.oid)
				if len(pending) != m.opts.TrimBatch {
					continue
				}
				attempted = true
				stmt, err := conn.PrepareContext(ctx, "DELETE FROM commits WHERE oid = ?")
				if err != nil {
					return err
				}
				defer stmt.Close()
				for _, oid := range pending {
					result, err := stmt.ExecContext(ctx, oid)
					if err != nil {
						return err
					}
					n, err := result.RowsAffected()
					if err != nil {
						return err
					}
					deleted += n
				}
				if _, err := conn.ExecContext(ctx, "DELETE FROM complete_tips"); err != nil {
					return err
				}
				pending = pending[:0]
				break
			}
			return nil
		})
		if err != nil {
			return err
		}
		// Protected pages still advance the cursor; partial stale batches remain.
		if scanned == 0 || (attempted && deleted == 0) {
			break
		}
	}
	if err := m.renewLeases(ctx, machine, st); err != nil {
		return err
	}
	// The cursor visits each protected row once in timestamp order. Residual
	// unprotected rows never contribute to the boundary-relative back-off P.
	for root := range boundaries {
		n := 0
		if ts, found := times[root]; found {
			n = sort.Search(len(protectedTimes), func(i int) bool { return protectedTimes[i] >= ts })
		}
		m.setProtectedCount(t.dir, root, n)
	}
	_, free, err := st.pageBytes(ctx)
	if err != nil {
		return err
	}
	if free > m.opts.MaxDBBytes/4 {
		if err := m.renewLeases(ctx, machine, st); err != nil {
			return err
		}
		_, err = st.db.ExecContext(ctx, "PRAGMA incremental_vacuum")
	}
	return err
}

type trimCursor struct {
	ts, rowid int64
	oid       string
}

func trimPage(ctx context.Context, conn *sql.Conn, cutoff int64, cursor trimCursor, limit int) ([]trimCursor, error) {
	query := "SELECT committer_ts, rowid, oid FROM commits WHERE committer_ts < ?"
	args := []any{cutoff}
	if cursor.oid != "" {
		query += " AND (committer_ts, rowid) > (?, ?)"
		args = append(args, cursor.ts, cursor.rowid)
	}
	query += " ORDER BY committer_ts, rowid LIMIT ?"
	args = append(args, limit)
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	page := make([]trimCursor, 0, limit)
	for rows.Next() {
		if len(page)%ctxCheckStride == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		var row trimCursor
		if err := rows.Scan(&row.ts, &row.rowid, &row.oid); err != nil {
			return nil, err
		}
		page = append(page, row)
	}
	return page, rows.Err()
}
