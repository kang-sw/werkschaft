//go:build windows

package wstestutil

import (
	"errors"
	"syscall"
)

const (
	processQueryLimitedInformation               = 0x1000
	errorInvalidParameter          syscall.Errno = 87
)

// processAlive is conservative: only ERROR_INVALID_PARAMETER from
// OpenProcess (no such PID) or a signaled process object (exited but still
// referenced) reports dead. Access denied and every other failure keep the
// PID alive so the suite-home sweep never removes a live run's home.
func processAlive(pid int) bool {
	handle, err := syscall.OpenProcess(processQueryLimitedInformation|syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		return !errors.Is(err, errorInvalidParameter)
	}
	defer syscall.CloseHandle(handle)
	event, err := syscall.WaitForSingleObject(handle, 0)
	if err != nil {
		return true
	}
	return event != syscall.WAIT_OBJECT_0
}
