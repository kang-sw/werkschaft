//go:build !windows

package wsholdergo

import (
	"os/exec"
	"syscall"
)

func configureServiceCommand(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true} }
