//go:build !windows

package main

import (
	"errors"
	"os"
	"syscall"
)

var errRemotePruneNoIdentity = errors.New("file identity unavailable")

// remotePruneFileIdentity reads (Dev, Ino) from info, the caller's os.Lstat of
// path, without further I/O. Field widths differ by GOOS (Darwin Dev is int32),
// so both widen to uint64. A missing *syscall.Stat_t is a capture failure,
// never a zero identity.
func remotePruneFileIdentity(path string, info os.FileInfo) (remotePruneFileID, error) {
	var st *syscall.Stat_t
	if info != nil {
		st, _ = info.Sys().(*syscall.Stat_t)
	}
	if st == nil {
		return remotePruneFileID{}, &os.PathError{Op: "lstat", Path: path, Err: errRemotePruneNoIdentity}
	}
	return remotePruneFileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, nil
}

// remotePruneLstatIdentity is the scan-time replacement for os.Lstat that also
// returns path's no-follow identity. Identity and metadata come from the same
// Lstat here, so there is no capture order to choose. Callers handle any error
// exactly like an os.Lstat failure at that site.
func remotePruneLstatIdentity(path string) (os.FileInfo, remotePruneFileID, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, remotePruneFileID{}, err
	}
	id, err := remotePruneFileIdentity(path, info)
	if err != nil {
		return nil, remotePruneFileID{}, err
	}
	return info, id, nil
}
