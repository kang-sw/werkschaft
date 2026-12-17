//go:build !windows

package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/unix"
)

func openEphemeralDir(path string, _ bool) (*ephemeralEntry, error) {
	return openEphemeralAt(nil, path, unix.O_RDONLY|unix.O_DIRECTORY)
}

func openEphemeralFile(dir *ephemeralEntry, name string, create bool) (*ephemeralEntry, error) {
	flags := unix.O_RDONLY
	if create {
		flags = unix.O_RDWR | unix.O_CREAT | unix.O_EXCL
	}
	return openEphemeralAt(dir, name, flags)
}

func openEphemeralAt(dir *ephemeralEntry, name string, flags int) (*ephemeralEntry, error) {
	parent, path := unix.AT_FDCWD, name
	if dir != nil {
		parent, path = int(dir.Fd()), filepath.Join(dir.Name(), name)
	}
	// A FIFO must not block open before we can reject it with fstat.
	fd, err := unix.Openat(parent, name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	runtime.KeepAlive(dir)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = unix.Close(fd)
		return nil, err
	}
	if st.Ino == 0 || (flags&unix.O_DIRECTORY == 0 && st.Mode&unix.S_IFMT != unix.S_IFREG) {
		_ = unix.Close(fd)
		return nil, errors.New("ephemeral pool: invalid namespace entry")
	}
	return &ephemeralEntry{os.NewFile(uintptr(fd), path), fmt.Sprintf("%x:%x", st.Dev, st.Ino)}, nil
}

func lockEphemeralFile(lock *ephemeralEntry) error {
	err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	runtime.KeepAlive(lock)
	return err
}

func removeEphemeralFile(dir *ephemeralEntry, name string) error {
	err := unix.Unlinkat(int(dir.Fd()), name, 0)
	runtime.KeepAlive(dir)
	return err
}

// Go 1.23 lacks os.Root. Keep recursion relative to the verified directory
// descriptor so a replaced path cannot redirect removal into a sibling.
func removeEphemeralTree(dir *ephemeralEntry, name string) error {
	if err := removeEphemeralFile(dir, name); err == nil || errors.Is(err, unix.ENOENT) {
		return nil
	}
	child, err := openEphemeralAt(dir, name, unix.O_RDONLY|unix.O_DIRECTORY)
	if err != nil {
		return err
	}
	defer child.Close()
	names, err := child.Readdirnames(-1)
	if err != nil {
		return err
	}
	for _, entry := range names {
		if err := removeEphemeralTree(child, entry); err != nil {
			return err
		}
	}
	err = unix.Unlinkat(int(dir.Fd()), name, unix.AT_REMOVEDIR)
	runtime.KeepAlive(dir)
	return err
}

func (l *ephemeralNamespaceLease) removeEmptyDir(dir *ephemeralEntry) {
	current, err := openEphemeralDir(dir.Name(), false)
	if err != nil {
		return
	}
	defer current.Close()
	if current.id == l.dirID {
		_ = unix.Rmdir(dir.Name())
	}
}
