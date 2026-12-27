package wsrationale

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// flightInputs returns freshly allocated inputs, so callers that share a build
// match by value and never by backing.
func flightInputs() corpusInputs {
	in := corpusInputs{
		key:     corpusCacheKey{root: "flight", scanCap: 10},
		tickets: []liveTicketFile{{stem: "260101-feat-alpha", status: "ready", body: corpusTicketContent("alpha ticket decision")}},
	}
	for _, c := range corpusCommits() {
		in.commits = append(in.commits, c.raw())
	}
	return flightDigest(in)
}

// flightDigest returns in with the digests of its commits and tickets, which a
// caller that changed either must recompute.
func flightDigest(in corpusInputs) corpusInputs {
	commits, err := digestCommits(context.Background(), in.commits, in.truncatedAt)
	if err != nil {
		panic(err)
	}
	tickets, err := digestLiveTickets(context.Background(), in.tickets)
	if err != nil {
		panic(err)
	}
	in.commitDigest, in.ticketDigest = commits, tickets.digest
	in.ticketCount, in.ticketTotalBytes = tickets.count, tickets.totalBytes
	return in
}

func flightEntry(t *testing.T, in corpusInputs) *corpusCacheEntry {
	t.Helper()
	entry, err := buildCorpus(context.Background(), in, false, true)
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

// flightCache returns a cache cleared when t ends, which stops the idle timers
// of its entries before another cache retains the same ones. Register callers
// after it, so that they are joined first.
func flightCache(t *testing.T, limits CorpusCacheLimits) *CorpusCache {
	t.Helper()
	c := NewCorpusCache(limits)
	t.Cleanup(c.Clear)
	return c
}

// flightGo runs fn on its own goroutine. Cleanup calls stop and joins it, so a
// failed assertion never strands a caller.
func flightGo(t *testing.T, name string, stop, fn func()) <-chan struct{} {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		fn()
	}()
	t.Cleanup(func() {
		stop()
		wstestutil.WaitSignal(t, name+" to exit", done)
	})
	return done
}

// flightCall is one CorpusCache.acquire caller. The first group configures it;
// the last group may be read once join returned.
type flightCall struct {
	in    corpusInputs
	stale *corpusCacheEntry
	hold  bool                                  // park in build until release
	build corpusBuildFunc                       // default: buildCorpus over in
	wrap  func(context.Context) context.Context // decorates the caller's context

	name    string
	cancel  context.CancelFunc
	release func()
	entered chan struct{} // closed when build starts
	done    <-chan struct{}

	builds   []bool // the retain argument of every build call
	entry    *corpusCacheEntry
	err      error
	panicked any
}

