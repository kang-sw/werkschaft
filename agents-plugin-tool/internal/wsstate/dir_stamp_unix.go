//go:build !windows

package wsstate

import (
	"fmt"
	"os"
	"syscall"
)

func dirIdentity(info os.FileInfo) string {
	s, ok := info.Sys().(*syscall.Stat_t)
	if !ok || s == nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", s.Dev, s.Ino)
}
