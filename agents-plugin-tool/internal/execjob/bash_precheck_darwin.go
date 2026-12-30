package execjob

import (
	"os/exec"
	"syscall"
	"time"
)

var localBash = &bashGuard{goos: "darwin", start: startBashCheck}

func startBashCheck(cmd *exec.Cmd) (bashWait, error) {
	configureCommand(cmd)
	// A PATH wrapper can leave children holding the output pipes. Kill
	// its process group directly without another PATH lookup on timeout.
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 100 * time.Millisecond
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() (int, error) {
		err := cmd.Wait()
		// Wait stops watching the context once the wrapper exits. Children
		// may still hold its pipes. A nonzero exit also masks ErrWaitDelay.
		if err != nil {
			_ = cmd.Cancel()
		}
		return cmd.ProcessState.ExitCode(), err
	}, nil
}
