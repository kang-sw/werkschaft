//go:build windows

package mcp

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

// fsHandlePath is the normalized final path of f's open handle, with
// symlinks and junctions resolved, in its drive-letter or UNC spelling.
func fsHandlePath(f *os.File) (string, bool) {
	conn, err := f.SyscallConn()
	if err != nil {
		return "", false
	}
	var path string
	var finalErr error
	if err := conn.Control(func(fd uintptr) {
		// FILE_NAME_NORMALIZED | VOLUME_NAME_DOS, both 0.
		buf := make([]uint16, windows.MAX_PATH)
		for {
			n, err := windows.GetFinalPathNameByHandle(windows.Handle(fd), &buf[0], uint32(len(buf)), 0)
			if err != nil {
				finalErr = err
				return
			}
			if int(n) < len(buf) {
				path = windows.UTF16ToString(buf[:n])
				return
			}
			buf = make([]uint16, n+1)
		}
	}); err != nil || finalErr != nil || path == "" {
		return "", false
	}
	if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
		return `\\` + rest, true
	}
	return strings.TrimPrefix(path, `\\?\`), true
}
