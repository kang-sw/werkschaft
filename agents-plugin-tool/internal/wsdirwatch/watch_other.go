//go:build !windows && !linux && !darwin

package wsdirwatch

import (
	"errors"
	"fmt"
	"runtime"
)

func platformStart(string, func(string), func()) (func(), error) {
	return nil, fmt.Errorf("wsdirwatch: native directory watching is unsupported on %s: %w", runtime.GOOS, errors.ErrUnsupported)
}

func platformNamespaceStart(dir string, invalid func()) (func(), error) {
	return platformStart(dir, nil, invalid)
}
