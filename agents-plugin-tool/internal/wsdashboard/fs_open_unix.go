//go:build unix

package wsdashboard

import (
	"os"
	"syscall"
)

// openNoFollow opens path for reading without following a symlink in its
// last element (O_NOFOLLOW) and without blocking on a FIFO or a device
// (O_NONBLOCK), so a source swapped after it was checked opens as itself:
// the caller then refuses anything but the regular file it planned.
func openNoFollow(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
