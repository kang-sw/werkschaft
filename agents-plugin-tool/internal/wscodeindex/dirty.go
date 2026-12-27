package wscodeindex

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
)

// The dirty registry. Each clone keeps one dirtyRoot per worktree root it
// refreshes, guarded by Manager.mu and never by the clone queue, so a write
// hint or a watcher event is recorded synchronously while a refresh holds
// the queue. A record is registered before the first refresh of its root
// starts git, so a write racing that cold git status is kept for the next
// refresh instead of being lost.
//
// Two kinds of background refresh exist. A hint (a host write or a watcher
// batch) starts a prefetch, only for a root that is already warm: a hint
// never starts a cold index. A bounded search starts a detached refresh (see
// detached.go), cold or not. While any detached refresh of the clone is in
// flight, hints are recorded as usual but start no prefetch, and a queued
// prefetch of the same root yields before taking them, so they stay pending
// for the detached refresh or the one after it.
//
// A refresh detaches the pending set (taken) under Manager.mu just before it
// starts and hands it to refreshWithHints. Hints recorded after that land in
// a fresh set and stay pending for the next refresh. A failed refresh merges
// its taken set back, so a root stays dirty until a refresh that accounted
// for its hints succeeded.

const (
	// maxDirtyPaths bounds the pending hint paths of one root. Past it the
	// root collapses to lost: the path list is dropped, its next refresh
	// runs git status, which lists every change itself, and distrusts every
	// previous dirty-file fingerprint, since no list names the touched ones.
	maxDirtyPaths = maxOverlayPaths
	// prefetchOp is the clone queue op of a background prefetch.
	prefetchOp = "prefetch"
)

// dirtyRoot is the manager's record of one worktree root of a clone. Every
// field is guarded by Manager.mu.
//
//   - root, alias: the cleaned Options.Root (the snapshot key) and git's
//     spelling of the same top level once a refresh reported it, so a hint
//     spelled either way is matched.
//   - gen: the manager-wide hint sequence at this root's latest hint or
//     watcher event; it never decreases for a root, even across records.
//   - paths, full: the pending hints (root-relative, '/'-separated) and
//     whether git status must run because a change was not tracked by path.
//   - lost: more than maxDirtyPaths paths were hinted, so paths was
//     dropped and stays empty; full is set, and the next refresh distrusts
//     every previous dirty-file fingerprint.
//   - statusSpent, deferred: a watcher-started background refresh already
//     ran its git status since the last foreground refresh (see
//     prefetchLocked), and a later one deferred its batch for want of git
//     status, so no further watcher refresh starts until a refresh takes
//     the pending set. Both reset when a foreground refresh prepares the
//     root.
//   - hasSnap, warm: the clone holds a snapshot for root, and it is not
//     invalidated. Only a warm root is prefetched.
//   - detached: the record left the registry (snapshot or clone eviction,
//     Close); late watcher callbacks ignore it.
//   - lastErr: the error of the last detached refresh, kept while a retry
//     runs and cleared only when a refresh of any kind succeeds or the
//     record is detached.
//   - watcher fields: see watch.go.
type dirtyRoot struct {
	root, alias string
	gen         uint64
	paths       map[string]struct{}
	full        bool
	lost        bool
	statusSpent bool
	deferred    bool
	hasSnap     bool
	warm        bool
	detached    bool
	lastErr     error

	w       wsdirwatch.Subtree
	armSeq  uint64
	healthy bool
	vouch   bool
	noWatch bool
	capped  bool
	factory func() (Options, bool)
}

// takenHints is a pending set detached for one refresh.
type takenHints struct {
	hints refreshHints
	paths map[string]struct{}
	full  bool
	lost  bool
	gen   uint64
	// w is the watcher that vouched at take time (nil when none did), and
	// armed is true when a watcher was armed but had not yet vouched, so
	// this refresh runs git status after it.
	w     wsdirwatch.Subtree
	armed bool
}

// rootLocked returns c's record for root, registering it when absent. A
// registration beyond maxCloneSnapshots records detaches every record
// without a snapshot, other than root's and those a detached refresh is
// about to fill; their watchers are returned for the caller to close outside
// Manager.mu. The caller holds Manager.mu.
func (m *Manager) rootLocked(c *cloneState, root string) (*dirtyRoot, []wsdirwatch.Subtree) {
	if e, ok := c.dirty[root]; ok {
		return e, nil
	}
	e := &dirtyRoot{root: root, gen: m.hintSeq, paths: map[string]struct{}{}}
	c.dirty[root] = e
	var dead []wsdirwatch.Subtree
	if len(c.dirty) > maxCloneSnapshots {
		for _, old := range c.dirty {
			if old != e && !old.hasSnap && c.detached[old.root] == nil {
				dead = append(dead, m.detachLocked(c, old)...)
			}
		}
	}
	return e, dead
}

