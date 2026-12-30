package wsfspipe

import (
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

func platformPathError(path string) error {
	path = strings.ReplaceAll(path, "\\", "/")
	// Reject Win32/NT device namespaces and alternate data streams before any
	// Stat or open. DOS device names are reserved even with an extension.
	if strings.HasPrefix(path, "//") && (strings.HasPrefix(path, "//?/") || strings.HasPrefix(path, "//./")) ||
		strings.HasPrefix(path, "/??/") {
		return errSpecialFile
	}
	for index, part := range strings.Split(path, "/") {
		if index == 0 && len(part) == 2 && driveLetter(part[0]) && part[1] == ':' {
			continue
		}
		if strings.Contains(part, ":") {
			return errSpecialFile
		}
		name := strings.ToUpper(strings.TrimRight(part, " ."))
		if dot := strings.IndexByte(name, '.'); dot >= 0 {
			name = name[:dot]
		}
		if name == "CON" || name == "PRN" || name == "AUX" || name == "NUL" || name == "CONIN$" || name == "CONOUT$" ||
			len(name) == 4 && (strings.HasPrefix(name, "COM") || strings.HasPrefix(name, "LPT")) && name[3] >= '0' && name[3] <= '9' ||
			(strings.HasPrefix(name, "COM") || strings.HasPrefix(name, "LPT")) && strings.ContainsAny(name[3:], "¹²³") {
			return errSpecialFile
		}
	}
	return nil
}

func openReadOnly(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	kind, err := windows.GetFileType(h)
	if err != nil || kind != windows.FILE_TYPE_DISK {
		windows.CloseHandle(h)
		return nil, errSpecialFile
	}
	return os.NewFile(uintptr(h), path), nil
}
