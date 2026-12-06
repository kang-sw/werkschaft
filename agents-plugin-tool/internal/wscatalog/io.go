package wscatalog

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"path/filepath"
)

// Count resolution attempts explicitly; EvalSymlinks may perform multiple OS
// operations internally, so this counter is not a kernel syscall count.
func catalogRealPath(p string) (string, error) {
	wsstate.CountFileIO("eval_symlinks")
	return filepath.EvalSymlinks(p)
}
