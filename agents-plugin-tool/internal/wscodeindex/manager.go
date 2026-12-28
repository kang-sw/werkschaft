package wscodeindex

import (
	"container/list"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
)

const (
	// maxManagerClones bounds the clone stores a manager keeps open. Beyond
	// it, the least recently used idle store is closed; its file stays.
	maxManagerClones = 8
	// maxCloneSnapshots bounds the worktree snapshots remembered per clone.
	// An evicted snapshot only costs its worktree one git status.
	maxCloneSnapshots = 32
	// defaultGCInterval spaces the background sweep cycles of one clone. A
	// cycle starts only after a search of that clone, never at startup.
	defaultGCInterval = 10 * time.Minute
	// maxGCBatchesPerCycle bounds one cycle; the rest waits for the next.
	maxGCBatchesPerCycle = 64
	// maxResultNotes bounds the notes one search returns.
	maxResultNotes = 16
	// maxSearchAttempts bounds the refresh-and-query rounds of one search
	// when another writer or a sweep keeps changing its worktree mapping.
	maxSearchAttempts = 3

	searchOp = "search"
	gcOp     = "gc"
)

// ErrClosed is returned by Search once Close has begun.
var ErrClosed = errors.New("wscodeindex: code index manager is closed")

// Manager serves code index searches for any number of clones. Each clone
// store (keyed by its cleaned Options.SharedDir) has one queue: a search's
// refresh and query, and each bounded GC batch, run while holding it, so a
// clone has a single writer and a sweep never interleaves with a refresh.
// Every clone shares one parse semaphore of min(4, NumCPU) slots and one
// grammar loader. Nothing is opened, read, or started before the first
// search; a disabled search touches nothing.
//
// Capability lifetimes. The manager retains no request capability:
// Options.Env, OpenDirty, RefreshFactory, and Query.Include run only inside
// the Search call that supplied them, and Search returns only after every
// such callback has returned. Three host-supplied capabilities outlive a
// call, all bounded and joined by Close:
//   - the Options a HintWrite prepare returns: owned by the one background
//     refresh (prefetch) they start, used only by it, and dropped when it
//     returns;
//   - Options.WatchPrefetch: a detached factory retained per root only while
//     that root's subtree watcher (Windows) is armed, called outside every
//     lock once per background refresh, whose returned Options that refresh
//     owns as above;
//   - the Options a RefreshFactory returns: owned by the one detached
//     refresh a bounded Search starts with them, and dropped when it
//     returns. The factory itself is never retained.
//
// Every background refresh reads through a host OpenDirty guard and holds
// the clone queue like a search. Two kinds exist. A prefetch, started by a
// write hint or a watcher batch, only refreshes a root that already holds a
// warm snapshot, and runs at most once at a time per clone. A detached
// refresh, started by a bounded Search (Options.RefreshWait), may index a
// cold root or refresh a stale one, and runs at most once at a time per
// root: concurrent searches share it. No prefetch starts while a detached
// refresh of the clone is in flight; a hint that arrives while either kind
// runs stays pending for the next refresh. See dirty.go for the dirty
// registry, detached.go for bounded searches, and watch.go for the
// watchers.
type Manager struct {
	cfg    managerConfig
	slots  chan struct{}
	stop   context.Context
	cancel context.CancelCauseFunc
	wg     sync.WaitGroup // in-flight searches, GC cycles, and background refreshes

	mu        sync.Mutex
	closed    bool
	loader    *grammarLoader
	clones    map[string]*list.Element // *cloneState
	lru       *list.List               // most recently used first
	fallbacks map[string]uint64        // fast-path fallbacks by reason
	hintSeq   uint64                   // manager-wide hint sequence (dirtyRoot.gen)
	watchers  int                      // reserved watcher handles, <= maxManagerWatchers
	phases    RefreshPhaseStats

	closeOnce sync.Once
	closeErr  error
}

