package wstestutil

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	// localWaitBudget and ciWaitBudget are the global positive-wait budgets.
	localWaitBudget = time.Minute
	ciWaitBudget    = 3 * time.Minute
	// waitTimeoutEnv overrides the global budget (time.ParseDuration syntax).
	waitTimeoutEnv = "WS_TEST_WAIT_TIMEOUT"

	waitPollInterval = 10 * time.Millisecond
	// waitDeadlineReserve is left before t.Deadline() so a failed wait still
	// reports through t.Fatal and runs cleanup before -test.timeout panics.
	waitDeadlineReserve = 5 * time.Second
	// waitTightBudgetCap bounds the budget when at most waitDeadlineReserve
	// remains; the budget is then min(waitTightBudgetCap, remaining/4).
	waitTightBudgetCap     = 100 * time.Millisecond
	waitBreadcrumbInterval = 30 * time.Second
	shortTimeoutMax        = 2 * time.Second
)

type waitBudget struct {
	start    time.Time
	deadline time.Time
	duration time.Duration
	mode     string
	clamped  bool
}

func ciWaitScale(ci string) int {
	switch strings.ToLower(ci) {
	case "", "false", "0":
		return 1
	default:
		return 3
	}
}

// makeWaitBudget is the pure budget computation. A positive requested budget
// is a legacy caller budget: requested × ciWaitScale(ci), ignoring override.
// Otherwise the global budget applies (1m local, 3m CI, or a valid override).
// Either result is clamped by an available test deadline.
func makeWaitBudget(now time.Time, requested time.Duration, ci, override string, deadline time.Time) (waitBudget, error) {
	var budget time.Duration
	var mode string
	switch {
	case requested > 0:
		scale := ciWaitScale(ci)
		budget = time.Duration(math.MaxInt64)
		if requested <= time.Duration(math.MaxInt64)/time.Duration(scale) {
			budget = requested * time.Duration(scale)
		}
		mode = fmt.Sprintf("legacy budget, CI scale %d", scale)
	case override != "":
		parsed, err := time.ParseDuration(override)
		if err != nil {
			return waitBudget{}, fmt.Errorf("%s=%q is not a valid duration: %v", waitTimeoutEnv, override, err)
		}
		if parsed <= 0 {
			return waitBudget{}, fmt.Errorf("%s=%q must be positive", waitTimeoutEnv, override)
		}
		budget, mode = parsed, "override"
	case ciWaitScale(ci) == 1:
		budget, mode = localWaitBudget, "local"
	default:
		budget, mode = ciWaitBudget, "CI"
	}
	clamped := false
	if !deadline.IsZero() {
		limit := deadline.Sub(now)
		switch {
		case limit > waitDeadlineReserve:
			limit -= waitDeadlineReserve
		case limit > 0:
			limit = min(waitTightBudgetCap, limit/4)
		}
		if limit < budget {
			budget, clamped = limit, true
		}
	}
	return waitBudget{start: now, deadline: now.Add(budget), duration: budget, mode: mode, clamped: clamped}, nil
}

func testWaitBudget(t testing.TB, requested time.Duration, now time.Time) waitBudget {
	t.Helper()
	var deadline time.Time
	if dt, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if d, available := dt.Deadline(); available {
			deadline = d
		}
	}
	b, err := makeWaitBudget(now, requested, os.Getenv("CI"), os.Getenv(waitTimeoutEnv), deadline)
	if err != nil {
		t.Fatalf("wstestutil wait budget: %v", err)
	}
	return b
}

func (b waitBudget) label() string {
	if b.clamped {
		return b.mode + ", clamped by test deadline"
	}
	return b.mode
}

func (b waitBudget) failure(condition, last string) string {
	return fmt.Sprintf("waiting for %s: effective budget %s (%s); last observed: %s", condition, b.duration, b.label(), last)
}

func (b waitBudget) noBudget() string {
	return "no budget remains before the test deadline reserve"
}

// waitLogger is the testing.TB subset the stall breadcrumbs need.
type waitLogger interface {
	Helper()
	Logf(format string, args ...any)
}

func (b waitBudget) breadcrumb(log waitLogger, condition string, now time.Time, state string) {
	log.Helper()
	msg := fmt.Sprintf("still waiting for %s: elapsed %s of effective budget %s (%s)", condition, now.Sub(b.start), b.duration, b.label())
	if state != "" {
		msg += "; latest state: " + state
	}
	log.Logf("%s", msg)
}

// nextBreadcrumb returns the first breadcrumb instant after now.
func nextBreadcrumb(next, now time.Time) time.Time {
	for !next.After(now) {
		next = next.Add(waitBreadcrumbInterval)
	}
	return next
}

