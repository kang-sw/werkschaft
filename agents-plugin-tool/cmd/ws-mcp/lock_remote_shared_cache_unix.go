//go:build darwin || linux

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

func remoteSharedCacheOpenDir(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open cache directory", Path: path, Err: err}
	}
	return os.NewFile(uintptr(fd), path), nil
}

func remoteSharedCacheMkdir(parent *os.File, name string) error {
	return unix.Mkdirat(int(parent.Fd()), name, 0700)
}

func remoteSharedCacheOpenMarker(dir *os.File, create bool) (*os.File, error) {
	flags := unix.O_RDWR | unix.O_NOFOLLOW | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_NOCTTY
	if !create {
		var info unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), remoteSharedCacheMarker, &info, unix.AT_SYMLINK_NOFOLLOW); err != nil {
			return nil, &os.PathError{Op: "stat cache marker", Path: dir.Name(), Err: err}
		}
		if info.Mode&unix.S_IFMT != unix.S_IFREG || info.Nlink != 1 {
			return nil, errors.New("cache marker must be regular and link-free, including hardlinks")
		}
	}
	if create {
		flags |= unix.O_CREAT | unix.O_EXCL
	}
	fd, err := unix.Openat(int(dir.Fd()), remoteSharedCacheMarker, flags, 0600)
	if err != nil {
		return nil, &os.PathError{Op: "open cache marker", Path: dir.Name(), Err: err}
	}
	return os.NewFile(uintptr(fd), dir.Name()+"/"+remoteSharedCacheMarker), nil
}

func remoteSharedCacheLock(f *os.File, exclusive bool) error {
	operation := unix.LOCK_SH
	if exclusive {
		operation = unix.LOCK_EX
	}
	if err := unix.Flock(int(f.Fd()), operation|unix.LOCK_NB); err != nil {
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return errRemoteSharedCacheBusy
		}
		return err
	}
	return nil
}

func remoteSharedCacheDowngrade(f *os.File) error { return remoteSharedCacheLock(f, false) }

func remoteSharedCacheOwned(f *os.File, directory bool) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st.Uid != uint32(os.Geteuid()) || info.Mode().Perm()&0022 != 0 {
		return fmt.Errorf("cache %q is not exclusively owned by the current user", f.Name())
	}
	if directory {
		if !info.IsDir() {
			return errors.New("cache root is not a directory")
		}
	} else if !info.Mode().IsRegular() || st.Nlink != 1 {
		return errors.New("cache marker must be regular and link-free, including hardlinks")
	}
	return nil
}

func remoteSharedCacheAncestorOwner(path string, info os.FileInfo) error {
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || (st.Uid != uint32(os.Geteuid()) && st.Uid != 0) ||
		(info.Mode().Perm()&0022 != 0 && info.Mode()&os.ModeSticky == 0) {
		return fmt.Errorf("unsafe cache ancestor ownership: %q", path)
	}
	return nil
}

// Compare metadata from the held descriptor against a fresh no-follow open;
// os.SameFile is safe here on Unix but is deliberately not used on Windows.
func remoteSharedCacheMatchPath(held *os.File, path string, directory bool) error {
	var current *os.File
	var err error
	if directory {
		current, err = remoteSharedCacheOpenDir(path)
	} else {
		fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK|unix.O_NOCTTY, 0)
		err = e
		if e == nil {
			current = os.NewFile(uintptr(fd), path)
		}
	}
	if err != nil {
		return err
	}
	defer current.Close()
	before, err := held.Stat()
	if err != nil {
		return err
	}
	after, err := current.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(before, after) {
		return fmt.Errorf("held cache handle identity changed: %q", path)
	}
	return nil
}

// Append AFTER the workspace payload claim (fd 3). Descendants retaining these
// descriptors keep the same flock open-file descriptions after worker death.
func remoteSharedCacheInherit(cmd *exec.Cmd, leases []*remoteSharedCacheLease) {
	for _, lease := range leases {
		cmd.ExtraFiles = append(cmd.ExtraFiles, lease.marker)
	}
}
