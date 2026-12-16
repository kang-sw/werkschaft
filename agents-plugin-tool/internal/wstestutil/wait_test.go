package wstestutil

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"testing"
	"time"
)

var ciWaitValues = []struct {
	ci    string
	scale int
}{
	{"", 1}, {"0", 1}, {"false", 1}, {"FaLsE", 1}, {" false ", 3}, {" ", 3}, {"1", 3}, {"true", 3}, {"yes", 3}, {"github", 3},
}

func TestWaitBudgetGlobalDefaults(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range ciWaitValues {
		t.Run(tc.ci, func(t *testing.T) {
			b, err := makeWaitBudget(now, 0, tc.ci, "", time.Time{})
			want, mode := localWaitBudget, "local"
			if tc.scale != 1 {
				want, mode = ciWaitBudget, "CI"
			}
			if err != nil || b.duration != want || b.mode != mode || b.clamped || !b.start.Equal(now) || !b.deadline.Equal(now.Add(want)) {
				t.Fatalf("budget for CI=%q: %+v err=%v", tc.ci, b, err)
			}
			if got := b.failure("ready", "state"); !strings.Contains(got, fmt.Sprintf("effective budget %s (%s)", want, mode)) {
				t.Fatalf("failure %q", got)
			}
		})
	}
	if localWaitBudget != time.Minute || ciWaitBudget != 3*time.Minute {
		t.Fatalf("global budgets %s/%s", localWaitBudget, ciWaitBudget)
	}
}

func TestWaitBudgetOverride(t *testing.T) {
	now := time.Unix(100, 0)
	for _, ci := range []string{"", "1"} {
		for _, tc := range []struct {
			override string
			want     time.Duration
		}{{"90s", 90 * time.Second}, {"250ms", 250 * time.Millisecond}, {"10m", 10 * time.Minute}} {
			b, err := makeWaitBudget(now, 0, ci, tc.override, time.Time{})
			if err != nil || b.duration != tc.want || b.mode != "override" {
				t.Fatalf("CI=%q override=%q: %+v err=%v", ci, tc.override, b, err)
			}
		}
		for _, bad := range []string{"bogus", "0", "0s", "-5s", " ", "1", "90s "} {
			_, err := makeWaitBudget(now, 0, ci, bad, time.Time{})
			if err == nil || !strings.Contains(err.Error(), waitTimeoutEnv) || !strings.Contains(err.Error(), fmt.Sprintf("%q", bad)) {
				t.Fatalf("CI=%q override=%q: err=%v", ci, bad, err)
			}
		}
	}
}

func TestWaitBudgetLegacyPositiveIgnoresOverride(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range ciWaitValues {
		for _, override := range []string{"", "10m", "bogus", "-1s"} {
			b, err := makeWaitBudget(now, 5*time.Second, tc.ci, override, time.Time{})
			want := 5 * time.Second * time.Duration(tc.scale)
			mode := fmt.Sprintf("legacy budget, CI scale %d", tc.scale)
			if err != nil || b.duration != want || b.mode != mode || !b.deadline.Equal(now.Add(want)) {
				t.Fatalf("CI=%q override=%q: %+v err=%v", tc.ci, override, b, err)
			}
		}
	}
	if b, err := makeWaitBudget(now, time.Duration(math.MaxInt64), "1", "", time.Time{}); err != nil || b.duration != time.Duration(math.MaxInt64) {
		t.Fatalf("overflowed: %+v err=%v", b, err)
	}
}

