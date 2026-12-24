//go:build windows

// Package wsprivfile creates owner-only files atomically. It is a leaf
// package so the at-rest envelope code can use it without importing wscred.
package wsprivfile

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CreateExclusive creates path with CREATE_NEW and a protected DACL granting
// the current user alone full access, applied at creation so no window exists
// where the file carries inherited entries. An existing path fails with an
// error satisfying errors.Is(err, fs.ErrExist). The file is opened read-write.
func CreateExclusive(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	_, sd, err := BuildOwnerOnlyDACL("")
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	handle, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, share, &sa,
		windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	runtime.KeepAlive(sd)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// BuildOwnerOnlyDACL returns the protected DACL "D:P(A;<aceFlags>;FA;;;<current
// user SID>)" and the security descriptor that owns its memory. Callers must
// keep the descriptor alive with runtime.KeepAlive(sd) until any syscall using
// the returned DACL returns.
func BuildOwnerOnlyDACL(aceFlags string) (*windows.ACL, *windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, nil, err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;" + aceFlags + ";FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return nil, nil, err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return nil, nil, err
	}
	return dacl, sd, nil
}