func flightStart(t *testing.T, c *CorpusCache, name string, call *flightCall) *flightCall {
	t.Helper()
	if call.in.commits == nil {
		call.in = flightInputs()
	}
	if call.build == nil {
		call.build = func(ctx context.Context, retain bool) (*corpusCacheEntry, error) {
			return buildCorpus(ctx, call.in, false, retain)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if call.wrap != nil {
		ctx = call.wrap(ctx)
	}
	gate := make(chan struct{})
	call.name, call.cancel, call.entered = name, cancel, make(chan struct{})
	call.release = sync.OnceFunc(func() { close(gate) })
	if !call.hold {
		call.release()
	}
	stop := func() {
		cancel()
		call.release()
	}
	call.done = flightGo(t, name, stop, func() {
		defer func() { call.panicked = recover() }()
		call.entry, call.err = c.acquire(ctx, call.in, call.stale, func(ctx context.Context, retain bool) (*corpusCacheEntry, error) {
			call.builds = append(call.builds, retain)
			if len(call.builds) == 1 {
				close(call.entered)
			}
			<-gate
			return call.build(ctx, retain)
		})
	})
	return call
}

// flightLead starts a caller and returns once it is parked in its build, with
// its flight registered.
func flightLead(t *testing.T, c *CorpusCache, name string, call *flightCall) *flightCall {
	t.Helper()
	call.hold = true
	flightStart(t, c, name, call)
	wstestutil.WaitSignal(t, name+" to build", call.entered)
	return call
}

func (call *flightCall) join(t *testing.T) {
	t.Helper()
	wstestutil.WaitSignal(t, call.name+" to return", call.done)
}

// requireServed joins a caller that must succeed with its own corpus after
// exactly the given builds.
func (call *flightCall) requireServed(t *testing.T, builds ...bool) {
	t.Helper()
	call.join(t)
	if call.err != nil || call.panicked != nil || call.entry == nil {
		t.Fatalf("%s: entry %v, err %v, panic %v; want a corpus", call.name, call.entry, call.err, call.panicked)
	}
	if want := flightEntry(t, call.in).records; !reflect.DeepEqual(call.entry.records, want) {
		t.Fatalf("%s: records %+v, want %+v", call.name, call.entry.records, want)
	}
	call.requireBuilds(t, builds...)
}

func (call *flightCall) requireCanceled(t *testing.T, builds ...bool) {
	t.Helper()
	call.join(t)
	if !errors.Is(call.err, context.Canceled) || call.entry != nil || call.panicked != nil {
		t.Fatalf("%s: entry %v, err %v, panic %v; want context.Canceled", call.name, call.entry, call.err, call.panicked)
	}
	call.requireBuilds(t, builds...)
}

func (call *flightCall) requireBuilds(t *testing.T, builds ...bool) {
	t.Helper()
	if !slices.Equal(call.builds, builds) {
		t.Fatalf("%s: build retain args = %v, want %v", call.name, call.builds, builds)
	}
}

// flightWaitMisses returns once n callers were counted. joinFlight counts a
// miss in the critical section that joins the flight, so with a leader parked
// this proves that the others joined it.
func flightWaitMisses(t *testing.T, c *CorpusCache, n int64) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d callers to miss", n), func() (bool, string) {
		counts := c.Counters()
		return counts["misses"] == n, fmt.Sprint(counts)
	})
}

// flightRequireCounts compares every counter except bytes; omitted ones must
// be zero.
func flightRequireCounts(t *testing.T, c *CorpusCache, want map[string]int64) {
	t.Helper()
	got := c.Counters()
	for name, n := range got {
		if name != "bytes" && n != want[name] {
			t.Fatalf("counter %s = %d, want %d (all %v)", name, n, want[name], got)
		}
	}
	if got["entries"] == 0 && got["bytes"] != 0 {
		t.Fatalf("empty cache accounts %d bytes", got["bytes"])
	}
}

func flightRequireInflight(t *testing.T, c *CorpusCache, want int) {
	t.Helper()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.inflight) != want {
		t.Fatalf("inflight = %d flights, want %d", len(c.inflight), want)
	}
}

func TestCorpusCacheFlightSharesIdenticalBuild(t *testing.T) {
	c := flightCache(t, CorpusCacheLimits{})
	leader := flightLead(t, c, "leader", &flightCall{})
	waiters := make([]*flightCall, 3)
	for i := range waiters {
		waiters[i] = flightStart(t, c, fmt.Sprintf("waiter %d", i), &flightCall{})
	}
	flightWaitMisses(t, c, 4)

	// Flights are per key: another corpus builds while this one is parked. These
	// synthetic builds run outside the build slot, which only Query's builds take.
	other := flightInputs()
	other.key.root = "elsewhere"
	flightStart(t, c, "other key", &flightCall{in: other}).requireServed(t, true)
	flightRequireInflight(t, c, 1)

	leader.release()
	leader.requireServed(t, true)
	for _, w := range waiters {
		w.requireServed(t)
		if w.entry != leader.entry {
			t.Fatalf("%s did not get the leader's corpus", w.name)
		}
	}
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 5, "stores": 2, "entries": 2, "singleflight_shared": 3})
}

