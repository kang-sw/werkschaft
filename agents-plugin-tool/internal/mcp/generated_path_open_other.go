//go:build !windows

package mcp

import (
	"fmt"
	"os"
	"syscall"

	"github.com/kang-sw/devenv/internal/wsstate"
)

// holdGeneratedPathGrant is true where POSIX semantics apply: the grant caches
// its open descriptor in a bounded process-local FD pool for path.write, and
// path.write reopens the path and re-verifies the persisted FileID when the
// descriptor was evicted or after a daemon restart.
const holdGeneratedPathGrant = true

// openGeneratedPathGrant opens the held path.write descriptor. POSIX
// unlink/rename never conflicts with an open descriptor, so a caller that
// saves the generated file by replace is unaffected by the cached descriptor.
func openGeneratedPathGrant(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR, 0)
}

// lstatGeneratedPath is the identity probe paired with
// openGeneratedPathGrant: it inspects the same path form the grant opens.
func lstatGeneratedPath(path string) (os.FileInfo, error) {
	return os.Lstat(path)
}

// generatedPathFileID extracts the POSIX (dev, ino) file identity from the
// already-fetched Lstat and Stat FileInfo values without extra syscalls.
func generatedPathFileID(_ *os.File, pathInfo, fileInfo os.FileInfo) (wsstate.FileID, error) {
	pathID, ok := fileIDFromStatInfo(pathInfo)
	if !ok {
		return wsstate.FileID{}, fmt.Errorf("missing POSIX stat identity for path")
	}
	fileID, ok := fileIDFromStatInfo(fileInfo)
	if !ok {
		return wsstate.FileID{}, fmt.Errorf("missing POSIX stat identity for open file")
	}
	if pathID != fileID {
		return wsstate.FileID{}, fmt.Errorf("POSIX file identity mismatch between path (%+v) and open file (%+v)", pathID, fileID)
	}
	if fileID.Index == 0 {
		return wsstate.FileID{}, fmt.Errorf("POSIX file identity has zero inode")
	}
	return fileID, nil
}

func fileIDFromStatInfo(info os.FileInfo) (wsstate.FileID, bool) {
	if info == nil {
		return wsstate.FileID{}, false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || st == nil {
		return wsstate.FileID{}, false
	}
	return wsstate.FileID{Volume: uint64(st.Dev), Index: uint64(st.Ino)}, true
}
