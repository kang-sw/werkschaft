package wsrationalecache

import (
	"context"
	"errors"
	"time"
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
	m.mu.Unlock()
	if victim != nil {
		_ = victim.close()
	}

	st, err := openStore(ctx, dir)
	m.mu.Lock()
	h.st, h.err = st, err
	if err != nil {
		h.refs--
		if m.handles[dir] == h {
			delete(m.handles, dir)
		}
	}
	m.mu.Unlock()
	close(h.ready)
	if err != nil {
		return nil, err
	}
	return h, nil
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
	m.mu.Unlock()
	_ = h.st.close()
}

// openHandles reports how many handles the pool holds (tests).
func (m *Manager) openHandles() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.handles)
}
