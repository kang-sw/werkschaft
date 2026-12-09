//go:build !windows

package wslockremote

import "os"

// IsReparsePoint reports whether info represents a symbolic link on POSIX hosts.
func IsReparsePoint(_ string, info os.FileInfo) bool {
	return info != nil && info.Mode()&os.ModeSymlink != 0
}
