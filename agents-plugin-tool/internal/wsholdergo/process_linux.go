//go:build linux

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
func reapGroup(pgid int) error {
	for {
		err := syscall.Kill(-pgid, 0)
		if err == syscall.ESRCH {
			return nil
		}
		if err != nil {
			return err
		}
		t := time.NewTimer(100 * time.Millisecond)
		<-t.C
		t.Stop()
	}
}
