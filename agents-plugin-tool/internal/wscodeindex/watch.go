package wscodeindex

import (
	"errors"
	"path"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
)

// Subtree watchers (Windows). A root whose clone refreshes it gets one
// wsdirwatch.WatchSubtree handle, armed on the clone queue before the git
// status whose snapshot it vouches for, and at most maxManagerWatchers
// handles are reserved per manager, counting handles being opened and ones
// being closed. Every delivered batch is recorded as hints for the root
// (see watchHint), and a refresh drains completed notifications, without
// blocking on future ones, before it takes them. While the watcher stays
// healthy, the root's snapshot answers past snapshotTTL with no git status.
// Watcher batches on a warm root start background refreshes, of which at
// most one runs git status between foreground refreshes of the root (see
// prefetchLocked); the rest re-read tracked paths in process or stay
// pending for the next search.
// An overflow or failure marks the root full and unhealthy: its next
// refresh closes the dead watcher, arms a new one, and runs git status.
// Roots without a watcher (other OSes, unsupported paths, the cap) keep git
// status and the TTL; each such fallback is counted by reason.
//
// Lock order: Manager.mu is never held while a watcher is armed, drained,
// or closed, because Drain and Close join the callbacks and the callbacks
// take Manager.mu. A watcher is closed only by a clone queue holder, the
// last reference of an evicted clone, or Close, and is always detached
// from its record under Manager.mu first, so a late callback sees the
// record detached (or a newer armSeq) and does nothing.

// maxManagerWatchers caps the subtree watcher handles one manager holds.
const maxManagerWatchers = 32

// watchFunc arms a subtree watcher; wsdirwatch.WatchSubtree in production.
type watchFunc func(root string, changed func([]string), failed func(error)) (wsdirwatch.Subtree, error)

// defaultWatch is the production watcher: Windows only, since every other
// OS lacks a single-handle recursive watch and keeps the TTL without trying.
func defaultWatch() watchFunc {
	if runtime.GOOS != "windows" {
		return nil
	}
	return wsdirwatch.WatchSubtree
}

// prepareRoot registers root, replaces a dead watcher, arms one when none is
// armed, retains factory only while a watcher is armed, and drains the
// watcher's completed notifications. It runs on c's queue, before the root's
// hints are taken, and holds Manager.mu only around bookkeeping. Only a
// foreground search calls it, so it also renews the root's background git
// status allowance and lifts a deferral.
func (m *Manager) prepareRoot(c *cloneState, root string, factory func() (Options, bool)) *dirtyRoot {
	return m.prepareWatched(c, root, func(*dirtyRoot) func() (Options, bool) { return factory })
}

// prepareDetachedRoot is prepareRoot for a search-triggered detached
// refresh, which has no WatchPrefetch of its own: it keeps the factory the
// last search retained, under the same rule.
func (m *Manager) prepareDetachedRoot(c *cloneState, root string) *dirtyRoot {
	return m.prepareWatched(c, root, func(e *dirtyRoot) func() (Options, bool) { return e.factory })
}

// prepareWatched implements prepareRoot; factoryOf picks the factory to
// retain, given root's record under Manager.mu.
func (m *Manager) prepareWatched(c *cloneState, root string, factoryOf func(*dirtyRoot) func() (Options, bool)) *dirtyRoot {
	m.mu.Lock()
	e, dead := m.rootLocked(c, root)
	factory := factoryOf(e)
	e.statusSpent, e.deferred = false, false
	if e.w != nil && !e.healthy {
		dead = append(dead, e.w)
		e.w, e.vouch, e.factory = nil, false, nil
	}
	m.mu.Unlock()
	m.closeWatchers(dead)
	m.arm(c, e)
	m.mu.Lock()
	if e.w != nil {
		e.factory = factory
	} else {
		e.factory = nil
	}
	m.mu.Unlock()
	m.drain(e)
	return e
}

