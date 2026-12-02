//go:build !windows

package wsremote

import (
	"context"
	"os/exec"

	"github.com/kang-sw/devenv/internal/execjob"
)

func newCFDeployCmd(ctx context.Context, name string, args []string) (*exec.Cmd, error) {
	return exec.CommandContext(ctx, name, args...), nil
}

func configureCFDeployCmd(cmd *exec.Cmd) {
	execjob.ConfigureCommand(cmd)
}

func killCFDeployProcessTree(cmd *exec.Cmd) {
	if cmd != nil && cmd.Process != nil {
		_ = execjob.KillTree(cmd.Process.Pid)
	}
}
