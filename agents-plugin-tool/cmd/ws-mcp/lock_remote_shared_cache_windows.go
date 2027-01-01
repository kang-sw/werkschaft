//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func remoteSharedCacheOpen(path string, directory, create bool) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(remotePruneLongPath(path))
	if err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_READ | windows.READ_CONTROL)
	flags := uint32(windows.FILE_FLAG_OPEN_REPARSE_POINT)
	disposition := uint32(windows.OPEN_EXISTING)
	if directory {
		flags |= windows.FILE_FLAG_BACKUP_SEMANTICS
	} else {
		access |= windows.GENERIC_WRITE
	}
	if create {
		disposition = windows.CREATE_NEW
	}
	// No DELETE sharing: the held root and sentinel cannot be renamed/replaced.
	handle, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil, disposition, flags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open managed cache", Path: path, Err: err}
	}
	file := os.NewFile(uintptr(handle), path)
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(handle, &info)
	if err == nil && (info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory) {
		err = errors.New("managed cache handle is a reparse point or has the wrong type")
	}
	if err != nil {
		_ = file.Close()
		return nil, err
	}
	return file, nil
}

func remoteSharedCacheOpenDir(path string) (*os.File, error) {
	return remoteSharedCacheOpen(path, true, false)
}

func remoteSharedCacheMkdir(parent *os.File, name string) error {
	if err := remoteSharedCacheMatchPath(parent, parent.Name(), true); err != nil {
		return err
	}
	return os.Mkdir(filepath.Join(parent.Name(), name), 0700)
}

func remoteSharedCacheOpenMarker(dir *os.File, create bool) (*os.File, error) {
	if err := remoteSharedCacheMatchPath(dir, dir.Name(), true); err != nil {
		return nil, err
	}
	return remoteSharedCacheOpen(filepath.Join(dir.Name(), remoteSharedCacheMarker), false, create)
}

func remoteSharedCacheLock(file *os.File, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	var overlap windows.Overlapped
	if err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &overlap); err != nil {
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return errRemoteSharedCacheBusy
		}
		return err
	}
	return nil
}

func remoteSharedCacheDowngrade(file *os.File) error {
	var overlap windows.Overlapped
	if err := windows.UnlockFileEx(windows.Handle(file.Fd()), 0, 1, 0, &overlap); err != nil {
		return err
	}
	// Windows cannot downgrade atomically. A trimmer winning this gap makes
	// admission fail closed; no access occurs before a shared lock is acquired.
	return remoteSharedCacheLock(file, false)
}

func remoteSharedCacheOwned(file *os.File, directory bool) error {
	handle := windows.Handle(file.Fd())
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	kind, err := windows.GetFileType(handle)
	if err != nil {
		return err
	}
	if kind != windows.FILE_TYPE_DISK || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 ||
		(info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != directory {
		return errors.New("cache root/marker must be native, regular and reparse-free")
	}
	if !directory && info.NumberOfLinks != 1 {
		return errors.New("cache marker must be link-free, including hardlinks")
	}
	security, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := security.Owner()
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	if owner == nil || !windows.EqualSid(owner, user.User.Sid) {
		return errors.New("cache root/marker is not owned by the current user")
	}
	return nil
}

func remoteSharedCacheAncestorOwner(_ string, _ os.FileInfo) error { return nil }

func remoteSharedCacheMatchPath(held *os.File, path string, directory bool) error {
	current, err := remoteSharedCacheOpen(path, directory, false)
	if err != nil {
		return err
	}
	defer current.Close()
	var before, after windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(windows.Handle(held.Fd()), &before); err != nil {
		return err
	}
	if err := windows.GetFileInformationByHandle(windows.Handle(current.Fd()), &after); err != nil {
		return err
	}
	if before.VolumeSerialNumber != after.VolumeSerialNumber || before.FileIndexHigh != after.FileIndexHigh || before.FileIndexLow != after.FileIndexLow {
		return fmt.Errorf("held cache handle identity changed: %q", path)
	}
	return nil
}

// LockFileEx leases cannot be inherited. The worker/adapter holds its handle
// while the no-breakaway Job contains all descendants; admission refuses an
// effective job_breakaway run before transfers or payload access.
func remoteSharedCacheInherit(_ *exec.Cmd, _ []*remoteSharedCacheLease) {}
