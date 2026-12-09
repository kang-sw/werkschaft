//go:build !windows

package mcp

import (
	"os/exec"
	"syscall"
)

func configureWorktreeProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}
