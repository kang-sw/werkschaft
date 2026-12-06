//go:build !windows

package wsdashboard

import (
	"os"
	"syscall"
)

func attachmentSingleLink(_ string, info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return ok && stat.Nlink == 1
}
