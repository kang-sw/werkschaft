//go:build !windows

package wssplash

import "io"

// Main runs the standalone startup splash helper. On non-Windows platforms it
// is a Phase 1 no-op returning 0 immediately.
func Main(_ io.Reader) int {
	return 0
}
