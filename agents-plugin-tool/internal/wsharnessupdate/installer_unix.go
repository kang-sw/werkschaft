//go:build !windows

package wsharnessupdate

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// launchInstall uses a separate process group, closed stdin and a trusted cwd.
// WaitDelay closes inherited pipes when a grandchild outlives its parent; the
// group is killed on a bounded pipe-drain failure, while ordinary reaped
// success never triggers a negative-PID kill that could hit a reused PID.
func launchInstall(ctx context.Context, c command, out io.Writer) (int, error) {
	if !filepath.IsAbs(c.Path) || len(c.Args) == 0 || c.Args[0] != c.Path || !filepath.IsAbs(c.Dir) {
		return -1, errNotAllowlisted
	}
	cmd := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return -1, err
}
