package wsdashboard

import (
	"os"

	"github.com/kang-sw/devenv/internal/wsfs"
)

// Windows exposes link counts on handles rather than os.FileInfo.
func attachmentSingleLink(path string, info os.FileInfo) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return false
	}
	multiple, err := wsfs.HasMultipleLinks(f, opened)
	return err == nil && !multiple
}