// arm arms e's watcher when the manager has a watcher, e has none, and no
// earlier attempt ruled it out. It reserves a handle slot before opening and
// counts a watch.* fallback once per cause.
func (m *Manager) arm(c *cloneState, e *dirtyRoot) {
	m.mu.Lock()
	if m.cfg.watch == nil || m.closed || e.detached || e.w != nil || e.noWatch {
		m.mu.Unlock()
		return
	}
	if _, inside := relUnder(e.root, c.key); inside {
		// The clone store lies in the worktree: its own writes would feed
		// the watcher forever.
		e.noWatch = true
		m.mu.Unlock()
		m.recordFallback(fallbackWatchUnsupported)
		return
	}
	if m.watchers >= maxManagerWatchers {
		first := !e.capped
		e.capped = true
		m.mu.Unlock()
		if first {
			m.recordFallback(fallbackWatchCap)
		}
		return
	}
	m.watchers++
	e.armSeq++
	seq := e.armSeq
	// healthy is set before the watcher can call back, so a failure
	// delivered before the install below is not overwritten.
	e.healthy, e.vouch = true, false
	m.mu.Unlock()

	w, err := m.cfg.watch(e.root,
		func(names []string) { m.watchChanged(c, e, seq, names) },
		func(err error) { m.watchFailed(e, seq, err) })
	m.mu.Lock()
	if err != nil || w == nil {
		m.watchers--
		e.noWatch, e.healthy = true, false
		m.mu.Unlock()
		reason := fallbackWatchFailure
		if errors.Is(err, wsdirwatch.ErrSubtreeUnsupported) || errors.Is(err, errors.ErrUnsupported) {
			reason = fallbackWatchUnsupported
		}
		m.recordFallback(reason)
		return
	}
	if e.detached || m.closed {
		e.healthy = false
		m.mu.Unlock()
		m.closeWatchers([]wsdirwatch.Subtree{w})
		return
	}
	e.w, e.capped = w, false
	m.mu.Unlock()
}

// drain delivers e's completed watcher notifications. It never blocks on
// future I/O and runs without Manager.mu, since delivery takes it.
func (m *Manager) drain(e *dirtyRoot) {
	m.mu.Lock()
	w := e.w
	healthy := e.healthy
	m.mu.Unlock()
	if w != nil && healthy {
		w.Drain()
	}
}

// closeWatchers closes detached watchers, joining their callbacks, then
// releases their handle slots. The caller holds no Manager.mu.
func (m *Manager) closeWatchers(ws []wsdirwatch.Subtree) {
	if len(ws) == 0 {
		return
	}
	for _, w := range ws {
		w.Close()
	}
	m.mu.Lock()
	m.watchers -= len(ws)
	m.mu.Unlock()
}

// watchChanged records one delivered batch as hints for e and starts the
// clone's background refresh when e is warm, a WatchPrefetch factory is
// retained, and e is not deferred. A batch that needs git status after the
// root's background allowance is spent defers e without starting one. It
// runs on the watcher's thread; it is bounded and never blocks beyond
// Manager.mu.
func (m *Manager) watchChanged(c *cloneState, e *dirtyRoot, seq uint64, names []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if e.detached || e.armSeq != seq || m.closed {
		return
	}
	marked := false
	for _, name := range names {
		rel, full, keep := watchHint(name)
		if !keep {
			continue
		}
		m.markLocked(e, rel, full)
		marked = true
	}
	if !marked || !e.warm || e.factory == nil || e.deferred {
		return
	}
	if e.full && e.statusSpent {
		e.deferred = true
		return
	}
	m.startPrefetchLocked(c, prefetchJob{root: e.root, factory: e.factory})
}

// watchFailed marks e unhealthy and full after an overflow or a read
// failure; the watcher has already released its handle.
func (m *Manager) watchFailed(e *dirtyRoot, seq uint64, err error) {
	m.mu.Lock()
	if e.detached || e.armSeq != seq {
		m.mu.Unlock()
		return
	}
	e.healthy = false
	m.markLocked(e, "", true)
	m.mu.Unlock()
	reason := fallbackWatchFailure
	if errors.Is(err, wsdirwatch.ErrSubtreeOverflow) {
		reason = fallbackWatchOverflow
	}
	m.recordFallback(reason)
}

// watchHint maps one watcher name to a hint. Only names inside a .git
// directory are dropped (git's own state: objects, refs, logs, the index
// that git status rewrites), except the top-level .git/info/exclude and
// .git/config, which change ignore rules and force git status, as does any
// .gitignore. Every other name is kept as reported, whatever its case or
// short form: an untracked, unknown, ignored, or directory path falls back
// to git status in the targeted refresh, never to a dropped change.
func watchHint(name string) (rel string, full, keep bool) {
	segs := strings.Split(name, "/")
	for i, seg := range segs {
		if !strings.EqualFold(seg, ".git") {
			continue
		}
		if i == 0 && gitIgnoreControl(segs[1:]) {
			return name, true, true
		}
		return "", false, false
	}
	return name, strings.EqualFold(path.Base(name), ".gitignore"), true
}

// gitIgnoreControl reports whether rest, the segments under a top-level
// .git, names info/exclude or config.
func gitIgnoreControl(rest []string) bool {
	switch len(rest) {
	case 1:
		return strings.EqualFold(rest[0], "config")
	case 2:
		return strings.EqualFold(rest[0], "info") && strings.EqualFold(rest[1], "exclude")
	}
	return false
}
