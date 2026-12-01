package wstestutil

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"
)

const (
	defaultWaitBudget  = 5 * time.Second
	waitPollInterval   = 10 * time.Millisecond
	waitCleanupReserve = 100 * time.Millisecond
)

type waitBudget struct {
	deadline time.Time
	duration time.Duration
	scale    int
}

func ciWaitScale(ci string) int {
	switch strings.ToLower(ci) {
	case "", "false", "0":
		return 1
	default:
		return 3
	}
}

func makeWaitBudget(now time.Time, requested time.Duration, ci string, deadline time.Time) waitBudget {
	if requested <= 0 {
		requested = defaultWaitBudget
	}
	scale := ciWaitScale(ci)
	budget := time.Duration(math.MaxInt64)
	if requested <= time.Duration(math.MaxInt64)/time.Duration(scale) {
		budget = requested * time.Duration(scale)
	}
	if !deadline.IsZero() {
		remaining := deadline.Sub(now) - waitCleanupReserve
		if remaining < budget {
			budget = remaining
		}
	}
	return waitBudget{deadline: now.Add(budget), duration: budget, scale: scale}
}

func testWaitBudget(t testing.TB, requested time.Duration) waitBudget {
	t.Helper()
	var deadline time.Time
	if dt, ok := t.(interface{ Deadline() (time.Time, bool) }); ok {
		if d, available := dt.Deadline(); available {
			deadline = d
		}
	}
	return makeWaitBudget(time.Now(), requested, os.Getenv("CI"), deadline)
}

func (b waitBudget) failure(condition, last string) string {
	return fmt.Sprintf("waiting for %s: effective budget %s (CI scale %d); last observed: %s", condition, b.duration, b.scale, last)
}

// Deadline returns a CI-scaled deadline, reserving 100ms before t.Deadline for
// cleanup. A nonpositive budget selects the 5s default (15s on CI).
// Use it with a stopped timer when a select must preserve channel semantics.
func Deadline(t testing.TB, budget time.Duration) time.Time {
	t.Helper()
	b := testWaitBudget(t, budget)
	if b.duration <= 0 {
		t.Fatal(b.failure("usable test deadline", "no budget remains after cleanup reserve"))
	}
	return b.deadline
}

// Wait waits for a synchronized, nonblocking predicate with the default budget.
// The returned string describes the last state or error for timeout diagnostics.
// Prefer a fixture event when one exists; never hold a lock its producer needs.
func Wait(t testing.TB, condition string, predicate func() (bool, string)) {
	t.Helper()
	WaitFor(t, 0, condition, predicate)
}

// WaitFor evaluates predicate immediately, then every 10ms until success or the
// CI-scaled budget expires. It starts no goroutines and stops its polling timer.
// Scaling affects only the maximum budget, never the successful-path cadence.
func WaitFor(t testing.TB, budget time.Duration, condition string, predicate func() (bool, string)) {
	t.Helper()
	b := testWaitBudget(t, budget)
	if err := pollWait(b, condition, predicate, realWaitClock{}); err != nil {
		t.Fatal(err)
	}
}

// WaitSignal receives one signal (or closure) directly, without polling or a
// forwarding goroutine. It does not make a negative assertion about later work.
func WaitSignal(t testing.TB, condition string, signal <-chan struct{}) {
	t.Helper()
	b := testWaitBudget(t, 0)
	if b.duration <= 0 {
		t.Fatal(b.failure(condition, "no budget remains after cleanup reserve"))
		return
	}
	timer := time.NewTimer(time.Until(b.deadline))
	defer timer.Stop()
	select {
	case <-signal:
	case <-timer.C:
		t.Fatal(b.failure(condition, "signal not received"))
	}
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

func pollWait(b waitBudget, condition string, predicate func() (bool, string), clock waitClock) error {
	if b.duration <= 0 {
		return fmt.Errorf("%s", b.failure(condition, "no budget remains after cleanup reserve"))
	}
	var timer waitTimer
	defer func() {
		if timer != nil {
			timer.stop()
		}
	}()
	last := "predicate not evaluated"
	for {
		ready, state := predicate()
		last = state
		if ready {
			return nil
		}
		remaining := b.deadline.Sub(clock.now())
		if remaining <= 0 {
			return fmt.Errorf("%s", b.failure(condition, last))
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
