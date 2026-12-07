//go:build unix

package wsattach

import (
	"os"
	"syscall"
)

// Nonblocking/no-follow prevents a final-hop replacement from opening a FIFO
// indefinitely or following a new symlink before SameFile can reject it.
func openRegular(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
}
