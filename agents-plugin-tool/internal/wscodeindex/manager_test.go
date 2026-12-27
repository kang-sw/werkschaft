package wscodeindex

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The manager tests run real git and the pinned grammars like the snapshot
// tests. Background GC is off (gcInterval < 0) unless a test drives it; the
// hooks give causal ordering points instead of timing.

type managerHarness struct {
	t                    *testing.T
	m                    *Manager
	local, cache, shared string
}

func newManagerHarness(t *testing.T, cfg managerConfig, grammars ...string) *managerHarness {
	t.Helper()
	l, local := newTestLoader(t, grammars...)
	cfg.loader = l
	if cfg.gcInterval == 0 {
		cfg.gcInterval = -1
	}
	m := newManager(cfg)
	t.Cleanup(func() { _ = m.Close() })
	return &managerHarness{t: t, m: m, local: local, cache: t.TempDir(), shared: filepath.Join(t.TempDir(), "shared")}
}

func (h *managerHarness) opts(r *gitRepo) Options {
	return Options{Root: r.root, SharedDir: h.shared, CacheRoot: h.cache, LocalDir: h.local, Env: r.env}
}

func (h *managerHarness) search(opts Options, pattern string) Result {
	h.t.Helper()
	res, err := h.m.Search(context.Background(), opts, Query{Pattern: pattern, Limit: 100})
	if err != nil {
		h.t.Fatalf("search %q in %s: %v", pattern, opts.Root, err)
	}
	return res
}

// clone returns the clone store for shared; the caller must not race a
// queue holder.
func (h *managerHarness) clone(shared string) *cloneState {
	h.t.Helper()
	h.m.mu.Lock()
	defer h.m.mu.Unlock()
	el, ok := h.m.clones[filepath.Clean(shared)]
	if !ok {
		h.t.Fatalf("no clone store for %s", shared)
	}
	return el.Value.(*cloneState)
}

func rowNames(res Result) []string {
	out := make([]string, 0, len(res.Rows))
	for _, r := range res.Rows {
		out = append(out, r.Path+":"+r.QName)
	}
	return out
}

func cloneCount(m *Manager) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.clones)
}

func TestManagerSearchRefreshesSynchronouslyAndSharesStore(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	assertStrings(t, "alpha", rowNames(h.search(opts, "Alpha")), "a.go:Alpha")
	c := h.clone(h.shared)
	db := c.db

	// The next search sees an edit as soon as the TTL allows a refresh,
	// without any background step.
	repo.write("b.go", "package a\n\nfunc Beta() {}\n")
	clock.advance(snapshotTTL)
	assertStrings(t, "beta", rowNames(h.search(opts, "Beta")), "b.go:Beta")

	// A second worktree of the clone shares the store handle and queue.
	second := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), "second"), env: repo.env}
	repo.git("worktree", "add", "-q", "-b", "side", second.root)
	assertStrings(t, "second alpha", rowNames(h.search(h.opts(second), "Alpha")), "a.go:Alpha")
	if got := h.clone(h.shared); got != c || got.db != db || cloneCount(h.m) != 1 {
		t.Fatalf("second worktree used another store: same clone %v, same db %v, clones %d", got == c, got.db == db, cloneCount(h.m))
	}
	if len(c.snaps) != 2 {
		t.Fatalf("clone remembers %d snapshots, want 2", len(c.snaps))
	}

	// Another clone gets its own store; every clone shares the parse cap.
	other := newGitRepo(t, map[string]string{"z.go": "package z\n\nfunc Zeta() {}\n"})
	otherOpts := h.opts(other)
	otherOpts.SharedDir = filepath.Join(t.TempDir(), "other-shared")
	assertStrings(t, "zeta", rowNames(h.search(otherOpts, "Zeta")), "z.go:Zeta")
	if cloneCount(h.m) != 2 || h.clone(otherOpts.SharedDir).db == db {
		t.Fatal("a second clone did not get its own store")
	}
	if want := min(4, runtime.NumCPU()); cap(h.m.slots) != want {
		t.Fatalf("parse cap = %d, want %d", cap(h.m.slots), want)
	}
	if _, err := os.Stat(filepath.Join(h.shared, storeFileName)); err != nil {
		t.Fatalf("store file: %v", err)
	}
}

