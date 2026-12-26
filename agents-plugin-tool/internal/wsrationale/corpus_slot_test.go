package wsrationale

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// slotFixture returns a cache and n repository roots, so n corpus keys, whose
// tickets differ.
func slotFixture(t *testing.T, limits CorpusCacheLimits, n int) (*CorpusCache, []string) {
	t.Helper()
	prev := scanTimeout
	scanTimeout = 0 // parked queries must not depend on wall time
	t.Cleanup(func() { scanTimeout = prev })

	roots := make([]string, n)
	for i := range roots {
		roots[i] = t.TempDir()
		corpusWriteTicket(t, roots[i], "ready", "260101-feat-alpha", fmt.Sprintf("alpha ticket decision of root %d", i))
	}
	return flightCache(t, limits), roots
}

func slotOptions(c *CorpusCache) Options {
	return Options{Query: "alpha", Detail: DetailFull, CorpusCache: c,
		CommitSource: &corpusFakeSource{set: CommitSet{Commits: corpusCommits()}}}
}

// slotTake occupies the build slot until release, which also reports a slot
// that somebody else gave back meanwhile.
func slotTake(t *testing.T, c *CorpusCache) (release func()) {
	t.Helper()
	select {
	case c.buildSlot <- struct{}{}:
	default:
		t.Fatal("build slot is taken")
	}
	release = sync.OnceFunc(func() {
		select {
		case <-c.buildSlot:
		default:
			t.Error("build slot was released by a caller that did not hold it")
		}
	})
	t.Cleanup(release)
	return release
}

func slotRequireFree(t *testing.T, c *CorpusCache) {
	t.Helper()
	if n := len(c.buildSlot); n != 0 {
		t.Fatalf("build slot holds %d tokens after all builds returned", n)
	}
	flightRequireInflight(t, c, 0)
}

// slotWaitBuilds returns once n builds found the slot taken. A build counted
// while the slot stays taken cannot start.
func slotWaitBuilds(t *testing.T, c *CorpusCache, n int64) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d builds to queue", n), func() (bool, string) {
		counts := c.Counters()
		return counts["build_waits"] == n, fmt.Sprint(counts)
	})
}

// slotQuery is a real query whose context the test can cancel or observe.
type slotQuery struct {
	flightQuery
	cancel context.CancelFunc
}

func slotStartQuery(t *testing.T, c *CorpusCache, root string, wrap func(context.Context) context.Context) *slotQuery {
	t.Helper()
	q := &slotQuery{}
	ctx, cancel := context.WithCancel(context.Background())
	if wrap != nil {
		ctx = wrap(ctx)
	}
	q.cancel = cancel
	q.done = flightGo(t, "query", cancel, func() { q.res, q.err = Query(ctx, wsgit.ExecRunner{}, root, slotOptions(c)) })
	return q
}

func (q *slotQuery) requireCanceled(t *testing.T) {
	t.Helper()
	wstestutil.WaitSignal(t, "canceled query to return", q.done)
	if !errors.Is(q.err, context.Canceled) || !reflect.DeepEqual(q.res, Result{}) {
		t.Fatalf("canceled query = %+v, err %v; want context.Canceled", q.res, q.err)
	}
}

// slotErrHook runs onErr at every cancellation checkpoint of a query, which
// always run on the query's goroutine without CorpusCache.mu.
type slotErrHook struct {
	context.Context
	onErr func()
}

func (h slotErrHook) Err() error {
	h.onErr()
	return h.Context.Err()
}

func TestCorpusCacheBuildOneAtATimeAcrossKeys(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 2)
	wants := []Result{query(t, roots[0], slotOptions(nil)), query(t, roots[1], slotOptions(nil))}
	if reflect.DeepEqual(wants[0], wants[1]) {
		t.Fatal("fixture roots have the same result")
	}

	// The first query parks at its second checkpoint under the slot. The first
	// one follows the grant, so this one is inside the build.
	var parked, overlapped atomic.Bool
	reached, gate := make(chan struct{}), make(chan struct{})
	leave := sync.OnceFunc(func() {
		parked.Store(false)
		close(gate)
	})
	checkpoints := 0
	first := slotStartQuery(t, c, roots[0], func(ctx context.Context) context.Context {
		return slotErrHook{ctx, func() {
			if len(c.buildSlot) == 0 {
				return
			}
			if checkpoints++; checkpoints == 2 {
				parked.Store(true)
				close(reached)
				<-gate
			}
		}}
	})
	t.Cleanup(leave) // runs before the first query's join
	wstestutil.WaitSignal(t, "first query to build", reached)

	// Once counted as waiting, the second query passes no checkpoint until it
	// is granted the slot.
	second := slotStartQuery(t, c, roots[1], func(ctx context.Context) context.Context {
		return slotErrHook{ctx, func() {
			if c.Counters()["build_waits"] > 0 && parked.Load() {
				overlapped.Store(true)
			}
		}}
	})
	slotWaitBuilds(t, c, 1)
	flightRequireInflight(t, c, 2)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "build_waits": 1})

	leave()
	first.require(t, wants[0])
	second.require(t, wants[1])
	if overlapped.Load() {
		t.Fatal("the second corpus was built while the first build was running")
	}
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "stores": 2, "entries": 2, "build_waits": 1})
}