// detachLocked removes e from c's registry and returns its watcher, if any,
// for the caller to close outside Manager.mu (see closeWatchers).
func (m *Manager) detachLocked(c *cloneState, e *dirtyRoot) []wsdirwatch.Subtree {
	if e.detached {
		return nil
	}
	e.detached = true
	if c.dirty[e.root] == e {
		delete(c.dirty, e.root)
	}
	e.factory, e.lastErr = nil, nil
	if e.w == nil {
		return nil
	}
	w := e.w
	e.w, e.healthy, e.vouch = nil, false, false
	return []wsdirwatch.Subtree{w}
}

// detachAllLocked detaches every record of c.
func (m *Manager) detachAllLocked(c *cloneState) []wsdirwatch.Subtree {
	var dead []wsdirwatch.Subtree
	for _, e := range c.dirty {
		dead = append(dead, m.detachLocked(c, e)...)
	}
	return dead
}

// markLocked records one hint for e. rel "" (the root itself, or a change
// not tracked by path) and full force git status. Every hint bumps the
// generation, even once the root is lost. The caller holds Manager.mu.
func (m *Manager) markLocked(e *dirtyRoot, rel string, full bool) {
	m.hintSeq++
	e.gen = m.hintSeq
	if full || rel == "" {
		e.full = true
	}
	if rel == "" || e.lost {
		return
	}
	if _, ok := e.paths[rel]; ok {
		return
	}
	if len(e.paths) >= maxDirtyPaths {
		collapseLocked(e)
		return
	}
	e.paths[rel] = struct{}{}
}

// collapseLocked drops e's pending path list and marks it lost and full,
// keeping its generation. The caller holds Manager.mu.
func collapseLocked(e *dirtyRoot) {
	e.paths = map[string]struct{}{}
	e.full, e.lost = true, true
}

// takeHints detaches e's pending set for one refresh. A watcher vouches
// (hints.watching) only while it is healthy and a git status already ran
// after it was armed; until then the refresh is forced to run git status,
// so the watcher is always armed before the status it vouches for.
func (m *Manager) takeHints(e *dirtyRoot) takenHints {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := takenHints{full: e.full, lost: e.lost, gen: e.gen}
	if len(e.paths) > 0 {
		t.paths, e.paths = e.paths, map[string]struct{}{}
	}
	e.full, e.lost, e.deferred = false, false, false
	t.hints.distrustAll = t.lost
	if e.w != nil && e.healthy {
		t.w = e.w
		if e.vouch {
			t.hints.watching = true
		} else {
			t.armed = true
		}
	}
	t.hints.full = t.full || t.armed
	if len(t.paths) == 0 {
		return t
	}
	t.hints.paths = make([]string, 0, len(t.paths))
	for p := range t.paths {
		t.hints.paths = append(t.hints.paths, p)
	}
	sort.Strings(t.hints.paths)
	return t
}

// restoreLocked merges a failed or deferred refresh's taken set back into
// e, keeping every hint recorded since, so the root stays dirty until a
// refresh succeeds. A lost set, or a merge past maxDirtyPaths, leaves e
// lost. The generation is untouched. The caller holds Manager.mu.
func (m *Manager) restoreLocked(e *dirtyRoot, t takenHints) {
	if e.detached {
		return
	}
	e.full = e.full || t.full
	if e.lost || t.lost {
		collapseLocked(e)
		return
	}
	for p := range t.paths {
		if _, ok := e.paths[p]; ok {
			continue
		}
		if len(e.paths) >= maxDirtyPaths {
			collapseLocked(e)
			return
		}
		e.paths[p] = struct{}{}
	}
}

// putSnapshot stores s for root, updates root's record, and closes the
// watchers of roots the snapshot bound evicted. t is the taken set the
// refresh that produced s accounted for: once it succeeded with the same
// healthy watcher, git status has run after that watcher was armed, and the
// watcher vouches for later refreshes. The caller holds c's queue.
func (m *Manager) putSnapshot(c *cloneState, root string, s *snapshot, t takenHints) {
	evicted := c.putSnapshot(root, s)
	m.mu.Lock()
	if e := c.dirty[root]; e != nil {
		e.hasSnap, e.warm = true, !s.invalid
		if !s.invalid {
			e.lastErr = nil
		}
		if s.toplevel != "" {
			if alias := filepath.Clean(s.toplevel); alias != root {
				e.alias = alias
			}
		}
		if t.w != nil && e.w == t.w && e.healthy {
			e.vouch = true
		}
	}
	var dead []wsdirwatch.Subtree
	for _, r := range evicted {
		if e := c.dirty[r]; e != nil {
			dead = append(dead, m.detachLocked(c, e)...)
		}
	}
	m.mu.Unlock()
	m.closeWatchers(dead)
}

