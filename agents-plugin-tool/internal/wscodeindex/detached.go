package wscodeindex

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"path/filepath"
	"time"

	"github.com/kang-sw/devenv/internal/wsdirwatch"
)

// Bounded searches. A Search with RefreshWait and RefreshFactory never
// refreshes in its own goroutine: when the worktree is not warm it starts,
// or joins, the root's one detached refresh and waits for it, its turn on
// the clone queue included, for at most RefreshWait in total. The refresh
// owns factory-built Options and outlives the Search; Close cancels and
// joins it. Everything that needs the caller's own capabilities (Include,
// and the Env of a warm HEAD check) stays in the Search's goroutine.
//
// c.detached holds the in-flight refresh per root. It is settled (removed,
// lastErr recorded, done closed) while its goroutine still holds the clone
// queue, so a queue holder never sees a finished refresh as running or a
// failed one without its error.

// refreshOp is the clone queue op of a detached refresh.
const refreshOp = "refresh"

var errRefreshFactoryOptions = errors.New("wscodeindex: RefreshFactory returned options that are disabled, unguarded, or for another worktree or settings")

// detachedRefresh is one in-flight background refresh of a root. full
// forces git status even when the root became warm meanwhile. snap, gen,
// and err are written before done closes and read only after: the stored
// snapshot, the hint generation it accounts for, or why there is none.
type detachedRefresh struct {
	full bool
	done chan struct{}
	snap *snapshot
	gen  uint64
	err  error
}

// boundedSearch is one bounded Search's progress.
type boundedSearch struct {
	c      *cloneState
	root   string
	opts   Options
	q      Query
	expiry <-chan time.Time // fires once; its receiver returns at once
	// startGen is the root's hint generation when the Search began. Hints
	// up to it must be visible in the answer; later ones are concurrent.
	startGen uint64
	joined   *detachedRefresh // the last refresh waited for, succeeded
	// joinedOwn is true iff this Search itself started joined. Only then may
	// it answer from joined's snapshot without observing the worktree.
	joinedOwn bool
	attempt   int
	// full asks the next refresh for git status because of a denied path;
	// deniedSpent records that this Search already started that one refresh,
	// so a path its own guard still denies is not retried.
	full, deniedSpent bool
}

// boundedStep is what a bounded Search does after its turn on the queue.
type boundedStep uint8

const (
	boundedAnswered boundedStep = iota
	boundedRecheck              // a refresh is running or failed: look again
	boundedRefresh              // the root needs a refresh
)

func (m *Manager) searchBounded(ctx context.Context, c *cloneState, opts Options, q Query) (Result, error) {
	expiry, stopTimer := m.cfg.newTimer(opts.RefreshWait)
	defer stopTimer()
	s := &boundedSearch{c: c, root: filepath.Clean(opts.Root), opts: opts, q: q, expiry: expiry, attempt: 1}
	m.mu.Lock()
	if e := c.dirty[s.root]; e != nil {
		s.startGen = e.gen
	}
	m.mu.Unlock()
	var started *detachedRefresh
	var startedOwn bool
	for {
		if err := context.Cause(ctx); err != nil {
			return Result{}, err
		}
		dr, drOwn := started, startedOwn
		started, startedOwn = nil, false
		if dr == nil {
			var failed bool
			if dr, failed = m.detachedState(c, s.root); failed {
				return m.answerFailed(s, dr)
			}
		}
		if dr != nil {
			if res, joined, err := m.joinDetached(ctx, s, dr); !joined || err != nil {
				return res, err
			}
			s.joined, s.joinedOwn = dr, drOwn
		}
		acquired, err := m.lockBounded(ctx, c, searchOp, expiry)
		if err != nil {
			return Result{}, err
		}
		if !acquired {
			return m.expireQueued(ctx, s)
		}
		res, step, err := m.boundedLocked(ctx, s)
		m.unlock(c, searchOp)
		switch {
		case err != nil:
			return Result{}, err
		case step == boundedAnswered:
			m.scheduleGC(c, s.root)
			return res, nil
		case step == boundedRecheck:
			continue
		}
		if started, startedOwn, err = m.startDetached(c, s.root, opts, s.full); err != nil {
			return Result{}, err
		}
		// A refresh another Search started ran under that Search's guard,
		// so only an own one spends the denied retry.
		s.deniedSpent = s.deniedSpent || startedOwn && s.full
		s.full = false
	}
}

// detachedState returns root's in-flight detached refresh, if any, and
// whether the last finished one failed with no success since.
func (m *Manager) detachedState(c *cloneState, root string) (*detachedRefresh, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := c.dirty[root]
	return c.detached[root], e != nil && e.lastErr != nil
}