// flightQueryFixture is a repository root whose corpus a held acquire leader
// builds without BM25 statistics while real queries run against it.
func flightQueryFixture(t *testing.T) (root string, c *CorpusCache, leader *flightCall) {
	t.Helper()
	prev := scanTimeout
	scanTimeout = 0 // parked queries must not depend on wall time
	t.Cleanup(func() { scanTimeout = prev })

	root = t.TempDir()
	corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket decision about caching")
	tickets, err := readTicketFiles(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	in := flightInputs()
	in.key, in.tickets = corpusCacheKey{root: root, scanCap: scanCap}, tickets
	in = flightDigest(in)
	c = flightCache(t, CorpusCacheLimits{})
	return root, c, flightLead(t, c, "leader", &flightCall{in: in})
}

type flightQuery struct {
	done <-chan struct{}
	res  Result
	err  error
}

func flightStartQuery(t *testing.T, root string, opts Options) *flightQuery {
	t.Helper()
	q := &flightQuery{}
	ctx, cancel := context.WithCancel(context.Background())
	q.done = flightGo(t, "query", cancel, func() { q.res, q.err = Query(ctx, wsgit.ExecRunner{}, root, opts) })
	return q
}

func (q *flightQuery) require(t *testing.T, want Result) {
	t.Helper()
	wstestutil.WaitSignal(t, "query to return", q.done)
	if q.err != nil || !reflect.DeepEqual(q.res, want) {
		t.Fatalf("waiting query = %+v, err %v; want uncached result %+v", q.res, q.err, want)
	}
}

func TestCorpusCacheFlightSharesWithQuery(t *testing.T) {
	for _, tc := range []struct {
		name      string
		texts     []string
		wantStats bool
	}{
		{"no text leaves stats unbuilt", []string{""}, false},
		{"each text scores itself", []string{"alpha", "beta"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, c, leader := flightQueryFixture(t)
			n := int64(len(tc.texts))
			wants := make([]Result, n)
			opts := make([]Options, n)
			calls := make([]*flightQuery, n)
			for i, text := range tc.texts {
				opts[i] = Options{Query: text, Detail: DetailFull, CommitSource: &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}}
				wants[i] = query(t, root, opts[i])
				opts[i].CorpusCache = c
				calls[i] = flightStartQuery(t, root, opts[i])
			}
			if n > 1 && reflect.DeepEqual(wants[0], wants[1]) {
				t.Fatal("fixture texts score alike")
			}
			flightWaitMisses(t, c, 1+n)
			leader.release()
			leader.requireServed(t, true)

			// Each page is checked after the earlier ones were overwritten, and
			// the retained corpus is checked after all of them were.
			for i, call := range calls {
				call.require(t, wants[i])
				flightOverwritePage(t, &call.res)
			}
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 1 + n, "stores": 1, "entries": 1, "singleflight_shared": n})
			if corpusOnlyEntry(t, c) != leader.entry {
				t.Fatal("retained corpus is not the shared one")
			}
			stats, ok := c.statsSnapshot(leader.entry)
			if ok != tc.wantStats {
				t.Fatalf("shared corpus has stats = %v, want %v", ok, tc.wantStats)
			}
			if got, want := c.Counters()["bytes"], corpusEntrySize(leader.entry.key, leader.entry.records, stats); got != want {
				t.Fatalf("accounted bytes = %d, want %d", got, want)
			}
			for i := range opts {
				if got := query(t, root, opts[i]); !reflect.DeepEqual(got, wants[i]) {
					t.Fatalf("a returned page aliased the shared corpus:\n got %+v\nwant %+v", got, wants[i])
				}
			}
			flightRequireCounts(t, c, map[string]int64{"hits": n, "misses": 1 + n, "stores": 1, "entries": 1, "singleflight_shared": n})
		})
	}
}

