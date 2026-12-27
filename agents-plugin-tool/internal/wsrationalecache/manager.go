// Package wsrationalecache is the clone-shared SQLite commit cache behind
// rationale.query's pathless and literal-prefix scans. It implements wsrationale.CommitSource
// (wsrationale itself stays SQLite-free) over <CloneProjectDir>/rationale-cache-v3.db.
//
// Contract summary (ticket 261214-feat-rationale-query-bound-and-sqlite-cache,
// decisions (3928), (3931)-(3934), (3846)):
//   - Rows hold raw immutable per-commit data keyed by OID (wsrationale.Commit)
//     and are shared by every worktree of the clone. Derived rationale is never
//     stored.
//   - Completeness is per queried HEAD, up to MaxHistoryCommits newest commits:
//     every OID of `git rev-list --max-count=<MaxHistoryCommits+1> HEAD` (or
//     full history when within MaxHistoryCommits) is present, and that
//     rev-list order is the source order. For literal prefixes the caller
//     selects and orders OIDs separately. A per-HEAD known-complete tip table
//     is only an uncapped fast-path hint; capped windows never read or write
//     it, and background trims clear it.
//   - Missing OIDs are fetched with `git log --no-walk=sorted --stdin` (OIDs on
//     stdin, never argv) and written with INSERT OR IGNORE in chunked WAL
//     transactions. Insert batches share admission until reset closes it.
//     Foreground batches then yield to Git while admitted batches drain.
//   - A changed shallow boundary invalidates the clone's rows.
//   - Any SQLite error, lock timeout, or newer schema makes the source report
//     a failure so the query answers through the bounded git scan.
//   - Large backfills run detached under two leases: a per-clone lease row in
//     the DB and a machine-wide lease file under wsstate.CacheRoot, so at most
//     one clone backfills on the machine at a time.
package wsrationalecache

import (
	"container/list"
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsrationale"
	"github.com/kang-sw/devenv/internal/wsstate"
)

const (
	// DBName isolates this cache from legacy writers that can publish a
	// complete tip after another writer trims the corresponding rows, and
	// from v2 writers that know nothing of the parent_count column: each
	// generation keeps its own file at SchemaVersion 1.
	DBName = "rationale-cache-v3.db"
	// SchemaVersion is the newest schema this binary reads and writes.
	SchemaVersion = 1
)

