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

func TestDeadlinePublicAndExhaustedBudget(t *testing.T) {
	t.Setenv("CI", "1")
	if Deadline(t, 0).IsZero() {
		t.Fatal("zero deadline")
	}
	r := &deadlineRecorderTB{TB: t, deadline: time.Unix(1, 0)}
	func() {
		defer func() {
			if recover() != "recorded fatal" {
				t.Error("missing exhausted-budget failure")
			}
		}()
		Deadline(r, 0)
	}()
	if !strings.Contains(r.failure, "no budget remains") || !strings.Contains(r.failure, "CI scale 3") {
		t.Fatalf("failure: %s", r.failure)
	}
}
