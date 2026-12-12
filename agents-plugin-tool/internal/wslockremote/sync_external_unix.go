//go:build !windows

package wslockremote

import (
	"context"
	"errors"
	"os/exec"
	"syscall"
)

func externalSyncCommand(ctx context.Context, rawCmd, dir string, env ...[]string) *exec.Cmd {
	return exec.CommandContext(ctx, "/bin/sh", "-c", rawCmd)
}

func startExternalSync(cmd *exec.Cmd) (func() error, error) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stop := func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}
	cmd.Cancel = stop
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return stop, nil
}
