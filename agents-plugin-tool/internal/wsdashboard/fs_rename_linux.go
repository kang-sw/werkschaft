//go:build linux

package wsdashboard

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames from to to, refusing an existing to atomically
// (renameat2 RENAME_NOREPLACE); a kernel or file system without it gets
// renameChecked.
func renameNoReplace(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) {
		return renameChecked(from, to)
	}
	if err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// crossDevice reports a rename refused because from and to are on two
// file systems.
func crossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
