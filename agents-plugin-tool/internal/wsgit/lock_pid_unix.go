//go:build !windows

package wsgit

import "syscall"

func lockPIDStatus(pid int) string {
	if pid <= 0 {
		return "unknown"
	}
	err := syscall.Kill(pid, 0)
	if err == nil {
		return "alive"
	}
	if err == syscall.ESRCH {
		return "exited"
	}
	return "unknown"
}
