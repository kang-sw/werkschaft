//go:build darwin

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/unix"
)

// renameArchive fails closed when the platform cannot refuse replacement.
func renameArchive(from, to string) error {
	wsstate.CountFileIO("rename")
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
