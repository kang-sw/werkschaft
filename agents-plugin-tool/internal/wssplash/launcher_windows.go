//go:build windows

package wssplash

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows"
)

// applySplashProcAttr suppresses console allocation without setting HideWindow
// so STARTUPINFO does not suppress the helper's own Win32 popup window.
func applySplashProcAttr(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_NO_WINDOW | windows.NORMAL_PRIORITY_CLASS,
	}
}
