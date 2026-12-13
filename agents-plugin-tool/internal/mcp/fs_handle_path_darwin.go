//go:build darwin

package mcp

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// fsHandlePath is the path of f's open handle. F_GETPATH reports the
// canonical spelling: symlinks and the /var alias resolved, firmlinked
// data-volume paths in their root form, and the stored letter case.
func fsHandlePath(f *os.File) (string, bool) {
	conn, err := f.SyscallConn()
	if err != nil {
		return "", false
	}
	buf := make([]byte, unix.PathMax)
	var errno syscall.Errno
	if err := conn.Control(func(fd uintptr) {
		_, _, errno = syscall.Syscall(syscall.SYS_FCNTL, fd, unix.F_GETPATH, uintptr(unsafe.Pointer(&buf[0])))
	}); err != nil || errno != 0 {
		return "", false
	}
	n := bytes.IndexByte(buf, 0)
	if n <= 0 || buf[0] != '/' {
		return "", false
	}
	return string(buf[:n]), true
}
