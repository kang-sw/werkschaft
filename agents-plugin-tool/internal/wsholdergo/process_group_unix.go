//go:build !windows

package wsholdergo

import (
	"runtime"
	"syscall"
	"time"
)

// Leave orphan adoption to the OS reaper. A process-wide subreaper also adopts
// descendants that escape with setsid, outside every group we own and wait on.
func prepareReaping() error { return nil }

// The direct child's sole cmd.Wait has returned and its group has been killed.
// The OS reaper owns orphaned descendants; wait for their group to disappear
// without consuming any other exec.Cmd's exit status. This exit-path kernel
// query performs no file I/O and never runs on stdin/output/status paths.
const groupReapBudget = 5 * time.Second

// On Darwin (XNU), killpg1() returns EPERM instead of ESRCH when every
// remaining member of a process group is an exiting/zombie process awaiting
// reap by launchd (PID 1). Retry briefly until the group accepts the signal or
// disappears (ESRCH), while still surfacing persistent EPERM.
const darwinZombieEPERMBudget = 2 * time.Second

func signalGroup(pgid int, sig syscall.Signal) error {
	return signalGroupWithClock(pgid, sig, wallClock{}, syscall.Kill, runtime.GOOS == "darwin")
}

func signalGroupWithClock(pgid int, sig syscall.Signal, clock Clock, kill func(int, syscall.Signal) error, retryZombieEPERM bool) error {
	err := kill(-pgid, sig)
	if err == nil || err == syscall.ESRCH {
		return nil
	}
	if err != syscall.EPERM || !retryZombieEPERM {
		return err
	}
	deadline := clock.Now().Add(darwinZombieEPERMBudget)
	interval := 5 * time.Millisecond
	for {
		remaining := deadline.Sub(clock.Now())
		if remaining <= 0 {
			return err
		}
		ready := make(chan struct{})
		t := clock.AfterFunc(min(interval, remaining), func() { close(ready) })
		<-ready
		t.Stop()
		err = kill(-pgid, sig)
		if err == nil || err == syscall.ESRCH {
			return nil
		}
		if err != syscall.EPERM {
			return err
		}
		interval = min(interval*2, 100*time.Millisecond)
	}
}

func darwinAwareReapProbe(clock Clock, probe func(int, syscall.Signal) error, retryZombieEPERM bool) func(int, syscall.Signal) error {
	if !retryZombieEPERM {
		return probe
	}
	var epermSince time.Time
	return func(pgid int, sig syscall.Signal) error {
		err := probe(pgid, sig)
		if err != syscall.EPERM {
			epermSince = time.Time{}
			return err
		}
		now := clock.Now()
		if epermSince.IsZero() {
			epermSince = now
			return nil
		}
		if now.Sub(epermSince) < darwinZombieEPERMBudget {
			return nil
		}
		return err
	}
}

func reapGroup(pgid int) error {
	clock := wallClock{}
	return reapGroupWithClock(pgid, clock, darwinAwareReapProbe(clock, syscall.Kill, runtime.GOOS == "darwin"))
}

func reapGroupWithClock(pgid int, clock Clock, probe func(int, syscall.Signal) error) error {
	deadline := clock.Now().Add(groupReapBudget)
	for {
		err := probe(-pgid, 0)
		if err == syscall.ESRCH {
			return nil
		}
		if err != nil {
			return err
		}
		remaining := deadline.Sub(clock.Now())
		if remaining <= 0 {
			return refusal("cleanup_pending", "process group still exists after bounded reap wait")
		}
		ready := make(chan struct{})
		t := clock.AfterFunc(min(100*time.Millisecond, remaining), func() { close(ready) })
		<-ready
		t.Stop()
	}
}