// managerConfig holds construction seams. The zero value is production.
type managerConfig struct {
	// loader replaces the lazily created grammar loader; the manager
	// closes it on Close.
	loader *grammarLoader
	// gcInterval spaces GC cycles: zero selects defaultGCInterval and a
	// negative value disables background GC.
	gcInterval time.Duration
	now        func() time.Time
	hooks      managerHooks
	// watch arms subtree watchers; nil (the zero value, and every OS but
	// Windows in production) keeps git status and the TTL for every root.
	watch watchFunc
	// newTimer starts a bounded Search's wait timer and returns its channel
	// and stop function; nil uses a real timer.
	newTimer func(d time.Duration) (<-chan time.Time, func())
}

// managerHooks are causal test seams; nil hooks are skipped. op is searchOp,
// refreshOp, prefetchOp, or gcOp.
type managerHooks struct {
	// joining runs just before a bounded Search waits for a detached refresh.
	joining func()
	// waiting runs before op blocks on a clone queue; acquired runs once op
	// holds it, and released just before op lets it go.
	waiting, acquired, released func(op string)
	// gcDone runs after a background GC cycle has released the clone.
	gcDone func(err error)
	// gitSpawn runs with the subcommand (rev-parse, status, ls-tree,
	// cat-file, worktree) just before this manager starts each git process,
	// from search, prefetch, and background GC goroutines alike, so it must
	// be safe for concurrent use.
	gitSpawn func(sub string)
	// prefetched runs after a background refresh of root ended and released
	// the clone; err is its refresh error (nil when it skipped).
	prefetched func(root string, err error)
	// detachedDone runs after a detached refresh of root ended and released
	// the clone; err is its error.
	detachedDone func(root string, err error)
}

// cloneState is one clone store. refs, gcRunning, lastGC, prefetching, the
// dirty registry, and detached are guarded by Manager.mu; db and the
// snapshots only by holding queue.
type cloneState struct {
	key         string
	queue       chan struct{}
	refs        int
	gcRunning   bool
	lastGC      time.Time
	prefetching bool
	dirty       map[string]*dirtyRoot
	detached    map[string]*detachedRefresh // in flight, by root

	db       *sql.DB
	snaps    map[string]*list.Element // root -> *snapshot
	snapsLRU *list.List
}

// NewManager returns an idle manager. Close releases it.
func NewManager() *Manager { return newManager(managerConfig{watch: defaultWatch()}) }

// NewManagerWithGrammarSource is NewManager with the Core98 pack fetched
// through client from packURL instead of the default transport and the
// release URL; a configured mirror is still tried first. client must not be
// nil. The protections are unchanged: packURL and every redirect hop must be
// HTTPS without credentials, and the embedded SHA256SUMS verify the pack and
// every extracted file. It lets a host or test pin the grammar source.
func NewManagerWithGrammarSource(client *http.Client, packURL string) *Manager {
	if client == nil {
		panic("wscodeindex: NewManagerWithGrammarSource needs a non-nil client")
	}
	sums, err := parseGrammarSums(grammarSumsFile)
	return newManager(managerConfig{loader: newGrammarLoaderWith(sums, err, client, packURL), watch: defaultWatch()})
}

func newManager(cfg managerConfig) *Manager {
	if cfg.gcInterval == 0 {
		cfg.gcInterval = defaultGCInterval
	}
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.newTimer == nil {
		cfg.newTimer = func(d time.Duration) (<-chan time.Time, func()) {
			t := time.NewTimer(d)
			return t.C, func() { t.Stop() }
		}
	}
	stop, cancel := context.WithCancelCause(context.Background())
	return &Manager{
		cfg: cfg, slots: make(chan struct{}, min(4, runtime.NumCPU())), stop: stop, cancel: cancel,
		loader: cfg.loader, clones: map[string]*list.Element{}, lru: list.New(),
	}
}

