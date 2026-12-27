package wscodeindex

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The bounded-search tests drive the wait through managerConfig.newTimer and
// hold detached refreshes at causal points: before their turn on the clone
// queue, just before git status, or in their OpenDirty guard. No test
// depends on elapsed time.

// boundedWait is the RefreshWait of the tests; only the fake timer sees it.
const boundedWait = 3 * time.Second

// refreshGate holds a goroutine at a hook until released.
type refreshGate struct {
	entered, release chan struct{}
	enterOnce        sync.Once
	releaseOnce      sync.Once
}

func newRefreshGate(t *testing.T) *refreshGate {
	g := &refreshGate{entered: make(chan struct{}), release: make(chan struct{})}
	t.Cleanup(g.open) // before the harness's Close, which joins the refresh
	return g
}

func (g *refreshGate) open() { g.releaseOnce.Do(func() { close(g.release) }) }

func (g *refreshGate) wait() {
	g.enterOnce.Do(func() { close(g.entered) })
	<-g.release
}

// boundedRig is a manager whose bounded searches wait on a fake timer. An
// expired timer has already fired when the Search starts, so that Search
// waits for nothing that is not ready; any other never fires.
type boundedRig struct {
	t       *testing.T
	h       *managerHarness
	fw      *fakeWatch
	log     *spawnLog
	done    chan error // detached refreshes that ended
	fetched chan error // prefetches that ended
	expired atomic.Bool
	timers  atomic.Int32
	stopped atomic.Int32
	joins   atomic.Int32 // searches that began waiting for a refresh

	mu    sync.Mutex
	queue *refreshGate // holds the next detached refresh before its queue turn
}

func newBoundedRig(t *testing.T, watched bool) *boundedRig {
	t.Helper()
	r := &boundedRig{t: t, log: &spawnLog{}, done: make(chan error, 16), fetched: make(chan error, 16)}
	cfg := managerConfig{
		hooks: managerHooks{
			gitSpawn:     r.log.add,
			waiting:      r.waiting,
			joining:      func() { r.joins.Add(1) },
			detachedDone: func(_ string, err error) { r.done <- err },
			prefetched:   func(_ string, err error) { r.fetched <- err },
		},
		newTimer: func(d time.Duration) (<-chan time.Time, func()) {
			if d != boundedWait {
				t.Errorf("wait timer of %v, want %v", d, boundedWait)
			}
			r.timers.Add(1)
			c := make(chan time.Time, 1)
			if r.expired.Load() {
				c <- time.Time{}
			}
			return c, func() { r.stopped.Add(1) }
		},
	}
	if watched {
		r.fw = &fakeWatch{log: r.log}
		cfg.watch = r.fw.watch
	}
	r.h = newManagerHarness(t, cfg, "go")
	return r
}

func (r *boundedRig) waiting(op string) {
	if op != refreshOp {
		return
	}
	r.mu.Lock()
	g := r.queue
	r.queue = nil
	r.mu.Unlock()
	if g != nil {
		g.wait()
	}
}

// holdBeforeQueue holds the next detached refresh while the queue is free.
func (r *boundedRig) holdBeforeQueue() *refreshGate {
	g := newRefreshGate(r.t)
	r.mu.Lock()
	r.queue = g
	r.mu.Unlock()
	return g
}

// holdStatus holds the next git status, on the clone queue.
func (r *boundedRig) holdStatus() *refreshGate {
	g := newRefreshGate(r.t)
	r.log.setOnStatus(g.wait)
	return g
}

// boundedOpts returns request Options whose own OpenDirty must never run,
// and the RefreshFactory's call count. A refresh reads through open.
func (r *boundedRig) boundedOpts(repo *gitRepo, open func(string) (*os.File, error)) (Options, *atomic.Int32) {
	calls := &atomic.Int32{}
	base := r.h.opts(repo)
	opts := base
	opts.RefreshWait = boundedWait
	opts.OpenDirty = func(p string) (*os.File, error) {
		r.t.Errorf("a background refresh read %s through the request's guard", filepath.Base(p))
		return nil, fs.ErrNotExist
	}
	opts.RefreshFactory = func() (Options, error) {
		calls.Add(1)
		o := base
		o.Env = slices.Clone(base.Env)
		o.OpenDirty = open
		// A retained factory would be called by a watcher prefetch.
		o.WatchPrefetch = func() (Options, bool) {
			r.t.Error("a detached refresh retained its Options' WatchPrefetch")
			return Options{}, false
		}
		return o, nil
	}
	return opts, calls
}

// expiredSearch runs a Search whose wait has already expired.
func (r *boundedRig) expiredSearch(opts Options, pattern string) Result {
	r.t.Helper()
	r.expired.Store(true)
	defer r.expired.Store(false)
	return r.h.search(opts, pattern)
}

type searchOutcome struct {
	res Result
	err error
}

func (r *boundedRig) goSearch(ctx context.Context, opts Options, pattern string) <-chan searchOutcome {
	out := make(chan searchOutcome, 1)
	go func() {
		res, err := r.h.m.Search(ctx, opts, Query{Pattern: pattern, Limit: 100})
		out <- searchOutcome{res, err}
	}()
	return out
}

func (r *boundedRig) outcome(what string, c <-chan searchOutcome) searchOutcome {
	r.t.Helper()
	o, _ := wstestutil.WaitSignalOr[searchOutcome](r.t, what, nil, c)
	return o
}

