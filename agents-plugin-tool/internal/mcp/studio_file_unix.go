//go:build unix

package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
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
	// Pin the source inode, not just its parent: a checked basename can be
	// replaced with a directory or symlink before a name-based rename.
	fd, err := unix.Openat(from, source, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	file := os.NewFile(uintptr(fd), source)
	defer file.Close()
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		return err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return os.ErrInvalid
	}
	return studioRenamePinned(from, source, to, target, overwrite, file, &st)
}

// Publish only bytes from the pinned regular file. The staging name is random
// and exclusively created in the pinned destination directory. This is a
// copy-and-unlink rename: inode identity and hard links are not preserved.
func studioRenamePinned(from int, source string, to int, target string, overwrite bool, file io.Reader, st *unix.Stat_t) error {
	matches := func() bool {
		var current unix.Stat_t
		return unix.Fstatat(from, source, &current, unix.AT_SYMLINK_NOFOLLOW) == nil &&
			current.Mode&unix.S_IFMT == unix.S_IFREG && current.Dev == st.Dev && current.Ino == st.Ino
	}
	if !matches() {
		return fmt.Errorf("source changed before rename")
	}
	if err := studioRegularAt(to, target, true); err != nil {
		return err
	}
	var fromDir, toDir unix.Stat_t
	if source == target && unix.Fstat(from, &fromDir) == nil && unix.Fstat(to, &toDir) == nil && fromDir.Dev == toDir.Dev && fromDir.Ino == toDir.Ino {
		if overwrite {
			return nil
		}
		return os.ErrExist
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temp := ".studio-rename-" + hex.EncodeToString(nonce[:])
	fd, err := unix.Openat(to, temp, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0600)
	if err != nil {
		return err
	}
	defer unix.Unlinkat(to, temp, 0)
	stage := os.NewFile(uintptr(fd), temp)
	_, copyErr := io.CopyN(stage, file, st.Size)
	if copyErr == nil {
		copyErr = stage.Chmod(os.FileMode(st.Mode & 0777))
	}
	closeErr := stage.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if !matches() {
		return fmt.Errorf("source changed before rename")
	}
	if overwrite {
		err = unix.Renameat(to, temp, to, target)
	} else {
		err = studioRenameNoReplace(to, temp, to, target)
	}
	if err != nil {
		return err
	}
	if !matches() {
		return fmt.Errorf("destination published; source changed and was retained")
	}
	// Unlinkat without AT_REMOVEDIR can never remove a swapped directory.
	return unix.Unlinkat(from, source, 0)
}