// Search refreshes the worktree snapshot at opts.Root, then returns q's
// Tier 1 and 2 definitions within it. The refresh is synchronous and bounded
// only by ctx, unless opts sets both RefreshWait and RefreshFactory: then a
// background refresh does it, and once RefreshWait expires Search answers
// partial without rows (Result.RefreshPending) while that refresh goes on; a
// background refresh that failed is reported at once as offline
// (Result.RefreshFailed) and retried in the background. Cancellation of ctx
// always returns its cause, never a partial answer. Result.Status and Notes
// carry the snapshot's degradation (grammar downloading, offline, or
// partial) and the grammar notes about this request's own LocalDir and
// MirrorURL. A disabled request returns status disabled without touching
// the store, git, or grammars.
//
// The snapshot is shared by every caller, while OpenDirty and q.Include are
// this caller's own: a dirty file an earlier refresh (a search or a
// background prefetch) skipped because its OpenDirty denied it is read again
// through opts.OpenDirty, with git status, whenever q.Include admits it (nil
// admits every path). A caller whose Include rejects it is answered without
// that refresh. An unguarded caller (nil OpenDirty) cannot recheck the path;
// it keeps the prior snapshot within the TTL and disables watcher vouching so
// the TTL eventually repairs the omission through the default os.Open.
//
// A refresh error discards the worktree's snapshot and returns the error
// without querying, so rows of a partially written mapping are never
// returned. When another process's writer or sweep changed the mapping
// under the snapshot, the snapshot is invalidated and the worktree is
// listed in full again, at most maxSearchAttempts times. Close cancels a
// running search.
func (m *Manager) Search(ctx context.Context, opts Options, q Query) (Result, error) {
	if ctx == nil {
		return Result{}, errors.New("wscodeindex: nil context")
	}
	if err := m.enter(); err != nil {
		return Result{}, err
	}
	defer m.wg.Done()
	if _, err := compileQuery(q); err != nil {
		return Result{}, err
	}
	if opts.Disabled {
		return Result{Status: snapshotDisabled, Notes: mergeNotes(mirrorNotes(configOf(opts)))}, nil
	}
	if err := validateOptions(opts); err != nil {
		return Result{}, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	stopAfter := context.AfterFunc(m.stop, func() { cancel(ErrClosed) })
	defer func() {
		stopAfter()
		cancel(nil)
	}()

	c := m.acquire(filepath.Clean(opts.SharedDir))
	defer m.release(c)
	if opts.RefreshWait > 0 && opts.RefreshFactory != nil {
		return m.searchBounded(ctx, c, opts, q)
	}
	if err := m.lock(ctx, c, searchOp); err != nil {
		return Result{}, err
	}
	res, err := m.searchLocked(ctx, c, opts, q)
	m.unlock(c, searchOp)
	if err == nil {
		m.scheduleGC(c, filepath.Clean(opts.Root))
	}
	return res, err
}

func validateOptions(opts Options) error {
	for _, p := range []struct{ name, path string }{
		{"root", opts.Root}, {"shared directory", opts.SharedDir},
	} {
		if p.path == "" || !filepath.IsAbs(p.path) {
			return fmt.Errorf("wscodeindex: %s %q is not an absolute path", p.name, p.path)
		}
	}
	for _, p := range []struct{ name, path string }{
		{"cache root", opts.CacheRoot}, {"grammar local directory", opts.LocalDir},
	} {
		if p.path != "" && !filepath.IsAbs(p.path) {
			return fmt.Errorf("wscodeindex: %s %q is not an absolute path", p.name, p.path)
		}
	}
	return nil
}

// searchLocked runs on the clone queue.
func (m *Manager) searchLocked(ctx context.Context, c *cloneState, opts Options, q Query) (Result, error) {
	if c.db == nil {
		db, err := openStore(ctx, c.key)
		if err != nil {
			return Result{}, err
		}
		c.db = db
	}
	loader := m.grammarLoader()
	root := filepath.Clean(opts.Root)
	for attempt := 1; ; attempt++ {
		// Register the root (and arm its watcher) before any git status, then
		// detach its pending hints: anything recorded later stays pending.
		e := m.prepareRoot(c, root, opts.WatchPrefetch)
		prev := c.snapshot(root)
		// A path another request's guard denied is read again through this
		// search's guard once its own Include admits it. Checked before the
		// hints are taken, so a canceled check leaves them pending.
		var recheck bool
		var err error
		if opts.OpenDirty != nil {
			recheck, err = prev.deniedAdmitted(ctx, q.Include)
			if err != nil {
				return Result{}, err
			}
		}
		t := m.takeHints(e)
		if opts.OpenDirty == nil && prev != nil && len(prev.denied) > 0 {
			t.hints.watching = false
		}
		if recheck {
			t.hints.full = true
		}
		snap, err := refreshWithHints(ctx, c.db, loader, m.slots, opts, prev, m.probe(), t.hints)
		if err != nil {
			m.dropSnapshot(c, root, t)
			if errors.Is(err, errWorktreeChanged) && attempt < maxSearchAttempts {
				continue
			}
			return Result{}, err
		}
		res, err := search(ctx, c.db, snap.ref(), snap.scoped(q))
		if errors.Is(err, errWorktreeChanged) {
			// Keep only the dirty-file fingerprints; the next round lists
			// the whole tree.
			m.putSnapshot(c, root, snap.invalidated(), t)
			if attempt < maxSearchAttempts {
				continue
			}
			return Result{}, err
		}
		m.putSnapshot(c, root, snap, t)
		if err != nil {
			return Result{}, err
		}
		return snap.annotate(ctx, res, q, loader.grammarNotes(opts))
	}
}

// probe wires a refresh to this manager's spawn hook, fallback counters, and
// phase timings.
func (m *Manager) probe() refreshProbe {
	return refreshProbe{spawn: m.cfg.hooks.gitSpawn, fallback: m.recordFallback, phases: m.recordPhases}
}

// PhaseTiming accumulates the durations of one refresh phase.
type PhaseTiming struct {
	Count uint64        `json:"count"`
	Total time.Duration `json:"total"`
	Max   time.Duration `json:"max"`
}

func (t *PhaseTiming) merge(o PhaseTiming) {
	t.Count += o.Count
	t.Total += o.Total
	t.Max = max(t.Max, o.Max)
}

// RefreshPhaseStats is where a manager's searches and refreshes spent their
// time since it was created.
//   - QueueWait: each wait for a clone queue by a search or a background
//     refresh (never GC), whether it got the queue or gave up.
//   - GitStatus, LsTree: each git status, and each listing of HEAD.
//   - Parse: each parsed blob. Parses run concurrently, so Total may exceed
//     the elapsed time.
//   - Write: each mapping write transaction.
type RefreshPhaseStats struct {
	QueueWait PhaseTiming `json:"queue_wait"`
	GitStatus PhaseTiming `json:"git_status"`
	LsTree    PhaseTiming `json:"ls_tree"`
	Parse     PhaseTiming `json:"parse"`
	Write     PhaseTiming `json:"write"`
}

// refreshPhases collects one refresh's phase timings from its own goroutine
// and its parse workers, so none of them takes Manager.mu per file.
type refreshPhases struct {
	mu    sync.Mutex
	stats RefreshPhaseStats
}

// observe adds the time since start to t, one of p.stats's phases.
func (p *refreshPhases) observe(t *PhaseTiming, start time.Time) {
	d := time.Since(start)
	p.mu.Lock()
	t.merge(PhaseTiming{Count: 1, Total: d, Max: d})
	p.mu.Unlock()
}

// flushPhases reports the refresh's phase timings to probe, once.
func (r *refresher) flushPhases(probe refreshProbe) {
	r.phases.mu.Lock()
	stats := r.phases.stats
	r.phases.mu.Unlock()
	if probe.phases != nil && stats != (RefreshPhaseStats{}) {
		probe.phases(stats)
	}
}

func (m *Manager) recordPhases(s RefreshPhaseStats) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.phases.QueueWait.merge(s.QueueWait)
	m.phases.GitStatus.merge(s.GitStatus)
	m.phases.LsTree.merge(s.LsTree)
	m.phases.Parse.merge(s.Parse)
	m.phases.Write.merge(s.Write)
}

