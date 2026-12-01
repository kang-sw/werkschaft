//go:build !windows

package wsholdergo

import (
	"golang.org/x/sys/unix"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

func startServiceCommand(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// PrepareServiceProcess is for the executable entrypoint, never embedding
// callers: detaching changes process-global session/console ownership.
func PrepareServiceProcess() error {
	// Private readiness uses stdout. A vanished launcher must yield EPIPE,
	// even for fd 1, instead of killing a service that has already published.
	signal.Ignore(syscall.SIGPIPE)
	pid := os.Getpid()
	sid, err := unix.Getsid(0)
	if err != nil {
		return err
	}
	if sid == pid {
		return nil
	}
	if _, err = unix.Setsid(); err == nil {
		return nil
	}
	// A shell may make a foreground command a process-group leader before
	// exec. Joining its parent's group removes the setsid leader restriction.
	pgid, groupErr := unix.Getpgid(0)
	parentSID, sidErr := unix.Getsid(os.Getppid())
	parentGroup, parentErr := unix.Getpgid(os.Getppid())
	if groupErr != nil || sidErr != nil || parentErr != nil || pgid != pid || parentSID != sid || parentGroup == pid {
		return err
	}
	if err = unix.Setpgid(0, parentGroup); err != nil {
		return err
	}
	_, err = unix.Setsid()
	return err
}
