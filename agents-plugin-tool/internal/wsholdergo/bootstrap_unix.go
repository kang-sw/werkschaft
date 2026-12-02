//go:build !windows

package wsholdergo

import (
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"
)

func startServiceCommand(newCommand func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := newCommand()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return cmd, nil
}

var serviceSIGPIPEOnce sync.Once

// PrepareServiceProcess is for the executable entrypoint, never embedding
// callers: detaching changes process-global session/console ownership.
func PrepareServiceProcess() (restartSafe bool, err error) {
	// Private readiness uses stdout. A vanished launcher must yield EPIPE,
	// even for fd 1, instead of killing a service that has already published.
	serviceSIGPIPEOnce.Do(func() {
		// Notify suppresses Go's fd 1/2 EPIPE exit while keeping a caught
		// handler, which Go/exec resets to SIG_DFL in hosted children.
		// Delivery is nonblocking: a full channel drops signals. No drain
		// goroutine is needed, and repeated preparation registers only once.
		signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	})
	pid := os.Getpid()
	sid, err := unix.Getsid(0)
	if err != nil {
		return false, err
	}
	if sid == pid {
		return true, nil
	}
	if _, err = unix.Setsid(); err == nil {
		return true, nil
	}
	// A shell may make a foreground command a process-group leader before
	// exec. Joining its parent's group removes the setsid leader restriction.
	pgid, groupErr := unix.Getpgid(0)
	parentSID, sidErr := unix.Getsid(os.Getppid())
	parentGroup, parentErr := unix.Getpgid(os.Getppid())
	if groupErr != nil || sidErr != nil || parentErr != nil || pgid != pid || parentSID != sid || parentGroup == pid {
		return false, err
	}
	if err = unix.Setpgid(0, parentGroup); err != nil {
		return false, err
	}
	_, err = unix.Setsid()
	return err == nil, err
}
