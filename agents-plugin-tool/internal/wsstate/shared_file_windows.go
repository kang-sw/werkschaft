//go:build windows

package wsstate

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"runtime"
	"time"
)

const sharedModes = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func openShared(path string, access, creation, flags uint32) (*os.File, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, access, sharedModes, nil, creation, flags, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
func openAppendShared(path string, perm os.FileMode) (*os.File, error) {
	flags := uint32(windows.FILE_ATTRIBUTE_NORMAL)
	if perm&0200 == 0 {
		flags = windows.FILE_ATTRIBUTE_READONLY
	}
	return openShared(path, windows.FILE_APPEND_DATA|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.OPEN_ALWAYS, flags)
}
func openReadShared(path string) (*os.File, error) {
	return openShared(path, windows.GENERIC_READ, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL)
}
func replaceFileOnce(src, dst, openSite, replaceSite string) error {
	countFileIOAt(openSite)
	f, err := openShared(src, windows.DELETE|windows.SYNCHRONIZE, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL)
	if err != nil {
		return err
	}
	defer f.Close()
	countFileIOAt(openSite)
	// The rename resolves the target name relative to this handle; wscred's
	// POSIX replace opens its parent with the same traverse access.
	parent, err := openShared(filepath.Dir(dst), windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		return err
	}
	defer parent.Close()
	countFileIOAt(replaceSite)
	err = renameFileAt(parent, f, filepath.Base(dst), true, windows.NtSetInformationFile)
	if !errors.Is(err, errors.ErrUnsupported) {
		return err
	}
	from, err := windows.UTF16PtrFromString(src)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(dst)
	if err != nil {
		return err
	}
	countFileIOAt(replaceSite)
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING)
}
func statHandle(f *os.File) (FileStamp, error) {
	var info windows.ByHandleFileInformation
	err := windows.GetFileInformationByHandle(windows.Handle(f.Fd()), &info)
	runtime.KeepAlive(f)
	if err != nil {
		return FileStamp{}, err
	}
	return FileStamp{ID: FileID{uint64(info.VolumeSerialNumber), uint64(info.FileIndexHigh)<<32 | uint64(info.FileIndexLow)}, Size: int64(uint64(info.FileSizeHigh)<<32 | uint64(info.FileSizeLow)), ModTime: time.Unix(0, info.LastWriteTime.Nanoseconds())}, nil
}
func statPath(path string) (FileStamp, error) {
	f, err := openShared(path, windows.FILE_READ_ATTRIBUTES, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS)
	if err != nil {
		if errors.Is(err, windows.ERROR_FILE_NOT_FOUND) || errors.Is(err, windows.ERROR_PATH_NOT_FOUND) {
			return FileStamp{}, &os.PathError{Op: "stat", Path: path, Err: os.ErrNotExist}
		}
		return FileStamp{}, err
	}
	defer f.Close()
	return statHandle(f)
}
