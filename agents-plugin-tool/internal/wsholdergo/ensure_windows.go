//go:build windows

package wsholdergo

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

func connectionRefused(err error) bool {
	// Winsock errors do not compare equal to the portable syscall errno.
	return errors.Is(err, windows.WSAECONNREFUSED) || errors.Is(err, syscall.ECONNREFUSED)
}

// isTransientAcceptError reports listener Accept failures caused by brief
// socket-handle or buffer exhaustion; the accept loop backs off and retries.
func isTransientAcceptError(err error) bool {
	return errors.Is(err, windows.WSAEMFILE) || errors.Is(err, windows.WSAENOBUFS)
}