func TestCorpusCacheBuildSlotNotTakenByHitsAndJoins(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 2)
	wants := []Result{query(t, roots[0], slotOptions(nil)), query(t, roots[1], slotOptions(nil))}
	flightStartQuery(t, roots[0], slotOptions(c)).require(t, wants[0])
	release := slotTake(t, c)

	flightStartQuery(t, roots[0], slotOptions(c)).require(t, wants[0]) // while the slot is taken
	flightRequireCounts(t, c, map[string]int64{"hits": 1, "misses": 1, "stores": 1, "entries": 1})

	calls := make([]*flightQuery, 3)
	for i := range calls {
		calls[i] = flightStartQuery(t, roots[1], slotOptions(c))
	}
	flightWaitMisses(t, c, 4)
	slotWaitBuilds(t, c, 1)
	release()
	for _, call := range calls {
		call.require(t, wants[1])
	}
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"hits": 1, "misses": 4, "stores": 2, "entries": 2, "singleflight_shared": 2, "build_waits": 1})
}

func TestCorpusCacheBuildSlotQueuedCancel(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 2)
	release := slotTake(t, c)
	quitter := slotStartQuery(t, c, roots[0], nil)
	patient := slotStartQuery(t, c, roots[1], nil)
	slotWaitBuilds(t, c, 2)

	quitter.cancel()
	quitter.requireCanceled(t) // while the slot is still taken
	flightRequireInflight(t, c, 1)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "build_waits": 2})

	release()
	patient.require(t, query(t, roots[1], slotOptions(nil)))
	slotRequireFree(t, c)
	flightStartQuery(t, roots[0], slotOptions(c)).require(t, query(t, roots[0], slotOptions(nil)))
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 2, "entries": 2, "build_waits": 2})
}

func TestCorpusCacheBuildSlotLeaderCancelHandsOff(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
	want := query(t, roots[0], slotOptions(nil))
	release := slotTake(t, c)
	leader := slotStartQuery(t, c, roots[0], nil)
	slotWaitBuilds(t, c, 1)
	var waits atomic.Int64
	waiters := make([]*slotQuery, 2)
	for i := range waiters {
		waiters[i] = slotStartQuery(t, c, roots[0], func(ctx context.Context) context.Context {
			return flightDoneCounter{ctx, &waits}
		})
	}
	flightWaitMisses(t, c, 3)

	leader.cancel()
	leader.requireCanceled(t)
	slotWaitBuilds(t, c, 2) // the promoted waiter queues as a build of its own
	// Each waiter waited on the first flight. Then one waits for the slot and
	// the other for the new flight.
	wstestutil.Wait(t, "both waiters to wait again", func() (bool, string) {
		n := waits.Load()
		return n == 4, fmt.Sprintf("%d waits", n)
	})
	flightRequireInflight(t, c, 1)

	release()
	for _, w := range waiters {
		w.require(t, want)
	}
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 1, "entries": 1, "singleflight_shared": 1, "build_waits": 2})
}

func TestCorpusCacheBuildSlotSurvivesClear(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
	want := query(t, roots[0], slotOptions(nil))
	slot := c.buildSlot
	release := slotTake(t, c)
	detached := flightStartQuery(t, roots[0], slotOptions(c))
	slotWaitBuilds(t, c, 1)

	c.Clear()
	if c.buildSlot != slot || len(slot) != 1 {
		t.Fatal("Clear replaced or released the build slot")
	}
	flightRequireCounts(t, c, map[string]int64{"misses": 1, "build_waits": 1})
	replacement := flightStartQuery(t, roots[0], slotOptions(c))
	slotWaitBuilds(t, c, 2) // still excluded by the build from before Clear

	release()
	detached.require(t, want)
	replacement.require(t, want)
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "stores": 1, "entries": 1, "build_waits": 2})
}

