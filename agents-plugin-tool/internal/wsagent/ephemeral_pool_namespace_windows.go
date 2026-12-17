//go:build windows

package wsagent

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"golang.org/x/sys/windows"
)

func openEphemeralDir(path string, pin bool) (*ephemeralEntry, error) {
	return openEphemeralHandle(path, true, false, pin)
}

func openEphemeralFile(dir *ephemeralEntry, name string, create bool) (*ephemeralEntry, error) {
	return openEphemeralHandle(filepath.Join(dir.Name(), name), false, create, false)
}

func openEphemeralHandle(path string, directory, create, pin bool) (*ephemeralEntry, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access, disposition := uint32(windows.GENERIC_READ), uint32(windows.OPEN_EXISTING)
	if create {
		access |= windows.GENERIC_WRITE
		disposition = windows.CREATE_NEW
	}
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	if directory {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	}
	// Pin the directory against rename only during deletion. The lock itself
	// must always share delete so it can be removed while locked.
	share := uint32(windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE)
	if pin {
		access |= windows.DELETE
		share &^= windows.FILE_SHARE_DELETE
	}
	h, err := windows.CreateFile(name, access, share, nil, disposition, flags, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		_ = windows.CloseHandle(h)
		return nil, err
	}
	index := uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)
	if index == 0 || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		_ = windows.CloseHandle(h)
		return nil, errors.New("ephemeral pool: invalid namespace entry")
	}
	return &ephemeralEntry{os.NewFile(uintptr(h), path), fmt.Sprintf("%x:%x", info.VolumeSerialNumber, index)}, nil
}

func lockEphemeralFile(lock *ephemeralEntry) error {
	err := windows.LockFileEx(windows.Handle(lock.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &windows.Overlapped{})
	runtime.KeepAlive(lock)
	return err
}

func removeEphemeralFile(dir *ephemeralEntry, name string) error {
	return os.Remove(filepath.Join(dir.Name(), name))
}

func removeEphemeralTree(dir *ephemeralEntry, name string) error {
	return os.RemoveAll(filepath.Join(dir.Name(), name))
}

func (l *ephemeralNamespaceLease) removeEmptyDir(dir *ephemeralEntry) {
	// Finish deleting the pending lock before deleting the pinned directory.
	l.release()
	deleteOnClose := byte(1)
	_ = windows.SetFileInformationByHandle(windows.Handle(dir.Fd()), windows.FileDispositionInfo, &deleteOnClose, 1)
	runtime.KeepAlive(dir)
}
