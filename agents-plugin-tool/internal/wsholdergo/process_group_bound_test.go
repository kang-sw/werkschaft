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

func TestSignalGroupDarwinTransientZombieEPERM(t *testing.T) {
	t.Run("transient_eperm_to_esrch", func(t *testing.T) {
		clock := newClock()
		var calls atomic.Int32
		done := make(chan error, 1)
		go func() {
			done <- signalGroupWithClock(42, syscall.SIGKILL, clock, func(pgid int, sig syscall.Signal) error {
				if pgid != -42 || sig != syscall.SIGKILL {
					return fmt.Errorf("unexpected kill(%d, %v)", pgid, sig)
				}
				if calls.Add(1) < 3 {
					return syscall.EPERM
				}
				return syscall.ESRCH
			}, true)
		}()
		for i := 0; i < 2; i++ {
			wstestutil.Wait(t, "retry timer armed", func() (bool, string) {
				return clock.count() == 1, fmt.Sprintf("timers=%d", clock.count())
			})
			clock.Advance(darwinZombieEPERMBudget / 10)
		}
		if err := <-done; err != nil {
			t.Fatalf("transient EPERM failed: %v", err)
		}
		if calls.Load() != 3 || clock.count() != 0 {
			t.Fatalf("calls=%d timers=%d", calls.Load(), clock.count())
		}
	})

	t.Run("persistent_eperm_surfaces", func(t *testing.T) {
		clock := newClock()
		done := make(chan error, 1)
		go func() {
			done <- signalGroupWithClock(42, syscall.SIGKILL, clock, func(int, syscall.Signal) error {
				return syscall.EPERM
			}, true)
		}()
		wstestutil.Wait(t, "persistent EPERM surfaced", func() (bool, string) {
			if clock.count() > 0 {
				clock.Advance(darwinZombieEPERMBudget)
			}
			select {
			case err := <-done:
				if err != syscall.EPERM {
					t.Errorf("err=%v want=EPERM", err)
				}
				return true, ""
			default:
				return false, fmt.Sprintf("timers=%d", clock.count())
			}
		})
	})

	t.Run("non_darwin_eperm_immediate", func(t *testing.T) {
		clock := newClock()
		err := signalGroupWithClock(42, syscall.SIGKILL, clock, func(int, syscall.Signal) error {
			return syscall.EPERM
		}, false)
		if err != syscall.EPERM || clock.count() != 0 {
			t.Fatalf("err=%v timers=%d", err, clock.count())
		}
	})
}

func TestDarwinAwareReapProbeTransientAndPersistentEPERM(t *testing.T) {
	t.Run("transient_eperm_to_esrch", func(t *testing.T) {
		clock := newClock()
		var calls atomic.Int32
		probe := darwinAwareReapProbe(clock, func(int, syscall.Signal) error {
			if calls.Add(1) < 3 {
				return syscall.EPERM
			}
			return syscall.ESRCH
		}, true)
		done := make(chan error, 1)
		go func() { done <- reapGroupWithClock(42, clock, probe) }()
		for i := 0; i < 2; i++ {
			wstestutil.Wait(t, "reap timer armed", func() (bool, string) {
				return clock.count() == 1, fmt.Sprintf("timers=%d", clock.count())
			})
			clock.Advance(darwinZombieEPERMBudget / 10)
		}
		if err := <-done; err != nil {
			t.Fatalf("transient reap EPERM failed: %v", err)
		}
	})

	t.Run("persistent_eperm_surfaces", func(t *testing.T) {
		clock := newClock()
		probe := darwinAwareReapProbe(clock, func(int, syscall.Signal) error {
			return syscall.EPERM
		}, true)
		done := make(chan error, 1)
		go func() { done <- reapGroupWithClock(42, clock, probe) }()
		wstestutil.Wait(t, "persistent reap EPERM surfaced", func() (bool, string) {
			if clock.count() > 0 {
				clock.Advance(darwinZombieEPERMBudget)
			}
			select {
			case err := <-done:
				if err != syscall.EPERM {
					t.Errorf("err=%v want=EPERM", err)
				}
				return true, ""
			default:
				return false, fmt.Sprintf("timers=%d", clock.count())
			}
		})
	})
}