func flightOverwritePage(t *testing.T, res *Result) {
	t.Helper()
	wrote := false
	for i := range res.Threads {
		for _, rec := range res.Threads[i].Records {
			for _, s := range [][]string{rec.Paths, rec.Stems, rec.OtherStems} {
				for k := range s {
					s[k], wrote = "overwritten", true
				}
			}
		}
	}
	if !wrote {
		t.Fatal("fixture page has no slices to overwrite")
	}
}

func TestCorpusCacheFlightQueryMismatchBuildsOwnCorpus(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(t *testing.T, root string, set *CommitSet)
	}{
		{"commits", func(_ *testing.T, _ string, set *CommitSet) {
			set.Commits[0].Body = strings.Replace(set.Commits[0].Body, "alpha decision", "alpha reversal", 1)
		}},
		{"ticket body", func(t *testing.T, root string, _ *CommitSet) {
			corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket reversal about caching")
		}},
		{"truncation", func(_ *testing.T, _ string, set *CommitSet) { set.TruncatedAt = len(set.Commits) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, c, leader := flightQueryFixture(t)
			set := CommitSet{Commits: corpusCommits()}
			before := query(t, root, Options{Query: "alpha", CommitSource: &corpusFakeSource{set: set}})
			tc.change(t, root, &set)
			opts := Options{Query: "alpha", CommitSource: &corpusFakeSource{set: set}}
			want := query(t, root, opts)
			if reflect.DeepEqual(want, before) {
				t.Fatal("fixture change is not visible in the result")
			}
			opts.CorpusCache = c
			call := flightStartQuery(t, root, opts)
			flightWaitMisses(t, c, 2)
			leader.release()
			leader.requireServed(t, true)
			call.require(t, want)

			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 2, "stores": 1, "entries": 1})
			if corpusOnlyEntry(t, c) != leader.entry {
				t.Fatal("the mismatched waiter replaced the leader's corpus")
			}
			if _, ok := c.statsSnapshot(leader.entry); ok {
				t.Fatal("the mismatched waiter attached its statistics to the leader's corpus")
			}
		})
	}
}

// Every way a flight ends without a corpus to share makes its live waiters
// build for themselves, retaining nothing, and leaves the key buildable.
func TestCorpusCacheFlightWithoutSharedCorpus(t *testing.T) {
	boom := errors.New("boom")
	fail := func(context.Context, bool) (*corpusCacheEntry, error) { return nil, boom }
	explode := func(context.Context, bool) (*corpusCacheEntry, error) { panic("boom") }
	// Admitted by preflight, refused by the exact size.
	tight := CorpusCacheLimits{MaxBytes: flightEntry(t, flightInputs()).size - 1}
	for _, tc := range []struct {
		name      string
		limits    CorpusCacheLimits
		build     corpusBuildFunc
		act       func(c *CorpusCache, leader *flightCall) // while the leader is parked
		wantErr   error
		wantPanic any
		bypasses  int64 // per retaining build
	}{
		{name: "error", build: fail, wantErr: boom},
		{name: "panic", build: explode, wantPanic: "boom"},
		{name: "refused at store", limits: tight, bypasses: 1},
		{name: "clear", act: func(c *CorpusCache, _ *flightCall) { c.Clear() }},
		{name: "clear then leader cancel", wantErr: context.Canceled, act: func(c *CorpusCache, l *flightCall) { c.Clear(); l.cancel() }},
		{name: "leader cancel then clear", wantErr: context.Canceled, act: func(c *CorpusCache, l *flightCall) { l.cancel(); c.Clear() }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := flightCache(t, tc.limits)
			leader := flightLead(t, c, "leader", &flightCall{build: tc.build})
			waiters := []*flightCall{flightStart(t, c, "waiter 0", &flightCall{}), flightStart(t, c, "waiter 1", &flightCall{})}
			flightWaitMisses(t, c, 3)
			if tc.act != nil {
				tc.act(c, leader)
			}
			leader.release()
			leader.join(t)
			if !errors.Is(leader.err, tc.wantErr) || leader.panicked != tc.wantPanic {
				t.Fatalf("leader err %v, panic %v; want %v, %v", leader.err, leader.panicked, tc.wantErr, tc.wantPanic)
			}
			if tc.wantErr == nil && tc.wantPanic == nil {
				leader.requireServed(t, true)
			}
			leader.requireBuilds(t, true)
			for _, w := range waiters {
				w.requireServed(t, false)
			}
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 3, "bypasses": tc.bypasses})

			flightStart(t, c, "next caller", &flightCall{}).requireServed(t, true)
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 4, "bypasses": 2 * tc.bypasses, "stores": 1 - tc.bypasses, "entries": 1 - tc.bypasses})
		})
	}
}

