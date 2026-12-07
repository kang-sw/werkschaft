package wsattach

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

var sensitiveWalkMaxEntries = 4096

const sensitiveWalkMaxDepth = 16

var errSensitiveWalk = errors.New("sensitive attachment walk stopped")

// hardlinkBlocked runs only after opening and verifying the attachment. Base
// directory identities alone cannot detect a hard link to a sensitive child.
// Bound the total walk across all bases, and fail closed when safety is unknown.
func (s sensitivePaths) hardlinkBlocked(opened os.FileInfo) bool {
	entries := 0
	var seen []os.FileInfo
	for _, base := range s.bases {
		if base == "" {
			continue
		}
		root, err := filepath.EvalSymlinks(base)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return true
		}
		info, err := os.Lstat(root)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return true
		}
		if os.SameFile(opened, info) {
			return true
		}
		if !info.IsDir() {
			continue
		}
		duplicate := false
		for _, id := range seen {
			if os.SameFile(info, id) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		seen = append(seen, info)
		// WalkDir never follows child symlinks; DirEntry.Info uses Lstat.
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			entries++
			if entries > sensitiveWalkMaxEntries {
				return errSensitiveWalk
			}
			rel, err := filepath.Rel(root, path)
			if err != nil || rel != "." && strings.Count(rel, string(filepath.Separator))+1 > sensitiveWalkMaxDepth {
				return errSensitiveWalk
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			if info.Mode().IsRegular() && os.SameFile(opened, info) {
				return errSensitiveWalk
			}
			return nil
		})
		if err != nil {
			return true
		}
	}
	return false
}
