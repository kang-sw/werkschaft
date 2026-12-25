package wscodeindex

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	// gcBatchRows bounds worktree_files and symbols rows one batch deletes.
	// A single orphan blob is always removed whole, so a batch may exceed it
	// by at most one blob's symbols.
	gcBatchRows = 4096
	// gcBatchBlobs bounds blobs one batch examines.
	gcBatchBlobs = 512
	// gcCursorKey stores the last examined blobs key so successive batches
	// walk the table once per cycle instead of rescanning it.
	gcCursorKey = "gc_blob_cursor"
)

type gcLimits struct{ rows, blobs int }

// sweep runs one bounded GC batch. The caller runs it on the per-clone
// single writer, off the query path, and repeats it on its own schedule.
// liveRoots lists the clone's current worktree roots exactly as registered;
// an empty list skips root pruning rather than pruning every worktree.
func sweep(ctx context.Context, db *sql.DB, liveRoots []string) error {
	_, err := sweepBatch(ctx, db, liveRoots, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs})
	return err
}

type gcBlob struct {
	oid, version string
	symbols      int
	referenced   bool
}

// sweepBatch runs one batch in one write transaction, in order: mappings of
// worktrees missing from liveRoots (then the emptied worktree rows), mappings
// of blobs under a non-current parser version, then blobs that no mapping
// references with their symbols (and, through the trigger, their FTS rows).
// Each worktree whose mappings the batch deletes gets a new revision and a
// NULL marker in the same transaction (see integrity.go), so a refresher
// that attached earlier fails its next claim and no snapshot keeps
// answering from a partly pruned mapping. The blob walk resumes from
// gcCursorKey. more reports that a limit was hit or the walk has not
// finished its cycle.
func sweepBatch(ctx context.Context, db *sql.DB, liveRoots []string, lim gcLimits) (more bool, err error) {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc: %w", err)
	}
	defer tx.Rollback()
	budget := lim.rows
	if len(liveRoots) > 0 {
		pruneMore, err := gcPruneRoots(ctx, tx, liveRoots, &budget)
		if err != nil {
			return false, err
		}
		more = pruneMore
	}
	walkMore, err := gcWalkBlobs(ctx, tx, lim.blobs, &budget)
	if err != nil {
		return false, err
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("wscodeindex: gc commit: %w", err)
	}
	return more || walkMore, nil
}

func gcPruneRoots(ctx context.Context, tx *sql.Tx, liveRoots []string, budget *int) (bool, error) {
	live := make(map[string]bool, len(liveRoots))
	for _, r := range liveRoots {
		live[r] = true
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, root FROM worktrees ORDER BY id`)
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc worktrees: %w", err)
	}
	var dead []int64
	for rows.Next() {
		var id int64
		var root string
		if err := rows.Scan(&id, &root); err != nil {
			rows.Close()
			return false, err
		}
		if !live[root] {
			dead = append(dead, id)
		}
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	for _, id := range dead {
		if *budget <= 0 {
			return true, nil
		}
		if _, err := tx.ExecContext(ctx, invalidateWorktreeSQL, newRevision(), id); err != nil {
			return false, fmt.Errorf("wscodeindex: gc pruned worktree: %w", err)
		}
		allowed := *budget
		res, err := tx.ExecContext(ctx, `DELETE FROM worktree_files WHERE worktree_id = ?1 AND path IN
  (SELECT path FROM worktree_files WHERE worktree_id = ?1 ORDER BY path LIMIT ?2)`, id, allowed)
		if err != nil {
			return false, fmt.Errorf("wscodeindex: gc pruned mappings: %w", err)
		}
		n, _ := res.RowsAffected()
		*budget -= int(n)
		if int(n) == allowed {
			// Possibly more rows; the worktree row goes once none remain.
			return true, nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM worktrees WHERE id = ?`, id); err != nil {
			return false, fmt.Errorf("wscodeindex: gc pruned worktree: %w", err)
		}
	}
	return false, nil
}