func TestCorpusCacheBuildSlotUsedByUnsharedBuilds(t *testing.T) {
	t.Run("oversize", func(t *testing.T) {
		c, roots := slotFixture(t, CorpusCacheLimits{MaxBytes: 1}, 1)
		want := query(t, roots[0], slotOptions(nil))
		release := slotTake(t, c)
		// A refused corpus leaves no flight, so both queries build.
		calls := make([]*flightQuery, 2)
		for i := range calls {
			calls[i] = flightStartQuery(t, roots[0], slotOptions(c))
			slotWaitBuilds(t, c, int64(i+1))
			flightRequireInflight(t, c, 0)
		}
		release()
		for _, call := range calls {
			call.require(t, want)
		}
		slotRequireFree(t, c)
		flightRequireCounts(t, c, map[string]int64{"misses": 2, "bypasses": 2, "build_waits": 2})
	})

	t.Run("mismatched waiter", func(t *testing.T) {
		// The fixture's leader builds outside the slot, so only the waiter's
		// own build can queue.
		root, c, leader := flightQueryFixture(t)
		corpusWriteTicket(t, root, "ready", "260101-feat-alpha", "alpha ticket reversal about caching")
		release := slotTake(t, c)
		call := flightStartQuery(t, root, slotOptions(c))
		flightWaitMisses(t, c, 2)
		leader.release()
		leader.requireServed(t, true)
		slotWaitBuilds(t, c, 1)
		release()
		call.require(t, query(t, root, slotOptions(nil)))
		slotRequireFree(t, c)
		flightRequireCounts(t, c, map[string]int64{"misses": 2, "stores": 1, "entries": 1, "build_waits": 1})
	})
}

func TestCorpusCacheBuildSlotReleasedOnFailure(t *testing.T) {
	boom := errors.New("boom")
	for _, tc := range []struct {
		name      string
		build     func() (*corpusCacheEntry, error)
		wantErr   error
		wantPanic any
	}{
		{"error", func() (*corpusCacheEntry, error) { return nil, boom }, boom, nil},
		{"panic", func() (*corpusCacheEntry, error) { panic("boom") }, nil, "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
			entered, gate := make(chan struct{}), make(chan struct{})
			leave := sync.OnceFunc(func() { close(gate) })
			var err error
			var panicked any
			failed := flightGo(t, "failing build", leave, func() {
				defer func() { panicked = recover() }()
				_, err = c.withBuildSlot(context.Background(), func() (*corpusCacheEntry, error) {
					close(entered)
					<-gate
					return tc.build()
				})
			})
			wstestutil.WaitSignal(t, "failing build to start", entered)
			next := flightStartQuery(t, roots[0], slotOptions(c))
			slotWaitBuilds(t, c, 1)

			leave()
			wstestutil.WaitSignal(t, "failing build to return", failed)
			if err != tc.wantErr || panicked != tc.wantPanic {
				t.Fatalf("failing build: err %v, panic %v; want %v, %v", err, panicked, tc.wantErr, tc.wantPanic)
			}
			next.require(t, query(t, roots[0], slotOptions(nil)))
			slotRequireFree(t, c)
			flightRequireCounts(t, c, map[string]int64{"misses": 1, "stores": 1, "entries": 1, "build_waits": 1})
		})
	}
}

// A context that has ended by the time of the grant gives the slot back
// without building. Only a deadline that ended a wait for the slot is marked.
func TestCorpusCacheBuildSlotGrantRacesContextEnd(t *testing.T) {
	for _, tc := range []struct {
		name   string
		queued bool
		end    error
		want   error
	}{
		{"free slot deadline", false, context.DeadlineExceeded, context.DeadlineExceeded},
		{"free slot cancel", false, context.Canceled, context.Canceled},
		{"queued deadline", true, context.DeadlineExceeded, errBuildSlotDeadline},
		{"queued cancel", true, context.Canceled, context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := flightCache(t, CorpusCacheLimits{})
			release := func() {}
			var waits int64
			if tc.queued {
				release, waits = slotTake(t, c), 1
			}
			// Done never fires, so the grant always wins the race and only Err
			// reports the end.
			ctx := &countdownContext{Context: context.Background(), err: tc.end, cancel: func() {}}
			built := false
			var err error
			done := flightGo(t, "build", release, func() {
				_, err = c.withBuildSlot(ctx, func() (*corpusCacheEntry, error) {
					built = true
					return nil, nil
				})
			})
			slotWaitBuilds(t, c, waits)
			release()
			wstestutil.WaitSignal(t, "build to return", done)
			if err != tc.want || !errors.Is(err, tc.end) || built {
				t.Fatalf("err %v, built %v; want %v and no build", err, built, tc.want)
			}
			slotRequireFree(t, c)
			flightRequireCounts(t, c, map[string]int64{"build_waits": waits})
		})
	}
}

// slotDeadlineContext reports the end of its parent as an expired deadline, so
// canceling the parent is a deadline that fires on demand.
type slotDeadlineContext struct{ context.Context }

func (d slotDeadlineContext) Err() error {
	if d.Context.Err() != nil {
		return context.DeadlineExceeded
	}
	return nil
}

