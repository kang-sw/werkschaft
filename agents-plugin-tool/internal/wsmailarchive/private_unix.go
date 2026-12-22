//go:build !windows

package wsmailarchive

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

var errNotRegular = errors.New("not a regular file")

// createDraftUploadSpool creates the raw draft-attachment spool beside
// the archive database. os.CreateTemp creates it with mode 0600,
// owner-only from the moment of creation, under a random
// .draft-upload-*.spool name.
func createDraftUploadSpool(dir string) (*os.File, error) {
	return os.CreateTemp(dir, ".draft-upload-*.spool")
}

// makePrivate creates the database and any missing side files owner-only and
// leaves existing ones owner-only. Open calls it only after the bounded
// preflight has accepted the file (or found it absent), so a refused foreign
// file is never created-over, chmodded, or given sidecars here. Pre-creating
// -wal/-journal with 0600 matters: SQLite reuses them, so sidecars it writes
// never appear with a broader mode than the database itself.
func makePrivate(dbPath string) error {
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-journal"} {
		if err := privateOpen(p, os.O_RDWR|os.O_CREATE); err != nil {
			return err
		}
	}
	return nil
}

func privateOpen(path string, flag int) error {
	f, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return &fs.PathError{Op: "open", Path: path, Err: errNotRegular}
	}
	if info.Mode().Perm()&0o077 != 0 {
		if err := f.Chmod(0o600); err != nil {
			return err
		}
	}
	return nil
}