// joinDetached waits for dr. joined is true when it succeeded in time;
// otherwise the Search returns res and err.
func (m *Manager) joinDetached(ctx context.Context, s *boundedSearch, dr *detachedRefresh) (res Result, joined bool, err error) {
	expired := false
	if h := m.cfg.hooks.joining; h != nil {
		h()
	}
	select {
	case <-dr.done: // prefer a finished refresh over an expired wait
	default:
		select {
		case <-dr.done:
		case <-ctx.Done():
		case <-s.expiry:
			expired = true
		}
	}
	if err := context.Cause(ctx); err != nil {
		return Result{}, false, err
	}
	if expired {
		return partialRefreshingResult(s.opts), false, nil
	}
	if dr.err != nil {
		if errors.Is(dr.err, ErrClosed) || m.stop.Err() != nil {
			return Result{}, false, ErrClosed
		}
		return offlineRefreshFailedResult(s.opts), false, nil
	}
	return Result{}, true, nil
}

// answerFailed reports the recorded refresh failure at once, starting one
// background retry unless running is that retry.
func (m *Manager) answerFailed(s *boundedSearch, running *detachedRefresh) (Result, error) {
	if running == nil {
		if _, _, err := m.startDetached(s.c, s.root, s.opts, false); err != nil {
			return Result{}, err
		}
	}
	return offlineRefreshFailedResult(s.opts), nil
}

// expireQueued answers a Search whose wait expired on the clone queue. A
// pending partial answer always has a detached refresh behind it: the one
// running, or one queued here, so the root is warm once the queue clears.
func (m *Manager) expireQueued(ctx context.Context, s *boundedSearch) (Result, error) {
	if err := context.Cause(ctx); err != nil {
		return Result{}, err
	}
	dr, failed := m.detachedState(s.c, s.root)
	if failed {
		return m.answerFailed(s, dr)
	}
	if dr == nil {
		if _, _, err := m.startDetached(s.c, s.root, s.opts, false); err != nil {
			return Result{}, err
		}
	}
	return partialRefreshingResult(s.opts), nil
}

// boundedLocked answers from the root's snapshot when it is current, and
// otherwise says what to do next. It runs on the clone queue and never
// refreshes anything itself.
func (m *Manager) boundedLocked(ctx context.Context, s *boundedSearch) (Result, boundedStep, error) {
	c, root, opts := s.c, s.root, s.opts
	prev := c.snapshot(root)
	own := s.joinedOwn && s.joined != nil && prev == s.joined.snap
	if dr, failed := m.detachedState(c, root); failed || dr != nil && !own {
		return Result{}, boundedRecheck, nil
	}
	if c.db == nil {
		db, err := openStore(ctx, c.key)
		if err != nil {
			return Result{}, boundedAnswered, err
		}
		c.db = db
	}
	e := m.prepareRoot(c, root, opts.WatchPrefetch)
	cfg := configOf(opts)
	usable := prev != nil && !prev.invalid && prev.config == cfg
	recheck := false
	if opts.OpenDirty != nil {
		var err error
		if recheck, err = prev.deniedAdmitted(ctx, s.q.Include); err != nil {
			return Result{}, boundedAnswered, err
		}
	}
	m.mu.Lock()
	hinted := e.full || len(e.paths) > 0
	watched := e.w != nil && e.healthy
	vouch := e.vouch
	m.mu.Unlock()

	switch {
	case recheck && !s.deniedSpent:
		s.full = true
		return Result{}, boundedRefresh, nil
	case usable && recheck:
		// This Search's own refresh already asked its guard again.
		return m.boundedQuery(ctx, s, prev)
	case usable && own && (!hinted || s.joined.gen >= s.startGen):
		// Hints newer than this Search stay pending for the next one; an
		// older hint the refresh missed (it was already running) does not.
		return m.boundedQuery(ctx, s, prev)
	case usable && !hinted && (!watched || vouch):
		watching := watched && (opts.OpenDirty != nil || len(prev.denied) == 0)
		now := snapshotNow()
		// A snapshot no observation could vouch for is not worth one.
		if !prev.canVouch(now, watching, true) {
			break
		}
		g := newCodeGit(root, opts.Env)
		g.spawn = m.cfg.hooks.gitSpawn
		obs, err := observeWorktree(ctx, g, prev, root, now, m.probe())
		if cause := context.Cause(ctx); cause != nil {
			return Result{}, boundedAnswered, cause
		}
		if err == nil && prev.toplevel == obs.info.toplevel && prev.vouchedAt(cfg, obs.info, obs.index, now, watching, true) {
			snap := prev.withHeadMetadata(obs, obs.info)
			c.putSnapshot(root, snap)
			return m.boundedQuery(ctx, s, snap)
		}
	}
	// Without a usable snapshot the refresh reads every changed path anyway,
	// so an own one also settles what this Search's guard denies.
	s.full = !usable
	return Result{}, boundedRefresh, nil
}

