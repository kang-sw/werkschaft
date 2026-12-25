package main

import (
	"os"

	"github.com/kang-sw/devenv/internal/wsgocache"
)

// remotePruneFileID is the shared no-follow identity (wsgocache.FileID): it is
// captured eagerly at scan time and compared at recheck time instead of
// os.SameFile, whose lazy Windows reopen matches a rename-and-recreate
// replacement. The zero value is never a captured identity.
type remotePruneFileID = wsgocache.FileID

// remotePruneSameIdentity reports whether path, whose fresh os.Lstat result is
// info, still has the scan-time identity want; a capture failure reports a
// mismatch (fail closed). See wsgocache.SameIdentity.
func remotePruneSameIdentity(path string, info os.FileInfo, want remotePruneFileID) bool {
	return wsgocache.SameIdentity(path, info, want)
}

// remotePruneFileIdentity captures path's no-follow identity; see
// wsgocache.FileIdentity for the per-platform source.
func remotePruneFileIdentity(path string, info os.FileInfo) (remotePruneFileID, error) {
	return wsgocache.FileIdentity(path, info)
}

// remotePruneLstatIdentity is the scan-time replacement for os.Lstat that also
// returns path's no-follow identity, with Windows capturing the identity before
// the Lstat. Callers handle any error exactly like an os.Lstat failure at that
// site. See wsgocache.LstatIdentity.
func remotePruneLstatIdentity(path string) (os.FileInfo, remotePruneFileID, error) {
	return wsgocache.LstatIdentity(path)
}
