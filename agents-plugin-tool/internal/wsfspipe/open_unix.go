//go:build unix

package wsfspipe

import (
	"os"

	"golang.org/x/sys/unix"
)

func platformPathError(string) error { return nil }

func openReadOnly(path string) (*os.File, error) {
	// Pre-stat refuses special files. NONBLOCK also bounds a FIFO swapped in
	// after that check; NOCTTY prevents a swapped terminal taking control.
	// Regular/network filesystem kernel calls themselves are not preemptible.
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}
