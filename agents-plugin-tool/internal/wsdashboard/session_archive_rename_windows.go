//go:build windows

package wsdashboard

import (
	"errors"
	"syscall"
)

func isRetryableRename(err error) bool {
	return errors.Is(err, syscall.Errno(32)) || errors.Is(err, syscall.ERROR_ACCESS_DENIED)
}