// RefreshPhaseStats returns a copy of the phase timings. It is safe for
// concurrent use, including after Close.
func (m *Manager) RefreshPhaseStats() RefreshPhaseStats {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.phases
}

// recordFallback counts one fast-path fallback. reason is one of the static
// fallbackReasons keys (head.*); anything else is counted as fallbackOther,
// so the key set stays bounded.
func (m *Manager) recordFallback(reason string) {
	if !fallbackReasons[reason] {
		reason = fallbackOther
	}
	m.mu.Lock()
	if m.fallbacks == nil {
		m.fallbacks = map[string]uint64{}
	}
	m.fallbacks[reason]++
	n := m.fallbacks[reason]
	m.mu.Unlock()
	slog.Debug("wscodeindex: fast path fell back", "reason", reason, "count", n)
}

// FallbackCounts returns a copy of the fast-path fallback counters by
// reason. Keys come from a fixed set namespaced by path (head.* for the
// in-process HEAD resolution that fell back to git rev-parse, watch.* for a
// root that fell back from its subtree watcher to git status and the TTL);
// a reason never seen is absent. It is safe for concurrent use, including after
// Close.
func (m *Manager) FallbackCounts() map[string]uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make(map[string]uint64, len(m.fallbacks))
	for k, v := range m.fallbacks {
		out[k] = v
	}
	return out
}

