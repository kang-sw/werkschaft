//go:build windows

package mcp

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const shortPathShare = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE

func fsReadShortPathDefaultProbe() func(string) fsShortPathIdentity {
	return fsReadShortPathProbe
}

func fsReadShortPathEqual(a, b string) bool {
	return fsReadShortPathSame(a, b, fsReadShortPathProbe)
}

func fsReadShortPathCanonical(path string) string {
	return fsReadShortPathCanonicalWith(path, fsReadShortPathProbe)
}

// fsReadShortPathProbe walks path from its local drive root one segment at a
// time with OBJ_DONT_REPARSE and FILE_OPEN_REPARSE_POINT, rejecting any reparse
// point, device, or non-disk object along the path before reading its identity
// and canonical stored path from the final handle.
func fsReadShortPathProbe(path string) fsShortPathIdentity {
	vol, segs, ok := fsReadWindowsStrictSplit(path)
	if !ok || len(segs) == 0 {
		return fsShortPathIdentity{}
	}
	rootPtr, err := windows.UTF16PtrFromString(`\\?\` + vol + `\`)
	if err != nil {
		return fsShortPathIdentity{}
	}
	parent, err := windows.CreateFile(
		rootPtr,
		windows.FILE_TRAVERSE|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE,
		shortPathShare,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err != nil {
		return fsShortPathIdentity{}
	}
	defer func() {
		if parent != 0 && parent != windows.InvalidHandle {
			_ = windows.CloseHandle(parent)
		}
	}()

	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(parent, &info); err != nil ||
		info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0 {
		return fsShortPathIdentity{}
	}

	for i, seg := range segs {
		isLast := i == len(segs)-1
		child, err := windows.NewNTUnicodeString(seg)
		if err != nil {
			return fsShortPathIdentity{}
		}
		attrs := windows.OBJECT_ATTRIBUTES{
			RootDirectory: parent,
			ObjectName:    child,
			Attributes:    windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
		}
		attrs.Length = uint32(unsafe.Sizeof(attrs))
		access := uint32(windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE)
		options := uint32(windows.FILE_SYNCHRONOUS_IO_NONALERT | windows.FILE_OPEN_REPARSE_POINT)
		if !isLast {
			access |= windows.FILE_TRAVERSE
			options |= windows.FILE_DIRECTORY_FILE
		}
		var next windows.Handle
		var status windows.IO_STATUS_BLOCK
		err = windows.NtCreateFile(
			&next,
			access,
			&attrs,
			&status,
			nil,
			windows.FILE_ATTRIBUTE_NORMAL,
			shortPathShare,
			windows.FILE_OPEN,
			options,
			0,
			0,
		)
		runtime.KeepAlive(child)
		_ = windows.CloseHandle(parent)
		parent = 0
		if err != nil {
			return fsShortPathIdentity{}
		}
		parent = next
		if err := windows.GetFileInformationByHandle(parent, &info); err != nil ||
			info.FileAttributes&(windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 ||
			(!isLast && info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY == 0) {
			return fsShortPathIdentity{}
		}
	}

	ft, err := windows.GetFileType(parent)
	if err != nil || ft != windows.FILE_TYPE_DISK {
		return fsShortPathIdentity{}
	}
	stored, ok := fsShortPathFinalName(parent)
	if !ok {
		return fsShortPathIdentity{}
	}
	return fsShortPathIdentity{
		stored: stored,
		volume: info.VolumeSerialNumber,
		high:   info.FileIndexHigh,
		low:    info.FileIndexLow,
		isDir:  info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0,
	}
}

func fsShortPathFinalName(handle windows.Handle) (string, bool) {
	// FILE_NAME_NORMALIZED | VOLUME_NAME_DOS, both 0.
	buf := make([]uint16, windows.MAX_PATH)
	for {
		n, err := windows.GetFinalPathNameByHandle(handle, &buf[0], uint32(len(buf)), 0)
		if err != nil {
			return "", false
		}
		if int(n) < len(buf) {
			path := windows.UTF16ToString(buf[:n])
			if path == "" {
				return "", false
			}
			if rest, ok := strings.CutPrefix(path, `\\?\UNC\`); ok {
				return `\\` + rest, true
			}
			return strings.TrimPrefix(path, `\\?\`), true
		}
		buf = make([]uint16, n+1)
	}
}

// fsReadWindowsNoReparsePath inspects every raw component of a Windows drive
// path before collapsing ".." so NTFS junctions or reparse points preceding
// ".." fail closed, returning the cleaned lexical path on success.
func fsReadWindowsNoReparsePath(path string) (string, bool) {
	vol, rest, ok := fsReadWindowsDriveRaw(path)
	if !ok {
		return "", false
	}
	cur := vol + `\`
	parts := strings.FieldsFunc(rest, func(r rune) bool { return r == '\\' || r == '/' })
	for _, part := range parts {
		switch part {
		case ".":
			continue
		case "..":
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		info, err := os.Lstat(next)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			return "", false
		}
		attr, ok := info.Sys().(*syscall.Win32FileAttributeData)
		if !ok || attr.FileAttributes&(syscall.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_DEVICE) != 0 {
			return "", false
		}
		cur = next
	}
	return cur, true
}

func fsReadWindowsNoReparseRaw(path string) bool {
	_, ok := fsReadWindowsNoReparsePath(path)
	return ok
}

func fsReadMetadataPathPlatform(path string) bool {
	cur, ok := fsReadWindowsNoReparsePath(path)
	return ok && fsReadSamePath(path, cur)
}
