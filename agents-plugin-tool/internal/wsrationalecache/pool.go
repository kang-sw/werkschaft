package wsrationalecache

import (
	"container/list"
	"context"
	"errors"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// errPoolFull reports that MaxHandles handles are all in use; the query falls
// back to the git scan rather than waiting or exceeding the bound.
var errPoolFull = errors.New("wsrationalecache: every cache handle is in use")

// handle is one pooled store for a clone project directory. ready closes once
// the open attempt finished (st or err set). refs counts active users; an idle
// handle (refs == 0) arms timer to close after Options.IdleClose, and gen
// invalidates a timer that fired after the handle was reused.
type handle struct {
	dir     string
	ready   chan struct{}
	st      *store
	err     error
	refs    int
	lastUse uint64
	timer   *time.Timer
	gen     uint64
	// Manager.mu protects admission while callers pin this handle.
	// A non-nil resetDrain bars new batches even after the last insert
	// closes it, until reset finishes publishing its memo.
	activeInserts int
	resetDrain    chan struct{}
}

var errResetBusy = errors.New("wsrationalecache: reset in progress")

// withInsertGate admits one batch without waiting for reset. Concurrent
// batches share admission and contend for the store's writer gate
// after releasing Manager.mu.
func (m *Manager) withInsertGate(ctx context.Context, h *handle, insert func() error) error {
	m.mu.Lock()
	if h.resetDrain != nil {
		m.mu.Unlock()
		return errResetBusy
	}
	h.activeInserts++
	_, oversized := m.oversizedMemos.get(h.dir)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		h.activeInserts--
		if h.activeInserts == 0 && h.resetDrain != nil {
			close(h.resetDrain)
		}
		m.mu.Unlock()
	}()

	if err := ctx.Err(); err != nil {
		return err
	}
	if oversized {
		return ErrRepoTooLarge
	}
	return insert()
}

// withResetGate runs only in the Manager's single backfill slot. Stop
// admission before waiting for prior batches, then renew leases, reset
// and publish the memo without holding Manager.mu across waits or I/O.
func (m *Manager) withResetGate(ctx context.Context, h *handle, reset func() error) error {
	m.mu.Lock()
	drained := make(chan struct{})
	h.resetDrain = drained
	if h.activeInserts == 0 {
		close(drained)
	}
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		h.resetDrain = nil
		m.mu.Unlock()
	}()

	select {
	case <-drained:
	case <-ctx.Done():
		return ctx.Err()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if m.oversized(h.dir) {
		return ErrRepoTooLarge
	}
	return reset()
}

// stopIdle disarms the idle timer; the caller holds Manager.mu.
func (h *handle) stopIdle() {
	if h.timer != nil {
		h.timer.Stop()
		h.timer = nil
	}
	h.gen++
}

// acquire returns dir's open handle, opening it outside the pool lock when
// absent. At MaxHandles it evicts the least-recently-used idle handle; with
// none idle it returns errPoolFull. Every successful acquire pairs with release.
func (m *Manager) acquire(ctx context.Context, dir string) (*handle, error) {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil, ErrClosed
	}
	if h := m.handles[dir]; h != nil {
		h.refs++
		m.holds.Add(1)
		h.stopIdle()
		m.mu.Unlock()
		select {
		case <-h.ready:
		case <-ctx.Done():
			m.release(h)
			return nil, ctx.Err()
		}
		if h.err != nil {
			m.release(h)
			return nil, h.err
		}
		return h, nil
	}
	if err := m.failedLocked(dir); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	var victim *store
	if len(m.handles) >= m.opts.MaxHandles {
		v := m.lruIdleLocked()
		if v == nil {
			m.mu.Unlock()
			return nil, errPoolFull
		}
		delete(m.handles, v.dir)
		v.stopIdle()
		victim = v.st
	}
	h := &handle{dir: dir, ready: make(chan struct{}), refs: 1}
	m.handles[dir] = h
	// The hold also covers closing the evicted victim below.
	m.holds.Add(1)
	m.mu.Unlock()
	if victim != nil {
		_ = victim.close()
	}

	st, err := m.open(ctx, dir)
	m.mu.Lock()
	h.st, h.err = st, err
	if err != nil {
		h.refs--
		if m.handles[dir] == h {
			delete(m.handles, dir)
		}
		if isPermanentOpenErr(err) && !m.closed {
			m.rememberFailureLocked(dir, err)
		}
	}
	m.mu.Unlock()
	close(h.ready)
	if err != nil {
		m.holds.Done()
		return nil, err
	}
	return h, nil
}

// openFailure is one negative-cache entry: a permanent open error for a
// clone directory, served until until.
type openFailure struct {
	err   error
	until time.Time
}

