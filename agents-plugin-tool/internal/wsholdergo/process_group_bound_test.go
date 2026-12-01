//go:build !windows

package wsholdergo

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type boundedGroupProcess struct {
	*fakeProcess
	clock   *fakeClock
	gone    atomic.Bool
	entered chan struct{}
	once    sync.Once
}

func (p *boundedGroupProcess) Close() error {
	p.once.Do(func() { close(p.entered) })
	return reapGroupWithClock(p.PID(), p.clock, func(pgid int, sig syscall.Signal) error {
		if p.gone.Load() {
			return syscall.ESRCH
		}
		return nil // Model a zombie retained by an uncooperative namespace init.
	})
}

func TestUnixBoundedReapPublishesCleanupPending(t *testing.T) {
	clock := newClock()
	p := &boundedGroupProcess{fakeProcess: newProcess(), clock: clock, entered: make(chan struct{})}
	var release sync.Once
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	t.Cleanup(func() {
		p.gone.Store(true)
		clock.Advance(groupReapBudget)
		release.Do(func() { close(p.cleanupReady) })
	})
	spec := reserveSpec(t, s)
	if _, err := s.spawn(testContext(t), nil, spec); err != nil {
		t.Fatal(err)
	}
	p.finish()
	wstestutil.WaitSignal(t, "Unix group cleanup entered", p.entered)
	wstestutil.Wait(t, "group poll armed", func() (bool, string) {
		return clock.count() == 1, fmt.Sprintf("timers=%d", clock.count())
	})
	clock.Advance(groupReapBudget)
	waitState(t, s, spec.ChildID, "cleanup_pending")
	s.mu.Lock()
	err := s.children[spec.ChildID].cleanupErr
	active := s.active
	s.mu.Unlock()
	code(t, err, "cleanup_pending")
	if active != 1 || clock.count() != 0 {
		t.Fatalf("bounded failure dropped ownership or leaked timer: active=%d timers=%d", active, clock.count())
	}
	p.gone.Store(true)
	release.Do(func() { close(p.cleanupReady) })
	waitState(t, s, spec.ChildID, "exited")
}

func TestUnixReapProbeOutcomes(t *testing.T) {
	for _, want := range []error{syscall.ESRCH, syscall.EPERM} {
		clock := newClock()
		err := reapGroupWithClock(42, clock, func(pgid int, sig syscall.Signal) error {
			if pgid != -42 || sig != 0 {
				t.Fatalf("probe pgid=%d signal=%d", pgid, sig)
			}
			return want
		})
		if want == syscall.ESRCH {
			if err != nil {
				t.Fatal(err)
			}
		} else if err != want {
			t.Fatalf("probe error=%v want=%v", err, want)
		}
		if clock.count() != 0 {
			t.Fatal("terminal probe armed a timer")
		}
	}
}
