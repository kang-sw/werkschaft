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
// extraEnv entries (KEY=value) are appended to the child's environment only,
// where os/exec keeps the last value of a duplicated key; the starter's own
// environment is never modified.
func startDetachedWithPipes(exe string, args []string, dir string, stdin, stdout *os.File, _ detachMode, extraEnv ...string) (*exec.Cmd, error) {
	cmd := exec.Command(exe, args...)
	cmd.Dir = dir
	if runtime.GOOS == "darwin" {
		// Match the PATH provided by the launchd wrapper.
		// Environ carries PWD for dir.
		cmd.Env = append(wspathenv.DarwinFallback(cmd.Environ()), extraEnv...)
	} else if len(extraEnv) > 0 {
		cmd.Env = append(cmd.Environ(), extraEnv...)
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
