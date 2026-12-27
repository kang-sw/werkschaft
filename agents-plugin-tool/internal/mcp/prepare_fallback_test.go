package mcp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// prepareFakeClock moves only by Advance, which fires every due timer before
// it returns.
type prepareFakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers []*prepareFakeTimer
}

type prepareFakeTimer struct {
	clock  *prepareFakeClock
	at     time.Time
	c      chan time.Time
	active bool
}

func newPrepareFakeClock() *prepareFakeClock {
	return &prepareFakeClock{now: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
}

func (c *prepareFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *prepareFakeClock) NewTimer(d time.Duration) PrepareTimer {
	c.mu.Lock()
	defer c.mu.Unlock()
	timer := &prepareFakeTimer{clock: c, at: c.now.Add(d), c: make(chan time.Time, 1), active: true}
	c.timers = append(c.timers, timer)
	return timer
}

func (c *prepareFakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	for _, timer := range c.timers {
		if timer.active && !timer.at.After(c.now) {
			timer.active = false
			timer.c <- c.now
		}
	}
}

func (c *prepareFakeClock) activeTimers() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := 0
	for _, timer := range c.timers {
		if timer.active {
			n++
		}
	}
	return n
}

func (t *prepareFakeTimer) C() <-chan time.Time { return t.c }

func (t *prepareFakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	was := t.active
	t.active = false
	return was
}

var prepareTestCandidates = []PrepareCandidate{
	{Step: "one", Backend: "b1", Model: "m1"}, {Step: "two", Backend: "b2", Model: "m2"}, {Step: "three", Backend: "b3", Model: "m3"},
}

type prepareAttemptFunc func(ctx context.Context, markStarted func()) (string, error)

// runPrepareScript runs one scripted attempt per candidate and returns the
// steps tried. An attempt past the script fails the test.
func runPrepareScript(t *testing.T, ctx context.Context, clock *prepareFakeClock, opts PrepareFallbackOptions, script ...prepareAttemptFunc) (string, PrepareCandidate, []string, error) {
	t.Helper()
	opts.Clock = clock
	var tried []string
	value, candidate, err := RunPrepareFallback(ctx, prepareTestCandidates, opts,
		func(ctx context.Context, c PrepareCandidate, markStarted func()) (string, error) {
			tried = append(tried, c.Step)
			if len(tried) > len(script) {
				t.Errorf("unexpected attempt on %s", c.Step)
				return "", errors.New("unexpected attempt")
			}
			return script[len(tried)-1](ctx, markStarted)
		})
	if n := clock.activeTimers(); n != 0 {
		t.Errorf("%d timers left running", n)
	}
	return value, candidate, tried, err
}

func prepareSucceed(value string) prepareAttemptFunc {
	return func(context.Context, func()) (string, error) { return value, nil }
}

func prepareFail(err error) prepareAttemptFunc {
	return func(context.Context, func()) (string, error) { return "", err }
}

func expectPrepareSteps(t *testing.T, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Fatalf("tried %q, want %q", got, want)
	}
}

func TestRunPrepareFallbackStartupCapFailsOver(t *testing.T) {
	t.Parallel()
	clock := newPrepareFakeClock()
	start := clock.Now()
	value, candidate, tried, err := runPrepareScript(t, context.Background(), clock, PrepareFallbackOptions{},
		func(ctx context.Context, markStarted func()) (string, error) {
			clock.Advance(DefaultPrepareStartupCap - time.Nanosecond)
			if clock.activeTimers() != 2 {
				t.Error("the startup cap fired early")
			}
			clock.Advance(time.Nanosecond)
			wstestutil.WaitSignal(t, "startup cap cancels the attempt", ctx.Done())
			if cause := context.Cause(ctx); !errors.Is(cause, ErrPrepareStartupTimeout) {
				t.Errorf("cause = %v", cause)
			}
			markStarted() // too late to revive the attempt
			return "", ctx.Err()
		},
		func(ctx context.Context, _ func()) (string, error) {
			if at, ok := ctx.Deadline(); !ok || !at.Equal(start.Add(DefaultPrepareTimeout)) {
				t.Errorf("second attempt deadline = %v, want the chain's", at)
			}
			return "ok", nil
		})
	if err != nil || value != "ok" || candidate.Step != "two" {
		t.Fatalf("got %q from %+v, %v", value, candidate, err)
	}
	expectPrepareSteps(t, tried, "one", "two")
}