// dropSnapshot forgets root's snapshot after a failed refresh and keeps the
// taken hints pending. The record and its watcher stay: the next refresh
// lists the whole tree with git status anyway. The caller holds c's queue.
func (m *Manager) dropSnapshot(c *cloneState, root string, t takenHints) {
	c.dropSnapshot(root)
	m.mu.Lock()
	if e := c.dirty[root]; e != nil {
		e.hasSnap, e.warm = false, false
		m.restoreLocked(e, t)
	}
	m.mu.Unlock()
}

// HintWrite records that the host wrote the file at the absolute path abs,
// and returns once every matching root is marked dirty. A root matches when
// abs lies strictly beneath its Options.Root or git's spelling of the same
// top level (separators normalized; compared case-insensitively on Windows
// and macOS); a sibling sharing a name prefix never matches. Roots this
// manager has not refreshed, or whose snapshot it evicted, are ignored: a
// hint never starts a cold index. A hinted root's next Search re-reads the
// hinted path (without git status when the path-targeted refresh can prove
// it tracked), so a write through the host is visible to the next Search on
// every OS, regardless of snapshotTTL.
//
// When a matching root holds a warm snapshot and its clone runs no prefetch
// and no detached refresh, HintWrite calls prepare(root, sharedDir)
// synchronously, outside every manager lock, for the deepest such root of
// each clone (sharedDir is the cleaned clone key), and starts one background
// refresh with the returned Options. prepare must return independently owned Options built
// from the writing session's binding: a fresh OpenDirty host guard, a
// cloned Env, and the resolved settings, for that same Root and SharedDir.
// The background refresh owns them until it returns and Close joins it; the
// manager retains nothing after that. ok false, a nil prepare or OpenDirty,
// Disabled, or another Root or SharedDir skips the prefetch, and the root
// stays dirty for the next Search. HintWrite never runs git or reads files.
// It is safe for concurrent use and a no-op after Close.
func (m *Manager) HintWrite(abs string, prepare func(root, sharedDir string) (Options, bool)) {
	if abs == "" || !filepath.IsAbs(abs) {
		return
	}
	abs = filepath.Clean(abs)
	type candidate struct {
		c    *cloneState
		root string
	}
	var cands []candidate
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	for _, el := range m.clones {
		c := el.Value.(*cloneState)
		var best *dirtyRoot
		depth := -1
		for _, e := range c.dirty {
			rel, n, ok := e.match(abs)
			if !ok {
				continue
			}
			m.markLocked(e, rel, false)
			if e.warm && n > depth {
				best, depth = e, n
			}
		}
		if best != nil && prepare != nil && !c.prefetching && len(c.detached) == 0 {
			cands = append(cands, candidate{c: c, root: best.root})
		}
	}
	m.mu.Unlock()
	for _, cand := range cands {
		opts, ok := prepare(cand.root, cand.c.key)
		if !ok || !guardedFor(opts, cand.root, cand.c.key) {
			continue
		}
		opts.WatchPrefetch = nil
		m.mu.Lock()
		m.startPrefetchLocked(cand.c, prefetchJob{root: cand.root, opts: opts})
		m.mu.Unlock()
	}
}

// WatchGeneration reports root's hint generation in the clone keyed by
// sharedDir and whether a subtree watcher is armed and healthy for it. The
// generation grows with every write hint and every delivered watcher batch,
// so a test or timing harness waits causally for an external edit to be
// delivered before it queries. An unknown root reports (0, false). It is
// safe for concurrent use, including after Close.
func (m *Manager) WatchGeneration(root, sharedDir string) (uint64, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	el, ok := m.clones[filepath.Clean(sharedDir)]
	if !ok {
		return 0, false
	}
	e := el.Value.(*cloneState).dirty[filepath.Clean(root)]
	if e == nil {
		return 0, false
	}
	return e.gen, e.w != nil && e.healthy
}

// match reports abs's root-relative '/'-separated path under e's root or
// alias ("" for the root itself) and the matched base length.
func (e *dirtyRoot) match(abs string) (string, int, bool) {
	if rel, ok := relUnder(e.root, abs); ok {
		return rel, len(e.root), true
	}
	if e.alias != "" {
		if rel, ok := relUnder(e.alias, abs); ok {
			return rel, len(e.alias), true
		}
	}
	return "", 0, false
}

// foldPathCase reports whether paths are matched case-insensitively. A
// fold on a case-sensitive volume only over-marks a root, which costs one
// extra re-read and never hides a change.
var foldPathCase = runtime.GOOS == "windows" || runtime.GOOS == "darwin"

