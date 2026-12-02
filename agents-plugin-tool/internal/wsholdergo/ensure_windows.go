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
