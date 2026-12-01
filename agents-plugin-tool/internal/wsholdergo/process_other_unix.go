//go:build !windows && !linux

package wsholdergo

import (
	"syscall"
	"time"
)

func prepareReaping() error { return nil }
func reapGroup(pgid int) error {
	// These descendants are reaped by the OS, not this process. Wait for group
	// disappearance after KILL before releasing ownership. This exit-path kernel
	// query touches no files and never runs on stdin/output/status paths.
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