const (
	// negativeCacheTTL is how long a corrupt or newer-schema database is
	// not reopened; queries fall back to git meanwhile.
	negativeCacheTTL = 10 * time.Minute
	// maxNegativeEntries bounds the negative cache (it is keyed by the clone
	// directories this process touched).
	maxNegativeEntries = 64
)

// isPermanentOpenErr reports open failures that retrying soon cannot fix: a
// newer schema or a corrupt / non-database file. Busy, locked, and context
// errors are transient and never cached.
func isPermanentOpenErr(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || isBusy(err) {
		return false
	}
	if errors.Is(err, ErrNewerSchema) {
		return true
	}
	var se *sqlite.Error
	if errors.As(err, &se) {
		primary := se.Code() & 0xff
		return primary == sqlite3.SQLITE_CORRUPT || primary == sqlite3.SQLITE_NOTADB
	}
	return false
}

// failedLocked returns dir's cached permanent open error while it is fresh,
// dropping it once expired. The caller holds Manager.mu.
func (m *Manager) failedLocked(dir string) error {
	f, ok := m.failed[dir]
	if !ok {
		return nil
	}
	if m.opts.Now().Before(f.until) {
		return f.err
	}
	delete(m.failed, dir)
	return nil
}

// rememberFailureLocked records a permanent open error. At the cap it evicts
// expired entries, then the entry expiring soonest; the scan is bounded by
// maxNegativeEntries. The caller holds Manager.mu.
func (m *Manager) rememberFailureLocked(dir string, err error) {
	now := m.opts.Now()
	if _, ok := m.failed[dir]; !ok && len(m.failed) >= maxNegativeEntries {
		oldest := ""
		for d, f := range m.failed {
			if !now.Before(f.until) {
				delete(m.failed, d)
				continue
			}
			if oldest == "" || f.until.Before(m.failed[oldest].until) {
				oldest = d
			}
		}
		if len(m.failed) >= maxNegativeEntries && oldest != "" {
			delete(m.failed, oldest)
		}
	}
	m.failed[dir] = openFailure{err: err, until: now.Add(negativeCacheTTL)}
}

// lruIdleLocked returns the least-recently-used idle open handle, or nil. The
// scan is bounded by MaxHandles.
func (m *Manager) lruIdleLocked() *handle {
	var best *handle
	for _, h := range m.handles {
		if h.refs != 0 || h.st == nil {
			continue
		}
		if best == nil || h.lastUse < best.lastUse {
			best = h
		}
	}
	return best
}

// release drops one reference and arms the idle close when it was the last.
func (m *Manager) release(h *handle) {
	defer m.holds.Done() // runs after the unlock below
	m.mu.Lock()
	defer m.mu.Unlock()
	h.refs--
	m.useSeq++
	h.lastUse = m.useSeq
	if h.refs > 0 || m.closed || m.handles[h.dir] != h {
		return
	}
	h.gen++
	gen := h.gen
	h.timer = time.AfterFunc(m.opts.IdleClose, func() { m.closeIdle(h, gen) })
}

func (m *Manager) closeIdle(h *handle, gen uint64) {
	m.mu.Lock()
	if m.closed || m.handles[h.dir] != h || h.refs > 0 || h.gen != gen {
		m.mu.Unlock()
		return
	}
	delete(m.handles, h.dir)
	h.timer = nil
	m.holds.Add(1) // Close no longer sees h; it waits for this close instead
	m.mu.Unlock()
	defer m.holds.Done()
	_ = h.st.close()
}

// openHandles reports how many handles the pool holds (tests).
func (m *Manager) openHandles() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.handles)
}

// Since is the stable query scope. SinceUnix includes the current time of
// day and is only used to select rows for each individual read.
type refusalKey struct {
	dir, head, since  string
	maxHistoryCommits int
	maxDBBytes        int64
}

func (m *Manager) refusalKey(dir, head, since string) refusalKey {
	return refusalKey{
		dir: dir, head: head, since: since,
		maxHistoryCommits: m.opts.MaxHistoryCommits,
		maxDBBytes:        m.opts.MaxDBBytes,
	}
}

// A trim covers one capped worktree window across all query dates.
type staleKey struct {
	dir, root, head, fp, boundary string
}

func newStaleKey(dir, root, head, fp, boundary string) staleKey {
	return staleKey{dir: dir, root: normalizeWorktreeRoot(root), head: head, fp: fp, boundary: boundary}
}

type pendingTrim struct {
	generation uint64
	slot       *list.Element
}