func TestRunPrepareFallbackStartedAttemptOutlivesStartupCap(t *testing.T) {
	t.Parallel()
	clock := newPrepareFakeClock()
	value, candidate, tried, err := runPrepareScript(t, context.Background(), clock, PrepareFallbackOptions{},
		func(ctx context.Context, markStarted func()) (string, error) {
			clock.Advance(DefaultPrepareStartupCap - time.Second)
			var wg sync.WaitGroup
			for range 8 {
				wg.Add(1)
				go func() { defer wg.Done(); markStarted() }()
			}
			wg.Wait()
			if n := clock.activeTimers(); n != 1 {
				t.Errorf("%d timers after markStarted, want the chain timer alone", n)
			}
			clock.Advance(2 * time.Minute)
			return "slow", ctx.Err()
		})
	if err != nil || value != "slow" || candidate.Step != "one" {
		t.Fatalf("got %q from %+v, %v", value, candidate, err)
	}
	expectPrepareSteps(t, tried, "one")
}

// markStarted wins when the cap timer fired but was not handled yet.
func TestPrepareAttemptGuardStartedIgnoresFiredCap(t *testing.T) {
	t.Parallel()
	clock := newPrepareFakeClock()
	opts := PrepareFallbackOptions{Clock: clock}.withDefaults()
	guard := newPrepareAttemptGuard(context.Background(), opts, clock.Now().Add(opts.TotalBudget), opts.TotalBudget)
	guard.markStarted()
	if guard.expire(ErrPrepareStartupTimeout) || guard.ctx.Err() != nil {
		t.Fatal("a started attempt was ended by the startup cap")
	}
	if err := guard.finish(); err != nil {
		t.Fatalf("finish = %v", err)
	}
}

func TestRunPrepareFallbackRetryableErrors(t *testing.T) {
	t.Parallel()
	for _, reason := range []string{"unavailable", "spawn", "auth", "quota", "rate_limit", "transport", "malformed_selector_json"} {
		cause := errors.New(reason + " failure")
		value, _, tried, err := runPrepareScript(t, context.Background(), newPrepareFakeClock(), PrepareFallbackOptions{},
			prepareFail(fmt.Errorf("attempt: %w", MarkPrepareRetryable(reason, cause))), prepareSucceed("ok"))
		if err != nil || value != "ok" {
			t.Fatalf("%s: got %q, %v", reason, value, err)
		}
		expectPrepareSteps(t, tried, "one", "two")
	}

	// A started attempt that hits its own timeout falls back on what is left.
	clock := newPrepareFakeClock()
	_, _, tried, err := runPrepareScript(t, context.Background(), clock, PrepareFallbackOptions{},
		func(_ context.Context, markStarted func()) (string, error) {
			markStarted()
			clock.Advance(time.Minute)
			return "", MarkPrepareRetryable("attempt_timeout", context.DeadlineExceeded)
		}, prepareSucceed("ok"))
	if err != nil {
		t.Fatal(err)
	}
	expectPrepareSteps(t, tried, "one", "two")

	last := errors.New("last")
	retry := prepareFail(MarkPrepareRetryable("quota", errors.New("quota")))
	_, candidate, tried, err := runPrepareScript(t, context.Background(), newPrepareFakeClock(), PrepareFallbackOptions{},
		retry, retry, prepareFail(MarkPrepareRetryable("quota", last)))
	if !errors.Is(err, last) || candidate.Step != "three" {
		t.Fatalf("exhausted = %+v, %v", candidate, err)
	}
	expectPrepareSteps(t, tried, "one", "two", "three")
}

func TestPrepareRetryableClassification(t *testing.T) {
	t.Parallel()
	cause := errors.New("cause")
	marked := MarkPrepareRetryable("quota", cause)
	if !IsPrepareRetryable(marked) || !errors.Is(marked, cause) || marked.Error() != "retryable (quota): cause" {
		t.Fatalf("marked = %v", marked)
	}
	if MarkPrepareRetryable("quota", nil) != nil {
		t.Fatal("a nil error became a failure")
	}
	for _, err := range []error{nil, cause, context.Canceled, context.DeadlineExceeded} {
		if IsPrepareRetryable(err) {
			t.Errorf("%v is retryable without a mark", err)
		}
	}
}

func TestRunPrepareFallbackUnclassifiedErrorFailsFast(t *testing.T) {
	t.Parallel()
	bug := errors.New("bug")
	_, candidate, tried, err := runPrepareScript(t, context.Background(), newPrepareFakeClock(), PrepareFallbackOptions{}, prepareFail(bug))
	if !errors.Is(err, bug) || candidate.Step != "one" {
		t.Fatalf("got %+v, %v", candidate, err)
	}
	expectPrepareSteps(t, tried, "one")

	classify := func(err error) bool { return errors.Is(err, bug) }
	_, _, tried, err = runPrepareScript(t, context.Background(), newPrepareFakeClock(), PrepareFallbackOptions{Classify: classify},
		prepareFail(bug), prepareFail(MarkPrepareRetryable("quota", errors.New("quota"))))
	if !IsPrepareRetryable(err) {
		t.Fatalf("override result = %v, want the second attempt's error", err)
	}
	expectPrepareSteps(t, tried, "one", "two")
}

