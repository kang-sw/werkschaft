//go:build !windows

package wslive

import (
	"errors"
	"os"
)

func isClosedHandleStatErr(err error) bool {
	return errors.Is(err, os.ErrClosed)
}
