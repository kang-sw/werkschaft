//go:build !windows

package wsdashboard

import (
	"errors"
	"syscall"
)

func isRetryableRename(err error) bool {
	return errors.Is(err, syscall.EBUSY) || errors.Is(err, syscall.EACCES)
}