// flightErrGate parks its first Err call, which for a leader is the one that
// opens preflight: registered, but not yet admitted.
type flightErrGate struct {
	context.Context
	once           sync.Once
	reached, leave chan struct{}
}

func (g *flightErrGate) Err() error {
	g.once.Do(func() {
		close(g.reached)
		<-g.leave
	})
	return g.Context.Err()
}

func TestCorpusCacheFlightPreflightRefusalFreesWaiters(t *testing.T) {
	c := flightCache(t, CorpusCacheLimits{MaxBytes: 1})
	gate := &flightErrGate{reached: make(chan struct{}), leave: make(chan struct{})}
	leave := sync.OnceFunc(func() { close(gate.leave) })
	leader := flightStart(t, c, "leader", &flightCall{hold: true, wrap: func(ctx context.Context) context.Context {
		gate.Context = ctx
		return gate
	}})
	t.Cleanup(leave) // runs before the leader's join
	wstestutil.WaitSignal(t, "leader to reach preflight", gate.reached)
	waiters := []*flightCall{flightStart(t, c, "waiter 0", &flightCall{}), flightStart(t, c, "waiter 1", &flightCall{})}
	flightWaitMisses(t, c, 3)

	// The leader stays parked in its build: nobody may queue behind a corpus
	// that can never be shared.
	leave()
	wstestutil.WaitSignal(t, "leader to build", leader.entered)
	for _, w := range waiters {
		w.requireServed(t, false)
	}
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 3, "bypasses": 1})
	flightStart(t, c, "next caller", &flightCall{}).requireServed(t, false)

	leader.release()
	leader.requireServed(t, false)
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 4, "bypasses": 2})
}

// flightDoneCounter counts Done calls. acquire makes one each time it starts
// waiting on a flight it has joined.
type flightDoneCounter struct {
	context.Context
	waits *atomic.Int64
}

func (d flightDoneCounter) Done() <-chan struct{} {
	d.waits.Add(1)
	return d.Context.Done()
}

func TestCorpusCacheFlightLeaderCancelHandsOff(t *testing.T) {
	c := flightCache(t, CorpusCacheLimits{})
	leader := flightLead(t, c, "leader", &flightCall{})
	var waits atomic.Int64
	waiters := make([]*flightCall, 3)
	for i := range waiters {
		waiters[i] = flightStart(t, c, fmt.Sprintf("waiter %d", i), &flightCall{hold: true, wrap: func(ctx context.Context) context.Context {
			return flightDoneCounter{ctx, &waits}
		}})
	}
	flightWaitMisses(t, c, 4)
	leader.cancel()
	leader.release()
	leader.requireCanceled(t, true)

	// Three first waits, then one more by each waiter that was not promoted.
	wstestutil.Wait(t, "two waiters to join the promoted one", func() (bool, string) {
		n := waits.Load()
		return n == 5, fmt.Sprintf("%d waits", n)
	})
	flightRequireInflight(t, c, 1)
	for _, w := range waiters {
		w.release()
	}
	promoted := 0
	for _, w := range waiters {
		w.join(t)
		if len(w.builds) > 0 {
			promoted++
			w.requireServed(t, true)
		} else {
			w.requireServed(t)
		}
		if w.entry != waiters[0].entry {
			t.Fatalf("%s got a different corpus", w.name)
		}
	}
	if promoted != 1 {
		t.Fatalf("%d waiters built after the leader left, want 1", promoted)
	}
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 4, "stores": 1, "entries": 1, "singleflight_shared": 2})
}

