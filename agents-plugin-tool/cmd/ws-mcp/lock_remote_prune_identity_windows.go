//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// remotePruneFileIdentity opens path itself and ignores info. The handle never
// follows a final reparse point (FILE_FLAG_OPEN_REPARSE_POINT), opens
// directories (FILE_FLAG_BACKUP_SEMANTICS), and requests only
// FILE_READ_ATTRIBUTES with full sharing, so it neither blocks nor is blocked by
// other openers, unlike the share-mode-0 handle os.SameFile opens lazily.
// Errors wrap the raw errno in *os.PathError, so ERROR_FILE_NOT_FOUND and
// ERROR_PATH_NOT_FOUND satisfy os.IsNotExist.
func remotePruneFileIdentity(path string, _ os.FileInfo) (remotePruneFileID, error) {
	name, err := windows.UTF16PtrFromString(remotePruneLongPath(path))
	if err != nil {
		return remotePruneFileID{}, &os.PathError{Op: "CreateFile", Path: path, Err: err}
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return remotePruneFileID{}, &os.PathError{Op: "CreateFile", Path: path, Err: err}
	}
	defer windows.CloseHandle(h)
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return remotePruneFileID{}, &os.PathError{Op: "GetFileInformationByHandle", Path: path, Err: err}
	}
	return remotePruneFileID{dev: uint64(d.VolumeSerialNumber), ino: uint64(d.FileIndexHigh)<<32 | uint64(d.FileIndexLow)}, nil
}

// remotePruneLstatIdentity is the scan-time replacement for os.Lstat that also
// returns path's no-follow identity. The identity is captured before the Lstat
// whose metadata (type, reparse, ModTime) callers store: a replacement landing
// between the two calls leaves a stored identity that no longer matches, so the
// later recheck fails closed. Callers handle any error exactly like an os.Lstat
// failure at that site.
func remotePruneLstatIdentity(path string) (os.FileInfo, remotePruneFileID, error) {
	id, err := remotePruneFileIdentity(path, nil)
	if err != nil {
		return nil, remotePruneFileID{}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, remotePruneFileID{}, err
	}
	return info, id, nil
}

// remotePruneLongPath mirrors the os package's long-path handling for the raw
// CreateFile call: os.Lstat accepts absolute paths beyond MAX_PATH, so identity
// capture must as well rather than turn a deep path into a scan failure.
func remotePruneLongPath(path string) string {
	if len(path) < 248 || strings.HasPrefix(path, `\\?\`) || strings.HasPrefix(path, `\\.\`) || !filepath.IsAbs(path) {
		return path
	}
	path = filepath.Clean(path)
	if strings.HasPrefix(path, `\\`) {
		return `\\?\UNC\` + path[2:]
	}
	return `\\?\` + path
}