// Deadline returns an absolute deadline for an existing select that must keep
// its value-receive or closed-channel semantics; use it with a stopped timer.
// A nonpositive budget selects the global budget (see WaitDeadline). A positive
// legacy budget keeps budget × 3 on CI (CI nonempty except case-insensitive
// "false"/"0"), ignores WS_TEST_WAIT_TIMEOUT, and only shares the deadline
// clamp. New code uses WaitDeadline; new positive budgets are not permitted.
func Deadline(t testing.TB, budget time.Duration) time.Time {
	t.Helper()
	b := testWaitBudget(t, budget, time.Now())
	if b.duration <= 0 {
		t.Fatal(b.failure("usable test deadline", b.noBudget()))
	}
	return b.deadline
}

// WaitDeadline returns the absolute deadline of the global positive-wait
// budget: 1m locally, 3m when CI is nonempty except case-insensitive
// "false"/"0", or a positive WS_TEST_WAIT_TIMEOUT (an invalid or nonpositive
// value fails the test). With more than 5s left before t.Deadline() the budget
// is clamped to that deadline minus 5s; with less, to min(100ms, remaining/4).
// It fails the test when no budget remains. The timer form gets no breadcrumbs.
func WaitDeadline(t testing.TB) time.Time {
	t.Helper()
	return Deadline(t, 0)
}

// Wait waits for a synchronized, nonblocking predicate with the global budget
// (see WaitDeadline). The returned string describes the last state or error
// for 30s stall breadcrumbs and the timeout diagnostic. Prefer a fixture event
// when one exists; never hold a lock its producer needs. It starts no
// goroutines.
func Wait(t testing.TB, condition string, predicate func() (bool, string)) {
	t.Helper()
	WaitFor(t, 0, condition, predicate)
}

// WaitFor evaluates predicate immediately, then every 10ms until success or the
// budget expires, logging a breadcrumb with the latest state every 30s. A
// nonpositive budget selects the global budget (see WaitDeadline); a positive
// legacy budget behaves as described on Deadline. It starts no goroutines and
// stops its polling timer. The budget never changes the successful-path
// cadence.
func WaitFor(t testing.TB, budget time.Duration, condition string, predicate func() (bool, string)) {
	t.Helper()
	b := testWaitBudget(t, budget, time.Now())
	if err := pollWait(b, condition, predicate, realWaitClock{}, t); err != nil {
		t.Fatal(err)
	}
}

// WaitSignal receives one signal (or closure) directly with the global budget
// (see WaitDeadline), logging a breadcrumb every 30s while it waits. It starts
// no goroutines and does not make a negative assertion about later work.
func WaitSignal(t testing.TB, condition string, signal <-chan struct{}) {
	t.Helper()
	b := testWaitBudget(t, 0, time.Now())
	if err := signalWait(b, condition, signal, realWaitClock{}, t); err != nil {
		t.Fatal(err)
	}
}

// WaitSignalOr waits for a signal (or closure) or an early result under the
// WaitContext budget. It returns the result and true if the producer finished
// early. Otherwise it returns the zero value and false, leaving the result for
// the caller to receive later. Closing result without a value fails the test.
func WaitSignalOr[T any](t testing.TB, condition string, signal <-chan struct{}, result <-chan T) (T, bool) {
	t.Helper()
	ctx, cancel := WaitContext(t)
	defer cancel()
	var zero T
	select {
	case <-signal:
		return zero, false
	case v, ok := <-result:
		if !ok {
			t.Fatalf("waiting for %s: result channel closed without a value", condition)
		}
		return v, true
	case <-ctx.Done():
		t.Fatalf("waiting for %s: %v", condition, ctx.Err())
		return zero, false
	}
}

// WaitContext returns a context whose deadline is the global positive-wait
// budget (see WaitDeadline). Unlike Wait/WaitFor/WaitSignal it starts one
// breadcrumb goroutine that logs every 30s until the budget ends or the
// context is cancelled. The returned CancelFunc and a registered t.Cleanup
// both cancel the context and wait for that goroutine to exit before
// returning, so no breadcrumb is logged after the test completes. Cancelling
// more than once is safe.
func WaitContext(t testing.TB) (context.Context, context.CancelFunc) {
	t.Helper()
	return waitContext(t, realWaitClock{})
}

const waitContextCondition = "WaitContext"

func waitContext(t testing.TB, clock waitClock) (context.Context, context.CancelFunc) {
	t.Helper()
	b := testWaitBudget(t, 0, clock.now())
	if b.duration <= 0 {
		t.Fatal(b.failure(waitContextCondition, b.noBudget()))
		return context.Background(), func() {}
	}
	ctx, cancel := context.WithDeadline(context.Background(), b.deadline)
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		contextBreadcrumbs(b, clock, t, stop)
	}()
	var once sync.Once
	cancelAndJoin := func() {
		once.Do(func() {
			cancel()
			close(stop)
			<-done
		})
	}
	t.Cleanup(cancelAndJoin)
	return ctx, cancelAndJoin
}