// boundedQuery answers from snap on the clone queue. A mapping another
// writer changed asks for a full refresh, within maxSearchAttempts.
func (m *Manager) boundedQuery(ctx context.Context, s *boundedSearch, snap *snapshot) (Result, boundedStep, error) {
	res, err := search(ctx, s.c.db, snap.ref(), snap.scoped(s.q))
	if errors.Is(err, errWorktreeChanged) {
		m.putSnapshot(s.c, s.root, snap.invalidated(), takenHints{})
		if s.attempt < maxSearchAttempts {
			s.attempt++
			s.joined, s.joinedOwn = nil, false
			return Result{}, boundedRefresh, nil
		}
	}
	if err != nil {
		return Result{}, boundedAnswered, err
	}
	res, err = snap.annotate(ctx, res, s.q, m.grammarLoader().grammarNotes(s.opts))
	return res, boundedAnswered, err
}

// startDetached returns root's in-flight detached refresh, or starts one
// with Options from opts.RefreshFactory; own reports the latter. The caller
// holds a reference on c, and neither c's queue nor Manager.mu.
func (m *Manager) startDetached(c *cloneState, root string, opts Options, full bool) (dr *detachedRefresh, own bool, err error) {
	m.mu.Lock()
	dr = c.detached[root]
	m.mu.Unlock()
	if dr != nil {
		return dr, false, nil
	}
	det, err := opts.RefreshFactory()
	if err != nil {
		return nil, false, err
	}
	// Other settings would never satisfy this Search, which would refresh
	// again and again until its wait expired.
	if !guardedFor(det, root, c.key) || configOf(det) != configOf(opts) {
		return nil, false, fmt.Errorf("%w: %s", errRefreshFactoryOptions, root)
	}
	det.WatchPrefetch, det.RefreshFactory, det.RefreshWait = nil, nil, 0
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, false, ErrClosed
	}
	if dr := c.detached[root]; dr != nil {
		return dr, false, nil
	}
	dr = &detachedRefresh{full: full, done: make(chan struct{})}
	c.detached[root] = dr
	c.refs++
	m.wg.Add(1) // m.closed is false under m.mu, so Close has not begun waiting
	go m.runDetached(c, root, det, dr)
	return dr, true, nil
}

func (m *Manager) runDetached(c *cloneState, root string, opts Options, dr *detachedRefresh) {
	defer m.wg.Done()
	err := m.lock(m.stop, c, refreshOp)
	if err != nil {
		m.settleDetached(c, root, dr, err)
	} else {
		err = m.detachedLocked(c, root, opts, dr)
		m.settleDetached(c, root, dr, err)
		m.unlock(c, refreshOp)
	}
	if err == nil {
		m.scheduleGC(c, root)
	}
	m.release(c)
	if h := m.cfg.hooks.detachedDone; h != nil {
		h(root, err)
	}
}

// detachedLocked refreshes root like a foreground Search would, without
// querying. It runs on c's queue.
func (m *Manager) detachedLocked(c *cloneState, root string, opts Options, dr *detachedRefresh) error {
	if c.db == nil {
		db, err := openStore(m.stop, c.key)
		if err != nil {
			return err
		}
		c.db = db
	}
	for attempt := 1; ; attempt++ {
		e := m.prepareDetachedRoot(c, root)
		prev := c.snapshot(root)
		t := m.takeHints(e)
		t.hints.detached = true
		if dr.full {
			t.hints.full = true
		}
		snap, err := refreshWithHints(m.stop, c.db, m.grammarLoader(), m.slots, opts, prev, m.probe(), t.hints)
		if err == nil {
			m.putSnapshot(c, root, snap, t)
			dr.snap, dr.gen = snap, t.gen
			return nil
		}
		m.dropSnapshot(c, root, t)
		if !errors.Is(err, errWorktreeChanged) || attempt >= maxSearchAttempts {
			return err
		}
	}
}

// settleDetached ends dr with err: it records a failure other than Close as
// root's lastErr, removes dr from the clone, and wakes its waiters.
func (m *Manager) settleDetached(c *cloneState, root string, dr *detachedRefresh, err error) {
	var dead []wsdirwatch.Subtree
	logErr := false
	m.mu.Lock()
	if err != nil && !errors.Is(err, ErrClosed) && m.stop.Err() == nil {
		var e *dirtyRoot
		e, dead = m.rootLocked(c, root)
		e.lastErr = err
		logErr = true
	}
	if c.detached[root] == dr {
		delete(c.detached, root)
	}
	dr.err = err
	close(dr.done)
	m.mu.Unlock()
	m.closeWatchers(dead)
	if logErr {
		slog.Debug("wscodeindex: background refresh failed", "root", root, "error", err)
	}
}

func partialRefreshingResult(opts Options) Result {
	return Result{Status: grammarPartial, RefreshPending: true,
		Notes: mergeNotes(mirrorNotes(configOf(opts)), []string{RefreshPartialNote})}
}

func offlineRefreshFailedResult(opts Options) Result {
	return Result{Status: grammarOffline, RefreshFailed: true,
		Notes: mergeNotes(mirrorNotes(configOf(opts)), []string{RefreshOfflineNote})}
}