func TestManagerDisabledBypassAndArgumentErrors(t *testing.T) {
	m := newManager(managerConfig{gcInterval: -1})
	t.Cleanup(func() { _ = m.Close() })
	ctx := context.Background()

	res, err := m.Search(ctx, Options{Root: "relative", Disabled: true,
		MirrorURL: "http://user:secret@mirror.invalid/grammars?token=abc#frag"}, Query{Pattern: "x"})
	if err != nil || res.Status != snapshotDisabled || len(res.Rows) != 0 {
		t.Fatalf("disabled: %+v, %v", res, err)
	}
	if len(res.Notes) != 1 || !strings.Contains(res.Notes[0], "mirror") {
		t.Fatalf("disabled notes = %q", res.Notes)
	}
	for _, secret := range []string{"secret", "user", "token", "abc", "#frag"} {
		if strings.Contains(res.Notes[0], secret) {
			t.Fatalf("note leaks %q: %s", secret, res.Notes[0])
		}
	}

	abs := t.TempDir()
	valid := Options{Root: abs, SharedDir: abs}
	var nilCtx context.Context
	cases := []struct {
		name string
		ctx  context.Context
		opts Options
		q    Query
		want string
	}{
		{"nil context", nilCtx, valid, Query{Pattern: "x"}, "nil context"},
		{"relative root", ctx, Options{Root: "repo", SharedDir: abs}, Query{Pattern: "x"}, "root"},
		{"empty shared", ctx, Options{Root: abs}, Query{Pattern: "x"}, "shared directory"},
		{"relative shared", ctx, Options{Root: abs, SharedDir: "shared"}, Query{Pattern: "x"}, "shared directory"},
		{"relative cache", ctx, Options{Root: abs, SharedDir: abs, CacheRoot: "cache"}, Query{Pattern: "x"}, "cache root"},
		{"relative local", ctx, Options{Root: abs, SharedDir: abs, LocalDir: "local"}, Query{Pattern: "x"}, "grammar local directory"},
		{"match_in", ctx, valid, Query{Pattern: "x", MatchIn: "body"}, "match_in"},
		{"kind", ctx, valid, Query{Pattern: "x", Kinds: []string{"call"}}, "kind"},
		{"pattern", ctx, valid, Query{Pattern: "("}, "pattern"},
		{"offset", ctx, valid, Query{Pattern: "x", Offset: -1}, "offset"},
		{"disabled pattern", ctx, Options{Disabled: true}, Query{Pattern: "("}, "pattern"},
	}
	for _, tc := range cases {
		if _, err := m.Search(tc.ctx, tc.opts, tc.q); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want mention of %q", tc.name, err, tc.want)
		}
	}
	m.mu.Lock()
	clones, loader := len(m.clones), m.loader
	m.mu.Unlock()
	if clones != 0 || loader != nil {
		t.Fatalf("rejected and disabled requests created state: clones %d, loader %v", clones, loader != nil)
	}
}

func TestManagerStatusAndNotesPropagate(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	if err := os.WriteFile(filepath.Join(h.local, "python.bin"), []byte("not a grammar"), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := newGitRepo(t, map[string]string{
		"a.go": "package a\n\nfunc Alpha() {}\n",
		"b.py": "def beta():\n    pass\n",
	})
	opts := h.opts(repo)
	opts.MirrorURL = "http://user:secret@mirror.invalid/grammars?token=abc"
	res := h.search(opts, "Alpha|beta")
	assertStrings(t, "rows", rowNames(res), "a.go:Alpha")
	if res.Status != grammarPartial {
		t.Fatalf("status = %q, want %q (notes %q)", res.Status, grammarPartial, res.Notes)
	}
	joined := strings.Join(res.Notes, "\n")
	for _, want := range []string{"local grammar python skipped", "python grammar partial", "grammar mirror skipped"} {
		if !strings.Contains(joined, want) {
			t.Errorf("notes lack %q:\n%s", want, joined)
		}
	}
	for _, secret := range []string{"secret", "token=abc"} {
		if strings.Contains(joined, secret) {
			t.Errorf("notes leak %q:\n%s", secret, joined)
		}
	}
}

func TestManagerRefreshErrorDropsSnapshot(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	c := h.clone(h.shared)
	if c.snapshot(repo.root) == nil {
		t.Fatal("no snapshot after a successful search")
	}

	repo.write("dirty.go", "package a\n\nfunc Dirty() {}\n")
	clock.advance(snapshotTTL)
	ctx, cancel := context.WithCancel(context.Background())
	failing := opts
	failing.OpenDirty = func(string) (*os.File, error) {
		cancel()
		return nil, errors.New("canceled by test")
	}
	res, err := h.m.Search(ctx, failing, Query{Pattern: "Alpha|Dirty"})
	if !errors.Is(err, context.Canceled) || len(res.Rows) != 0 || res.Status != "" || len(res.Notes) != 0 {
		t.Fatalf("failed refresh: %+v, %v", res, err)
	}
	if c.snapshot(repo.root) != nil {
		t.Fatal("a failed refresh kept the previous snapshot")
	}
	assertStrings(t, "recovered", rowNames(h.search(opts, "Alpha|Dirty")), "a.go:Alpha", "dirty.go:Dirty")
}

// orderLog records hook events in order.
type orderLog struct {
	mu     sync.Mutex
	events []string
}

func (l *orderLog) add(e string) {
	l.mu.Lock()
	l.events = append(l.events, e)
	l.mu.Unlock()
}

func (l *orderLog) reset() {
	l.mu.Lock()
	l.events = nil
	l.mu.Unlock()
}

func (l *orderLog) take() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.events...)
}