// ShortTimeoutContext returns a context expiring after d (0 < d <= 2s). It
// exists only to assert an intentional timeout-error path (for example
// context.DeadlineExceeded); prefer an injected fake clock. Positive waits use
// WaitContext. The context is cancelled on cleanup.
func ShortTimeoutContext(t testing.TB, d time.Duration) (context.Context, context.CancelFunc) {
	t.Helper()
	if !validShortTimeout(t, "ShortTimeoutContext", d) {
		return context.Background(), func() {}
	}
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx, cancel
}

// ShortTimeoutTimer returns a timer firing after d (0 < d <= 2s). It exists
// only to assert an intentional timeout-error path; prefer an injected fake
// clock. Positive waits use Wait, WaitSignal or WaitDeadline. The timer is
// stopped on cleanup.
func ShortTimeoutTimer(t testing.TB, d time.Duration) *time.Timer {
	t.Helper()
	if !validShortTimeout(t, "ShortTimeoutTimer", d) {
		return nil
	}
	timer := time.NewTimer(d)
	t.Cleanup(func() { timer.Stop() })
	return timer
}

func validShortTimeout(t testing.TB, name string, d time.Duration) bool {
	t.Helper()
	if d <= 0 || d > shortTimeoutMax {
		t.Fatalf("%s(%s): duration must be in (0, %s]; it only asserts intentional timeout-error paths, positive waits use the global wait helpers", name, d, shortTimeoutMax)
		return false
	}
	return true
}

type waitTimer interface {
	channel() <-chan time.Time
	reset(time.Duration)
	stop()
}

type waitClock interface {
	now() time.Time
	newTimer(time.Duration) waitTimer
}

type realWaitClock struct{}
type realWaitTimer struct{ *time.Timer }

func (realWaitClock) now() time.Time                     { return time.Now() }
func (realWaitClock) newTimer(d time.Duration) waitTimer { return realWaitTimer{time.NewTimer(d)} }
func (t realWaitTimer) channel() <-chan time.Time        { return t.C }
func (t realWaitTimer) reset(d time.Duration)            { t.Reset(d) }
func (t realWaitTimer) stop()                            { t.Stop() }

func pollWait(b waitBudget, condition string, predicate func() (bool, string), clock waitClock, log waitLogger) error {
	log.Helper()
	if b.duration <= 0 {
		return fmt.Errorf("%s", b.failure(condition, b.noBudget()))
	}
	var timer waitTimer
	defer func() {
		if timer != nil {
			timer.stop()
		}
	}()
	next := b.start.Add(waitBreadcrumbInterval)
	for {
		ready, last := predicate()
		if ready {
			return nil
		}
		now := clock.now()
		remaining := b.deadline.Sub(now)
		if remaining <= 0 {
			return fmt.Errorf("%s", b.failure(condition, last))
		}
		if !now.Before(next) {
			b.breadcrumb(log, condition, now, last)
			next = nextBreadcrumb(next, now)
		}
		interval := min(waitPollInterval, remaining)
		if timer == nil {
			timer = clock.newTimer(interval)
		} else {
			timer.reset(interval)
		}
		<-timer.channel()
	}
}

// signalWait wakes only for the signal, the next breadcrumb or the deadline.
// A ready signal wins over a simultaneously fired timer.
func signalWait(b waitBudget, condition string, signal <-chan struct{}, clock waitClock, log waitLogger) error {
	log.Helper()
	if b.duration <= 0 {
		return fmt.Errorf("%s", b.failure(condition, b.noBudget()))
	}
	select {
	case <-signal:
		return nil
	default:
	}
	next := b.start.Add(waitBreadcrumbInterval)
	now := clock.now()
	timer := clock.newTimer(min(next.Sub(now), b.deadline.Sub(now)))
	defer timer.stop()
	for {
		select {
		case <-signal:
			return nil
		case <-timer.channel():
		}
		select {
		case <-signal:
			return nil
		default:
		}
		now = clock.now()
		if !now.Before(b.deadline) {
			return fmt.Errorf("%s", b.failure(condition, "signal not received"))
		}
		if !now.Before(next) {
			b.breadcrumb(log, condition, now, "")
			next = nextBreadcrumb(next, now)
		}
		timer.reset(min(next.Sub(now), b.deadline.Sub(now)))
	}
}

// contextBreadcrumbs runs on WaitContext's goroutine until stop closes or the
// budget ends.
func contextBreadcrumbs(b waitBudget, clock waitClock, log waitLogger, stop <-chan struct{}) {
	next := b.start.Add(waitBreadcrumbInterval)
	now := clock.now()
	timer := clock.newTimer(min(next.Sub(now), b.deadline.Sub(now)))
	defer timer.stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.channel():
		}
		select {
		case <-stop:
			return
		default:
		}
		now = clock.now()
		if !now.Before(b.deadline) {
			return
		}
		if !now.Before(next) {
			b.breadcrumb(log, waitContextCondition, now, "")
			next = nextBreadcrumb(next, now)
		}
		timer.reset(min(next.Sub(now), b.deadline.Sub(now)))
	}
}