func TestWaitBudgetDeadlineClamp(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		name      string
		requested time.Duration
		ci        string
		override  string
		remaining time.Duration
		want      time.Duration
		clamped   bool
	}{
		{"ample local", 0, "", "", 10 * time.Minute, time.Minute, false},
		{"ample CI", 0, "1", "", 10 * time.Minute, 3 * time.Minute, false},
		{"exact fit", 0, "", "", time.Minute + waitDeadlineReserve, time.Minute, false},
		{"local reserve", 0, "", "", time.Minute, 55 * time.Second, true},
		{"CI reserve", 0, "1", "", 30 * time.Second, 25 * time.Second, true},
		{"override reserve", 0, "", "10m", 2 * time.Minute, 115 * time.Second, true},
		{"legacy reserve", 5 * time.Second, "1", "", 10 * time.Second, 5 * time.Second, true},
		{"legacy unclamped", 5 * time.Second, "1", "", time.Minute, 15 * time.Second, false},
		{"just above reserve", 0, "", "", waitDeadlineReserve + time.Millisecond, time.Millisecond, true},
		{"reserve boundary", 0, "", "", waitDeadlineReserve, waitTightBudgetCap, true},
		{"tight", 0, "1", "", 2 * time.Second, waitTightBudgetCap, true},
		{"tight quarter", 0, "", "", 200 * time.Millisecond, 50 * time.Millisecond, true},
		{"tight legacy below cap", 20 * time.Millisecond, "", "", time.Second, 20 * time.Millisecond, false},
		{"exhausted", 0, "1", "", 0, 0, true},
		{"already past", 0, "1", "", -time.Second, -time.Second, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, err := makeWaitBudget(now, tc.requested, tc.ci, tc.override, now.Add(tc.remaining))
			if err != nil || b.duration != tc.want || b.clamped != tc.clamped || !b.deadline.Equal(now.Add(tc.want)) {
				t.Fatalf("got %+v err=%v; want %v clamped=%v", b, err, tc.want, tc.clamped)
			}
			if tc.clamped && !strings.Contains(b.failure("x", "y"), "clamped by test deadline") {
				t.Fatalf("failure %q lacks clamp label", b.failure("x", "y"))
			}
		})
	}
}

type fakeWaitClock struct {
	instant time.Time
	created int
	timer   *fakeWaitTimer
	// advanced runs after each simulated timer advance.
	advanced func(time.Time)
}

type fakeWaitTimer struct {
	clock   *fakeWaitClock
	c       chan time.Time
	stopped bool
	delays  []time.Duration
}

func (c *fakeWaitClock) now() time.Time { return c.instant }
func (c *fakeWaitClock) newTimer(d time.Duration) waitTimer {
	c.created++
	c.timer = &fakeWaitTimer{clock: c, c: make(chan time.Time, 1)}
	c.timer.reset(d)
	return c.timer
}
func (t *fakeWaitTimer) channel() <-chan time.Time { return t.c }
func (t *fakeWaitTimer) stop()                     { t.stopped = true }
func (t *fakeWaitTimer) reset(d time.Duration) {
	t.delays = append(t.delays, d)
	t.clock.instant = t.clock.instant.Add(d)
	if t.clock.advanced != nil {
		t.clock.advanced(t.clock.instant)
	}
	t.c <- t.clock.instant
}

// logRecorder is a waitLogger that records breadcrumbs.
type logRecorder struct {
	mu    sync.Mutex
	lines []string
}

func (r *logRecorder) Helper() {}
func (r *logRecorder) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, fmt.Sprintf(format, args...))
}

