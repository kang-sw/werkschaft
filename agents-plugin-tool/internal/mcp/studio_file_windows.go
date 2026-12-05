package mcp

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"unsafe"
)

const studioShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func studioOpenAt(parent *os.File, name string, access, options, disposition uint32) (*os.File, error) {
	path := filepath.Join(parent.Name(), name)
	child, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()),
		ObjectName:    child,
		Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	options |= windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_REPARSE_POINT
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE, &attrs, &status, nil,
		windows.FILE_ATTRIBUTE_NORMAL, studioShare, disposition, options, 0, 0)
	runtime.KeepAlive(parent)
	if code, ok := err.(windows.NTStatus); ok {
		err = code.Errno()
	}
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return studioPlainHandle(handle, path)
}

func studioPlainHandle(handle windows.Handle, path string) (*os.File, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(handle, &info)
	if err == nil && info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		err = windows.ERROR_CANT_ACCESS_FILE
	}
	if err != nil {
		_ = windows.CloseHandle(handle)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(handle), path), nil
}

// studioOpenDirAt opens a directory for mutation relative to parent (or
// the path name itself when parent is nil), refusing a reparse point.
func studioOpenDirAt(parent *os.File, name string) (*os.File, error) {
	if parent != nil {
		return studioOpenAt(parent, name, windows.GENERIC_READ|windows.FILE_TRAVERSE, windows.FILE_DIRECTORY_FILE, windows.FILE_OPEN)
	}
	open := name
	if abs, err := filepath.Abs(name); err == nil {
		open = abs
	}
	path, err := windows.UTF16PtrFromString(open)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.FILE_TRAVERSE, studioShare, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: name, Err: err}
	}
	return studioPlainHandle(handle, name)
}

func studioRemoveAt(dir *os.File, name string) error {
	f, err := studioOpenRegular(dir, name)
	if err != nil {
		return err
	}
	defer f.Close()
	flags := uint32(windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS)
	err = windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfoEx, (*byte)(unsafe.Pointer(&flags)), uint32(unsafe.Sizeof(flags)))
	if err != nil {
		// Volumes without POSIX semantics take the classic delete-on-close.
		deleteFile := byte(1)
		err = windows.SetFileInformationByHandle(windows.Handle(f.Fd()), windows.FileDispositionInfo, &deleteFile, 1)
	}
	runtime.KeepAlive(f)
	if err != nil {
		return &os.PathError{Op: "remove", Path: f.Name(), Err: err}
	}
	return nil
}

func studioPinParent(root, relative string) (*os.File, string, error) {
	if !filepath.IsLocal(relative) || relative == "." || strings.ContainsAny(relative, ":") {
		return nil, "", os.ErrInvalid
	}
	parts := strings.FieldsFunc(relative, func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		if part == "." || part == ".." {
			return nil, "", os.ErrInvalid
		}
	}
	dir, err := studioOpenDirAt(nil, root)
	if err != nil {
		return nil, "", err
	}
	for _, part := range parts[:len(parts)-1] {
		next, err := studioOpenDirAt(dir, part)
		dir.Close()
		if err != nil {
			return nil, "", err
		}
		dir = next
	}
	return dir, parts[len(parts)-1], nil
}
func studioOpenRegular(dir *os.File, name string) (*os.File, error) {
	f, err := studioOpenAt(dir, name, windows.DELETE|windows.FILE_READ_ATTRIBUTES, windows.FILE_NON_DIRECTORY_FILE, windows.FILE_OPEN)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err == nil && !st.Mode().IsRegular() {
		err = os.ErrInvalid
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
func studioFileDelete(root, relative string) error {
	dir, name, err := studioPinParent(root, relative)
	if err != nil {
		return err
	}
	defer dir.Close()
	return studioRemoveAt(dir, name)
}
func studioFileRename(root, fromRel, toRel string, overwrite bool) error {
	from, source, err := studioPinParent(root, fromRel)
	if err != nil {
		return err
	}
	defer from.Close()
	to, target, err := studioPinParent(root, toRel)
	if err != nil {
		return err
	}
	defer to.Close()
	f, err := studioOpenRegular(from, source)
	if err != nil {
		return err
	}
	defer f.Close()
	existing, err := studioOpenRegular(to, target)
	if err == nil {
		existing.Close()
	} else if !os.IsNotExist(err) {
		return err
	}
	return wsstate.RenameFileAt(to, f, target, overwrite)
}
