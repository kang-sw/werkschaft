//go:build darwin

package mcp

import (
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// fsReadCasePrefix admits only the authority-sized prefix whose stored spelling
// and identity agree with root. EqualFold only selects a possible spelling;
// it never grants reach on its own, including on case-sensitive volumes.
func fsReadCasePrefix(root, path string) (string, string) {
	return fsReadCaseMatch(root, path, fsReadCasePath)
}

// fsReadCasePath never follows a link, even in an ancestor. Event-only,
// nonblocking opens inspect the prefix without reading file contents or waiting
// on a FIFO. Only regular files and directories can prove an authority spelling.
func fsReadCasePath(path string) (string, os.FileInfo) {
	flags := unix.O_EVTONLY | unix.O_NONBLOCK | unix.O_NOFOLLOW | unix.O_CLOEXEC
	fd, err := unix.Open("/", flags|unix.O_DIRECTORY, 0)
	if err != nil {
		return "", nil
	}
	for _, part := range strings.Split(strings.TrimPrefix(path, "/"), "/") {
		if part == "" || part == "." || part == ".." {
			unix.Close(fd)
			return "", nil
		}
		var before unix.Stat_t
		if err := unix.Fstatat(fd, part, &before, unix.AT_SYMLINK_NOFOLLOW); err != nil ||
			before.Mode&unix.S_IFMT != unix.S_IFREG && before.Mode&unix.S_IFMT != unix.S_IFDIR {
			unix.Close(fd)
			return "", nil
		}
		next, err := unix.Openat(fd, part, flags, 0)
		unix.Close(fd)
		if err != nil {
			return "", nil
		}
		fd = next
		var after unix.Stat_t
		if err := unix.Fstat(fd, &after); err != nil || before.Dev != after.Dev ||
			before.Ino != after.Ino || before.Mode&unix.S_IFMT != after.Mode&unix.S_IFMT {
			unix.Close(fd)
			return "", nil
		}
	}
	file := os.NewFile(uintptr(fd), path)
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", nil
	}
	stored, ok := fsHandlePath(file)
	if !ok {
		return "", nil
	}
	return stored, info
}