func TestManagerGCWaitsForSearchAndKeepsFreshBlobs(t *testing.T) {
	clock := useFakeClock(t)
	var (
		log      orderLog
		hold     atomic.Bool
		held     = make(chan struct{})
		release  = make(chan struct{})
		gcQueued = make(chan struct{})
		gcOnce   sync.Once
	)
	hooks := managerHooks{
		waiting: func(op string) {
			log.add("wait " + op)
			if op == gcOp {
				gcOnce.Do(func() { close(gcQueued) })
			}
		},
		acquired: func(op string) {
			log.add("acquire " + op)
			if op == searchOp && hold.Load() {
				close(held)
				<-release
			}
		},
		released: func(op string) { log.add("release " + op) },
	}
	h := newManagerHarness(t, managerConfig{hooks: hooks}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Old() {}\n"})
	opts := h.opts(repo)
	assertStrings(t, "old", rowNames(h.search(opts, "Old")), "a.go:Old")

	// The held search parses and maps two new blobs while GC queues behind it.
	repo.write("a.go", "package a\n\nfunc Renamed() {}\n")
	repo.write("fresh.go", "package a\n\nfunc Fresh() {}\n")
	clock.advance(snapshotTTL)
	log.reset()
	hold.Store(true)
	var (
		res       Result
		searchErr error
		gcErr     error
	)
	searchDone, gcDone := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(searchDone)
		res, searchErr = h.m.Search(context.Background(), opts, Query{Pattern: "Fresh|Renamed|Old"})
	}()
	wstestutil.WaitSignal(t, "search holds the clone queue", held)
	c := h.clone(h.shared)
	h.m.mu.Lock()
	c.refs++
	h.m.mu.Unlock()
	go func() {
		defer close(gcDone)
		gcErr = h.m.collect(context.Background(), c, repo.root)
	}()
	wstestutil.WaitSignal(t, "gc waits on the clone queue", gcQueued)
	close(release)
	wstestutil.WaitSignal(t, "search finished", searchDone)
	wstestutil.WaitSignal(t, "gc finished", gcDone)
	h.m.release(c)
	hold.Store(false)
	if searchErr != nil || gcErr != nil {
		t.Fatalf("search err %v, gc err %v", searchErr, gcErr)
	}
	assertStrings(t, "held search", rowNames(res), "fresh.go:Fresh", "a.go:Renamed")

	events := log.take()
	want := []string{"wait search", "acquire search", "wait gc", "release search", "acquire gc", "release gc"}
	if len(events) < len(want) {
		t.Fatalf("events = %q", events)
	}
	assertStrings(t, "queue order", events[:len(want)], want...)
	for _, e := range events[len(want):] {
		if !strings.HasSuffix(e, gcOp) {
			t.Fatalf("unexpected event after the gc cycle: %q in %q", e, events)
		}
	}

	// GC removed the unreferenced blob and kept both fresh ones.
	if n := countRows(t, c.db, `SELECT count(*) FROM symbols WHERE name = 'Old'`); n != 0 {
		t.Fatalf("orphan symbol Old survived gc (%d rows)", n)
	}
	assertStrings(t, "after gc", rowNames(h.search(opts, "Fresh|Renamed|Old")), "fresh.go:Fresh", "a.go:Renamed")
}

