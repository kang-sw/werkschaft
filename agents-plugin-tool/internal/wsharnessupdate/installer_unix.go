//go:build !windows

package wsharnessupdate

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"time"
)

// launchInstall keeps a supervisor as the unreaped process-group leader until
// every exit path has killed the group. Cmd.Wait can mask ErrWaitDelay behind a
// nonzero exit, and descendants may close output altogether; neither output EOF
// nor the installer's exit status establishes that its group is empty.
func launchInstall(ctx context.Context, c command, out io.Writer) (int, error) {
	if !filepath.IsAbs(c.Path) || len(c.Args) == 0 || c.Args[0] != c.Path || !filepath.IsAbs(c.Dir) {
		return -1, errNotAllowlisted
	}
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	statusR, statusW, err := os.Pipe()
	if err != nil {
		return -1, err
	}
	defer statusR.Close()
	defer statusW.Close()
	ownerR, ownerW, err := os.Pipe()
	if err != nil {
		return -1, err
	}
	defer ownerR.Close()
	defer ownerW.Close()
	// Only the supervisor inherits the private status and owner pipes. The
	// command receives its original argv, closed stdin, cwd and allowlisted env.
	// After reporting status it waits on the owner pipe until group cleanup;
	// losing the owner at that boundary triggers the same cleanup in the shell.
	const supervise = `"$@" 3>&- 4<&- &
wait "$!"
status=$?
printf '%03d' "$status" >&3
exec 3>&-
IFS= read -r _ <&4
kill -KILL -- "-$$"
`
	args := append([]string{"--noprofile", "--norc", "-c", supervise, "--"}, c.Args...)
	cmd := exec.Command("/bin/bash", args...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	cmd.Stdout, cmd.Stderr = out, out
	cmd.ExtraFiles = []*os.File{statusW, ownerR}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	_ = statusW.Close()
	_ = ownerR.Close()
	var code int
	var statusErr error
	ready := make(chan struct{})
	go func() {
		defer close(ready)
		var status [3]byte
		if _, statusErr = io.ReadFull(statusR, status[:]); statusErr == nil {
			code, statusErr = strconv.Atoi(string(status[:]))
		}
	}()
	select {
	case <-ready:
	case <-ctx.Done():
	}
	// No Wait (including a CommandContext watcher) may reap the supervisor
	// before this kill: its reserved PID makes the negative-PID signal safe
	// even if it unexpectedly exited before reporting a status.
	killErr := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = statusR.Close()
	<-ready
	waitErr := cmd.Wait()
	if err := ctx.Err(); err != nil {
		return -1, err
	}
	if killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
		return -1, killErr
	}
	if statusErr != nil {
		return -1, statusErr
	}
	// The supervisor is deliberately killed; preserve the private installer
	// status, including 80, rather than that supervisor's signal exit status.
	var exit *exec.ExitError
	if waitErr != nil && !errors.As(waitErr, &exit) {
		return -1, waitErr
	}
	return code, nil
}
