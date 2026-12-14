package wsrationalecache

import (
	"context"
	"errors"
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
