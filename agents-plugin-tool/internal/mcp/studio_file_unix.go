//go:build unix

package mcp

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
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
	return studioRenamePinned(from, source, to, target, overwrite, file, &st, nil, nil)
}

// Publication preserves the original inode, including concurrent appends and
// open writers, with zero byte copying. Linux no-replace links the pinned FD
// directly to the target without staging. Other publication paths validate a
// temporary hard link before rename. Directory substitutions cannot be linked;
// symlink substitutions fail the regular-file and device/inode checks.
//
// POSIX renameat takes names, not FDs: an adversary with the same UID and write
// access can still race a basename between validation and the next operation.
// Cleanup therefore moves the current source name to a private name atomically,
// checks that moved inode, and only unlinks that private name when it is the
// pinned inode. A changed source is moved back without ever unlinking its
// basename.
func studioRenamePinned(from int, source string, to int, target string, overwrite bool, file *os.File, st *unix.Stat_t, beforeLink, beforeCleanup func()) error {
	matches := func(fd int, name string) bool {
		var current unix.Stat_t
		return unix.Fstatat(fd, name, &current, unix.AT_SYMLINK_NOFOLLOW) == nil && current.Mode&unix.S_IFMT == unix.S_IFREG && current.Dev == st.Dev && current.Ino == st.Ino
	}
	if !matches(from, source) {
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
	cleanup := func() error {
		if beforeCleanup != nil {
			beforeCleanup()
		}
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return err
		}
		moved := ".studio-cleanup-" + hex.EncodeToString(nonce[:])
		if err := studioRenameNoReplace(from, source, from, moved); err != nil {
			return fmt.Errorf("source changed before cleanup: %w", err)
		}
		var movedStat unix.Stat_t
		if err := unix.Fstatat(from, moved, &movedStat, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if movedStat.Mode&unix.S_IFMT == unix.S_IFREG && movedStat.Dev == st.Dev && movedStat.Ino == st.Ino {
			return unix.Unlinkat(from, moved, 0)
		}
		if err := studioRenameNoReplace(from, moved, from, source); err != nil {
			return fmt.Errorf("destination published; changed source retained as %s: %w", moved, err)
		}
		return fmt.Errorf("destination published; source changed and was retained")
	}
	if beforeLink != nil {
		beforeLink()
	}
	if studioDirectPinnedLink {
		// Refuse an observed directory substitution before publication. A later
		// swap still cannot redirect the FD-based link to that directory.
		var current unix.Stat_t
		if err := unix.Fstatat(from, source, &current, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return err
		}
		if current.Mode&unix.S_IFMT == unix.S_IFDIR {
			return fmt.Errorf("source changed to directory")
		}
		err := studioLinkPinned(from, source, to, target, int(file.Fd()), true)
		if err == nil {
			if !matches(to, target) {
				_ = unix.Unlinkat(to, target, 0)
				return fmt.Errorf("linked source changed")
			}
			return cleanup()
		}
		if !errors.Is(err, unix.ENOSYS) {
			if !errors.Is(err, unix.EEXIST) || !overwrite {
				return err
			}
			if err := studioRegularAt(to, target, false); err != nil {
				return err
			}
		}
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return err
	}
	temp := ".studio-rename-" + hex.EncodeToString(nonce[:])
	if err := studioLinkPinned(from, source, to, temp, int(file.Fd()), false); err != nil {
		return err
	}
	defer unix.Unlinkat(to, temp, 0)
	if !matches(to, temp) {
		return fmt.Errorf("linked source changed")
	}
	if err := studioRegularAt(to, target, true); err != nil {
		return err
	}
	var err error
	if overwrite {
		err = unix.Renameat(to, temp, to, target)
	} else {
		err = studioRenameNoReplace(to, temp, to, target)
	}
	if err != nil {
		return err
	}
	return cleanup()
}
