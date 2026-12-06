//go:build unix

package mcp

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

func openStudioImageRoot(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	return os.NewFile(uintptr(fd), path), nil
}

// Each component is opened relative to an already pinned directory, never via
// the mutable absolute pathname. NONBLOCK ensures a swapped FIFO cannot stall.
func openConfinedStudioFile(root *os.File, relative string) (*os.File, error) {
	if !filepath.IsLocal(relative) || relative == "." || strings.Contains(relative, "\\") {
		return nil, os.ErrInvalid
	}
	parts := strings.Split(relative, string(filepath.Separator))
	parent := root
	for i, part := range parts {
		if part == "" || part == "." || part == ".." {
			if parent != root {
				parent.Close()
			}
			return nil, os.ErrInvalid
		}
		flags := unix.O_RDONLY | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
		if i < len(parts)-1 {
			flags |= unix.O_DIRECTORY
		}
		fd, err := unix.Openat(int(parent.Fd()), part, flags, 0)
		if parent != root {
			parent.Close()
		}
		if err != nil {
			return nil, err
		}
		parent = os.NewFile(uintptr(fd), filepath.Join(root.Name(), relative))
	}
	return parent, nil
}
