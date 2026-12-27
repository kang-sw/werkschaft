//go:build unix

package wstestutil

import (
	"errors"
	"syscall"
)

// processAlive is conservative: only ESRCH (no such process) reports dead.
// EPERM means the process exists under another user, and any other error
// keeps the PID alive so the suite-home sweep never removes a live run's home.
func processAlive(pid int) bool {
	return !errors.Is(syscall.Kill(pid, 0), syscall.ESRCH)
}
