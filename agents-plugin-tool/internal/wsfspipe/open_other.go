//go:build !unix && !windows

package wsfspipe

import (
	"errors"
	"os"
)

// Platforms without a safe nonblocking opener fail closed.
func platformPathError(string) error {
	return errors.New("unsupported filesystem platform")
}

func openReadOnly(string) (*os.File, error) {
	return nil, errors.New("unsupported filesystem platform")
}