// enter registers one in-flight call unless Close has begun.
func (m *Manager) enter() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return ErrClosed
	}
	m.wg.Add(1)
	return nil
}

func (m *Manager) grammarLoader() *grammarLoader {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loader == nil {
		m.loader = newGrammarLoader()
	}
	return m.loader
}

// acquire returns the clone store for key with one more reference. Only an
// in-flight call (counted in wg) acquires, so Close never races it.
func (m *Manager) acquire(key string) *cloneState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if el, ok := m.clones[key]; ok {
		m.lru.MoveToFront(el)
		c := el.Value.(*cloneState)
		c.refs++
		return c
	}
	c := &cloneState{
		key: key, queue: make(chan struct{}, 1), snaps: map[string]*list.Element{}, snapsLRU: list.New(), refs: 1,
		dirty: map[string]*dirtyRoot{}, detached: map[string]*detachedRefresh{},
	}
	m.clones[key] = m.lru.PushFront(c)
	return c
}

// release drops a reference and closes the least recently used idle stores
// beyond maxManagerClones, with their watchers. A busy store is never
// closed; it is reconsidered at its own release.
func (m *Manager) release(c *cloneState) {
	m.mu.Lock()
	c.refs--
	var evicted []*cloneState
	var dead []wsdirwatch.Subtree
	for el := m.lru.Back(); el != nil && m.lru.Len() > maxManagerClones; {
		prev := el.Prev()
		if old := el.Value.(*cloneState); old.refs == 0 {
			m.lru.Remove(el)
			delete(m.clones, old.key)
			evicted = append(evicted, old)
			dead = append(dead, m.detachAllLocked(old)...)
		}
		el = prev
	}
	m.mu.Unlock()
	m.closeWatchers(dead)
	for _, old := range evicted {
		_ = old.closeStore()
	}
}

func (m *Manager) lock(ctx context.Context, c *cloneState, op string) error {
	_, err := m.lockBounded(ctx, c, op, nil)
	return err
}