func mustBudget(t *testing.T, now time.Time, requested time.Duration, ci string) waitBudget {
	t.Helper()
	b, err := makeWaitBudget(now, requested, ci, "", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestWaitPollingImmediateSuccessAndCleanup(t *testing.T) {
	for _, ci := range []string{"", "1"} {
		for _, attempts := range []int{1, 3} {
			clock := &fakeWaitClock{instant: time.Unix(100, 0)}
			budget := mustBudget(t, clock.now(), 0, ci)
			calls := 0
			log := &logRecorder{}
			err := pollWait(budget, "published revision", func() (bool, string) { calls++; return calls == attempts, "revision=2" }, clock, log)
			if err != nil || calls != attempts || len(log.lines) != 0 {
				t.Fatalf("calls=%d err=%v logs=%q", calls, err, log.lines)
			}
			if attempts == 1 {
				if clock.created != 0 {
					t.Fatal("immediate success allocated a timer")
				}
			} else {
				if clock.created != 1 || !clock.timer.stopped || fmt.Sprint(clock.timer.delays) != "[10ms 10ms]" {
					t.Fatalf("timer: %+v", clock.timer)
				}
			}
		}
	}
}

func TestWaitTimeoutDiagnosticsWithoutWallClockThreshold(t *testing.T) {
	clock := &fakeWaitClock{instant: time.Unix(100, 0)}
	budget := mustBudget(t, clock.now(), 25*time.Millisecond, "")
	calls := 0
	log := &logRecorder{}
	err := pollWait(budget, "callback drained", func() (bool, string) { calls++; return false, "last error: callback held" }, clock, log)
	if err == nil {
		t.Fatal("expected timeout")
	}
	for _, want := range []string{"callback drained", "effective budget 25ms", "(legacy budget, CI scale 1)", "last error: callback held"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing %q", err, want)
		}
	}
	if calls != 4 || clock.created != 1 || !clock.timer.stopped || fmt.Sprint(clock.timer.delays) != "[10ms 10ms 5ms]" {
		t.Fatalf("calls=%d timer=%+v", calls, clock.timer)
	}
	budget.duration = 0
	err = pollWait(budget, "cleanup", func() (bool, string) { t.Error("called predicate with no budget"); return true, "" }, clock, log)
	if err == nil || !strings.Contains(err.Error(), "no budget remains") {
		t.Fatalf("error=%v", err)
	}
}

func TestWaitStopsTimerOnPredicatePanic(t *testing.T) {
	clock := &fakeWaitClock{instant: time.Unix(100, 0)}
	defer func() {
		if recover() != "fixture panic" || clock.timer == nil || !clock.timer.stopped {
			t.Fatal("timer leaked on predicate panic")
		}
	}()
	calls := 0
	_ = pollWait(mustBudget(t, clock.now(), 0, ""), "panic fixture", func() (bool, string) {
		calls++
		if calls == 2 {
			panic("fixture panic")
		}
		return false, "waiting"
	}, clock, &logRecorder{})
}

// wantBreadcrumbs checks exact breadcrumbs; state(i) is the expected latest
// state of breadcrumb i, or nil for waits without predicate state.
func wantBreadcrumbs(t *testing.T, lines []string, condition, budget, mode string, state func(int) string, elapsed ...string) {
	t.Helper()
	if len(lines) != len(elapsed) {
		t.Fatalf("breadcrumbs=%q, want %d", lines, len(elapsed))
	}
	for i, line := range lines {
		want := fmt.Sprintf("still waiting for %s: elapsed %s of effective budget %s (%s)", condition, elapsed[i], budget, mode)
		if state != nil {
			want += "; latest state: " + state(i)
		}
		if line != want {
			t.Fatalf("breadcrumb %d = %q, want %q", i, line, want)
		}
	}
}

func TestWaitBreadcrumbCadenceAndState(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		clock := &fakeWaitClock{instant: time.Unix(100, 0)}
		log := &logRecorder{}
		calls := 0
		err := pollWait(mustBudget(t, clock.now(), 0, "1"), "replica caught up", func() (bool, string) {
			calls++
			return false, fmt.Sprintf("attempt=%d", calls)
		}, clock, log)
		if err == nil || !strings.Contains(err.Error(), "effective budget 3m0s (CI); last observed: attempt=18001") {
			t.Fatalf("err=%v", err)
		}
		// The predicate runs at 0, 10ms, ...; the breadcrumb at k×30s carries
		// the state of the evaluation at that instant (attempt k×3000+1).
		attempt := func(i int) string { return fmt.Sprintf("attempt=%d", (i+1)*3000+1) }
		wantBreadcrumbs(t, log.lines, "replica caught up", "3m0s", "CI", attempt, "30s", "1m0s", "1m30s", "2m0s", "2m30s")
	})
	t.Run("success after breadcrumb", func(t *testing.T) {
		start := time.Unix(100, 0)
		clock := &fakeWaitClock{instant: start}
		log := &logRecorder{}
		err := pollWait(mustBudget(t, start, 0, ""), "lease released", func() (bool, string) {
			return clock.now().Sub(start) >= 45*time.Second, "holder=a"
		}, clock, log)
		if err != nil {
			t.Fatal(err)
		}
		wantBreadcrumbs(t, log.lines, "lease released", "1m0s", "local", func(int) string { return "holder=a" }, "30s")
	})
}

