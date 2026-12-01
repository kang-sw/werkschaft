package wstestutil

import (
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func TestWaitBudgetCIAndDeadline(t *testing.T) {
	now := time.Unix(100, 0)
	for _, tc := range []struct {
		ci    string
		scale int
	}{
		{"", 1}, {"0", 1}, {"false", 1}, {"FaLsE", 1}, {" false ", 3}, {" ", 3}, {"1", 3}, {"true", 3}, {"yes", 3}, {"github", 3},
	} {
		t.Run(tc.ci, func(t *testing.T) {
			b := makeWaitBudget(now, 0, tc.ci, time.Time{})
			if b.scale != tc.scale || b.duration != 5*time.Second*time.Duration(tc.scale) || b.deadline != now.Add(b.duration) {
				t.Fatalf("budget for CI=%q: %+v", tc.ci, b)
			}
		})
	}
	for _, tc := range []struct {
		name     string
		deadline time.Time
		want     time.Duration
	}{
		{"clamped", now.Add(time.Second), 900 * time.Millisecond},
		{"ample", now.Add(time.Minute), 15 * time.Second},
		{"reserve exhausted", now.Add(waitCleanupReserve), 0},
		{"already past", now.Add(-time.Second), -time.Second - waitCleanupReserve},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := makeWaitBudget(now, 0, "1", tc.deadline)
			if b.duration != tc.want {
				t.Fatalf("got %v want %v", b.duration, tc.want)
			}
		})
	}
	if b := makeWaitBudget(now, time.Duration(math.MaxInt64), "1", time.Time{}); b.duration != time.Duration(math.MaxInt64) {
		t.Fatalf("overflowed: %+v", b)
	}
}

type fakeWaitClock struct {
	instant time.Time
	created int
	timer   *fakeWaitTimer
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
	t.c <- t.clock.instant
}

func TestWaitPollingImmediateSuccessAndCleanup(t *testing.T) {
	for _, scale := range []int{1, 3} {
		for _, attempts := range []int{1, 3} {
			clock := &fakeWaitClock{instant: time.Unix(100, 0)}
			budget := makeWaitBudget(clock.now(), time.Second, "", time.Time{})
			budget.scale = scale
			calls := 0
			err := pollWait(budget, "published revision", func() (bool, string) { calls++; return calls == attempts, "revision=2" }, clock)
			if err != nil || calls != attempts {
				t.Fatalf("calls=%d err=%v", calls, err)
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
	budget := makeWaitBudget(clock.now(), 25*time.Millisecond, "", time.Time{})
	budget.scale = 3
	calls := 0
	err := pollWait(budget, "callback drained", func() (bool, string) { calls++; return false, "last error: callback held" }, clock)
	if err == nil {
		t.Fatal("expected timeout")
	}
	for _, want := range []string{"callback drained", "effective budget 25ms", "CI scale 3", "last error: callback held"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("%q missing %q", err, want)
		}
	}
	if calls != 4 || clock.created != 1 || !clock.timer.stopped || fmt.Sprint(clock.timer.delays) != "[10ms 10ms 5ms]" {
		t.Fatalf("calls=%d timer=%+v", calls, clock.timer)
	}
	budget.duration = 0
	err = pollWait(budget, "cleanup", func() (bool, string) { t.Error("called predicate with no budget"); return true, "" }, clock)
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
	_ = pollWait(makeWaitBudget(clock.now(), 0, "", time.Time{}), "panic fixture", func() (bool, string) {
		calls++
		if calls == 2 {
			panic("fixture panic")
		}
		return false, "waiting"
	}, clock)
}

type deadlineRecorderTB struct {
	testing.TB
	deadline time.Time
	failure  string
}

func (r *deadlineRecorderTB) Helper()                     {}
func (r *deadlineRecorderTB) Deadline() (time.Time, bool) { return r.deadline, true }
func (r *deadlineRecorderTB) Fatal(args ...any) {
	r.failure = fmt.Sprint(args...)
	panic("recorded fatal")
}

func TestWaitPublicAPIsAndExhaustedDeadline(t *testing.T) {
	t.Setenv("CI", "1")
	Wait(t, "ready", func() (bool, string) { return true, "ready" })
	WaitFor(t, time.Second, "ready", func() (bool, string) { return true, "ready" })
	signal := make(chan struct{})
	close(signal)
	WaitSignal(t, "closed", signal)
	if Deadline(t, 0).IsZero() {
		t.Fatal("zero deadline")
	}
	for _, invoke := range []func(*deadlineRecorderTB){
		func(r *deadlineRecorderTB) { Deadline(r, 0) },
		func(r *deadlineRecorderTB) {
			Wait(r, "published", func() (bool, string) { t.Error("predicate called"); return true, "" })
		},
		func(r *deadlineRecorderTB) { WaitSignal(r, "closed", signal) },
	} {
		r := &deadlineRecorderTB{TB: t, deadline: time.Unix(1, 0)}
		func() {
			defer func() {
				if recover() != "recorded fatal" {
					t.Error("missing failure")
				}
			}()
			invoke(r)
		}()
		if !strings.Contains(r.failure, "no budget remains") || !strings.Contains(r.failure, "CI scale 3") {
			t.Fatalf("failure: %s", r.failure)
		}
	}
}
