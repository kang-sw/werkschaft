//go:build !windows

package wsagent

import (
	"errors"
	"os"
	"os/exec"
	"sync"
	"syscall"
)

// startEphemeralChild puts the root in its own group before exec. The
// caller fences it once, on forced stop or immediately after Wait.
func startEphemeralChild(cmd *exec.Cmd) (func(), error) {
	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.Setpgid, attr.Pgid = true, 0
	cmd.SysProcAttr = &attr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	root := cmd.Process
	pgid := root.Pid
	killGroup := sync.OnceFunc(func() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
	})
	return func() {
		// A group can outlive its leader. After reap, a live process at
		// the old leader PID means the ID has already been recycled.
		// Go can also mark the process done just before reaping it.
		// Leave the fence available to the waiter in that case.
		if errors.Is(root.Signal(syscall.Signal(0)), os.ErrProcessDone) && syscall.Kill(pgid, 0) != syscall.ESRCH {
			return
		}
		killGroup()
	}, nil
}
