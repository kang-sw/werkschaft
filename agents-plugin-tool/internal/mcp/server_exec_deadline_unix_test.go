//go:build !windows

package mcp

import "syscall"

func deadlinePIDAlive(pid int) bool {
	return syscall.Kill(pid, 0) != syscall.ESRCH
}