func TestCorpusCacheFlightWaiterCancel(t *testing.T) {
	c := flightCache(t, CorpusCacheLimits{})
	leader := flightLead(t, c, "leader", &flightCall{})
	quitter := flightStart(t, c, "canceled waiter", &flightCall{})
	// This context ends at its first Err call, which is the validation of the
	// shared corpus.
	late := flightStart(t, c, "waiter canceled in validation", &flightCall{wrap: func(ctx context.Context) context.Context {
		return &countdownContext{Context: ctx, err: context.Canceled, cancel: func() {}}
	}})
	patient := flightStart(t, c, "live waiter", &flightCall{})
	flightWaitMisses(t, c, 4)

	quitter.cancel()
	quitter.requireCanceled(t) // while the leader is still parked
	flightRequireInflight(t, c, 1)

	leader.release()
	leader.requireServed(t, true)
	late.requireCanceled(t)
	patient.requireServed(t)
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 4, "stores": 1, "entries": 1, "singleflight_shared": 1})
}

func TestCorpusCacheFlightLastCallerCancel(t *testing.T) {
	// Only its caller's cancellation ends this build.
	untilCanceled := func(ctx context.Context, _ bool) (*corpusCacheEntry, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	for _, leaderFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("leader first %v", leaderFirst), func(t *testing.T) {
			c := flightCache(t, CorpusCacheLimits{})
			leader := flightStart(t, c, "leader", &flightCall{build: untilCanceled})
			wstestutil.WaitSignal(t, "leader to build", leader.entered)
			waiter := flightStart(t, c, "waiter", &flightCall{build: untilCanceled})
			flightWaitMisses(t, c, 2)
			if leaderFirst {
				leader.cancel()
				leader.requireCanceled(t, true)
				wstestutil.WaitSignal(t, "waiter to take over", waiter.entered)
				waiter.cancel()
				waiter.requireCanceled(t, true)
			} else {
				waiter.cancel()
				waiter.requireCanceled(t)
				leader.cancel()
				leader.requireCanceled(t, true)
			}
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 2})

			flightStart(t, c, "next caller", &flightCall{}).requireServed(t, true)
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 1, "entries": 1})
		})
	}
}

func TestCorpusCacheFlightClearKeepsReplacement(t *testing.T) {
	for _, canceled := range []bool{false, true} {
		t.Run(fmt.Sprintf("old leader canceled %v", canceled), func(t *testing.T) {
			c := flightCache(t, CorpusCacheLimits{})
			old := flightLead(t, c, "old leader", &flightCall{})
			oldWaiter := flightStart(t, c, "old waiter", &flightCall{})
			flightWaitMisses(t, c, 2)
			c.Clear()
			flightRequireInflight(t, c, 0)
			replacement := flightLead(t, c, "replacement leader", &flightCall{})
			waiter := flightStart(t, c, "replacement waiter", &flightCall{})
			flightWaitMisses(t, c, 4)

			// The detached flight ends first. Its waiter returns while the
			// replacement is parked, so it did not wait for that one.
			if canceled {
				old.cancel()
			}
			old.release()
			if canceled {
				old.requireCanceled(t, true)
			} else {
				old.requireServed(t, true)
			}
			oldWaiter.requireServed(t, false)
			flightRequireInflight(t, c, 1)
			flightRequireCounts(t, c, map[string]int64{"misses": 4})

			replacement.release()
			replacement.requireServed(t, true)
			waiter.requireServed(t)
			if waiter.entry != replacement.entry || corpusOnlyEntry(t, c) != replacement.entry {
				t.Fatal("the replacement flight's corpus was not shared and retained")
			}
			flightRequireInflight(t, c, 0)
			flightRequireCounts(t, c, map[string]int64{"misses": 4, "stores": 1, "entries": 1, "singleflight_shared": 1})
		})
	}
}

