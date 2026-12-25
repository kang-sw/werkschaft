//go:build windows

package wscodeindex

import (
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

func isNetworkFS(dir string) (bool, string, error) {
	// Resolve links so a local directory symlink to a share is caught too.
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if windowsUNCPath(dir) {
		return true, "unc", nil
	}
	p := strings.TrimPrefix(dir, `\\?\`)
	vol := filepath.VolumeName(p)
	if len(vol) != 2 || vol[1] != ':' {
		return false, "", nil
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil {
		return false, "", err
	}
	if windows.GetDriveType(root) == windows.DRIVE_REMOTE {
		return true, "mapped drive", nil
	}
	return false, "", nil
}
