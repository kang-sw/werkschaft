//go:build unix

package mcp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// studioPinParent walks from the trusted root with no-follow directory opens.
// The returned descriptor remains anchored across ancestor renames.
func studioPinParent(root, relative string) (int, string, error) {
	if !filepath.IsLocal(relative) || relative == "." || strings.Contains(relative, "\\") {
		return -1, "", os.ErrInvalid
	}
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		if part == ".." || part == "." || part == "" {
			return -1, "", os.ErrInvalid
		}
	}
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, "", err
	}
	parts := strings.Split(relative, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		next, err := unix.Openat(fd, part, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
		unix.Close(fd)
		if err != nil {
			return -1, "", err
		}
		fd = next
	}
	return fd, parts[len(parts)-1], nil
}

func studioRegularAt(fd int, name string, missingOK bool) error {
	var st unix.Stat_t
	err := unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW)
	if missingOK && errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return os.ErrInvalid
	}
	return nil
}

func studioFileDelete(root, relative string) error {
	fd, name, err := studioPinParent(root, relative)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	if err := studioRegularAt(fd, name, false); err != nil {
		return err
	}
	return unix.Unlinkat(fd, name, 0)
}

func studioFileRename(root, fromRel, toRel string, overwrite bool) error {
	from, source, err := studioPinParent(root, fromRel)
	if err != nil {
		return err
	}
	defer unix.Close(from)
	to, target, err := studioPinParent(root, toRel)
	if err != nil {
		return err
	}
	defer unix.Close(to)
	if err := studioRegularAt(from, source, false); err != nil {
		return err
	}
	if err := studioRegularAt(to, target, true); err != nil {
		return err
	}
	if overwrite {
		return unix.Renameat(from, source, to, target)
	}
	return studioRenameNoReplace(from, source, to, target)
}