// lockBounded waits for c's queue until ctx ends (its cause is returned) or
// expiry fires (acquired is false). A free queue wins over an expired wait.
// A nil expiry never fires.
func (m *Manager) lockBounded(ctx context.Context, c *cloneState, op string, expiry <-chan time.Time) (acquired bool, err error) {
	if h := m.cfg.hooks.waiting; h != nil {
		h(op)
	}
	start := time.Now()
	select {
	case c.queue <- struct{}{}:
		acquired = true
	default:
		select {
		case c.queue <- struct{}{}:
			acquired = true
		case <-ctx.Done():
			err = context.Cause(ctx)
		case <-expiry:
		}
	}
	if op != gcOp {
		d := time.Since(start)
		m.recordPhases(RefreshPhaseStats{QueueWait: PhaseTiming{Count: 1, Total: d, Max: d}})
	}
	if h := m.cfg.hooks.acquired; h != nil && acquired {
		h(op)
	}
	return acquired, err
}

func (m *Manager) unlock(c *cloneState, op string) {
	if h := m.cfg.hooks.released; h != nil {
		h(op)
	}
	<-c.queue
}

// closeStore runs with no reference left, so no queue holder exists.
func (c *cloneState) closeStore() error {
	c.snaps, c.snapsLRU = map[string]*list.Element{}, list.New()
	if c.db == nil {
		return nil
	}
	db := c.db
	c.db = nil
	return db.Close()
}

func (c *cloneState) snapshot(root string) *snapshot {
	if el, ok := c.snaps[root]; ok {
		return el.Value.(*snapshot)
	}
	return nil
}

// putSnapshot stores s for root and returns the roots whose snapshots the
// maxCloneSnapshots bound evicted; Manager.putSnapshot closes their
// watchers.
func (c *cloneState) putSnapshot(root string, s *snapshot) []string {
	if el, ok := c.snaps[root]; ok {
		el.Value = s
		c.snapsLRU.MoveToFront(el)
		return nil
	}
	c.snaps[root] = c.snapsLRU.PushFront(s)
	var evicted []string
	for c.snapsLRU.Len() > maxCloneSnapshots {
		old := c.snapsLRU.Remove(c.snapsLRU.Back()).(*snapshot)
		delete(c.snaps, old.root)
		evicted = append(evicted, old.root)
	}
	return evicted
}

func (c *cloneState) dropSnapshot(root string) {
	if el, ok := c.snaps[root]; ok {
		c.snapsLRU.Remove(el)
		delete(c.snaps, root)
	}
}

// scheduleGC starts one background cycle for c when none runs and the last
// one ended at least gcInterval ago. root is the worktree that was just
// searched; the cycle lists the clone's live worktrees from it.
func (m *Manager) scheduleGC(c *cloneState, root string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.cfg.gcInterval < 0 || c.gcRunning {
		return
	}
	if !c.lastGC.IsZero() && m.cfg.now().Sub(c.lastGC) < m.cfg.gcInterval {
		return
	}
	c.gcRunning = true
	c.refs++
	if el, ok := m.clones[c.key]; ok && el.Value == c {
		m.lru.MoveToFront(el)
	}
	m.wg.Add(1) // the scheduling search is still counted, so wg is not zero
	go func() {
		defer m.wg.Done()
		err := m.collect(m.stop, c, root)
		m.mu.Lock()
		c.gcRunning = false
		c.lastGC = m.cfg.now()
		m.mu.Unlock()
		m.release(c)
		if h := m.cfg.hooks.gcDone; h != nil {
			h(err)
		}
	}()
}

// collect runs bounded GC batches on c's queue until the sweep reports no
// more work, maxGCBatchesPerCycle is reached, or ctx ends. Each batch holds
// the queue for its own duration only, so searches interleave between
// batches. The worktree list is read inside each batch's hold, so a root
// this manager registers is never judged against an older list.
func (m *Manager) collect(ctx context.Context, c *cloneState, root string) error {
	for i := 0; i < maxGCBatchesPerCycle; i++ {
		if err := m.lock(ctx, c, gcOp); err != nil {
			return err
		}
		more, err := m.collectBatch(ctx, c, root)
		m.unlock(c, gcOp)
		if err != nil || !more {
			return err
		}
	}
	return nil
}