func TestWaitSignalBreadcrumbCadence(t *testing.T) {
	t.Run("received after three breadcrumbs", func(t *testing.T) {
		start := time.Unix(100, 0)
		signal := make(chan struct{})
		clock := &fakeWaitClock{instant: start}
		clock.advanced = func(now time.Time) {
			if now.Sub(start) >= 95*time.Second {
				select {
				case <-signal:
				default:
					close(signal)
				}
			}
		}
		log := &logRecorder{}
		if err := signalWait(mustBudget(t, start, 0, "1"), "worker exited", signal, clock, log); err != nil {
			t.Fatal(err)
		}
		wantBreadcrumbs(t, log.lines, "worker exited", "3m0s", "CI", nil, "30s", "1m0s", "1m30s")
		if !clock.timer.stopped || fmt.Sprint(clock.timer.delays) != "[30s 30s 30s 30s]" {
			t.Fatalf("timer: %+v", clock.timer)
		}
	})
	t.Run("timeout", func(t *testing.T) {
		clock := &fakeWaitClock{instant: time.Unix(100, 0)}
		log := &logRecorder{}
		err := signalWait(mustBudget(t, clock.now(), 0, ""), "worker exited", make(chan struct{}), clock, log)
		if err == nil || !strings.Contains(err.Error(), "waiting for worker exited: effective budget 1m0s (local); last observed: signal not received") {
			t.Fatalf("err=%v", err)
		}
		wantBreadcrumbs(t, log.lines, "worker exited", "1m0s", "local", nil, "30s")
		if !clock.timer.stopped || fmt.Sprint(clock.timer.delays) != "[30s 30s]" {
			t.Fatalf("timer: %+v", clock.timer)
		}
	})
	t.Run("legacy budget below breadcrumb interval", func(t *testing.T) {
		clock := &fakeWaitClock{instant: time.Unix(100, 0)}
		log := &logRecorder{}
		err := signalWait(mustBudget(t, clock.now(), 5*time.Second, "1"), "flushed", make(chan struct{}), clock, log)
		if err == nil || len(log.lines) != 0 || fmt.Sprint(clock.timer.delays) != "[15s]" {
			t.Fatalf("err=%v logs=%q timer=%+v", err, log.lines, clock.timer)
		}
	})
	t.Run("ready signal allocates no timer", func(t *testing.T) {
		clock := &fakeWaitClock{instant: time.Unix(100, 0)}
		signal := make(chan struct{}, 1)
		signal <- struct{}{}
		if err := signalWait(mustBudget(t, clock.now(), 0, ""), "sent", signal, clock, &logRecorder{}); err != nil || clock.created != 0 {
			t.Fatalf("err=%v created=%d", err, clock.created)
		}
	})
}

func TestWaitSignalOrReturnsEarlyTypedResult(t *testing.T) {
	signal := make(chan struct{})
	result := make(chan error, 1)
	want := errors.New("fixture start failed")
	result <- want

	got, early := WaitSignalOr(t, "fixture start", signal, result)
	if !early || got != want {
		t.Fatalf("got (%v, %t), want (%v, true)", got, early, want)
	}
}

