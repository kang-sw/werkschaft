//go:build !windows

package wsdostate

import "os"

// Closing a second descriptor for SQLite's file can release process-wide
// fcntl locks. Lstat already records device and inode on Unix.
func localGCStat(path string) (os.FileInfo, error) { return os.Lstat(path) }