func TestRunPrepareFallbackCallerContextEnds(t *testing.T) {
	t.Parallel()
	opts := PrepareFallbackOptions{Classify: func(error) bool { return true }}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	_, _, tried, err := runPrepareScript(t, ctx, newPrepareFakeClock(), opts,
		func(attemptCtx context.Context, _ func()) (string, error) {
			cancel()
			wstestutil.WaitSignal(t, "caller cancellation reaches the attempt", attemptCtx.Done())
			return "", MarkPrepareRetryable("transport", errors.New("cut"))
		})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	expectPrepareSteps(t, tried, "one")

	_, _, tried, err = runPrepareScript(t, ctx, newPrepareFakeClock(), opts)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled before the start = %v", err)
	}
	expectPrepareSteps(t, tried)

	expired, stop := wstestutil.ShortTimeoutContext(t, time.Millisecond)
	defer stop()
	_, _, tried, err = runPrepareScript(t, expired, newPrepareFakeClock(), opts,
		func(attemptCtx context.Context, _ func()) (string, error) {
			wstestutil.WaitSignal(t, "caller deadline reaches the attempt", attemptCtx.Done())
			return "", errors.New("cut")
		})
	if !errors.Is(err, context.DeadlineExceeded) || len(tried) > 1 {
		t.Fatalf("caller deadline = %v after %q", err, tried)
	}
}

func TestRunPrepareFallbackTotalDeadline(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name          string
		opts          PrepareFallbackOptions
		first, second time.Duration
	}{
		{"default", PrepareFallbackOptions{}, 100 * time.Second, 80 * time.Second},
		{"max budget lowers", PrepareFallbackOptions{TotalBudget: 180 * time.Second, MaxBudget: 170 * time.Second}, 100 * time.Second, 70 * time.Second},
		{"max budget never raises", PrepareFallbackOptions{TotalBudget: 60 * time.Second, MaxBudget: 170 * time.Second}, 40 * time.Second, 20 * time.Second},
		{"startup cap within what is left", PrepareFallbackOptions{TotalBudget: 30 * time.Second}, 20 * time.Second, 10 * time.Second},
	} {
		clock := newPrepareFakeClock()
		_, candidate, tried, err := runPrepareScript(t, context.Background(), clock, tc.opts,
			func(_ context.Context, markStarted func()) (string, error) {
				markStarted()
				clock.Advance(tc.first)
				return "", MarkPrepareRetryable("quota", errors.New("quota"))
			},
			func(ctx context.Context, markStarted func()) (string, error) {
				if tc.second > DefaultPrepareStartupCap {
					markStarted()
				}
				clock.Advance(tc.second - time.Nanosecond)
				if clock.activeTimers() != 1 {
					t.Errorf("%s: the chain deadline came early", tc.name)
				}
				clock.Advance(time.Nanosecond)
				wstestutil.WaitSignal(t, "chain deadline cancels the attempt", ctx.Done())
				return "", MarkPrepareRetryable("transport", ctx.Err())
			})
		if !errors.Is(err, context.DeadlineExceeded) || candidate.Step != "two" {
			t.Fatalf("%s: got %+v, %v", tc.name, candidate, err)
		}
		expectPrepareSteps(t, tried, "one", "two")
	}
}

func TestRunPrepareFallbackEmptyChainAndRealClock(t *testing.T) {
	t.Parallel()
	attempt := func(_ context.Context, c PrepareCandidate, markStarted func()) (string, error) {
		markStarted()
		return c.Model, nil
	}
	if _, _, err := RunPrepareFallback(context.Background(), nil, PrepareFallbackOptions{}, attempt); !errors.Is(err, ErrNoPrepareCandidate) {
		t.Fatalf("empty chain = %v", err)
	}
	value, candidate, err := RunPrepareFallback(context.Background(), prepareTestCandidates, PrepareFallbackOptions{}, attempt)
	if err != nil || value != "m1" || candidate != prepareTestCandidates[0] {
		t.Fatalf("real clock = %q, %+v, %v", value, candidate, err)
	}
}

func TestRunPrepareFallbackPanicReleasesTimers(t *testing.T) {
	t.Parallel()
	clock := newPrepareFakeClock()
	defer func() {
		if recover() == nil || clock.activeTimers() != 0 {
			t.Errorf("panic lost or %d timers left", clock.activeTimers())
		}
	}()
	_, _, _ = RunPrepareFallback(context.Background(), prepareTestCandidates, PrepareFallbackOptions{Clock: clock},
		func(context.Context, PrepareCandidate, func()) (string, error) { panic("attempt") })
}
