//go:build windows

package wsagent

import (
	"os/exec"
	"syscall"

	"github.com/kang-sw/devenv/internal/wsexec"
)

// configureOneShotCmd hides the console window and gives the child its own
// process group so execjob.KillTree ends everything it started.
func configureOneShotCmd(cmd *exec.Cmd) {
	wsexec.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}
