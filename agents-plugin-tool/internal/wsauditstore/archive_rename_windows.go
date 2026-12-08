//go:build windows

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
)

// renameArchive fails closed when the platform cannot refuse replacement.
func renameArchive(from, to string) error {
	wsstate.CountFileIO("rename")
	f, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	t, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(f, t, 0)
}
