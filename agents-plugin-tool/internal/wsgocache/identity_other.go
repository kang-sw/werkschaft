//go:build !windows

package wsgocache

import (
	"errors"
	"os"
	"syscall"
)

// ErrNoIdentity reports a FileInfo without a *syscall.Stat_t.
var ErrNoIdentity = errors.New("file identity unavailable")

// FileIdentity reads (Dev, Ino) from info, the caller's os.Lstat of path,
// without further I/O. Field widths differ by GOOS (Darwin Dev is int32), so
// both widen to uint64. A missing *syscall.Stat_t is a capture failure, never a
// zero identity.
func FileIdentity(path string, info os.FileInfo) (FileID, error) {
	var st *syscall.Stat_t
	if info != nil {
		st, _ = info.Sys().(*syscall.Stat_t)
	}
	if st == nil {
		return FileID{}, &os.PathError{Op: "lstat", Path: path, Err: ErrNoIdentity}
	}
	return FileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, nil
}

// LstatIdentity is the scan-time replacement for os.Lstat that also returns
// path's no-follow identity. Identity and metadata come from the same Lstat
// here, so there is no capture order to choose. Callers handle any error
// exactly like an os.Lstat failure at that site.
func LstatIdentity(path string) (os.FileInfo, FileID, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, FileID{}, err
	}
	id, err := FileIdentity(path, info)
	if err != nil {
		return nil, FileID{}, err
	}
	return info, id, nil
}
