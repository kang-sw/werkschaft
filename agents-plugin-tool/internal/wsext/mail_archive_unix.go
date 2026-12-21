//go:build !windows

package wsext

import (
	"os"
	"syscall"
)

// openStagingReadOnly opens a staging file without following a symlink
// substituted after the Lstat check.
func openStagingReadOnly(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_CLOEXEC|syscall.O_NONBLOCK, 0)
}
