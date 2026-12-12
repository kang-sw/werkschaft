//go:build !windows

package main

import (
	"os/exec"
	"syscall"
)

func daemonServeTestDetach(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