func (r *boundedRig) refreshed(what string) error {
	r.t.Helper()
	err, _ := wstestutil.WaitSignalOr[error](r.t, what, nil, r.done)
	return err
}

// state returns the root's detached refresh and dirty record facts.
func (r *boundedRig) state(repo *gitRepo) (running bool, lastErr error, pending []string, factory bool) {
	c := r.h.clone(r.h.shared)
	r.h.m.mu.Lock()
	defer r.h.m.mu.Unlock()
	running = c.detached[repo.root] != nil
	if e := c.dirty[repo.root]; e != nil {
		lastErr, factory = e.lastErr, e.factory != nil
		for p := range e.paths {
			pending = append(pending, p)
		}
		slices.Sort(pending)
	}
	return running, lastErr, pending, factory
}

func assertCalls(t *testing.T, what string, calls *atomic.Int32, want int32) {
	t.Helper()
	if got := calls.Load(); got != want {
		t.Fatalf("%s: RefreshFactory called %d times, want %d", what, got, want)
	}
}

func assertServed(t *testing.T, what string, res Result, want ...string) {
	t.Helper()
	if res.Status != "" || res.RefreshPending || res.RefreshFailed || !res.ServedAll() {
		t.Fatalf("%s: %+v, want a served result", what, res)
	}
	assertStrings(t, what, rowNames(res), want...)
}

func assertPartial(t *testing.T, what string, res Result) {
	t.Helper()
	if res.Status != grammarPartial || !res.RefreshPending || res.RefreshFailed || len(res.Rows) != 0 ||
		!slices.Contains(res.Notes, RefreshPartialNote) || res.ServedAll() {
		t.Fatalf("%s: %+v, want a pending partial result", what, res)
	}
}

func assertOffline(t *testing.T, what string, res Result) {
	t.Helper()
	if res.Status != grammarOffline || !res.RefreshFailed || res.RefreshPending || len(res.Rows) != 0 ||
		!slices.Contains(res.Notes, RefreshOfflineNote) || res.ServedAll() {
		t.Fatalf("%s: %+v, want a failed offline result", what, res)
	}
}

