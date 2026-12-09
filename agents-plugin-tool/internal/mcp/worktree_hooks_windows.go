//go:build windows

package mcp

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
)

func configureWorktreeProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | syscall.CREATE_NEW_PROCESS_GROUP, HideWindow: true}
}