func TestWaitSignalOrLeavesResultAfterSignal(t *testing.T) {
	for _, tc := range []struct {
		name        string
		closeSignal bool
	}{
		{name: "send"},
		{name: "close", closeSignal: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			signal := make(chan struct{}, 1)
			if tc.closeSignal {
				close(signal)
			} else {
				signal <- struct{}{}
			}
			result := make(chan error)

			got, early := WaitSignalOr(t, "fixture callback", signal, result)
			if early || got != nil {
				t.Fatalf("got (%v, %t), want (nil, false)", got, early)
			}

			want := errors.New("fixture callback failed")
			go func() { result <- want }()
			if gotLater := <-result; gotLater != want {
				t.Fatalf("result after signal = %v, want %v", gotLater, want)
			}
		})
	}
}

func TestWaitSignalOrClosedResultFails(t *testing.T) {
	setWaitEnv(t, "", "")
	signal := make(chan struct{})
	result := make(chan error)
	close(result)
	r := &deadlineRecorderTB{TB: t, noDeadline: true}
	failure := expectFatal(t, r, func(r *deadlineRecorderTB) {
		WaitSignalOr(r, "fixture start", signal, result)
	})
	if !strings.Contains(failure, "waiting for fixture start: result channel closed without a value") {
		t.Fatalf("failure = %q", failure)
	}
}

// manualWaitClock lets a test drive the WaitContext goroutine's timer.
type manualWaitClock struct {
	mu      sync.Mutex
	instant time.Time
	timer   *manualWaitTimer
	armed   chan time.Duration
}

type manualWaitTimer struct {
	clock   *manualWaitClock
	c       chan time.Time
	stopped bool
}

func newManualWaitClock(start time.Time) *manualWaitClock {
	return &manualWaitClock{instant: start, armed: make(chan time.Duration, 64)}
}

func (c *manualWaitClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.instant
}

func (c *manualWaitClock) newTimer(d time.Duration) waitTimer {
	c.mu.Lock()
	c.timer = &manualWaitTimer{clock: c, c: make(chan time.Time, 1)}
	timer := c.timer
	c.mu.Unlock()
	c.armed <- d
	return timer
}

func (t *manualWaitTimer) channel() <-chan time.Time { return t.c }
func (t *manualWaitTimer) reset(d time.Duration)     { t.clock.armed <- d }
func (t *manualWaitTimer) stop() {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	t.stopped = true
}

// next waits until the goroutine arms its timer and returns the delay.
func (c *manualWaitClock) next(t *testing.T) time.Duration {
	t.Helper()
	var d time.Duration
	Wait(t, "timer armed", func() (bool, string) {
		select {
		case d = <-c.armed:
			return true, ""
		default:
			return false, "not armed"
		}
	})
	return d
}

// fire advances the clock by d and fires the timer without blocking.
func (c *manualWaitClock) fire(t *testing.T, d time.Duration) {
	t.Helper()
	c.mu.Lock()
	c.instant = c.instant.Add(d)
	now, timer := c.instant, c.timer
	c.mu.Unlock()
	select {
	case timer.c <- now:
	default:
		t.Fatal("timer fired twice without a receive")
	}
}

func (c *manualWaitClock) timerStopped() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.timer != nil && c.timer.stopped
}

type deadlineRecorderTB struct {
	testing.TB
	deadline   time.Time
	noDeadline bool
	failure    string

	mu       sync.Mutex
	logs     []string
	returned bool
	late     int
}

func (r *deadlineRecorderTB) Helper() {}
func (r *deadlineRecorderTB) Deadline() (time.Time, bool) {
	return r.deadline, !r.noDeadline
}
func (r *deadlineRecorderTB) Fatal(args ...any) {
	r.failure = fmt.Sprint(args...)
	panic("recorded fatal")
}
func (r *deadlineRecorderTB) Fatalf(format string, args ...any) {
	r.failure = fmt.Sprintf(format, args...)
	panic("recorded fatal")
}
func (r *deadlineRecorderTB) Logf(format string, args ...any) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.returned {
		r.late++
	}
	r.logs = append(r.logs, fmt.Sprintf(format, args...))
}

