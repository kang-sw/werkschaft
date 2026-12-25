//go:build !windows && !darwin

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
)

func startLaunchDetached(_ context.Context, exe string, args []string, dir string, stdin, stdout *os.File, mode detachMode) (*exec.Cmd, error) {
	return startDetachedWithPipes(exe, args, dir, stdin, stdout, mode)
}
