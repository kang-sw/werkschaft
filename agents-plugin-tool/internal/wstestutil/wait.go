// Deadline/budget helpers copied from develop 74cef9e3fbfd57804a3fc98a8244677db43681a2; polling/ratchet stays separate.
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
