//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"

	"golang.org/x/sys/windows"
)

// remoteClaimLock opens path without following reparse points, refuses any
// non-regular file, and takes a non-blocking exclusive LockFileEx lock.
// Contention wraps errRemoteClaimBusy. Windows locks belong to the handle and
// are never inherited, so inherit is accepted for signature parity only.
// The adapter holds its handle through the payload lifetime; the domain Job's
// KILL_ON_JOB_CLOSE contains descendants (breakaway runs always promote).
func remoteClaimLock(path string, inherit bool) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_ALWAYS, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("open remote claim: %w", err)
	}
	f := os.NewFile(uintptr(h), path)
	var info windows.ByHandleFileInformation
	err = windows.GetFileInformationByHandle(h, &info)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat remote claim: %w", err)
	}
	kind, err := windows.GetFileType(h)
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("remote claim file type: %w", err)
	}
	if kind != windows.FILE_TYPE_DISK || info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
		_ = f.Close()
		return nil, fmt.Errorf("remote claim is not a regular file: %s", path)
	}
	var overlapped windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &overlapped); err != nil {
		_ = f.Close()
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
			return nil, fmt.Errorf("lock remote claim %s: %w", path, errRemoteClaimBusy)
		}
		return nil, fmt.Errorf("lock remote claim: %w", err)
	}
	return f, nil
}

func remotePayloadInheritClaim(cmd *exec.Cmd, claim *os.File) {
	// ExtraFiles is unsupported on Windows; the adapter owns the lock handle.
}