func (m *Manager) collectBatch(ctx context.Context, c *cloneState, root string) (bool, error) {
	if c.db == nil {
		return false, nil
	}
	live, err := liveWorktreesWith(ctx, root, m.cfg.hooks.gitSpawn)
	if err != nil {
		if cause := context.Cause(ctx); cause != nil {
			return false, cause
		}
		live = nil // unknown: skip root pruning, still sweep blobs
	}
	roots, err := registeredLiveRoots(ctx, c.db, live)
	if err != nil {
		return false, err
	}
	return sweepBatch(ctx, c.db, roots, gcLimits{rows: gcBatchRows, blobs: gcBatchBlobs})
}

// registeredLiveRoots maps git's live worktree list onto the worktrees.root
// keys, which keep each requester's own spelling (a symlinked path, or
// macOS's /var for /private/var). A registered root is live when it is the
// same directory as a listed worktree. An empty live list yields nil, which
// makes the sweep skip root pruning instead of pruning every worktree.
func registeredLiveRoots(ctx context.Context, db *sql.DB, live []string) ([]string, error) {
	var liveInfo []os.FileInfo
	for _, p := range live {
		if fi, err := os.Stat(p); err == nil {
			liveInfo = append(liveInfo, fi)
		}
	}
	if len(liveInfo) == 0 {
		return nil, nil
	}
	rows, err := db.QueryContext(ctx, `SELECT root FROM worktrees`)
	if err != nil {
		return nil, fmt.Errorf("wscodeindex: gc worktrees: %w", err)
	}
	var registered []string
	for rows.Next() {
		var root string
		if err := rows.Scan(&root); err != nil {
			rows.Close()
			return nil, fmt.Errorf("wscodeindex: gc worktrees: %w", err)
		}
		registered = append(registered, root)
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		return nil, fmt.Errorf("wscodeindex: gc worktrees: %w", err)
	}
	var out []string
	for _, root := range registered {
		fi, err := os.Stat(root)
		if err != nil {
			continue
		}
		for _, li := range liveInfo {
			if os.SameFile(fi, li) {
				out = append(out, root)
				break
			}
		}
	}
	return out, nil
}

// mergeNotes joins note groups in order without duplicates, bounded by
// maxResultNotes. Lower-bound notes (LowerBoundNote) lead, so the bound
// never drops them however many grammar or snapshot notes there are.
func mergeNotes(groups ...[]string) []string {
	var out []string
	seen := map[string]bool{}
	for _, lead := range []bool{true, false} {
		for _, g := range groups {
			for _, n := range g {
				if n != "" && !seen[n] && LowerBoundNote(n) == lead {
					seen[n] = true
					out = append(out, n)
				}
			}
		}
	}
	if len(out) > maxResultNotes {
		out = append(out[:maxResultNotes-1], fmt.Sprintf("%d more notes omitted", len(out)-maxResultNotes+1))
	}
	return out
}

// Close cancels running searches, background refreshes, and GC, waits for
// them (and so for every host callback and Options they own) to return,
// closes every watcher (joining its callbacks), then closes the clone stores
// and the grammar loader. Later calls return the first result.
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.mu.Lock()
		m.closed = true
		m.mu.Unlock()
		m.cancel(ErrClosed)
		m.wg.Wait()
		m.mu.Lock()
		var clones []*cloneState
		var dead []wsdirwatch.Subtree
		for el := m.lru.Front(); el != nil; el = el.Next() {
			c := el.Value.(*cloneState)
			clones = append(clones, c)
			dead = append(dead, m.detachAllLocked(c)...)
		}
		m.clones, m.lru = map[string]*list.Element{}, list.New()
		loader := m.loader
		m.mu.Unlock()
		m.closeWatchers(dead)
		var errs []error
		for _, c := range clones {
			errs = append(errs, c.closeStore())
		}
		if loader != nil {
			loader.close()
		}
		m.closeErr = errors.Join(errs...)
	})
	return m.closeErr
}
