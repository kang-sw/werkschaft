//go:build darwin || linux

package wslock

import (
	"errors"
	"syscall"
)

func classifyAccessDenied(err error) error {
	if errors.Is(err, syscall.EPERM) && !errors.Is(err, ErrAccessDenied) {
		return errors.Join(ErrAccessDenied, err)
	}
	return err
}
