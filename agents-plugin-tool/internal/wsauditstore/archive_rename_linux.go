//go:build linux

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

// renameArchive fails closed when the platform cannot refuse replacement.
func renameArchive(from, to string) error {
	wsstate.CountFileIO("rename")
	return unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
}
