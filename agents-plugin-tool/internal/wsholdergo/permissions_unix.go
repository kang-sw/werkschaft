//go:build !windows

package wsholdergo

import (
	"fmt"
	"os"
	"syscall"
)

func restrictPath(path string, directory bool) error {
	i, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if i.Mode()&os.ModeSymlink != 0 || i.IsDir() != directory || (!directory && !i.Mode().IsRegular()) {
		return fmt.Errorf("invalid holder state file type")
	}
	if stat, ok := i.Sys().(*syscall.Stat_t); !ok || stat.Uid != uint32(os.Geteuid()) {
		return fmt.Errorf("holder state belongs to another user")
	}
	mode := os.FileMode(0600)
	if directory {
		mode = 0700
	}
	return os.Chmod(path, mode)
}
