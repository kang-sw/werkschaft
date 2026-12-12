//go:build linux

package main

import (
	"io/fs"

	"golang.org/x/sys/unix"
)

func remoteAvailableBytes(path string) (int64, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return 0, &fs.PathError{Op: "statfs", Path: path, Err: err}
	}
	// f_bavail counts fragments of f_frsize (statvfs semantics); older kernels
	// report 0 there, where f_bsize is the unit.
	size := uint64(st.Frsize)
	if size == 0 {
		size = uint64(st.Bsize)
	}
	return statfsAvailable(st.Bavail, size), nil
}
