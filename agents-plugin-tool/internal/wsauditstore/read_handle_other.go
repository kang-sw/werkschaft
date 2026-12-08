//go:build !windows

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"os"
)

func openSegmentReader(path string) (*os.File, error) {
	return wsstate.OpenFile(path, os.O_RDONLY, 0)
}
