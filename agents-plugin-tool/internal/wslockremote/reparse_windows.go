//go:build windows

package wslockremote

import (
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

const reparseTagNameSurrogateBit uint32 = 0x20000000

// IsReparsePoint reports whether path/info is a symlink or a Windows
// name-surrogate reparse point (NTFS directory junction / symlink, tag bit
// 0x20000000). Non-surrogate reparse points such as cloud placeholder folders
// are not treated as links so normal cloud-backed workspaces continue working.
func IsReparsePoint(path string, info os.FileInfo) bool {
	if info != nil && info.Mode()&os.ModeSymlink != 0 {
		return true
	}
	if !hasReparseAttributes(path, info) {
		return false
	}
	return isNameSurrogateReparse(path)
}

func hasReparseAttributes(path string, info os.FileInfo) bool {
	if info != nil {
		if sys, ok := info.Sys().(*syscall.Win32FileAttributeData); ok {
			return sys.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
		}
	}
	if path == "" {
		return false
	}
	ptr, err := windows.UTF16PtrFromString(filepath.Clean(path))
	if err != nil {
		return false
	}
	attrs, err := windows.GetFileAttributes(ptr)
	if err != nil {
		return false
	}
	return attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0
}

func isNameSurrogateReparse(path string) bool {
	if path == "" {
		return false
	}
	ptr, err := windows.UTF16PtrFromString(filepath.Clean(path))
	if err != nil {
		return false
	}
	var data windows.Win32finddata
	handle, err := windows.FindFirstFile(ptr, &data)
	if err != nil {
		return false
	}
	_ = windows.FindClose(handle)
	if data.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT == 0 {
		return false
	}
	return data.Reserved0&reparseTagNameSurrogateBit != 0
}
