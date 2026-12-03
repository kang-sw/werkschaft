package wsstate

import (
	"fmt"
	"os"
	"syscall"
)

func dirIdentity(info os.FileInfo) string {
	s, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if !ok || s == nil {
		return ""
	}
	return fmt.Sprintf("%d:%d", s.CreationTime.HighDateTime, s.CreationTime.LowDateTime)
}
