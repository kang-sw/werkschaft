//go:build windows

package main

import (
	"io/fs"

	"golang.org/x/sys/windows"
)

func remoteAvailableBytes(path string) (int64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	// The caller-available count honors per-user quotas, like POSIX f_bavail.
	var available, total, free uint64
	if err := windows.GetDiskFreeSpaceEx(p, &available, &total, &free); err != nil {
		return 0, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	return statfsAvailable(available, 1), nil
}