func (r *deadlineRecorderTB) logCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.logs)
}

func (r *deadlineRecorderTB) markReturned() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.returned = true
}

func (r *deadlineRecorderTB) snapshot() ([]string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.logs...), r.late
}

func (r *deadlineRecorderTB) waitLogs(t *testing.T, want int) {
	t.Helper()
	Wait(t, fmt.Sprintf("%d breadcrumbs", want), func() (bool, string) {
		n := r.logCount()
		return n >= want, fmt.Sprintf("breadcrumbs=%d", n)
	})
}

// expectFatal returns the failure recorded by invoke, failing t when none.
func expectFatal(t *testing.T, r *deadlineRecorderTB, invoke func(*deadlineRecorderTB)) string {
	t.Helper()
	func() {
		defer func() {
			if recover() != "recorded fatal" {
				t.Error("missing failure")
			}
		}()
		invoke(r)
	}()
	return r.failure
}

func setWaitEnv(t *testing.T, ci, override string) {
	t.Helper()
	t.Setenv("CI", ci)
	t.Setenv(waitTimeoutEnv, override)
}

func TestWaitContextBreadcrumbsUntilBudgetEnds(t *testing.T) {
	setWaitEnv(t, "1", "")
	start := time.Now()
	clock := newManualWaitClock(start)
	r := &deadlineRecorderTB{TB: t, noDeadline: true}
	ctx, cancel := waitContext(r, clock)
	if dl, ok := ctx.Deadline(); !ok || !dl.Equal(start.Add(ciWaitBudget)) {
		t.Fatalf("context deadline %v ok=%v", dl, ok)
	}
	for i := 1; i <= 5; i++ {
		if d := clock.next(t); d != waitBreadcrumbInterval {
			t.Fatalf("delay %d = %s", i, d)
		}
		clock.fire(t, waitBreadcrumbInterval)
		r.waitLogs(t, i)
	}
	if d := clock.next(t); d != 30*time.Second {
		t.Fatalf("final delay %s", d)
	}
	clock.fire(t, 30*time.Second) // reaches the budget end; no breadcrumb
	Wait(t, "breadcrumb goroutine exited at budget end", func() (bool, string) {
		return clock.timerStopped(), "still running"
	})
	cancel()
	r.markReturned()
	logs, late := r.snapshot()
	wantBreadcrumbs(t, logs, "WaitContext", "3m0s", "CI", nil, "30s", "1m0s", "1m30s", "2m0s", "2m30s")
	if late != 0 || !clock.timerStopped() {
		t.Fatalf("late=%d stopped=%v", late, clock.timerStopped())
	}
}

func TestWaitContextCancelJoinsBreadcrumbGoroutine(t *testing.T) {
	setWaitEnv(t, "", "")
	clock := newManualWaitClock(time.Now())
	r := &deadlineRecorderTB{TB: t, noDeadline: true}
	ctx, cancel := waitContext(r, clock)
	clock.fire(t, clock.next(t))
	r.waitLogs(t, 1)
	clock.next(t)
	cancel()
	r.markReturned()
	// The join makes these observations exact: the goroutine stopped its
	// timer before cancel returned, and nothing receives a later fire.
	if !clock.timerStopped() || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("stopped=%v err=%v", clock.timerStopped(), ctx.Err())
	}
	clock.fire(t, waitBreadcrumbInterval)
	cancel()
	logs, late := r.snapshot()
	if late != 0 || len(logs) != 1 || !strings.Contains(logs[0], "still waiting for WaitContext: elapsed 30s of effective budget 1m0s (local)") {
		t.Fatalf("late=%d logs=%q", late, logs)
	}
}