func (m *Manager) markStale(key staleKey) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, exists := m.pendingStale[key]
	if !exists {
		if len(m.pendingStale) >= maxNegativeEntries {
			oldest := m.staleFIFO.Remove(m.staleFIFO.Front()).(staleKey)
			delete(m.pendingStale, oldest)
			// The evicted target may have checked refusals for many dates.
			// Invalidate only that window in one bounded FIFO pass.
			m.checkedRefusals.removeIf(func(k refusalKey) bool {
				return k.dir == oldest.dir && k.head == oldest.head
			})
		}
		p.slot = m.staleFIFO.PushBack(key)
	}
	// A fill may still hold a snapshot from before eviction and reentry.
	m.staleSeq++
	p.generation = m.staleSeq
	m.pendingStale[key] = p
}

func (m *Manager) staleGeneration(key staleKey) uint64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.pendingStale[key].generation
}

func (m *Manager) clearStale(key staleKey, generation uint64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if p, ok := m.pendingStale[key]; ok && !m.closed && p.generation == generation {
		m.staleFIFO.Remove(p.slot)
		delete(m.pendingStale, key)
	}
}

type protectedKey struct {
	dir  string
	root string
}

// fifoMap is a bounded map with constant-time FIFO eviction at cap.
type fifoMap[K comparable, V any] struct {
	cap     int
	entries map[K]V
	ring    []K
	head    int
}

func newFIFOMap[K comparable, V any](cap int) fifoMap[K, V] {
	if cap <= 0 {
		cap = maxNegativeEntries
	}
	return fifoMap[K, V]{
		cap:     cap,
		entries: make(map[K]V),
		ring:    make([]K, 0, cap),
	}
}

func (f *fifoMap[K, V]) get(k K) (V, bool) {
	if f.entries == nil {
		var zero V
		return zero, false
	}
	v, ok := f.entries[k]
	return v, ok
}

func (f *fifoMap[K, V]) set(k K, v V) {
	limit := f.cap
	if limit <= 0 {
		limit = maxNegativeEntries
	}
	if f.entries == nil {
		f.entries = make(map[K]V)
		f.ring = make([]K, 0, limit)
	}
	if _, ok := f.entries[k]; ok {
		f.entries[k] = v
		return
	}
	if len(f.entries) >= limit {
		oldest := f.ring[f.head]
		delete(f.entries, oldest)
		f.ring[f.head] = k
		f.head = (f.head + 1) % limit
	} else {
		f.ring = append(f.ring, k)
	}
	f.entries[k] = v
}

// removeIf compacts both representations in FIFO order in one bounded pass.
func (f *fifoMap[K, V]) removeIf(match func(K) bool) {
	// A full ring may wrap. Rotate its oldest entry to index zero before
	// filtering so subsequent appends and evictions preserve logical order.
	if f.head != 0 {
		slices.Reverse(f.ring[:f.head])
		slices.Reverse(f.ring[f.head:])
		slices.Reverse(f.ring)
	}
	f.head = 0
	n := 0
	for _, k := range f.ring {
		if match(k) {
			delete(f.entries, k)
		} else {
			f.ring[n] = k
			n++
		}
	}
	clear(f.ring[n:])
	f.ring = f.ring[:n]
}

func normalizeWorktreeRoot(root string) string {
	if root == "" {
		return ""
	}
	if abs, err := filepath.Abs(root); err == nil {
		root = abs
	} else {
		root = filepath.Clean(root)
	}
	if runtime.GOOS == "windows" {
		root = strings.ToLower(root)
	}
	return root
}

// oversized reports whether dir is memoized as exceeding MaxDBBytes.
func (m *Manager) oversized(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.oversizedMemos.get(dir)
	return ok
}

// markOversized records dir in the bounded FIFO oversized memo.
func (m *Manager) markOversized(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.oversizedMemos.set(dir, struct{}{})
}

// wasReset reports whether this Manager already reset dir's clone cache.
func (m *Manager) wasReset(dir string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.resetDirs.get(dir)
	return ok
}

// markReset records that this Manager has reset dir's clone cache.
func (m *Manager) markReset(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.resetDirs.set(dir, struct{}{})
}

// protectedCount returns the cached trailing protected row count for
// (dir, normalized root), or 0 when unknown.
func (m *Manager) protectedCount(dir, root string) int {
	key := protectedKey{dir: dir, root: normalizeWorktreeRoot(root)}
	m.mu.Lock()
	defer m.mu.Unlock()
	n, _ := m.protectedCounts.get(key)
	return n
}

// setProtectedCount records the trailing protected row count for
// (dir, normalized root) in the bounded FIFO map.
func (m *Manager) setProtectedCount(dir, root string, n int) {
	if n < 0 {
		n = 0
	}
	key := protectedKey{dir: dir, root: normalizeWorktreeRoot(root)}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.protectedCounts.set(key, n)
}
