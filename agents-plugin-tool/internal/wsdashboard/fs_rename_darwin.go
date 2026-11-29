//go:build darwin

package wsdashboard

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// renameNoReplace renames from to to, refusing an existing to atomically
// (renamex_np RENAME_EXCL); a file system without it gets renameChecked.
func renameNoReplace(from, to string) error {
	err := unix.RenamexNp(from, to, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOTSUP) {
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
