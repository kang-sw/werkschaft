//go:build windows

package main

import (
	"golang.org/x/sys/windows"
	"os/exec"
	"syscall"
)

func configureRemotePrune(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP | windows.BELOW_NORMAL_PRIORITY_CLASS, HideWindow: true}
}