var (
	// ErrRepoTooLarge reports a clone that exceeded the live byte limit
	// after background reclamation and a bounded rebuild.
	ErrRepoTooLarge = errors.New("wsrationalecache: repository cache exceeds size limit")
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
	// MaxHistoryCommits limits each HEAD to its newest commits (default 50,000).
	MaxHistoryCommits int
	// MaxDBBytes limits live database pages and loaded payloads (default 256 MiB).
	MaxDBBytes int64
	// TrimBatch is the stale-row threshold and deletion batch size
	// (default one tenth of MaxHistoryCommits, at least one).
	TrimBatch int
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
// least-recently-used idle eviction. It also retains bounded per-clone
// open failures, size limits and refusal checks, plus per-worktree protected
// counts and pending trims. It retains no commit rows in memory.
type Manager struct {
	opts Options

	// open opens a store; tests wrap it to count opens.
	open func(context.Context, string) (*store, error)
	// lazy gates onIncomplete (Options.LazyBackfill or EnableLazyBackfill).
	lazy atomic.Bool
	// bgCtx bounds every backfill; Close cancels it, then waits on bgWG.
	bgCtx    context.Context
	bgCancel context.CancelFunc
	bgWG     sync.WaitGroup
	// holds counts every handle reference (acquire to release) and every
	// closeIdle close in flight. Each Add happens under mu while !closed, so
	// Close (which sets closed under mu first) can wait for it to drain and
	// never closes a store whose *sql.Conn is still checked out.
	holds sync.WaitGroup

	mu      sync.Mutex
	closed  bool
	handles map[string]*handle
	useSeq  uint64
	// backfilling is the single backfill slot (lazy or Warm).
	backfilling bool
	// failed is the bounded negative cache of permanent open failures.
	failed map[string]openFailure
	// oversizedMemos records clones that exceeded MaxDBBytes after
	// reclamation and rebuild, bounded by maxNegativeEntries (FIFO).
	oversizedMemos fifoMap[string, struct{}]
	// checkedRefusals suppresses only repeated lazy checks after a decoded
	// payload refusal. A query always retries the actual load.
	checkedRefusals fifoMap[refusalKey, struct{}]
	// Pending trims survive dropped lazy triggers. Only active targets
	// occupy FIFO slots, and each positive probe advances staleSeq.
	pendingStale map[staleKey]pendingTrim
	staleFIFO    list.List
	staleSeq     uint64
	// resetDirs records clones already reset once during this Manager's
	// lifetime so the MaxDBBytes valve does not ping-pong across worktrees.
	resetDirs fifoMap[string, struct{}]
	// protectedCounts caches the trailing protected row count per
	// (cloneDir, normalized worktree root) after background trims.
	protectedCounts fifoMap[protectedKey, int]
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
	if opts.MaxHistoryCommits <= 0 {
		opts.MaxHistoryCommits = 50_000
	}
	if opts.MaxDBBytes <= 0 {
		opts.MaxDBBytes = 256 << 20
	}
	if opts.TrimBatch <= 0 {
		opts.TrimBatch = max(opts.MaxHistoryCommits/10, 1)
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
	if opts.Owner == "" {
		opts.Owner = defaultOwner()
	}
	m := &Manager{
		opts:            opts,
		open:            openStore,
		handles:         map[string]*handle{},
		failed:          map[string]openFailure{},
		oversizedMemos:  newFIFOMap[string, struct{}](maxNegativeEntries),
		checkedRefusals: newFIFOMap[refusalKey, struct{}](maxNegativeEntries),
		pendingStale:    make(map[staleKey]pendingTrim),
		resetDirs:       newFIFOMap[string, struct{}](maxNegativeEntries),
		protectedCounts: newFIFOMap[protectedKey, int](maxNegativeEntries),
	}
	m.lazy.Store(opts.LazyBackfill)
	m.bgCtx, m.bgCancel = context.WithCancel(context.Background())
	return m
}

// Source binds the manager to a per-call git runner (the caller's
// environment) as a wsrationale.CommitSource. A nil runner uses real git.
func (m *Manager) Source(runner wsgit.StdinStreamRunner) wsrationale.CommitSource {
	if runner == nil {
		runner = wsgit.ExecRunner{}
	}
	return source{m: m, runner: runner}
}

// Close marks the Manager closed (later triggers are no-ops and calls return
// ErrClosed), cancels running backfills and waits for them, waits for every
// foreground handle hold (an in-flight query, bounded by its own context) and
// idle close to finish, then closes every open handle. A backfill still
// holding a handle finishes with it (including its lease release) before the
// handle closes. Close holds no lock while waiting. Close is idempotent.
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
	m.bgCancel()
	m.bgWG.Wait()
	m.holds.Wait()
	var errs []error
	for _, h := range hs {
		<-h.ready // an in-flight open is bounded by busy_timeout and its ctx
		if h.st != nil {
			errs = append(errs, h.st.close())
		}
	}
	return errors.Join(errs...)
}

type source struct {
	m      *Manager
	runner wsgit.StdinStreamRunner
}

func (s source) Commits(ctx context.Context, root string, q wsrationale.CommitQuery) (wsrationale.CommitSet, bool, error) {
	return s.m.commits(ctx, s.runner, root, q)
}

// CommitsByOIDs serves literal-pathspec queries: the commits of the
// Git-selected oids, in that order, or ok=false when any of them cannot be
// served. It implements wsrationale's optional OID source extension.
func (s source) CommitsByOIDs(ctx context.Context, root string, oids []string) ([]wsrationale.Commit, bool, error) {
	return s.m.commitsByOIDs(ctx, s.runner, root, oids)
}