// slotRequireAdvice checks which advice a deadline error gives: to retry after
// a wait for the build slot, else to narrow the query.
func slotRequireAdvice(t *testing.T, err error, retry bool) {
	t.Helper()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v; want context.DeadlineExceeded", err)
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "retry") != retry || strings.Contains(msg, "indexes") != retry || strings.Contains(msg, "narrow") == retry {
		t.Fatalf("wrong advice in %q; want retry %v", err, retry)
	}
}

func (q *slotQuery) requireDeadline(t *testing.T, retry bool) {
	t.Helper()
	wstestutil.WaitSignal(t, "expired query to return", q.done)
	if !reflect.DeepEqual(q.res, Result{}) {
		t.Fatalf("expired query returned %+v", q.res)
	}
	slotRequireAdvice(t, q.err, retry)
}

func TestCorpusCacheBuildSlotQueuedDeadline(t *testing.T) {
	c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
	want := query(t, roots[0], slotOptions(nil))
	deadline := func(ctx context.Context) context.Context { return slotDeadlineContext{ctx} }
	release := slotTake(t, c)
	leader := slotStartQuery(t, c, roots[0], deadline)
	slotWaitBuilds(t, c, 1)
	waiter := slotStartQuery(t, c, roots[0], deadline)
	flightWaitMisses(t, c, 2)

	leader.cancel()
	leader.requireDeadline(t, true) // while the slot is still taken
	slotWaitBuilds(t, c, 2)         // the waiter leads a flight of its own
	flightRequireInflight(t, c, 1)
	waiter.cancel()
	waiter.requireDeadline(t, true)
	flightRequireInflight(t, c, 0)
	flightRequireCounts(t, c, map[string]int64{"misses": 2, "build_waits": 2})

	release()
	slotStartQuery(t, c, roots[0], deadline).require(t, want)
	slotRequireFree(t, c)
	flightRequireCounts(t, c, map[string]int64{"misses": 3, "stores": 1, "entries": 1, "build_waits": 2})
}

// A deadline that ends the query's own build is a scan timeout, even if the
// build had to wait for the slot.
func TestCorpusCacheBuildSlotDeadlineInOwnBuild(t *testing.T) {
	for _, queued := range []bool{false, true} {
		t.Run(fmt.Sprintf("queued %v", queued), func(t *testing.T) {
			c, roots := slotFixture(t, CorpusCacheLimits{}, 1)
			release := func() {}
			var waits int64
			if queued {
				release, waits = slotTake(t, c), 1
			}
			// The first checkpoint under the query's own slot follows the grant,
			// so the second one is inside the build.
			var own atomic.Bool
			own.Store(!queued)
			checkpoints := 0
			q := slotStartQuery(t, c, roots[0], func(ctx context.Context) context.Context {
				ctx, expire := context.WithCancel(ctx)
				t.Cleanup(expire)
				return slotErrHook{slotDeadlineContext{ctx}, func() {
					if !own.Load() || len(c.buildSlot) == 0 {
						return
					}
					if checkpoints++; checkpoints == 2 {
						expire()
					}
				}}
			})
			slotWaitBuilds(t, c, waits)
			// A queued query passes no checkpoint until it is granted the slot.
			own.Store(true)
			release()

			q.requireDeadline(t, false)
			if checkpoints < 2 {
				t.Fatalf("query ended after %d checkpoints under the slot; want it inside the build", checkpoints)
			}
			slotRequireFree(t, c)
			flightRequireCounts(t, c, map[string]int64{"misses": 1, "build_waits": waits})
		})
	}
}

// The advice depends on where the deadline ended the query, not on whose
// deadline it was, and a canceled caller stays canceled.
func TestCorpusCacheBuildSlotDeadlineClassified(t *testing.T) {
	const budget = 20 * time.Second
	live := context.Background()
	expired := newCountdownContext(0, context.DeadlineExceeded)
	for _, tc := range []struct {
		name         string
		parent, scan context.Context
		internal     bool
	}{
		{"internal timeout", live, expired, true},
		{"caller deadline", expired, expired, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, in := range []error{errBuildSlotDeadline, context.DeadlineExceeded} {
				err := classifyScanError(tc.parent, tc.scan, budget, in)
				slotRequireAdvice(t, err, in == errBuildSlotDeadline)
				if strings.Contains(err.Error(), budget.String()) != tc.internal {
					t.Fatalf("%q; want the internal budget named: %v", err, tc.internal)
				}
			}
		})
	}

	t.Run("caller canceled", func(t *testing.T) {
		canceled := newCountdownContext(0, context.Canceled)
		err := classifyScanError(canceled, expired, budget, errBuildSlotDeadline)
		if !errors.Is(err, context.Canceled) || strings.Contains(err.Error(), "timed out") {
			t.Fatalf("err %v; want context.Canceled and no timeout", err)
		}
	})
}