func TestCorpusCacheFlightRecheck(t *testing.T) {
	in := flightInputs()
	outdatedIn := flightInputs()
	outdatedIn.commits = outdatedIn.commits[1:]
	outdatedIn = flightDigest(outdatedIn)
	valid, outdated := flightEntry(t, in), flightEntry(t, outdatedIn)

	// What a caller finds in the cache when it re-checks after its lookup.
	for _, tc := range []struct {
		name   string
		stored *corpusCacheEntry
		stale  *corpusCacheEntry
		reuse  bool
	}{
		{"valid entry stored since a miss", valid, nil, true},
		{"valid entry replaced the stale one", valid, outdated, true},
		{"outdated entry stored since a miss", outdated, nil, false},
		{"still the stale entry", outdated, outdated, false},
		// Contents that would validate show a known-stale entry is not
		// compared again.
		{"stale entry is not revalidated", valid, valid, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := flightCache(t, CorpusCacheLimits{})
			c.put(tc.stored)
			call := flightStart(t, c, "caller", &flightCall{stale: tc.stale})
			if tc.reuse {
				call.requireServed(t)
				if call.entry != tc.stored {
					t.Fatal("caller did not get the stored corpus")
				}
				flightRequireCounts(t, c, map[string]int64{"hits": 1, "stores": 1, "entries": 1})
			} else {
				call.requireServed(t, true)
				if corpusOnlyEntry(t, c) != call.entry || call.entry == tc.stored {
					t.Fatal("the rebuilt corpus did not replace the stored one")
				}
				flightRequireCounts(t, c, map[string]int64{"misses": 1, "stores": 2, "entries": 1})
			}
			flightRequireInflight(t, c, 0)
		})
	}

	t.Run("outdated entry does not block joining", func(t *testing.T) {
		c := flightCache(t, CorpusCacheLimits{})
		c.put(outdated)
		leader := flightLead(t, c, "leader", &flightCall{stale: outdated})
		waiters := []*flightCall{
			flightStart(t, c, "waiter knowing it is stale", &flightCall{stale: outdated}),
			flightStart(t, c, "waiter finding it", &flightCall{}),
		}
		flightWaitMisses(t, c, 3)
		leader.release()
		leader.requireServed(t, true)
		for _, w := range waiters {
			w.requireServed(t)
		}
		flightRequireInflight(t, c, 0)
		flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 2, "entries": 1, "singleflight_shared": 2})
	})

	t.Run("canceled validation counts nothing", func(t *testing.T) {
		c := flightCache(t, CorpusCacheLimits{})
		c.put(valid)
		call := flightStart(t, c, "caller", &flightCall{wrap: func(ctx context.Context) context.Context {
			return &countdownContext{Context: ctx, err: context.Canceled, cancel: func() {}}
		}})
		call.requireCanceled(t)
		flightRequireInflight(t, c, 0)
		flightRequireCounts(t, c, map[string]int64{"stores": 1, "entries": 1})
	})

	t.Run("restarted waiter keeps its miss", func(t *testing.T) {
		c := flightCache(t, CorpusCacheLimits{})
		// The test owns the flight, so an entry can appear before it ends the
		// way a canceled leader does.
		_, flight, leads := c.joinFlight(in.key, nil, false)
		if !leads {
			t.Fatal("no flight registered")
		}
		waiter := flightStart(t, c, "waiter", &flightCall{})
		flightWaitMisses(t, c, 2)
		c.put(valid)
		c.endFlight(flight, nil, true)
		waiter.requireServed(t)
		if waiter.entry != valid {
			t.Fatal("restarted waiter did not get the stored corpus")
		}
		flightRequireInflight(t, c, 0)
		flightRequireCounts(t, c, map[string]int64{"misses": 2, "stores": 1, "entries": 1})
	})
}
