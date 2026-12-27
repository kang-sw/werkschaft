//go:build !windows

package wscomputeruse

import (
	"os"
	"syscall"
)

// openSeqFile never blocks on a FIFO swapped in after the regular-file check;
// the caller's fstat then rejects it.
func openSeqFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
}
