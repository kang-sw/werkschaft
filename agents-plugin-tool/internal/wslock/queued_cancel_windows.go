//go:build windows

package wslock

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

func renameQueueFile(from, to string) error {
	return retryTransientWindowsGate(func() error {
		return os.Rename(from, to)
	})
}

func isTransientWindowsGateError(err error) bool {
	return errors.Is(err, windows.ERROR_ACCESS_DENIED) ||
		errors.Is(err, windows.ERROR_SHARING_VIOLATION)
}

func retryTransientWindowsGate(op func() error) error {
	deadline := time.Now().Add(2 * time.Second)
	backoff := 2 * time.Millisecond
	for {
		err := op()
		if err == nil || !isTransientWindowsGateError(err) || time.Now().After(deadline) {
			return err
		}
		timer := time.NewTimer(backoff)
		<-timer.C
		timer.Stop()
		if backoff < 50*time.Millisecond {
			backoff *= 2
		}
	}
}

func withQueueGateOS(gatePath string, fn func() error) error {
	namePtr, err := windows.UTF16PtrFromString(gatePath)
	if err != nil {
		return &os.PathError{Op: "open", Path: gatePath, Err: err}
	}
	const (
		access = windows.GENERIC_READ | windows.GENERIC_WRITE | windows.DELETE
		flags  = windows.FILE_ATTRIBUTE_NORMAL | windows.FILE_FLAG_DELETE_ON_CLOSE
	)
	var h windows.Handle
	err = retryTransientWindowsGate(func() error {
		var openErr error
		h, openErr = windows.CreateFile(
			namePtr,
			access,
			0,
			nil,
			windows.OPEN_ALWAYS,
			flags,
			0,
		)
		return openErr
	})
	if err != nil {
		return &os.PathError{Op: "open", Path: gatePath, Err: err}
	}
	defer windows.CloseHandle(h)
	return fn()
}
