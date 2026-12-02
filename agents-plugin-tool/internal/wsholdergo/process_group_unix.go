//go:build !windows

package wsholdergo

import (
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

func reapGroup(pgid int) error {
	return reapGroupWithClock(pgid, wallClock{}, syscall.Kill)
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
