//go:build windows

package wsauditstore

import (
	"github.com/kang-sw/devenv/internal/wsstate"
	"golang.org/x/sys/windows"
	"os"
)

// Plain Go opens omit FILE_SHARE_DELETE. These long-lived read handles must
// allow rotation/retention to unlink a segment while a snapshot still reads it.
func openSegmentReader(path string) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	wsstate.CountFileIO("open_file")
	h, err := windows.CreateFile(name, windows.GENERIC_READ,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}
