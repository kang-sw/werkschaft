//go:build !windows

package wsholder

import "syscall"

// The caller has matched the holder's process identity immediately before this
// signal. The controller shares this group; its supervisor has its own session.
func terminateHolder(pid int) error {
	if pid <= 1 {
		return syscall.EINVAL
	}
	return syscall.Kill(-pid, syscall.SIGTERM)
}
