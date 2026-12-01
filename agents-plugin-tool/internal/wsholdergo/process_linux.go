//go:build linux

package wsholdergo

import (
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

var subreaper struct {
	once sync.Once
	err  error
}

func prepareReaping() error {
	subreaper.once.Do(func() { subreaper.err = unix.Prctl(unix.PR_SET_CHILD_SUBREAPER, 1, 0, 0, 0) })
	return subreaper.err
}

// The direct child's sole cmd.Wait has already returned. Wait only in its
// unique process group, never wait(-1), so no sibling's waiter can be stolen.
func reapGroup(pgid int) error {
	for {
		var status syscall.WaitStatus
		_, err := syscall.Wait4(-pgid, &status, 0, nil)
		if err == syscall.EINTR {
			continue
		}
		if err == syscall.ECHILD {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
