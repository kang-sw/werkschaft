//go:build !windows

package wsholdergo

import (
	"errors"
	"syscall"
)

func connectionRefused(err error) bool { return errors.Is(err, syscall.ECONNREFUSED) }

// isTransientAcceptError reports listener Accept failures caused by brief
// process/system descriptor exhaustion; the accept loop backs off and retries.
func isTransientAcceptError(err error) bool {
	return errors.Is(err, syscall.EMFILE) || errors.Is(err, syscall.ENFILE)
}
