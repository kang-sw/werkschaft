//go:build !windows

// Package wsprivfile creates owner-only files atomically. It is a leaf
// package so the at-rest envelope code can use it without importing wscred.
package wsprivfile

import "os"

// CreateExclusive creates path, failing with an error satisfying
// errors.Is(err, fs.ErrExist) when it already exists. The file is mode 0600
// from the moment it exists and is opened read-write.
func CreateExclusive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
}
