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
	"fmt"
	"io"
	"sync"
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

const (
	defaultChunkSize  = 1000
	defaultDeltaLimit = 1000
	defaultLeaseTTL   = 2 * time.Minute
	defaultIdleClose  = 60 * time.Second
	defaultMaxHandles = 4
)

// Manager owns open cache handles and background backfills for one process.
// Handles form a bounded pool keyed by clone project directory: reused while
// active, closed after IdleClose without use, and capped at MaxHandles with
// least-recently-used idle eviction. Nothing else (no commit rows) is retained
// across calls.
type Manager struct {
	opts Options

	mu      sync.Mutex
	closed  bool
	handles map[string]*handle
	useSeq  uint64
}

// NewManager returns a Manager; it opens nothing until first use.
func NewManager(opts Options) *Manager {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.ChunkSize <= 0 {
		opts.ChunkSize = defaultChunkSize
	}
	if opts.DeltaLimit <= 0 {
		opts.DeltaLimit = defaultDeltaLimit
	}
	if opts.LeaseTTL <= 0 {
		opts.LeaseTTL = defaultLeaseTTL
	}
	if opts.IdleClose <= 0 {
		opts.IdleClose = defaultIdleClose
	}
	if opts.MaxHandles <= 0 {
		opts.MaxHandles = defaultMaxHandles
	}
	if opts.Log == nil {
		opts.Log = io.Discard
	}
	return &Manager{opts: opts, handles: map[string]*handle{}}
}

// Source binds the manager to a per-call git runner (the caller's
// environment) as a wsrationale.CommitSource. A nil runner uses real git.
func (m *Manager) Source(runner wsgit.StdinStreamRunner) wsrationale.CommitSource {
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	return source{m: m, runner: runner}
}

// EnableLazyBackfill lets later queries that find a large gap start a
// detached backfill. The daemon calls it after its delayed warm-up.
//
// Minimal stub: lazy backfill is not implemented yet, so this is a no-op.
func (m *Manager) EnableLazyBackfill() {}

// Warm brings root's clone cache to completeness for root's HEAD in ctx,
// taking both backfill leases and committing resumable chunks. It returns nil
// at once when the cache is already complete for HEAD and ErrLeaseHeld when
// another owner is backfilling.
//
// Minimal stub: it runs the full sync inline (ignoring DeltaLimit, chunked
// commits) WITHOUT taking either lease; the lease-guarded backfill replaces it.
func (m *Manager) Warm(ctx context.Context, runner wsgit.StdinStreamRunner, root string) error {
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	st, release, err := m.syncHead(ctx, runner, root, -1)
	if err != nil {
		return err
	}
	defer release()
	if st.complete {
		return nil
	}
	missing, err := st.store.missing(ctx, st.order)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return fmt.Errorf("wsrationalecache: %d commits still missing after sync", len(missing))
	}
	return st.store.recordTip(ctx, st.head, st.fp, len(st.order), m.opts.Now())
}

// Close cancels background backfills, waits for them, and closes every open
// handle. Close is idempotent; later calls return ErrClosed.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	hs := make([]*handle, 0, len(m.handles))
	for _, h := range m.handles {
		h.stopIdle()
		hs = append(hs, h)
	}
	m.handles = nil
	m.mu.Unlock()
	var errs []error
	for _, h := range hs {
		<-h.ready // an in-flight open is bounded by busy_timeout and its ctx
		if h.st != nil {
			errs = append(errs, h.st.close())
		}
	}
	return errors.Join(errs...)
}

// onIncomplete runs when a query finds more than DeltaLimit missing commits
// and answers through the bounded git scan instead. It must never block the
// query. No-op until the lease-guarded lazy backfill lands.
func (m *Manager) onIncomplete(root string, runner wsgit.StdinStreamRunner) {}

type source struct {
	m      *Manager
	runner wsgit.StdinStreamRunner
}

func (s source) Commits(ctx context.Context, root string, q wsrationale.CommitQuery) ([]wsrationale.Commit, bool, error) {
	return s.m.commits(ctx, s.runner, root, q)
}