func TestWaitContextCleanupJoinsBreadcrumbGoroutine(t *testing.T) {
	setWaitEnv(t, "", "")
	clock := newManualWaitClock(time.Now())
	var r *deadlineRecorderTB
	var ctx context.Context
	t.Run("owner", func(t *testing.T) {
		r = &deadlineRecorderTB{TB: t, noDeadline: true}
		ctx, _ = waitContext(r, clock)
		clock.fire(t, clock.next(t))
		r.waitLogs(t, 1)
		clock.next(t)
	})
	r.markReturned()
	if !clock.timerStopped() || !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("cleanup did not join: stopped=%v err=%v", clock.timerStopped(), ctx.Err())
	}
	clock.fire(t, waitBreadcrumbInterval)
	if logs, late := r.snapshot(); late != 0 || len(logs) != 1 {
		t.Fatalf("late=%d logs=%q", late, logs)
	}
}

func TestWaitContextPublicDeadlineAndIdempotentCancel(t *testing.T) {
	setWaitEnv(t, "", "")
	ctx, cancel := WaitContext(t)
	dl, ok := ctx.Deadline()
	if remaining := time.Until(dl); !ok || remaining <= 0 || remaining > localWaitBudget {
		t.Fatalf("deadline ok=%v remaining=%s", ok, remaining)
	}
	cancel()
	cancel()
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatalf("err=%v", ctx.Err())
	}
}

func TestWaitDeadlineUsesEnvironmentBudget(t *testing.T) {
	for _, tc := range []struct {
		ci, override string
		want         time.Duration
	}{
		{"", "", localWaitBudget}, {"true", "", ciWaitBudget}, {"1", "2m", 2 * time.Minute}, {"", "1500ms", 1500 * time.Millisecond},
	} {
		setWaitEnv(t, tc.ci, tc.override)
		r := &deadlineRecorderTB{TB: t, noDeadline: true}
		for _, get := range []func() time.Time{func() time.Time { return WaitDeadline(r) }, func() time.Time { return Deadline(r, 0) }} {
			before := time.Now()
			got := get()
			after := time.Now()
			if got.Sub(before) < tc.want || got.Sub(after) > tc.want {
				t.Fatalf("CI=%q override=%q: deadline %s after start, want %s", tc.ci, tc.override, got.Sub(before), tc.want)
			}
		}
	}
}

func TestWaitInvalidOverrideFailsImmediately(t *testing.T) {
	signal := make(chan struct{})
	close(signal)
	for _, bad := range []string{"bogus", "0", "-1s", "1"} {
		setWaitEnv(t, "1", bad)
		for name, invoke := range map[string]func(*deadlineRecorderTB){
			"Wait": func(r *deadlineRecorderTB) {
				Wait(r, "ready", func() (bool, string) { t.Error("predicate called"); return true, "" })
			},
			"WaitFor0":     func(r *deadlineRecorderTB) { WaitFor(r, 0, "ready", func() (bool, string) { return true, "" }) },
			"WaitSignal":   func(r *deadlineRecorderTB) { WaitSignal(r, "closed", signal) },
			"WaitDeadline": func(r *deadlineRecorderTB) { WaitDeadline(r) },
			"Deadline0":    func(r *deadlineRecorderTB) { Deadline(r, 0) },
			"WaitContext":  func(r *deadlineRecorderTB) { WaitContext(r) },
		} {
			r := &deadlineRecorderTB{TB: t, noDeadline: true}
			failure := expectFatal(t, r, invoke)
			if !strings.Contains(failure, waitTimeoutEnv) || !strings.Contains(failure, fmt.Sprintf("%q", bad)) {
				t.Fatalf("%s with %q: failure %q", name, bad, failure)
			}
		}
		// Legacy positive budgets ignore the override entirely.
		r := &deadlineRecorderTB{TB: t, noDeadline: true}
		WaitFor(r, time.Second, "ready", func() (bool, string) { return true, "" })
		if Deadline(r, time.Second).IsZero() || r.failure != "" {
			t.Fatalf("legacy budget failed: %q", r.failure)
		}
	}
}

