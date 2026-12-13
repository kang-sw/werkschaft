//go:build darwin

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
	// Darwin f_bavail counts blocks of the fundamental f_bsize.
	return statfsAvailable(st.Bavail, uint64(st.Bsize)), nil
}
