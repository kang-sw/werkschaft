// Package wsrationalecache is the clone-shared SQLite commit cache behind
// rationale.query's pathless scans. It implements wsrationale.CommitSource
// (wsrationale itself stays SQLite-free) over <CloneProjectDir>/rationale-cache.db.
//
// Contract summary (ticket 261214-feat-rationale-query-bound-and-sqlite-cache,
// decisions (3928), (3931)-(3934), (3846)):
//   - Rows hold raw immutable per-commit data keyed by OID (wsrationale.Commit)
//     and are shared by every worktree of the clone. Derived rationale is never
//     stored.
//   - Completeness is per queried HEAD: every OID of `git rev-list HEAD` is
//     present. That rev-list order is the result order. A per-HEAD
//     known-complete tip table is only a fast-path hint.
//   - Missing OIDs are fetched with `git log --no-walk=sorted --stdin` (OIDs on
//     stdin, never argv) and written with INSERT OR REPLACE in chunked WAL
//     transactions.
//   - A changed shallow boundary invalidates the clone's rows.
//   - Any SQLite error, lock timeout, or newer schema makes the source report
//     a failure so the query answers through the bounded git scan.
//   - Large backfills run detached under two leases: a per-clone lease row in
//     the DB and a machine-wide lease file under wsstate.CacheRoot, so at most
//     one clone backfills on the machine at a time.
package wsrationalecache

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// DBName is the cache file under wsstate.CloneProjectDir.
	DBName = "rationale-cache.db"
	// SchemaVersion is the newest schema this binary reads and writes.
	SchemaVersion = 1
)

var (
	// ErrNewerSchema reports a database written by a newer binary.
	ErrNewerSchema = errors.New("wsrationalecache: database has a newer schema")
	// ErrClosed reports use after Manager.Close.
	ErrClosed = errors.New("wsrationalecache: closed")
	// ErrLeaseHeld reports that another owner holds a backfill lease.
	ErrLeaseHeld = errors.New("wsrationalecache: backfill lease held by another owner")
)

// Options configures a Manager. Zero values select the defaults noted.
type Options struct {
	// State resolves CloneProjectDir (the DB home) and CacheRoot (the
	// machine-wide lease file home).
	State wsstate.Options
	// Now is the clock for leases and timestamps (default time.Now).
	Now func() time.Time
	// ChunkSize is the backfill batch per WAL transaction (default 1000).
	ChunkSize int
	// DeltaLimit is the largest missing-OID count a query syncs inline within
	// its own deadline (default 1000); a larger gap reports not-served.
	DeltaLimit int
	// LeaseTTL is each backfill lease's expiry, renewed per chunk (default 2m).
	LeaseTTL time.Duration
	// IdleClose releases an idle open DB handle (default 60s).
	IdleClose time.Duration
	// MaxHandles bounds concurrently open DB handles (default 4).
	MaxHandles int
	// LazyBackfill lets a query that finds a large gap start a detached
	// backfill at once (standalone ws-mcp). The daemon leaves it false and
	// calls EnableLazyBackfill after its delayed warm-up.
	LazyBackfill bool
	// Owner is the lease owner identity (default host:pid:random).
	Owner string
	// Log receives diagnostics (default io.Discard).
	Log io.Writer
}

// Manager owns open cache handles and background backfills for one process.
type Manager struct {
	opts Options
}

// NewManager returns a Manager; it opens nothing until first use.
func NewManager(opts Options) *Manager {
	return &Manager{opts: opts}
}

// Source binds the manager to a per-call git runner (the caller's
// environment) as a wsrationale.CommitSource.
func (m *Manager) Source(runner wsgit.StdinStreamRunner) wsrationale.CommitSource {
	panic("wsrationalecache: Source not implemented")
}

// EnableLazyBackfill lets later queries that find a large gap start a
// detached backfill. The daemon calls it after its delayed warm-up.
func (m *Manager) EnableLazyBackfill() {
	panic("wsrationalecache: EnableLazyBackfill not implemented")
}

// Warm brings root's clone cache to completeness for root's HEAD in ctx,
// taking both backfill leases and committing resumable chunks. It returns nil
// at once when the cache is already complete for HEAD and ErrLeaseHeld when
// another owner is backfilling.
func (m *Manager) Warm(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error {
	panic("wsrationalecache: Warm not implemented")
}

// Close cancels background backfills, waits for them, and closes every open
// handle. Close is idempotent.
func (m *Manager) Close() error {
	panic("wsrationalecache: Close not implemented")
}
