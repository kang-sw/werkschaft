//go:build windows

package wsdirwatch

import "strings"

// platformFileLeaf watches the parent directory through the ordinary
// ReadDirectoryChangesW watch and forwards only notifications that name base
// (case-insensitively, as NTFS names compare). Notifications name the entry
// on write, create, delete, and rename, so a replaced file needs no re-arm.
func platformFileLeaf(base string) directoryStarter {
	return func(dir string, changed func(string), failed func()) (func(), error) {
		return platformStart(dir, fileNameFilter(base, strings.EqualFold, changed), failed)
	}
}
