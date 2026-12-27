//go:build !windows

package wsdirwatch

import (
	"fmt"
	"runtime"
)

func platformWatchSubtree(string, func([]string), func(error)) (Subtree, error) {
	return nil, fmt.Errorf("wsdirwatch: no single-handle subtree watcher on %s: %w", runtime.GOOS, ErrSubtreeUnsupported)
}