func TestManagerGCCanonicalizesLiveRoots(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	link := filepath.Join(wstestutil.CanonicalTempDir(t), "link")
	if err := os.Symlink(repo.root, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	linked := h.opts(repo)
	linked.Root = link
	assertStrings(t, "via link", rowNames(h.search(linked, "Alpha")), "a.go:Alpha")
	second := &gitRepo{t: t, root: filepath.Join(filepath.Dir(repo.root), "second"), env: repo.env}
	repo.git("worktree", "add", "-q", "-b", "side", second.root)
	h.search(h.opts(second), "Alpha")
	repo.git("worktree", "remove", "--force", second.root)

	c := h.clone(h.shared)
	h.m.mu.Lock()
	c.refs++
	h.m.mu.Unlock()
	err := h.m.collect(context.Background(), c, link)
	h.m.release(c)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.db.Query(`SELECT root FROM worktrees ORDER BY root`)
	if err != nil {
		t.Fatal(err)
	}
	var roots []string
	for rows.Next() {
		var r string
		if err := rows.Scan(&r); err != nil {
			t.Fatal(err)
		}
		roots = append(roots, r)
	}
	if err := errors.Join(rows.Close(), rows.Err()); err != nil {
		t.Fatal(err)
	}
	// The symlinked spelling stays registered; the removed worktree goes.
	assertStrings(t, "registered roots", roots, link)
	assertStrings(t, "still searchable", rowNames(h.search(linked, "Alpha")), "a.go:Alpha")
}

func TestManagerBackgroundGCSchedule(t *testing.T) {
	clock := useFakeClock(t)
	var cycles atomic.Int32
	var gcErr atomic.Value
	done := make(chan struct{}, 4)
	h := newManagerHarness(t, managerConfig{gcInterval: time.Minute, now: clock.Now, hooks: managerHooks{
		gcDone: func(err error) {
			if err != nil {
				gcErr.Store(err)
			}
			cycles.Add(1)
			done <- struct{}{}
		},
	}}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	h.search(opts, "Alpha")
	wstestutil.WaitSignal(t, "first gc cycle", done)
	c := h.clone(h.shared)
	first := clock.Now()
	lastGC := func() (bool, time.Time) {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		return c.gcRunning, c.lastGC
	}
	if running, at := lastGC(); running || !at.Equal(first) {
		t.Fatalf("after first cycle: running %v lastGC %v, want %v", running, at, first)
	}

	// Within the interval a search schedules nothing: a scheduled cycle
	// would be running or would have stamped the later clock.
	clock.advance(time.Second)
	h.search(opts, "Alpha")
	if running, at := lastGC(); running || !at.Equal(first) {
		t.Fatalf("search within the interval started gc: running %v lastGC %v", running, at)
	}

	clock.advance(time.Minute)
	h.search(opts, "Alpha")
	wstestutil.WaitSignal(t, "second gc cycle", done)
	if got := cycles.Load(); got != 2 {
		t.Fatalf("gc cycles = %d, want 2", got)
	}
	if err, _ := gcErr.Load().(error); err != nil {
		t.Fatalf("gc cycle failed: %v", err)
	}
}

func TestManagerCloseCancelsAndJoinsCallbacks(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	repo.write("dirty.go", "package a\n\nfunc Dirty() {}\n")
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var returned atomic.Bool
	opts := h.opts(repo)
	opts.OpenDirty = func(p string) (*os.File, error) {
		defer returned.Store(true)
		once.Do(func() { close(entered) })
		<-release
		return os.Open(p)
	}
	var searchErr error
	searchDone := make(chan struct{})
	go func() {
		defer close(searchDone)
		_, searchErr = h.m.Search(context.Background(), opts, Query{Pattern: "Dirty"})
	}()
	wstestutil.WaitSignal(t, "callback entered", entered)

	var closeErr error
	var sawReturned bool
	closeDone := make(chan struct{})
	go func() {
		defer close(closeDone)
		closeErr = h.m.Close()
		sawReturned = returned.Load()
	}()
	wstestutil.Wait(t, "close canceled the manager", func() (bool, string) {
		return h.m.stop.Err() != nil, "stop context live"
	})
	close(release)
	wstestutil.WaitSignal(t, "close returned", closeDone)
	wstestutil.WaitSignal(t, "search returned", searchDone)
	if closeErr != nil {
		t.Fatal(closeErr)
	}
	if !sawReturned {
		t.Fatal("Close returned before the request callback did")
	}
	if !errors.Is(searchErr, ErrClosed) && !errors.Is(searchErr, context.Canceled) {
		t.Fatalf("search during close: %v, want ErrClosed", searchErr)
	}
	if _, err := h.m.Search(context.Background(), h.opts(repo), Query{Pattern: "x"}); !errors.Is(err, ErrClosed) {
		t.Fatalf("search after close: %v", err)
	}
	if err := h.m.Close(); err != nil {
		t.Fatalf("second close: %v", err)
	}
	if cloneCount(h.m) != 0 {
		t.Fatal("close kept clone stores")
	}
}

func TestManagerBoundsClonesAndSnapshots(t *testing.T) {
	m := newManager(managerConfig{gcInterval: -1})
	t.Cleanup(func() { _ = m.Close() })
	busy := m.acquire("busy")
	for i := 0; i <= maxManagerClones; i++ {
		m.release(m.acquire(string(rune('a' + i))))
	}
	m.mu.Lock()
	_, busyKept := m.clones["busy"]
	_, oldestKept := m.clones["a"]
	n := len(m.clones)
	m.mu.Unlock()
	if !busyKept || oldestKept || n != maxManagerClones {
		t.Fatalf("clones = %d, busy kept %v, oldest idle kept %v", n, busyKept, oldestKept)
	}
	m.release(busy)

	c := &cloneState{snaps: map[string]*list.Element{}, snapsLRU: list.New()}
	for i := 0; i <= maxCloneSnapshots; i++ {
		root := filepath.Join("/r", string(rune('a'+i)))
		c.putSnapshot(root, &snapshot{root: root})
	}
	if len(c.snaps) != maxCloneSnapshots || c.snapshot(filepath.Join("/r", "a")) != nil {
		t.Fatalf("snapshots = %d, oldest kept %v", len(c.snaps), c.snapshot(filepath.Join("/r", "a")) != nil)
	}
}

func TestManagerMergeNotes(t *testing.T) {
	assertStrings(t, "dedupe", mergeNotes([]string{"a", "", "b"}, nil, []string{"a", "c"}), "a", "b", "c")
	var many []string
	for i := 0; i < maxResultNotes+3; i++ {
		many = append(many, string(rune('A'+i)))
	}
	got := mergeNotes(many)
	if len(got) != maxResultNotes || got[maxResultNotes-1] != "4 more notes omitted" {
		t.Fatalf("bounded notes = %q", got)
	}
	if got := mergeNotes(many[:maxResultNotes]); len(got) != maxResultNotes || got[maxResultNotes-1] != many[maxResultNotes-1] {
		t.Fatalf("exactly full notes = %q", got)
	}
}

// ServedAll holds only for a healthy result whose notes report no unserved
// file: each note comes from its real producer, so a reworded note that the
// check no longer recognizes fails here.
func TestResultServedAll(t *testing.T) {
	_, parseNotes := (&refresher{parseFailures: 2}).summary(snapshotConfig{})
	usageNotes := (&usageRun{failed: 1, loader: &grammarLoader{}}).result().Notes
	capNotes := (&pager{plan: &queryPlan{}, capped: true, rowCap: 7}).result().Notes
	if len(parseNotes) != 1 || len(usageNotes) != 1 || len(capNotes) != 1 {
		t.Fatalf("producer notes: refresh %q usage %q cap %q", parseNotes, usageNotes, capNotes)
	}
	_, healthy := (&refresher{}).summary(snapshotConfig{})
	for _, tc := range []struct {
		name string
		res  Result
		want bool
	}{
		{"healthy", Result{Notes: append(healthy, "an incidental note")}, true},
		{"degraded", Result{Status: grammarPartial}, false},
		{"row cap", Result{Notes: capNotes}, false},
		{"persistent parse failure", Result{ParseFailures: 1}, false},
		{"recoverable syntax error", Result{RecoverableErrors: 1}, true},
		{"refresh parse failure", Result{Notes: parseNotes}, false},
		{"usage parse failure", Result{Notes: append([]string{"an incidental note"}, usageNotes...)}, false},
	} {
		if got := tc.res.ServedAll(); got != tc.want {
			t.Errorf("%s: ServedAll() = %v, want %v (notes %q)", tc.name, got, tc.want, tc.res.Notes)
		}
	}
}

// The row cap note leads the merged notes however many snapshot and grammar
// notes precede it, so the bound never drops it.
func TestManagerMergeNotesKeepsRowCapFirst(t *testing.T) {
	capped := (&pager{plan: &queryPlan{}, capped: true, rowCap: 7}).result().Notes
	if len(capped) != 1 || !LowerBoundNote(capped[0]) {
		t.Fatalf("row cap notes %q are not lower-bound notes", capped)
	}
	var grammar []string
	for i := 0; i < 2*maxResultNotes; i++ {
		grammar = append(grammar, fmt.Sprintf("lang%02d grammar offline (1 files use text search): fetch failed", i))
	}
	if LowerBoundNote(grammar[0]) {
		t.Fatalf("%q classified as a lower-bound note", grammar[0])
	}
	got := mergeNotes(grammar[:maxSnapshotNotes], grammar[maxSnapshotNotes:], capped)
	total := len(grammar) + 1
	if len(got) != maxResultNotes || got[0] != capped[0] || got[1] != grammar[0] ||
		got[maxResultNotes-1] != fmt.Sprintf("%d more notes omitted", total-maxResultNotes+1) {
		t.Fatalf("merged notes = %q", got)
	}
}

// A dirty file OpenDirty denies with fs.ErrNotExist is skipped invisibly;
// any other open error yields one generic partial note that carries no
// path, count, or error text, including for another caller served warm.
func TestManagerDirtyReadFailuresStayGeneric(t *testing.T) {
	clock := useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	repo.write("secret.go", "package a\n\nfunc Secret() {}\n")
	detail := "private-detail-" + filepath.Base(repo.root)
	guarded := func(fail bool) func(string) (*os.File, error) {
		return func(p string) (*os.File, error) {
			switch base := filepath.Base(p); {
			case base == "secret.go":
				return nil, fs.ErrNotExist
			case fail && base == "broken.go":
				return nil, fmt.Errorf("open %s: %s: %w", p, detail, fs.ErrPermission)
			}
			return os.Open(p)
		}
	}
	opts := h.opts(repo)
	opts.OpenDirty = guarded(false)
	res := h.search(opts, "Alpha|Secret")
	assertStrings(t, "denied rows", rowNames(res), "a.go:Alpha")
	if res.Status != "" || len(res.Notes) != 0 {
		t.Fatalf("a denied file was visible: status %q notes %q", res.Status, res.Notes)
	}

	repo.write("broken.go", "package a\n\nfunc Broken() {}\n")
	clock.advance(snapshotTTL)
	opts.OpenDirty = guarded(true)
	generic := []string{"some changed files could not be read; they use text search"}
	check := func(what string, res Result) {
		t.Helper()
		assertStrings(t, what+" rows", rowNames(res), "a.go:Alpha")
		if res.Status != grammarPartial {
			t.Fatalf("%s status = %q, want %q", what, res.Status, grammarPartial)
		}
		assertStrings(t, what+" notes", res.Notes, generic...)
		joined := strings.Join(res.Notes, "\n")
		for _, leak := range []string{repo.root, "secret", "broken", detail, "permission", "1 "} {
			if strings.Contains(joined, leak) {
				t.Fatalf("%s notes leak %q: %q", what, leak, res.Notes)
			}
		}
	}
	check("failing caller", h.search(opts, "Alpha|Secret|Broken"))

	// Another caller within the TTL is answered from the same snapshot.
	c := h.clone(h.shared)
	cached := c.snapshot(repo.root)
	check("warm caller", h.search(h.opts(repo), "Alpha|Secret|Broken"))
	if c.snapshot(repo.root) != cached {
		t.Fatal("the second caller was not served from the warm snapshot")
	}
}

// parseGate holds each gated parse inside its parse slot until open closes
// or the parse's own search is canceled, and records in-slot parses in
// total and per clone.
type parseGate struct {
	mu       sync.Mutex
	inflight int
	maxSeen  int
	per      []int
	entered  []int
	open     chan struct{}
	openOnce sync.Once
}

func newParseGate(clones int) *parseGate {
	return &parseGate{per: make([]int, clones), entered: make([]int, clones), open: make(chan struct{})}
}

// hook is clone's parse hook; ctx is that clone's search context.
func (g *parseGate) hook(ctx context.Context, clone int) func(string) {
	return func(string) {
		g.mu.Lock()
		g.inflight++
		g.per[clone]++
		g.entered[clone]++
		g.maxSeen = max(g.maxSeen, g.inflight)
		g.mu.Unlock()
		select {
		case <-g.open:
		case <-ctx.Done():
		}
		g.mu.Lock()
		g.inflight--
		g.per[clone]--
		g.mu.Unlock()
	}
}

func (g *parseGate) release() { g.openOnce.Do(func() { close(g.open) }) }

func (g *parseGate) state() (inflight, maxSeen int, per, entered []int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.inflight, g.maxSeen, append([]int(nil), g.per...), append([]int(nil), g.entered...)
}

func TestManagerParseCapIsProcessWideAcrossClones(t *testing.T) {
	useFakeClock(t)
	h := newManagerHarness(t, managerConfig{}, "go")
	limit := cap(h.m.slots)
	// Every clone needs more parses than the whole process may run at once,
	// so no clone finishes while the gate is closed.
	const clones = 3
	files := limit + 2
	gate := newParseGate(clones)
	type run struct {
		opts   Options
		want   []string
		ctx    context.Context
		cancel context.CancelFunc
		done   chan struct{}
		res    Result
		err    error
	}
	runs := make([]*run, clones)
	for i := range runs {
		src := map[string]string{}
		var want []string
		for f := 0; f < files; f++ {
			p, name := fmt.Sprintf("f%d.go", f), fmt.Sprintf("C%dF%d", i, f)
			src[p] = "package p\n\nfunc " + name + "() {}\n"
			want = append(want, p+":"+name)
		}
		sort.Strings(want)
		opts := h.opts(newGitRepo(t, src))
		opts.SharedDir = filepath.Join(t.TempDir(), "shared")
		ctx, cancel := context.WithCancel(context.Background())
		runs[i] = &run{opts: opts, want: want, ctx: withParseHook(ctx, gate.hook(ctx, i)), cancel: cancel, done: make(chan struct{})}
	}
	// Release and join every search before the harness closes the manager.
	t.Cleanup(func() {
		gate.release()
		for _, r := range runs {
			r.cancel()
			wstestutil.WaitSignal(t, "search joined", r.done)
		}
	})
	for _, r := range runs {
		go func() {
			defer close(r.done)
			r.res, r.err = h.m.Search(r.ctx, r.opts, Query{Pattern: "^C[0-9]F", Limit: 100})
		}()
	}

	// The clones' parses saturate the manager's one semaphore: every slot
	// of m.slots is held by a gated parse, none by a per-clone pool.
	wstestutil.Wait(t, "parses fill the shared slots", func() (bool, string) {
		in, _, per, _ := gate.state()
		held := len(h.m.slots)
		return in == limit && held == limit, fmt.Sprintf("in-slot %d per clone %v, m.slots held %d of %d", in, per, held, limit)
	})
	_, _, per, _ := gate.state()
	victim := -1
	for i, n := range per {
		if n > 0 {
			victim = i
			break
		}
	}
	if victim < 0 {
		t.Fatalf("no clone holds a slot: %v", per)
	}

	// Canceling a search that holds slots returns only after its workers
	// let them go, and the other clones' parses take them over while the
	// gate is still closed.
	runs[victim].cancel()
	wstestutil.WaitSignal(t, "canceled search returned", runs[victim].done)
	if !errors.Is(runs[victim].err, context.Canceled) || len(runs[victim].res.Rows) != 0 {
		t.Fatalf("canceled search: %+v, %v", runs[victim].res, runs[victim].err)
	}
	wstestutil.Wait(t, "freed slots pass to the other clones", func() (bool, string) {
		in, _, per, _ := gate.state()
		return in == limit && per[victim] == 0, fmt.Sprintf("in-slot %d per clone %v", in, per)
	})

	gate.release()
	for i, r := range runs {
		if i == victim {
			continue
		}
		wstestutil.WaitSignal(t, "search finished", r.done)
		if r.err != nil {
			t.Fatalf("clone %d: %v", i, r.err)
		}
		got := rowNames(r.res)
		sort.Strings(got)
		assertStrings(t, fmt.Sprintf("clone %d rows", i), got, r.want...)
	}
	_, maxSeen, _, entered := gate.state()
	if maxSeen != limit {
		t.Fatalf("at most %d parses ran at once, want exactly the cap %d", maxSeen, limit)
	}
	for i, n := range entered {
		if i != victim && n != files {
			t.Fatalf("clone %d parsed %d blobs, want %d", i, n, files)
		}
	}
	if held := len(h.m.slots); held != 0 {
		t.Fatalf("%d parse slots still held after every search returned", held)
	}

	// The canceled clone recovers on an ungated search.
	got := rowNames(h.search(runs[victim].opts, "^C[0-9]F"))
	sort.Strings(got)
	assertStrings(t, "recovered clone", got, runs[victim].want...)
}

// TestManagerWarmSearchSpawnsNoGitAndCountsFallbacks pins the manager seams
// of the warm HEAD path: a warm search of a supported layout starts no git
// process and no rev-parse even after the TTL, while an unsupported layout
// runs exactly one rev-parse per search and FallbackCounts counts each one
// and returns a copy.
func TestManagerWarmSearchSpawnsNoGitAndCountsFallbacks(t *testing.T) {
	clock := useFakeClock(t)
	var mu sync.Mutex
	var spawns []string
	take := func() []string {
		mu.Lock()
		defer mu.Unlock()
		out := spawns
		spawns = nil
		return out
	}
	h := newManagerHarness(t, managerConfig{hooks: managerHooks{gitSpawn: func(sub string) {
		mu.Lock()
		spawns = append(spawns, sub)
		mu.Unlock()
	}}}, "go")

	repo := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	opts := h.opts(repo)
	assertStrings(t, "cold", rowNames(h.search(opts, "Alpha")), "a.go:Alpha")
	if cold := take(); countSub(cold, "rev-parse") != 1 {
		t.Fatalf("cold search git %q, want one rev-parse", cold)
	}
	for i := 0; i < 2; i++ {
		assertStrings(t, "warm", rowNames(h.search(opts, "Alpha")), "a.go:Alpha")
		if got := take(); len(got) != 0 {
			t.Fatalf("warm search %d started git %q", i, got)
		}
	}
	clock.advance(snapshotTTL)
	assertStrings(t, "after TTL", rowNames(h.search(opts, "Alpha")), "a.go:Alpha")
	got := take()
	if countSub(got, "rev-parse") != 0 {
		t.Fatalf("search after TTL git %q, want no rev-parse", got)
	}
	t.Logf("search after TTL started git %q", got)
	if counts := h.m.FallbackCounts(); len(counts) != 0 {
		t.Fatalf("supported layout counted fallbacks %v", counts)
	}

	// A reftable directory makes HEAD unsupported: every search resolves it
	// with exactly one rev-parse and counts one fallback.
	other := newGitRepo(t, map[string]string{"a.go": "package a\n\nfunc Alpha() {}\n"})
	_, common := other.gitDirs()
	if err := os.Mkdir(filepath.Join(common, "reftable"), 0o755); err != nil {
		t.Fatal(err)
	}
	otherOpts := h.opts(other)
	otherOpts.SharedDir = filepath.Join(t.TempDir(), "other-shared")
	for i := 1; i <= 3; i++ {
		assertStrings(t, "fallback", rowNames(h.search(otherOpts, "Alpha")), "a.go:Alpha")
		got := take()
		if (i == 1 && countSub(got, "rev-parse") != 1) || (i > 1 && !reflect.DeepEqual(got, []string{"rev-parse"})) {
			t.Fatalf("fallback search %d git %q, want one rev-parse", i, got)
		}
		counts := h.m.FallbackCounts()
		if !reflect.DeepEqual(counts, map[string]uint64{fallbackHeadReftable: uint64(i)}) {
			t.Fatalf("fallback counts after search %d = %v", i, counts)
		}
		counts[fallbackHeadReftable] = 100
		counts["injected"] = 1
	}
	if counts := h.m.FallbackCounts(); !reflect.DeepEqual(counts, map[string]uint64{fallbackHeadReftable: 3}) {
		t.Fatalf("FallbackCounts aliases internal state: %v", counts)
	}
}
