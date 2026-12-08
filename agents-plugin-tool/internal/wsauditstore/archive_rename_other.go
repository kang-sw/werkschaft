//go:build !darwin && !linux && !windows

package wsauditstore

import (
	"errors"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// renameArchive fails closed when the platform cannot refuse replacement.
func renameArchive(from, to string) error {
	wsstate.CountFileIO("rename")
	return errors.New("exclusive archive rename is unsupported on this platform")
}
