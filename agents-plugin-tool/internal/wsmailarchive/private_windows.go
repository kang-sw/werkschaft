//go:build windows

package wsmailarchive

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

var errNotRegular = errors.New("not a regular file")

// makePrivate gives the database and its side files a protected DACL granting
// full access to the current user alone before SQLite opens any of them.
// Open calls it only after the bounded preflight has accepted the file (or
// found it absent), so a refused foreign file never gains sidecars or a
// rewritten ACL here. Missing -wal/-journal files are created with the
// owner-only descriptor itself (createPrivate), so SQLite reuses them and
// never creates a sidecar carrying the parent directory's broader ACL.
func makePrivate(dbPath string) error {
	sd, err := ownerOnlyDescriptor()
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-journal"} {
		created, err := createPrivate(p, sd)
		if err != nil {
			return err
		}
		if created {
			continue
		}
		info, err := os.Lstat(p)
		switch {
		case err != nil:
			return err
		case !info.Mode().IsRegular():
			return &fs.PathError{Op: "open", Path: p, Err: errNotRegular}
		}
		if err := windows.SetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
			windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
			nil, nil, dacl, nil); err != nil {
			return &os.PathError{Op: "set owner-only ACL", Path: p, Err: err}
		}
	}
	return nil
}

func createPrivate(p string, sd *windows.SECURITY_DESCRIPTOR) (bool, error) {
	name, err := windows.UTF16PtrFromString(p)
	if err != nil {
		return false, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, &sa,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return false, nil
	}
	if err != nil {
		return false, &os.PathError{Op: "create", Path: p, Err: err}
	}
	if err := windows.CloseHandle(h); err != nil {
		return true, &os.PathError{Op: "close", Path: p, Err: err}
	}
	return true, nil
}

func ownerOnlyDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	return windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
}

// createDraftUploadSpool atomically creates the raw draft-attachment
// spool beside the archive database. Unlike os.CreateTemp on Windows,
// which leaves the parent directory's ACL in place, CREATE_NEW with the
// owner-only descriptor gives the file its protected DACL at creation:
// there is no interval in which the raw bytes are reachable under a
// broader ACL, and the file is never re-opened by path. The name carries
// 128 bits of crypto/rand entropy; a collision retries with a fresh
// name. The returned file wraps the creation handle itself, so callers
// write, seek, and read the spool through that one handle and close it
// before removing the path.
func createDraftUploadSpool(dir string) (*os.File, error) {
	sd, err := ownerOnlyDescriptor()
	if err != nil {
		return nil, err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	for range 100 {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return nil, err
		}
		path := filepath.Join(dir, ".draft-upload-"+hex.EncodeToString(random[:])+".spool")
		name, err := windows.UTF16PtrFromString(path)
		if err != nil {
			return nil, &os.PathError{Op: "create", Path: path, Err: err}
		}
		h, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, &sa,
			windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if errors.Is(err, windows.ERROR_FILE_EXISTS) || errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
			continue
		}
		if err != nil {
			return nil, &os.PathError{Op: "create", Path: path, Err: err}
		}
		f := os.NewFile(uintptr(h), path)
		if f == nil {
			_ = windows.CloseHandle(h)
			_ = os.Remove(path)
			return nil, &os.PathError{Op: "create", Path: path, Err: fmt.Errorf("os.NewFile rejected the creation handle")}
		}
		return f, nil
	}
	return nil, &os.PathError{Op: "create", Path: dir, Err: fmt.Errorf("no free .draft-upload-*.spool name after 100 attempts")}
}
