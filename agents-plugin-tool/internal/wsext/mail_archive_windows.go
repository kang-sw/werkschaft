//go:build windows

package wsext

import "os"

// openStagingReadOnly opens a staging file read-only. Windows has no
// O_NOFOLLOW equivalent in the standard library; the caller's Lstat check
// (regular file, no reparse/symlink mode bit) is the substitution guard and
// the staging directory is owner-private.
func openStagingReadOnly(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY, 0)
}