// relUnder returns abs relative to base, both cleaned, as a '/'-separated
// path ("" when they are the same) when abs is base or lies beneath it.
func relUnder(base, abs string) (string, bool) {
	if base == "" || len(abs) < len(base) {
		return "", false
	}
	prefix := abs[:len(base)]
	if prefix != base && !(foldPathCase && strings.EqualFold(prefix, base)) {
		return "", false
	}
	rest := abs[len(base):]
	if rest == "" {
		return "", true
	}
	if !os.IsPathSeparator(base[len(base)-1]) {
		if !os.IsPathSeparator(rest[0]) {
			return "", false
		}
		rest = rest[1:]
	}
	return filepath.ToSlash(rest), true
}

// guardedFor reports whether opts may drive a background refresh of root in
// the clone keyed by shared: enabled, guarded by a host OpenDirty, valid,
// and for that exact root and clone.
func guardedFor(opts Options, root, shared string) bool {
	if opts.Disabled || opts.OpenDirty == nil || validateOptions(opts) != nil {
		return false
	}
	return filepath.Clean(opts.Root) == root && filepath.Clean(opts.SharedDir) == shared
}

// prefetchJob is one background refresh: opts from HintWrite's prepare, or
// factory (a root's retained WatchPrefetch) called once by the job.
type prefetchJob struct {
	root    string
	opts    Options
	factory func() (Options, bool)
}

// startPrefetchLocked starts job as c's single prefetch unless one or a
// detached refresh already runs (the hint then stays pending for the next
// refresh), the manager is closing, or c left the manager. The job holds one
// clone reference and one wg count. The caller holds Manager.mu.
func (m *Manager) startPrefetchLocked(c *cloneState, job prefetchJob) bool {
	if m.closed || c.prefetching || len(c.detached) > 0 {
		return false
	}
	if el, ok := m.clones[c.key]; !ok || el.Value != c {
		return false
	}
	c.prefetching = true
	c.refs++
	m.wg.Add(1) // m.closed is false under m.mu, so Close has not begun waiting
	go m.prefetch(c, job)
	return true
}

func (m *Manager) prefetch(c *cloneState, job prefetchJob) {
	defer m.wg.Done()
	err := m.runPrefetch(c, job)
	m.mu.Lock()
	c.prefetching = false
	m.mu.Unlock()
	m.release(c)
	if h := m.cfg.hooks.prefetched; h != nil {
		h(job.root, err)
	}
}

func (m *Manager) runPrefetch(c *cloneState, job prefetchJob) error {
	opts := job.opts
	if job.factory != nil {
		var ok bool
		if opts, ok = job.factory(); !ok || !guardedFor(opts, job.root, c.key) {
			return nil
		}
	}
	opts.WatchPrefetch = nil
	if err := m.lock(m.stop, c, prefetchOp); err != nil {
		return err
	}
	defer m.unlock(c, prefetchOp)
	return m.prefetchLocked(m.stop, c, job.root, opts, job.factory != nil)
}

// prefetchLocked refreshes root's warm snapshot with its pending hints, so
// the next Search answers warm. A root that is no longer warm, whose
// snapshot was made under another configuration, that has no pending hint,
// or that a detached refresh is about to refresh is left alone. It runs on
// c's queue.
//
// A watcher-started refresh (watcher) may run git status once per root
// between foreground refreshes: the first spends the root's allowance just
// before git status starts, and a later one that would need git status
// stops right there (errStatusDeferred, before any mapping is written),
// keeps previous, restores every taken hint, and marks the root deferred
// so no further watcher refresh starts until a refresh takes the pending
// set. Neither a path-targeted refresh nor a HintWrite refresh spends the
// allowance or is deferred by it.
func (m *Manager) prefetchLocked(ctx context.Context, c *cloneState, root string, opts Options, watcher bool) error {
	prev := c.snapshot(root)
	if c.db == nil || prev == nil || prev.invalid || prev.config != configOf(opts) {
		return nil
	}
	m.mu.Lock()
	e, yield := c.dirty[root], c.detached[root] != nil
	m.mu.Unlock()
	if e == nil || yield {
		return nil
	}
	m.drain(e)
	t := m.takeHints(e)
	if !t.hints.full && len(t.hints.paths) == 0 {
		return nil
	}
	if watcher {
		t.hints.admitStatus = func() bool {
			m.mu.Lock()
			defer m.mu.Unlock()
			if e.statusSpent {
				return false
			}
			e.statusSpent = true
			return true
		}
	}
	snap, err := refreshWithHints(ctx, c.db, m.grammarLoader(), m.slots, opts, prev, m.probe(), t.hints)
	if errors.Is(err, errStatusDeferred) {
		m.mu.Lock()
		m.restoreLocked(e, t)
		e.deferred = !e.detached
		m.mu.Unlock()
		return nil
	}
	if err != nil {
		m.dropSnapshot(c, root, t)
		return err
	}
	m.putSnapshot(c, root, snap, t)
	return nil
}
