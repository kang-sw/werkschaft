//go:build windows

package wsdashboard

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// renameNoReplace renames from to to, refusing an existing to atomically:
// MoveFileEx without MOVEFILE_REPLACE_EXISTING (and without
// MOVEFILE_COPY_ALLOWED, so another volume answers ERROR_NOT_SAME_DEVICE).
func renameNoReplace(from, to string) error {
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(f, t, 0); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}

// crossDevice reports a rename refused because from and to are on two
// volumes.
func crossDevice(err error) bool { return errors.Is(err, windows.ERROR_NOT_SAME_DEVICE) }