func gcWalkBlobs(ctx context.Context, tx *sql.Tx, limit int, budget *int) (bool, error) {
	var cursor string
	err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, gcCursorKey).Scan(&cursor)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, fmt.Errorf("wscodeindex: gc cursor: %w", err)
	}
	afterOID, afterVersion, _ := strings.Cut(cursor, "\n")
	rows, err := tx.QueryContext(ctx, `SELECT b.blob_oid, b.parser_version, b.tier1 + b.tier2,
  EXISTS (SELECT 1 FROM worktree_files wf WHERE wf.blob_oid = b.blob_oid AND wf.parser_version = b.parser_version)
FROM blobs b WHERE (b.blob_oid, b.parser_version) > (?, ?)
ORDER BY b.blob_oid, b.parser_version LIMIT ?`, afterOID, afterVersion, limit)
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc blobs: %w", err)
	}
	var batch []gcBlob
	for rows.Next() {
		var b gcBlob
		if err := rows.Scan(&b.oid, &b.version, &b.symbols, &b.referenced); err != nil {
			rows.Close()
			return false, err
		}
		batch = append(batch, b)
	}
	if err := rows.Close(); err != nil {
		return false, err
	}
	if err := rows.Err(); err != nil {
		return false, err
	}
	reachedEnd := len(batch) < limit
	next := cursor
	for _, b := range batch {
		if *budget <= 0 {
			reachedEnd = false
			break
		}
		if b.referenced && !strings.HasPrefix(b.version, parserVersionPrefix) {
			done, err := gcUnmapStale(ctx, tx, b, budget)
			if err != nil {
				return false, err
			}
			if !done {
				reachedEnd = false
				break
			}
			b.referenced = false
		}
		if !b.referenced {
			res, err := tx.ExecContext(ctx, `DELETE FROM symbols WHERE blob_oid = ? AND parser_version = ?`, b.oid, b.version)
			if err != nil {
				return false, fmt.Errorf("wscodeindex: gc symbols: %w", err)
			}
			n, _ := res.RowsAffected()
			if _, err := tx.ExecContext(ctx, `DELETE FROM blobs WHERE blob_oid = ? AND parser_version = ?`, b.oid, b.version); err != nil {
				return false, fmt.Errorf("wscodeindex: gc blob: %w", err)
			}
			*budget -= int(n) + 1
		}
		next = b.oid + "\n" + b.version
	}
	if reachedEnd {
		next = ""
	}
	if next == cursor {
		return !reachedEnd, nil
	}
	if next == "" {
		_, err = tx.ExecContext(ctx, `DELETE FROM meta WHERE key = ?`, gcCursorKey)
	} else {
		_, err = tx.ExecContext(ctx, `INSERT INTO meta(key, value) VALUES (?, ?)
ON CONFLICT(key) DO UPDATE SET value = excluded.value`, gcCursorKey, next)
	}
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc cursor: %w", err)
	}
	return !reachedEnd, nil
}

// gcUnmapStale drops mappings to a blob under a non-current parser version
// and invalidates their worktrees, so the indexer refreshes those snapshots
// under the current version. It reports whether no mapping remains.
func gcUnmapStale(ctx context.Context, tx *sql.Tx, b gcBlob, budget *int) (bool, error) {
	if _, err := tx.ExecContext(ctx, `UPDATE worktrees SET revision = ?, head_oid = NULL
WHERE id IN (SELECT worktree_id FROM worktree_files WHERE blob_oid = ? AND parser_version = ?)`,
		newRevision(), b.oid, b.version); err != nil {
		return false, fmt.Errorf("wscodeindex: gc stale worktrees: %w", err)
	}
	allowed := *budget
	res, err := tx.ExecContext(ctx, `DELETE FROM worktree_files WHERE (worktree_id, path) IN
  (SELECT worktree_id, path FROM worktree_files WHERE blob_oid = ? AND parser_version = ? LIMIT ?)`,
		b.oid, b.version, allowed)
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc stale mappings: %w", err)
	}
	n, _ := res.RowsAffected()
	*budget -= int(n)
	if int(n) < allowed {
		return true, nil
	}
	var remaining int
	err = tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM worktree_files WHERE blob_oid = ? AND parser_version = ?)`,
		b.oid, b.version).Scan(&remaining)
	if err != nil {
		return false, fmt.Errorf("wscodeindex: gc stale mappings: %w", err)
	}
	return remaining == 0, nil
}
