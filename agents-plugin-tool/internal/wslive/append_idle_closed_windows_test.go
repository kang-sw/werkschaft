//go:build windows

package wslive

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func isClosedHandleStatErr(err error) bool {
	return errors.Is(err, os.ErrClosed) || errors.Is(err, windows.ERROR_INVALID_HANDLE)
}
