//go:build windows

package wsharnessupdate

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"golang.org/x/sys/windows"
)

// updateWaitDelay bounds how long Wait drains output pipes a grandchild
// still holds after the update child exits or is killed.
const updateWaitDelay = 5 * time.Second

// launchUpdate starts c.Path directly (never through cmd.exe or a .cmd
// shim) without a console window and with no stdin, and kills its whole
// tree when ctx ends.
func launchUpdate(ctx context.Context, c command, out io.Writer) (int, error) {
	if !filepath.IsAbs(c.Path) || !strings.EqualFold(filepath.Ext(c.Path), ".exe") || len(c.Args) == 0 || c.Args[0] != c.Path {
		return -1, errors.New("update child must be an absolute .exe")
	}
	cmd := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
	cmd.Dir = c.Dir
	cmd.Env = c.Env
	cmd.Stdout = out
	cmd.Stderr = out
	execjob.ConfigureCommand(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
	cmd.SysProcAttr.HideWindow = true
	cmd.Cancel = func() error { return execjob.KillTree(cmd.Process.Pid) }
	cmd.WaitDelay = updateWaitDelay
	err := cmd.Run()
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	if errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil {
		return cmd.ProcessState.ExitCode(), nil
	}
	return -1, err
}

// sharingViolation reports a Windows file-lock error.
func sharingViolation(err error) bool {
	return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
}
