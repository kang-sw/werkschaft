package main

import "os"

// remotePruneFileID is a no-follow filesystem identity captured eagerly at scan
// time and compared at recheck time instead of os.SameFile. On Windows,
// os.Lstat leaves the file id unloaded, so os.SameFile reopens the path at
// comparison time: after a rename-and-recreate both arguments resolve to the
// replacement and compare equal. Non-Windows reads (Dev, Ino) from Lstat's
// *syscall.Stat_t; Windows reads (VolumeSerialNumber, FileIndex) from a handle.
// The zero value is never a captured identity.
type remotePruneFileID struct {
	dev, ino uint64
}

// remotePruneSameIdentity reports whether path, whose fresh os.Lstat result is
// info, still has the scan-time identity want. Callers keep their own handling
// for the Lstat error; a capture failure here reports a mismatch (fail closed).
// On Windows the handle opens after the caller's Lstat, so a replacement that
// lands between the two calls also reports a mismatch.
func remotePruneSameIdentity(path string, info os.FileInfo, want remotePruneFileID) bool {
	got, err := remotePruneFileIdentity(path, info)
	return err == nil && got == want
}
