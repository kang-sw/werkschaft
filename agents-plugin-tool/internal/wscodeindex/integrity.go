package wscodeindex

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync/atomic"
	"time"
)

// Worktree mapping integrity.
//
// Several managers (one per process) may share one clone store, and the GC
// sweep prunes worktrees in bounded batches, after which SQLite may hand a
// deleted worktrees.id to another root. worktrees.revision is an opaque token
// naming one committed state of a worktree's mapping and head marker:
//
//   - Every transaction that changes a worktree's mapping or marker installs
//     a fresh revision. A refresher reads (id, revision) once when it attaches
//     and writes only after compare-and-swapping (id, root, revision) in the
//     same transaction as its writes, so a stale writer never touches a pruned
//     id, another root that reused it, or a mapping another writer changed.
//   - Each GC batch that deletes a worktree's mappings installs a fresh
//     revision and clears the marker first, so partial pruning invalidates
//     every holder of the old revision.
//   - A snapshot keeps the revision its refresh committed or observed. An
//     incremental refresh requires it unchanged, and every query checks
//     (id, revision, marker) inside its read transaction, so a warm snapshot
//     never answers from a mapping it did not produce or observe.
//
// Invariant: every worktree_files row references a worktrees row. Writers map
// only in a transaction whose claim proved the row, and the sweep deletes a
// worktree row only in the transaction that found no mapping left, so no
// orphan mapping is ever committed and none needs collecting.

// errWorktreeChanged reports a failed claim or check. The caller drops its
// snapshot and refreshes the whole tree.
var errWorktreeChanged = errors.New("wscodeindex: worktree mapping changed concurrently")

const (
	// readWorktreeSQL reads one root's row. Args: root.
	readWorktreeSQL = `SELECT id, revision, head_oid, last_seen FROM worktrees WHERE root = ?`

	// registerWorktreeSQL adds root (absolute) with a fresh revision and no
	// marker. An existing row is left untouched. Args: root, revision,
	// last_seen (Unix seconds).
	registerWorktreeSQL = `INSERT INTO worktrees(root, revision, head_oid, last_seen) VALUES (?, ?, NULL, ?)
ON CONFLICT(root) DO NOTHING`

	// claimWorktreeSQL swaps the revision when id, root and the expected
	// revision all still match, and clears the marker. Args: next, id, root,
	// expected.
	claimWorktreeSQL = `UPDATE worktrees SET revision = ?1, head_oid = NULL WHERE id = ?2 AND root = ?3 AND revision = ?4`

	// invalidateWorktreeSQL is the sweep's unconditional form. Args: next, id.
	invalidateWorktreeSQL = `UPDATE worktrees SET revision = ?, head_oid = NULL WHERE id = ?`
)

// worktreeRef identifies one committed state of a worktree's mapping: its
// row id under root, the revision, and the head marker it was complete for.
type worktreeRef struct {
	root     string
	id       int64
	revision string
	marker   string
}

var revisionFallback atomic.Uint64

// newRevision returns a random token. Should the system source fail, the
// process id, clock and a counter keep it unique.
func newRevision() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err == nil {
		return hex.EncodeToString(b[:])
	}
	return "p" + strconv.Itoa(os.Getpid()) + "-" + strconv.FormatInt(time.Now().UnixNano(), 36) + "-" +
		strconv.FormatUint(revisionFallback.Add(1), 36)
}

// claimWorktree must be tx's first write: it installs next as ref's revision
// and clears the marker, or returns errWorktreeChanged when ref is no longer
// current. The caller adopts next only after tx commits.
func claimWorktree(ctx context.Context, tx *sql.Tx, ref worktreeRef, next string) error {
	res, err := tx.ExecContext(ctx, claimWorktreeSQL, next, ref.id, ref.root, ref.revision)
	if err != nil {
		return fmt.Errorf("wscodeindex: claim worktree: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("wscodeindex: claim worktree: %w", err)
	}
	if n != 1 {
		return fmt.Errorf("%w: %s", errWorktreeChanged, ref.root)
	}
	return nil
}

type rowQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// checkWorktree returns errWorktreeChanged unless root's row still has ref's
// id, revision and marker. Run first in a read transaction, it pins the WAL
// snapshot the rest of the transaction reads.
func checkWorktree(ctx context.Context, q rowQuerier, ref worktreeRef) error {
	var (
		id       int64
		revision string
		marker   sql.NullString
		seen     int64
	)
	err := q.QueryRowContext(ctx, readWorktreeSQL, ref.root).Scan(&id, &revision, &marker, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", errWorktreeChanged, ref.root)
	}
	if err != nil {
		return fmt.Errorf("wscodeindex: resolve worktree: %w", err)
	}
	if id != ref.id || revision != ref.revision || !marker.Valid || marker.String != ref.marker {
		return fmt.Errorf("%w: %s", errWorktreeChanged, ref.root)
	}
	return nil
}

// Write stages passed to a write hook.
const (
	writeStageBatch  = "batch"
	writeStageFinish = "finish"
)

type writeHookKey struct{}

// withWriteHook is a causal test seam: a refresh under ctx calls fn with the
// stage just before each mapping write transaction begins.
func withWriteHook(ctx context.Context, fn func(stage string)) context.Context {
	return context.WithValue(ctx, writeHookKey{}, fn)
}

func beforeWrite(ctx context.Context, stage string) {
	if fn, ok := ctx.Value(writeHookKey{}).(func(string)); ok && fn != nil {
		fn(stage)
	}
}
