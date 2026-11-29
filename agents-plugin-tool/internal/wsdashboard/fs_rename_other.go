//go:build !darwin && !linux && !windows

package wsdashboard

import (
	"errors"
	"syscall"
)

// renameNoReplace renames from to to, refusing an existing to
// (renameChecked: this host offers no atomic no-replace rename here).
func renameNoReplace(from, to string) error { return renameChecked(from, to) }

// crossDevice reports a rename refused because from and to are on two
// file systems.
func crossDevice(err error) bool { return errors.Is(err, syscall.EXDEV) }
