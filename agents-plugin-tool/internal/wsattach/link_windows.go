//go:build windows

package wsattach

import (
	"os"
	"runtime"
	"syscall"
)

func singleLink(file *os.File, _ os.FileInfo) bool {
	var info syscall.ByHandleFileInformation
	err := syscall.GetFileInformationByHandle(syscall.Handle(file.Fd()), &info)
	runtime.KeepAlive(file)
	return err == nil && info.NumberOfLinks == 1
}
