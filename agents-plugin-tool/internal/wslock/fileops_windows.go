//go:build windows

package wslock

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

type ntFileDispositionInfoEx struct {
	Flags uint32
}

type ntFileDispositionInfo struct {
	DeleteFile uint8
}

func openParentDirHandle(path string) (dirHandle windows.Handle, baseName string, absPath string, err error) {
	absPath, err = filepath.Abs(path)
	if err != nil {
		return 0, "", path, err
	}
	dirPath := filepath.Dir(absPath)
	baseName = filepath.Base(absPath)
	if !validTargetBaseName(baseName) {
		return 0, "", absPath, windows.ERROR_INVALID_NAME
	}
	dirPtr, err := windows.UTF16PtrFromString(dirPath)
	if err != nil {
		return 0, "", absPath, err
	}
	const (
		dirAccess = windows.FILE_TRAVERSE | windows.FILE_READ_ATTRIBUTES
		dirShare  = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	)
	dirHandle, err = windows.CreateFile(
		dirPtr,
		dirAccess,
		dirShare,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return 0, "", absPath, err
	}
	return dirHandle, baseName, absPath, nil
}

func ntOpenFileRelative(dirHandle windows.Handle, baseName string, access, options uint32) (windows.Handle, error) {
	objName, err := windows.NewNTUnicodeString(baseName)
	if err != nil {
		return 0, err
	}
	oa := &windows.OBJECT_ATTRIBUTES{
		RootDirectory: dirHandle,
		ObjectName:    objName,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	oa.Length = uint32(unsafe.Sizeof(*oa))
	const shareMode = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	var h windows.Handle
	var iosb windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(
		&h,
		access,
		oa,
		&iosb,
		nil,
		windows.FILE_ATTRIBUTE_NORMAL,
		shareMode,
		windows.FILE_OPEN,
		options,
		0,
		0,
	)
	runtime.KeepAlive(objName)
	runtime.KeepAlive(oa)
	if err != nil {
		return 0, err
	}
	return h, nil
}

func isNTDeletePendingOrNotFound(err error) bool {
	return errors.Is(err, windows.STATUS_DELETE_PENDING) ||
		// Another reaper may unlink after this caller opens its DELETE handle.
		// Disposition on that held handle returns FILE_DELETED, not DELETE_PENDING.
		errors.Is(err, windows.STATUS_FILE_DELETED) ||
		errors.Is(err, windows.STATUS_OBJECT_NAME_NOT_FOUND) ||
		errors.Is(err, windows.STATUS_OBJECT_PATH_NOT_FOUND)
}

// classifyNTError maps NTSTATUS_DELETE_PENDING, FILE_DELETED and not-found statuses
// to os.ErrNotExist while preserving real STATUS_ACCESS_DENIED as
// windows.ERROR_ACCESS_DENIED (so os.IsPermission stays true and ACL denials
// are never swallowed).
func classifyNTError(op, path string, err error) error {
	if isNTDeletePendingOrNotFound(err) {
		return &os.PathError{Op: op, Path: path, Err: os.ErrNotExist}
	}
	if status, ok := err.(windows.NTStatus); ok {
		return &os.PathError{Op: op, Path: path, Err: status.Errno()}
	}
	return &os.PathError{Op: op, Path: path, Err: err}
}

// openReadFile opens an existing lock record with full share mode (including
// FILE_SHARE_DELETE) so readers neither collide with held DELETE publication
// handles nor block concurrent G1/G2/G3 unlinks.
//
// Fast path uses a single CreateFile call (zero extra parent directory opens).
// Only on ambiguous ERROR_ACCESS_DENIED does it open parent-relative via
// NtCreateFile so NT STATUS_DELETE_PENDING (classic non-POSIX delete from an
// older peer or AV-held handle) maps cleanly to os.ErrNotExist while genuine
// STATUS_ACCESS_DENIED remains fatal with os.IsPermission(err) == true.
func openReadFile(path string) (*os.File, error) {
	namePtr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	const shareMode = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	h, err := windows.CreateFile(
		namePtr,
		windows.GENERIC_READ,
		shareMode,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err == nil {
		return os.NewFile(uintptr(h), path), nil
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}

	dirHandle, baseName, absPath, dirErr := openParentDirHandle(path)
	if dirErr != nil {
		if os.IsNotExist(dirErr) {
			return nil, &os.PathError{Op: "open", Path: absPath, Err: dirErr}
		}
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer windows.CloseHandle(dirHandle)

	ntHandle, ntErr := ntOpenFileRelative(
		dirHandle,
		baseName,
		windows.FILE_GENERIC_READ|windows.SYNCHRONIZE,
		windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_NON_DIRECTORY_FILE,
	)
	if ntErr == nil {
		return os.NewFile(uintptr(ntHandle), absPath), nil
	}
	return nil, classifyNTError("open", absPath, ntErr)
}

// statFile preserves os.Stat's fast single-syscall path on success. Only on
// ambiguous ERROR_ACCESS_DENIED does it probe NTSTATUS parent-relative via
// NtCreateFile so STATUS_DELETE_PENDING maps to os.ErrNotExist while genuine
// ACL denials stay fatal.
func statFile(path string) (os.FileInfo, error) {
	info, err := os.Stat(path)
	if err == nil || !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		return info, err
	}

	dirHandle, baseName, absPath, dirErr := openParentDirHandle(path)
	if dirErr != nil {
		if os.IsNotExist(dirErr) {
			return nil, &os.PathError{Op: "stat", Path: absPath, Err: dirErr}
		}
		return nil, err
	}
	defer windows.CloseHandle(dirHandle)

	ntHandle, ntErr := ntOpenFileRelative(
		dirHandle,
		baseName,
		windows.FILE_READ_ATTRIBUTES,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE,
	)
	if ntErr != nil {
		if isNTDeletePendingOrNotFound(ntErr) {
			return nil, &os.PathError{Op: "stat", Path: absPath, Err: os.ErrNotExist}
		}
		return nil, err
	}
	_ = windows.CloseHandle(ntHandle)
	return os.Stat(path)
}

func isDispositionExUnsupported(err error) bool {
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, windows.STATUS_INVALID_PARAMETER) ||
		errors.Is(err, windows.STATUS_NOT_SUPPORTED) ||
		errors.Is(err, windows.STATUS_INVALID_INFO_CLASS)
}

func deleteHandleWith(fileHandle windows.Handle, targetPath string, setInfo ntSetInfoFn) error {
	var iosb windows.IO_STATUS_BLOCK
	ex := ntFileDispositionInfoEx{
		Flags: windows.FILE_DISPOSITION_DELETE | windows.FILE_DISPOSITION_POSIX_SEMANTICS,
	}
	err := setInfo(
		fileHandle,
		&iosb,
		(*byte)(unsafe.Pointer(&ex)),
		uint32(unsafe.Sizeof(ex)),
		windows.FileDispositionInformationEx,
	)
	runtime.KeepAlive(&ex)
	if err != nil && isDispositionExUnsupported(err) {
		// Pre-RS1 / filesystem fallback: classic class-13 FileDispositionInformation.
		classic := ntFileDispositionInfo{DeleteFile: 1}
		iosb = windows.IO_STATUS_BLOCK{}
		err = setInfo(
			fileHandle,
			&iosb,
			(*byte)(unsafe.Pointer(&classic)),
			uint32(unsafe.Sizeof(classic)),
			windows.FileDispositionInformation,
		)
		runtime.KeepAlive(&classic)
	}
	if err != nil {
		return classifyNTError("remove", targetPath, err)
	}
	return nil
}

// removeFile unlinks a lock record with NTFS POSIX delete semantics
// (FileDispositionInformationEx + FILE_DISPOSITION_POSIX_SEMANTICS) so the
// filename leaves the directory immediately on handle close even when a peer
// reader or AV scanner still holds an open handle. Falls back to classic
// FileDispositionInformation on older Windows builds, and maps NT
// STATUS_DELETE_PENDING to os.ErrNotExist without masking real ACL denials.
func removeFile(path string) error {
	dirHandle, baseName, absPath, err := openParentDirHandle(path)
	if err != nil {
		return &os.PathError{Op: "remove", Path: absPath, Err: err}
	}
	defer windows.CloseHandle(dirHandle)

	h, err := ntOpenFileRelative(
		dirHandle,
		baseName,
		windows.DELETE,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_NON_DIRECTORY_FILE,
	)
	if err != nil {
		return classifyNTError("remove", absPath, err)
	}
	delErr := deleteHandleWith(h, absPath, windows.NtSetInformationFile)
	closeErr := windows.CloseHandle(h)
	if delErr != nil {
		return delErr
	}
	if closeErr != nil {
		return &os.PathError{Op: "remove", Path: absPath, Err: closeErr}
	}
	return nil
}