func TestWaitPublicAPIsAndExhaustedDeadline(t *testing.T) {
	setWaitEnv(t, "1", "")
	Wait(t, "ready", func() (bool, string) { return true, "ready" })
	WaitFor(t, time.Second, "ready", func() (bool, string) { return true, "ready" })
	signal := make(chan struct{})
	close(signal)
	WaitSignal(t, "closed", signal)
	if Deadline(t, 0).IsZero() || WaitDeadline(t).IsZero() {
		t.Fatal("zero deadline")
	}
	for _, invoke := range []func(*deadlineRecorderTB){
		func(r *deadlineRecorderTB) { Deadline(r, 0) },
		func(r *deadlineRecorderTB) { WaitDeadline(r) },
		func(r *deadlineRecorderTB) {
			Wait(r, "published", func() (bool, string) { t.Error("predicate called"); return true, "" })
		},
		func(r *deadlineRecorderTB) { WaitSignal(r, "closed", signal) },
		func(r *deadlineRecorderTB) { WaitContext(r) },
	} {
		r := &deadlineRecorderTB{TB: t, deadline: time.Unix(1, 0)}
		failure := expectFatal(t, r, invoke)
		if !strings.Contains(failure, "no budget remains") || !strings.Contains(failure, "(CI, clamped by test deadline)") {
			t.Fatalf("failure: %s", failure)
		}
	}
	r := &deadlineRecorderTB{TB: t, deadline: time.Unix(1, 0)}
	if failure := expectFatal(t, r, func(r *deadlineRecorderTB) { Deadline(r, time.Second) }); !strings.Contains(failure, "(legacy budget, CI scale 3, clamped by test deadline)") {
		t.Fatalf("legacy failure: %s", failure)
	}
}

func TestShortTimeoutHelpersExpire(t *testing.T) {
	ctx, cancel := ShortTimeoutContext(t, time.Millisecond)
	defer cancel()
	if _, ok := ctx.Deadline(); !ok {
		t.Fatal("short timeout context has no deadline")
	}
	<-ctx.Done()
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatalf("err=%v", ctx.Err())
	}
	timer := ShortTimeoutTimer(t, time.Millisecond)
	<-timer.C
}

func TestShortTimeoutHelpersCleanup(t *testing.T) {
	var ctx context.Context
	var timer *time.Timer
	t.Run("owner", func(t *testing.T) {
		ctx, _ = ShortTimeoutContext(t, shortTimeoutMax)
		timer = ShortTimeoutTimer(t, shortTimeoutMax)
	})
	// Cleanup cancelled the context and stopped the timer (either is also
	// true after expiry, so this holds without a wall-clock assumption).
	if ctx.Err() == nil || timer.Stop() {
		t.Fatalf("cleanup left ctx err=%v or timer active", ctx.Err())
	}
}

func TestShortTimeoutHelpersRejectDurationsOutsideCap(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Millisecond, shortTimeoutMax + time.Nanosecond, 10 * time.Second} {
		for name, invoke := range map[string]func(*deadlineRecorderTB){
			"ShortTimeoutContext": func(r *deadlineRecorderTB) { ShortTimeoutContext(r, d) },
			"ShortTimeoutTimer":   func(r *deadlineRecorderTB) { ShortTimeoutTimer(r, d) },
		} {
			r := &deadlineRecorderTB{TB: t, noDeadline: true}
			failure := expectFatal(t, r, invoke)
			if !strings.Contains(failure, name+"("+d.String()+")") || !strings.Contains(failure, "(0, 2s]") {
				t.Fatalf("%s(%s): failure %q", name, d, failure)
			}
		}
	}
}
