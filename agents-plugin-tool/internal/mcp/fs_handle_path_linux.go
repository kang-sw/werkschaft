//go:build linux

package mcp

import (
	"os"
	"path/filepath"
	"strconv"
)

// fsHandlePath is the path of f's open handle as /proc reports it, with
// every symlink resolved. Without /proc it reports none.
func fsHandlePath(f *os.File) (string, bool) {
	conn, err := f.SyscallConn()
	if err != nil {
		return "", false
	}
	var path string
	var readErr error
	if err := conn.Control(func(fd uintptr) {
		path, readErr = os.Readlink("/proc/self/fd/" + strconv.FormatUint(uint64(fd), 10))
	}); err != nil || readErr != nil || !filepath.IsAbs(path) {
		return "", false
	}
	return path, true
}
