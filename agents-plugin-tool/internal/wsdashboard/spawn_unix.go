//go:build !windows

package wsdashboard

import (
	"os"
	"os/exec"
	"runtime"
	"syscall"

	"github.com/kang-sw/devenv/internal/wspathenv"
)

// startDetached starts exe in a new session, so it has no controlling
// terminal and no hangup or job-control signal aimed at the caller reaches it.
func startDetachedWithPipes(exe string, args []string, dir string, stdin, stdout *os.File, _ detachMode) (*exec.Cmd, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	if runtime.GOOS == "darwin" {
		// Match the PATH provided by the launchd wrapper.
		cmd.Env = wspathenv.DarwinFallback(cmd.Environ())
	}
	if stdin != nil {
		cmd.Stdin = stdin
	}
	if stdout != nil {
		cmd.Stdout = stdout
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, startWithStderr(cmd, dir)
}

func startDetached(exe string, args []string, dir string) (*exec.Cmd, error) {
	return startDetachedWithPipes(exe, args, dir, nil, nil, detachCold)
}