// An expired wait answers partial and leaves the one refresh running, which
// other searches join; once it ends, a search is a warm hit that starts no
// git status and builds no Options.
func TestBoundedRefreshExpiryThenWarm(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	gate := r.holdStatus()

	assertPartial(t, "cold", r.expiredSearch(opts, "Alpha"))
	wstestutil.WaitSignal(t, "refresh reached git status", gate.entered)
	assertPartial(t, "joined", r.expiredSearch(opts, "Alpha"))
	assertCalls(t, "joined", calls, 1)
	gate.open()
	if err := r.refreshed("background refresh"); err != nil {
		t.Fatal(err)
	}
	r.log.take()

	assertServed(t, "warm", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
	assertCalls(t, "warm", calls, 1)
	if got := r.log.take(); countSub(got, "status") != 0 {
		t.Fatalf("warm search started git %q", got)
	}
	if started, stopped := r.timers.Load(), r.stopped.Load(); started != 3 || stopped != 3 {
		t.Fatalf("%d timers started and %d stopped, want 3 and 3", started, stopped)
	}
}

// Concurrent searches of one root share one refresh and all answer from it
// when it ends in time.
func TestBoundedRefreshCoalesces(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	gate := r.holdStatus()

	first := r.goSearch(context.Background(), opts, "Alpha")
	wstestutil.WaitSignal(t, "refresh reached git status", gate.entered)
	second := r.goSearch(context.Background(), opts, "Alpha")
	wstestutil.Wait(t, "both searches started", func() (bool, string) {
		return r.timers.Load() == 2, "waiting for the second timer"
	})
	gate.open()
	for _, c := range []<-chan searchOutcome{first, second} {
		o := r.outcome("coalesced search", c)
		if o.err != nil {
			t.Fatal(o.err)
		}
		assertServed(t, "coalesced", o.res, "a.go:Alpha")
	}
	assertCalls(t, "coalesced", calls, 1)
	if got := r.log.take(); countSub(got, "status") != 1 {
		t.Fatalf("coalesced searches started git %q, want one status", got)
	}
}

// A wait that expires on the clone queue still queues the cold root's
// refresh, so the root is warm once the queue clears. A canceled one returns
// its cause and starts nothing.
func TestBoundedRefreshQueueExpiry(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	c := r.h.m.acquire(filepath.Clean(r.h.shared))
	defer r.h.m.release(c)
	if err := r.h.m.lock(context.Background(), c, gcOp); err != nil {
		t.Fatal(err)
	}

	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(context.Background())
	waiting := r.goSearch(ctx, opts, "Alpha")
	cancel(cause)
	if o := r.outcome("canceled search", waiting); !errors.Is(o.err, cause) || o.res.Status != "" {
		t.Fatalf("canceled on the queue: %+v, %v", o.res, o.err)
	}
	assertCalls(t, "canceled", calls, 0)

	assertPartial(t, "queue expiry", r.expiredSearch(opts, "Alpha"))
	assertPartial(t, "queue expiry again", r.expiredSearch(opts, "Alpha"))
	assertCalls(t, "queue expiry", calls, 1)
	r.h.m.unlock(c, gcOp)
	if err := r.refreshed("queued refresh"); err != nil {
		t.Fatal(err)
	}
	assertServed(t, "warm", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
	assertCalls(t, "warm", calls, 1)
}

// A search that joins a refresh another search started observes the worktree
// itself: a HEAD the refresh did not see makes it start its own.
func TestBoundedRefreshJoinerDetectsHEADChange(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	repo.write("a.go", goFunc("AlphaDirty"))
	gate := newPrefetchGate(t)
	opts, calls := r.boundedOpts(repo, gate.openDirty)

	assertPartial(t, "cold", r.expiredSearch(opts, "Alpha"))
	wstestutil.WaitSignal(t, "refresh reading a.go", gate.entered)
	repo.write("b.go", goFunc("BetaOnNewHead"))
	repo.git("add", "b.go")
	repo.git("commit", "-q", "-m", "b")
	before := r.joins.Load()
	joiner := r.goSearch(context.Background(), opts, "BetaOnNewHead")
	wstestutil.Wait(t, "the joining search waits for the refresh", func() (bool, string) {
		return r.joins.Load() == before+1, "waiting for its join"
	})
	assertCalls(t, "joined", calls, 1)
	gate.open()
	if err := r.refreshed("cold refresh"); err != nil {
		t.Fatal(err)
	}
	o := r.outcome("joining search", joiner)
	if o.err != nil {
		t.Fatal(o.err)
	}
	assertServed(t, "joining", o.res, "b.go:BetaOnNewHead")
	assertCalls(t, "joining", calls, 2)
	if err := r.refreshed("joiner's refresh"); err != nil {
		t.Fatal(err)
	}
}

// A refresh that outlasts snapshotTTL still warms bounded searches for
// snapshotTTL from its completion, subject to HEAD and the index, while
// synchronous searches keep counting from its start.
func TestBoundedRefreshSlowCompletionWarmsWithinTTL(t *testing.T) {
	// slow runs a cold refresh that ends boundedWait+1s after it began and
	// leaves the clock snapshotTTL/2 past its completion.
	slow := func(t *testing.T) (*boundedRig, *gitRepo, Options, *atomic.Int32, *fakeClock) {
		t.Helper()
		clock := useFakeClock(t)
		r := newBoundedRig(t, false)
		repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
		opts, calls := r.boundedOpts(repo, os.Open)
		gate := r.holdStatus()
		assertPartial(t, "cold", r.expiredSearch(opts, "Alpha"))
		wstestutil.WaitSignal(t, "refresh reached git status", gate.entered)
		clock.advance(boundedWait + time.Second)
		gate.open()
		if err := r.refreshed("slow refresh"); err != nil {
			t.Fatal(err)
		}
		clock.advance(snapshotTTL / 2)
		r.log.take()
		return r, repo, opts, calls, clock
	}

	t.Run("bounded", func(t *testing.T) {
		r, repo, opts, calls, clock := slow(t)
		assertServed(t, "warm", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
		assertCalls(t, "warm", calls, 1)
		if got := r.log.take(); countSub(got, "status") != 0 {
			t.Fatalf("warm search started git %q", got)
		}

		repo.write("b.go", goFunc("Beta"))
		repo.git("add", "b.go")
		repo.git("commit", "-q", "-m", "b")
		assertServed(t, "new HEAD", r.h.search(opts, "Beta"), "b.go:Beta")
		assertCalls(t, "new HEAD", calls, 2)
		if err := r.refreshed("new HEAD refresh"); err != nil {
			t.Fatal(err)
		}

		// Past both the TTL and the static revalidation interval, a search
		// that observed the worktree would add a rev-parse of its own.
		clock.advance(staticRevalidateInterval + 2*snapshotTTL)
		r.log.take()
		assertServed(t, "expired", r.h.search(opts, "Beta"), "b.go:Beta")
		assertCalls(t, "expired", calls, 3)
		if err := r.refreshed("expired refresh"); err != nil {
			t.Fatal(err)
		}
		if got := r.log.take(); countSub(got, "rev-parse") != 1 {
			t.Fatalf("expired search started git %q, want the refresh's one rev-parse", got)
		}
	})

	t.Run("synchronous", func(t *testing.T) {
		r, repo, _, calls, _ := slow(t)
		assertServed(t, "synchronous", r.h.search(r.h.opts(repo), "Alpha"), "a.go:Alpha")
		assertCalls(t, "synchronous", calls, 1)
		if got := r.log.take(); countSub(got, "status") != 1 {
			t.Fatalf("synchronous search started git %q, want one status", got)
		}
	})
}

// The search that started a refresh answers from it although a newer hint
// arrived meanwhile; that hint stays pending for the next search.
func TestBoundedRefreshOwnSearchKeepsPostStartHint(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	gate := newPrefetchGate(t)
	opts, calls := r.boundedOpts(repo, gate.openDirty)
	assertServed(t, "cold", r.h.search(opts, "Alpha"), "a.go:AlphaOld")
	if err := r.refreshed("cold refresh"); err != nil {
		t.Fatal(err)
	}

	repo.write("a.go", goFunc("AlphaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	own := r.goSearch(context.Background(), opts, "Alpha|Beta")
	wstestutil.WaitSignal(t, "refresh reading a.go", gate.entered)
	repo.write("b.go", goFunc("BetaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "b.go"), nil)
	gate.open()
	o := r.outcome("own search", own)
	if o.err != nil {
		t.Fatal(o.err)
	}
	assertServed(t, "own", o.res, "a.go:AlphaNew", "b.go:BetaOld")
	assertCalls(t, "own", calls, 2)
	if err := r.refreshed("own refresh"); err != nil {
		t.Fatal(err)
	}
	_, _, pending, _ := r.state(repo)
	assertStrings(t, "pending hints", pending, "b.go")

	assertServed(t, "next", r.h.search(opts, "Alpha|Beta"), "a.go:AlphaNew", "b.go:BetaNew")
	assertCalls(t, "next", calls, 3)
	if err := r.refreshed("next refresh"); err != nil {
		t.Fatal(err)
	}
}

// A wait that expires on the clone queue of a warm but expired root, with no
// pending hint, still queues the refresh its pending answer promises.
func TestBoundedRefreshQueueExpiryWarmStale(t *testing.T) {
	clock := useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	assertServed(t, "cold", r.h.search(opts, "Alpha"), "a.go:Alpha")
	if err := r.refreshed("cold refresh"); err != nil {
		t.Fatal(err)
	}
	clock.advance(2 * snapshotTTL)

	c := r.h.m.acquire(filepath.Clean(r.h.shared))
	defer r.h.m.release(c)
	if err := r.h.m.lock(context.Background(), c, gcOp); err != nil {
		t.Fatal(err)
	}
	assertPartial(t, "queue expiry", r.expiredSearch(opts, "Alpha"))
	assertCalls(t, "queue expiry", calls, 2)
	if running, _, _, _ := r.state(repo); !running {
		t.Fatal("no refresh queued behind the pending answer")
	}
	r.h.m.unlock(c, gcOp)
	if err := r.refreshed("queued refresh"); err != nil {
		t.Fatal(err)
	}
	assertServed(t, "warm", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
	assertCalls(t, "warm", calls, 2)
}

// A caller that cancels while it waits gets its own cause, never a partial
// answer, even when the wait has expired too; the refresh goes on.
func TestBoundedRefreshCancelReturnsCause(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	gate := r.holdStatus()
	cause := errors.New("caller gave up")
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)

	waiting := r.goSearch(ctx, opts, "Alpha")
	wstestutil.WaitSignal(t, "refresh reached git status", gate.entered)
	cancel(cause)
	if o := r.outcome("canceled search", waiting); !errors.Is(o.err, cause) || o.res.Status != "" || o.res.RefreshPending {
		t.Fatalf("canceled while waiting: %+v, %v", o.res, o.err)
	}
	r.expired.Store(true)
	res, err := r.h.m.Search(ctx, opts, Query{Pattern: "Alpha"})
	r.expired.Store(false)
	if !errors.Is(err, cause) || res.Status != "" {
		t.Fatalf("canceled and expired: %+v, %v", res, err)
	}

	gate.open()
	if err := r.refreshed("refresh of a canceled search"); err != nil {
		t.Fatal(err)
	}
	assertServed(t, "warm", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
	assertCalls(t, "warm", calls, 1)
}

// denySec opens every file but sec.go, and counts the refusals.
func denySec(refused *atomic.Int32) func(string) (*os.File, error) {
	return func(p string) (*os.File, error) {
		if filepath.Base(p) == "sec.go" {
			refused.Add(1)
			return nil, fs.ErrNotExist
		}
		return os.Open(p)
	}
}

// A search that joined another guard's refresh, which denied a path this
// search's Include admits, starts one full refresh of its own factory and
// answers from it. Include runs only in the search's goroutine.
func TestBoundedRefreshDeniedRecheckOnJoin(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha"), "sec.go": goFunc("SecretOld")})
	repo.write("sec.go", goFunc("SecretNew"))
	var refused atomic.Int32
	denying, denyCalls := r.boundedOpts(repo, denySec(&refused))
	permitted, permitCalls := r.boundedOpts(repo, os.Open)
	gate := r.holdStatus()

	assertPartial(t, "denying", r.expiredSearch(denying, "Alpha"))
	wstestutil.WaitSignal(t, "denying refresh reached git status", gate.entered)
	joiner := r.goSearch(context.Background(), permitted, "Secret")
	wstestutil.Wait(t, "the joining search started", func() (bool, string) {
		return r.timers.Load() == 2, "waiting for its timer"
	})
	gate.open()
	o := r.outcome("joining search", joiner)
	if o.err != nil {
		t.Fatal(o.err)
	}
	assertServed(t, "joining", o.res, "sec.go:SecretNew")
	assertCalls(t, "denying", denyCalls, 1)
	assertCalls(t, "joining", permitCalls, 1)
	if n := refused.Load(); n != 1 {
		t.Fatalf("denying guard refused %d reads, want 1", n)
	}
	if got := r.log.take(); countSub(got, "status") != 2 {
		t.Fatalf("started git %q, want two status", got)
	}
}

// A guard that still denies the path is asked again at most once per
// search: the search answers without the path instead of refreshing until
// its wait expires. A cold search's own refresh already asked it.
func TestBoundedRefreshStillDeniedDoesNotLoop(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha"), "sec.go": goFunc("SecretOld")})
	repo.write("sec.go", goFunc("SecretNew"))
	var refused atomic.Int32
	opts, calls := r.boundedOpts(repo, denySec(&refused))

	assertStrings(t, "cold", rowNames(r.h.search(opts, "Alpha|Secret")), "a.go:Alpha")
	assertCalls(t, "cold", calls, 1)
	assertStrings(t, "admitting", rowNames(r.h.search(opts, "Alpha|Secret")), "a.go:Alpha")
	assertCalls(t, "admitting", calls, 2)
	if n := refused.Load(); n != 2 {
		t.Fatalf("guard refused %d reads, want 2", n)
	}

	var asked []string // Include runs on this goroutine only
	res, err := r.h.m.Search(context.Background(), opts, Query{Pattern: "Alpha", Limit: 100, Include: func(p string) bool {
		asked = append(asked, p)
		return p != "sec.go"
	}})
	if err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "rejecting", rowNames(res), "a.go:Alpha")
	if !slices.Contains(asked, "sec.go") {
		t.Fatalf("Include asked for %q, want sec.go rechecked", asked)
	}
	assertCalls(t, "rejecting", calls, 2)
}

// A search sees every hint recorded before it began, although the refresh
// it joined had already taken its hints; that refresh keeps the later hint.
func TestBoundedRefreshSeesEarlierHint(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld")})
	gate := newPrefetchGate(t)
	opts, calls := r.boundedOpts(repo, gate.openDirty)
	assertServed(t, "cold", r.h.search(opts, "Alpha"), "a.go:AlphaOld")

	repo.write("a.go", goFunc("AlphaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	assertPartial(t, "stale", r.expiredSearch(opts, "Alpha"))
	wstestutil.WaitSignal(t, "refresh reading a.go", gate.entered)
	repo.write("b.go", goFunc("BetaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "b.go"), nil)
	later := r.goSearch(context.Background(), opts, "Alpha|Beta")
	wstestutil.Wait(t, "the later search started", func() (bool, string) {
		return r.timers.Load() == 3, "waiting for its timer"
	})
	gate.open()
	o := r.outcome("later search", later)
	if o.err != nil {
		t.Fatal(o.err)
	}
	assertServed(t, "later", o.res, "a.go:AlphaNew", "b.go:BetaNew")
	assertCalls(t, "later", calls, 3)
}

// A failed background refresh is reported by the search that waited for it
// and, from its record, by every later search at once, while at most one
// retry runs. Only a successful retry clears the record.
func TestDetachedRefreshFailureRecovers(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, calls := r.boundedOpts(repo, os.Open)
	gitDir, hidden := filepath.Join(repo.root, ".git"), filepath.Join(repo.root, ".git-hidden")
	if err := os.Rename(gitDir, hidden); err != nil {
		t.Fatal(err)
	}

	assertOffline(t, "waited", r.h.search(opts, "Alpha"))
	assertCalls(t, "waited", calls, 1)
	if err := r.refreshed("failing refresh"); err == nil {
		t.Fatal("a refresh without a repository succeeded")
	}
	if running, lastErr, _, _ := r.state(repo); running || lastErr == nil {
		t.Fatalf("after the failure: running %v, lastErr %v", running, lastErr)
	}

	// The retry is held, so an answer proves the search did not wait for it.
	gate := r.holdBeforeQueue()
	assertOffline(t, "recorded", r.h.search(opts, "Alpha"))
	wstestutil.WaitSignal(t, "retry started", gate.entered)
	assertOffline(t, "while retrying", r.h.search(opts, "Alpha"))
	assertCalls(t, "coalesced retry", calls, 2)
	if running, lastErr, _, _ := r.state(repo); !running || lastErr == nil {
		t.Fatalf("while retrying: running %v, lastErr %v", running, lastErr)
	}
	gate.open()
	if err := r.refreshed("failing retry"); err == nil {
		t.Fatal("a retry without a repository succeeded")
	}

	broken := opts
	errFactory := errors.New("binding revoked")
	broken.RefreshFactory = func() (Options, error) { return Options{}, errFactory }
	if _, err := r.h.m.Search(context.Background(), broken, Query{Pattern: "Alpha"}); !errors.Is(err, errFactory) {
		t.Fatalf("retry with a failing factory = %v, want its error", err)
	}

	if err := os.Rename(hidden, gitDir); err != nil {
		t.Fatal(err)
	}
	assertOffline(t, "before the good retry", r.h.search(opts, "Alpha"))
	if err := r.refreshed("good retry"); err != nil {
		t.Fatal(err)
	}
	if running, lastErr, _, _ := r.state(repo); running || lastErr != nil {
		t.Fatalf("after recovery: running %v, lastErr %v", running, lastErr)
	}
	assertServed(t, "recovered", r.expiredSearch(opts, "Alpha"), "a.go:Alpha")
	assertCalls(t, "recovered", calls, 3)
}

// A factory that fails, or that returns Options for something else or
// without a guard, fails the search and starts no refresh.
func TestBoundedRefreshFactoryFailsClosed(t *testing.T) {
	errFactory := errors.New("binding revoked")
	for _, tc := range []struct {
		name string
		edit func(*Options) error
		want error
	}{
		{"error", func(*Options) error { return errFactory }, errFactory},
		{"unguarded", func(o *Options) error { o.OpenDirty = nil; return nil }, errRefreshFactoryOptions},
		{"disabled", func(o *Options) error { o.Disabled = true; return nil }, errRefreshFactoryOptions},
		{"other root", func(o *Options) error { o.Root = filepath.Join(o.Root, "sub"); return nil }, errRefreshFactoryOptions},
		{"other clone", func(o *Options) error { o.SharedDir += "-other"; return nil }, errRefreshFactoryOptions},
		{"other settings", func(o *Options) error { o.CacheRoot += "-other"; return nil }, errRefreshFactoryOptions},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useFakeClock(t)
			r := newBoundedRig(t, false)
			repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
			opts, _ := r.boundedOpts(repo, os.Open)
			good := opts.RefreshFactory
			opts.RefreshFactory = func() (Options, error) {
				o, _ := good()
				err := tc.edit(&o)
				return o, err
			}
			res, err := r.h.m.Search(context.Background(), opts, Query{Pattern: "Alpha"})
			if !errors.Is(err, tc.want) || res.Status != "" || len(res.Rows) != 0 {
				t.Fatalf("search = %+v, %v, want %v", res, err, tc.want)
			}
			if running, lastErr, _, _ := r.state(repo); running || lastErr != nil {
				t.Fatalf("running %v, lastErr %v after a refused factory", running, lastErr)
			}
			if got := r.log.take(); len(got) != 0 {
				t.Fatalf("started git %q", got)
			}
		})
	}
}

// Without both RefreshWait and RefreshFactory a search refreshes
// synchronously through its own guard, without a timer or factory call.
func TestBoundedRefreshNeedsWaitAndFactory(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("AlphaOld")})
	repo.write("a.go", goFunc("AlphaNew"))
	bounded, calls := r.boundedOpts(repo, os.Open)
	bounded.OpenDirty = os.Open
	noFactory, noWait := bounded, bounded
	noFactory.RefreshFactory = nil
	noWait.RefreshWait = 0

	assertServed(t, "no factory", r.h.search(noFactory, "Alpha"), "a.go:AlphaNew")
	repo.write("a.go", goFunc("AlphaNewer"))
	r.h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	assertServed(t, "no wait", r.h.search(noWait, "Alpha"), "a.go:AlphaNewer")
	assertCalls(t, "synchronous", calls, 0)
	if n := r.timers.Load(); n != 0 {
		t.Fatalf("synchronous searches started %d timers", n)
	}
	if len(r.done) != 0 {
		t.Fatal("a synchronous search started a detached refresh")
	}
}

// Hints that arrive while a detached refresh runs are kept and start no
// prefetch; the next refresh reads exactly them. The root's WatchPrefetch
// factory survives the detached refresh and serves later events.
func TestDetachedRefreshKeepsHintsAndWatchPrefetch(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, true)
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("AlphaOld"), "b.go": goFunc("BetaOld"), "c.go": goFunc("GammaOld"), "d.go": goFunc("DeltaOld"),
	})
	gate := newPrefetchGate(t)
	opts, calls := r.boundedOpts(repo, gate.openDirty)
	var prefetches atomic.Int32
	watchOpener := &countingOpener{}
	opts.WatchPrefetch = func() (Options, bool) {
		prefetches.Add(1)
		o := r.h.opts(repo)
		o.OpenDirty = watchOpener.open
		return o, true
	}
	assertServed(t, "cold", r.h.search(opts, "Alpha"), "a.go:AlphaOld")
	assertCalls(t, "cold", calls, 1)
	if err := r.refreshed("cold refresh"); err != nil {
		t.Fatal(err)
	}

	repo.write("a.go", goFunc("AlphaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "a.go"), nil)
	assertPartial(t, "stale", r.expiredSearch(opts, "Alpha"))
	wstestutil.WaitSignal(t, "refresh reading a.go", gate.entered)

	repo.write("b.go", goFunc("BetaNew"))
	r.h.m.HintWrite(filepath.Join(repo.root, "b.go"), func(string, string) (Options, bool) {
		t.Error("HintWrite prepared a prefetch during a detached refresh")
		return Options{}, false
	})
	repo.write("c.go", goFunc("GammaNew"))
	r.fw.last().changed([]string{"c.go"})
	c := r.h.clone(r.h.shared)
	r.h.m.mu.Lock()
	prefetching := c.prefetching
	r.h.m.mu.Unlock()
	if prefetching || prefetches.Load() != 0 {
		t.Fatalf("a prefetch started during a detached refresh (running %v, %d factory calls)", prefetching, prefetches.Load())
	}
	gate.open()
	if err := r.refreshed("detached refresh"); err != nil {
		t.Fatal(err)
	}
	assertStrings(t, "detached opens", gate.opener.take(repo.root), "a.go")
	_, _, pending, factory := r.state(repo)
	assertStrings(t, "pending hints", pending, "b.go", "c.go")
	if !factory {
		t.Fatal("the detached refresh dropped WatchPrefetch")
	}

	assertServed(t, "next", r.h.search(opts, "Alpha|Beta|Gamma"), "a.go:AlphaNew", "b.go:BetaNew", "c.go:GammaNew")
	assertStrings(t, "next opens", gate.opener.take(repo.root), "b.go", "c.go")
	if err := r.refreshed("next refresh"); err != nil {
		t.Fatal(err)
	}

	repo.write("d.go", goFunc("DeltaNew"))
	r.fw.last().changed([]string{"d.go"})
	if err, _ := wstestutil.WaitSignalOr[error](t, "watcher prefetch", nil, r.fetched); err != nil {
		t.Fatal(err)
	}
	if n := prefetches.Load(); n != 1 {
		t.Fatalf("WatchPrefetch called %d times, want 1", n)
	}
	assertStrings(t, "prefetch opens", watchOpener.take(repo.root), "d.go")
	assertServed(t, "prefetched", r.expiredSearch(opts, "Delta"), "d.go:DeltaNew")
	assertCalls(t, "prefetched", calls, 3)
}

// Close cancels a detached refresh and returns only after it ended; the
// search waiting for it reports the closed manager.
func TestDetachedRefreshCloseJoins(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha")})
	opts, _ := r.boundedOpts(repo, os.Open)
	gate := r.holdStatus()
	waiting := r.goSearch(context.Background(), opts, "Alpha")
	wstestutil.WaitSignal(t, "refresh reached git status", gate.entered)

	closed := make(chan error, 1)
	var ended int // refreshes that ended before Close returned
	go func() {
		err := r.h.m.Close()
		ended = len(r.done)
		closed <- err
	}()
	if o := r.outcome("search during Close", waiting); !errors.Is(o.err, ErrClosed) {
		t.Fatalf("search during Close = %+v, %v", o.res, o.err)
	}
	select {
	case <-closed:
		t.Fatal("Close returned while a detached refresh ran")
	default:
	}
	gate.open()
	if err, _ := wstestutil.WaitSignalOr[error](t, "close returned", nil, closed); err != nil {
		t.Fatal(err)
	}
	if ended != 1 {
		t.Fatalf("%d refreshes ended before Close returned, want 1", ended)
	}
	if err := r.refreshed("canceled refresh"); err == nil {
		t.Fatal("a refresh canceled by Close succeeded")
	}
	if _, err := r.h.m.Search(context.Background(), opts, Query{Pattern: "Alpha"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("search after Close = %v", err)
	}
}

// Every phase is counted across a cold refresh and a search that waited for
// the queue; GC's own waits are not. The stats are a copy, readable after
// Close.
func TestRefreshPhaseStats(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{"a.go": goFunc("Alpha"), "b.go": goFunc("Beta")})
	m := r.h.m
	if got := m.RefreshPhaseStats(); got != (RefreshPhaseStats{}) {
		t.Fatalf("fresh manager stats %+v", got)
	}
	opts := r.h.opts(repo)
	gate := r.holdStatus()
	holder := r.goSearch(context.Background(), opts, "Alpha")
	wstestutil.WaitSignal(t, "holder reached git status", gate.entered)
	ctx, cancel := context.WithCancelCause(context.Background())
	cause := errors.New("caller gave up")
	cancel(cause)
	if _, err := m.Search(ctx, opts, Query{Pattern: "Alpha"}); !errors.Is(err, cause) {
		t.Fatalf("canceled on the queue = %v", err)
	}
	if n := m.RefreshPhaseStats().QueueWait.Count; n != 2 {
		t.Fatalf("%d queue waits after an acquired and a canceled one, want 2", n)
	}
	contended := r.goSearch(context.Background(), opts, "Beta")
	gate.open()
	for _, c := range []<-chan searchOutcome{holder, contended} {
		if o := r.outcome("search", c); o.err != nil {
			t.Fatal(o.err)
		}
	}

	got := m.RefreshPhaseStats()
	for _, tc := range []struct {
		name  string
		phase PhaseTiming
		count uint64
	}{
		{"queue_wait", got.QueueWait, 3}, {"git_status", got.GitStatus, 1}, {"ls_tree", got.LsTree, 1},
		{"parse", got.Parse, 2}, {"write", got.Write, 1},
	} {
		if tc.phase.Count < tc.count || tc.name != "write" && tc.phase.Count != tc.count {
			t.Errorf("%s count %d, want %d", tc.name, tc.phase.Count, tc.count)
		}
		if tc.phase.Max > tc.phase.Total || tc.phase.Max < 0 {
			t.Errorf("%s max %v exceeds total %v", tc.name, tc.phase.Max, tc.phase.Total)
		}
		// The Windows clock may be too coarse to see a short phase.
		if tc.phase.Total <= 0 && runtime.GOOS != "windows" {
			t.Errorf("%s took no time", tc.name)
		}
	}

	c := r.h.clone(r.h.shared)
	if err := m.lock(context.Background(), c, gcOp); err != nil {
		t.Fatal(err)
	}
	m.unlock(c, gcOp)
	changed := got
	changed.Parse.Count += 100
	if again := m.RefreshPhaseStats(); again != got {
		t.Fatalf("stats changed from %+v to %+v without a search", got, again)
	}
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	if after := m.RefreshPhaseStats(); after != got {
		t.Fatalf("stats after Close %+v, want %+v", after, got)
	}
}

const (
	goNoSymbols   = "}}}} ((((\n"                                         // a parse error and nothing extracted
	goRecoverable = "package a\n\nfunc Kept() {}\n\nfunc (((\n"           // a parse error after a symbol
	goRepaired    = "package a\n\nfunc Kept() {}\n\nfunc Repaired() {}\n" // goRecoverable, fixed
)

// The parse-failure counts of an incremental refresh always equal a full
// recount of the stored mapping, whichever way a file changed.
func TestPersistentParseFailureDeltaMatchesRecount(t *testing.T) {
	clock := useFakeClock(t)
	h := newSnapshotHarness(t, "go")
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("Alpha"), "bad.go": goNoSymbols, "rec.go": goRecoverable, "gone.go": goNoSymbols + "// x\n",
	})
	check := func(what string, s *snapshot, failed, recoverable int) {
		t.Helper()
		var f, r int
		if err := h.db.QueryRow(countBlobErrorsSQL, s.worktreeID).Scan(&f, &r); err != nil {
			t.Fatal(err)
		}
		if s.parseFailed != failed || s.recoverableErrors != recoverable || f != failed || r != recoverable {
			t.Fatalf("%s: counted %d failed and %d recoverable, stored %d and %d, want %d and %d",
				what, s.parseFailed, s.recoverableErrors, f, r, failed, recoverable)
		}
	}
	s := h.refresh(repo, nil)
	check("full", s, 2, 1)
	check("warm", h.refresh(repo, s), 2, 1)

	for _, step := range []struct {
		name                string
		edit                func()
		hints               []string // targeted when set, else git status
		failed, recoverable int
	}{
		{"unrelated edit", func() { repo.write("a.go", goFunc("Alpha2")) }, nil, 2, 1},
		{"targeted edit", func() { repo.write("a.go", goFunc("Alpha3")) }, []string{"a.go"}, 2, 1},
		{"targeted fix", func() { repo.write("bad.go", goFunc("Fixed")) }, []string{"bad.go"}, 1, 1},
		{"copies of a stored blob", func() { repo.write("bad2.go", goNoSymbols); repo.write("bad3.go", goNoSymbols) }, nil, 3, 1},
		{"copies of a new blob", func() { repo.write("new1.go", goNoSymbols+"//\n"); repo.write("new2.go", goNoSymbols+"//\n") }, nil, 5, 1},
		{"untracked deletions", func() { repo.remove("bad2.go"); repo.remove("new1.go") }, nil, 3, 1},
		{"tracked deletion", func() { repo.remove("gone.go") }, []string{"gone.go"}, 2, 1},
		{"recoverable fix", func() { repo.write("rec.go", goRepaired) }, []string{"rec.go"}, 2, 0},
		{"back to the committed files", func() { repo.git("checkout", "--", "."); repo.git("clean", "-fdq") }, nil, 2, 1},
		{"commit", func() { repo.write("bad.go", goFunc("Fixed")); repo.git("commit", "-qam", "fix") }, nil, 1, 1},
	} {
		step.edit()
		if step.hints == nil {
			clock.advance(2 * snapshotTTL)
			s = h.refresh(repo, s)
		} else {
			s = h.hinted(repo, s, &gitProbeLog{}, hintPaths(step.hints...))
		}
		check(step.name, s, step.failed, step.recoverable)
	}
}

// A file the index serves nothing for keeps every later result incomplete,
// not just the one whose refresh parsed it, until it is fixed or deleted. A
// recoverable error is counted but does not.
func TestPersistentParseFailureInResults(t *testing.T) {
	useFakeClock(t)
	r := newBoundedRig(t, false)
	repo := newGitRepo(t, map[string]string{
		"a.go": goFunc("Alpha"), "bad.go": goNoSymbols, "gone.go": goNoSymbols + "// x\n", "rec.go": goRecoverable,
	})
	bounded, _ := r.boundedOpts(repo, os.Open)
	direct := r.h.opts(repo)
	check := func(what string, opts Options, failed, recoverable int) Result {
		t.Helper()
		res := r.h.search(opts, "Alpha|Kept")
		if res.ParseFailures != failed || res.RecoverableErrors != recoverable || res.ServedAll() != (failed == 0) {
			t.Fatalf("%s: %d failures, %d recoverable, served all %v; want %d, %d, %v (%+v)", what,
				res.ParseFailures, res.RecoverableErrors, res.ServedAll(), failed, recoverable, failed == 0, res)
		}
		return res
	}
	hint := func(p string) { r.h.m.HintWrite(filepath.Join(repo.root, p), nil) }

	check("first", bounded, 2, 1)
	check("warm", bounded, 2, 1)
	check("warm, synchronous", direct, 2, 1)
	repo.write("a.go", goFunc("Alpha2"))
	hint("a.go")
	res := check("second refresh", bounded, 2, 1)
	if slices.ContainsFunc(res.Notes, parseFailureNote) {
		t.Fatalf("the second refresh parsed no broken file, yet notes %q", res.Notes)
	}
	repo.write("bad.go", goFunc("Fixed"))
	hint("bad.go")
	check("fixed", bounded, 1, 1)
	repo.remove("gone.go")
	hint("gone.go")
	res = check("deleted", direct, 0, 1)
	if names := strings.Join(rowNames(res), " "); !strings.Contains(names, "rec.go:Kept") {
		t.Fatalf("rows %q lack the symbol before the recoverable error", names)
	}
	repo.write("rec.go", goRepaired)
	hint("rec.go")
	if res = check("repaired", bounded, 0, 0); !reflect.DeepEqual(rowNames(res), []string{"a.go:Alpha2", "rec.go:Kept"}) {
		t.Fatalf("rows %q", rowNames(res))
	}
}
