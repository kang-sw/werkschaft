//go:build darwin || linux

package wslock

import (
	"errors"
	"fmt"
	"os/exec"
	"runtime"

	"golang.org/x/sys/unix"
)

// startPayloadWithNice lowers the calling OS thread's scheduling priority to
// *target before starting cmd when *target is positive and higher than the
// current nice value. Locking the OS thread across Getpriority, Setpriority,
// and cmd.Start ensures thread-scoped Linux setpriority(2) is deterministically
// inherited by the child process. EPERM/EACCES and other priority errors fail
// open with a notice written to cmd.Stderr.
func startPayloadWithNice(cmd *exec.Cmd, target *int) error {
	if target == nil || *target <= 0 {
		return cmd.Start()
	}
	targetNice := *target
	if targetNice > maxLaneNice {
		targetNice = maxLaneNice
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	notice := applyProcessNice(
		targetNice,
		currentProcessNice,
		func(prio int) error {
			return unix.Setpriority(unix.PRIO_PROCESS, 0, prio)
		},
	)
	if notice != "" && cmd.Stderr != nil {
		fmt.Fprintln(cmd.Stderr, notice)
	}
	return cmd.Start()
}

func applyProcessNice(targetNice int, getNice func() (int, error), setNice func(int) error) string {
	if targetNice <= 0 {
		return ""
	}
	if targetNice > maxLaneNice {
		targetNice = maxLaneNice
	}
	currentNice, err := getNice()
	if err != nil {
		return fmt.Sprintf("wslock: unable to read current nice level (%v); continuing without nice adjustment", err)
	}
	if targetNice <= currentNice {
		return ""
	}
	if err := setNice(targetNice); err != nil {
		if errors.Is(err, unix.EPERM) || errors.Is(err, unix.EACCES) {
			return fmt.Sprintf("wslock: nice %d denied (%v); continuing fail-open", targetNice, err)
		}
		return fmt.Sprintf("wslock: nice %d failed (%v); continuing fail-open", targetNice, err)
	}
	return ""
}
