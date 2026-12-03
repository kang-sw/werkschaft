//go:build linux

package wsext

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
	"sync"
	"syscall"
)

type managedProc struct {
	cmd  *exec.Cmd
	pid  int
	done chan struct{}

	mu      sync.Mutex
	waitErr error
}

// startManagedProcess launches cmd in its own process group (Setpgid) and binds
// Pdeathsig=SIGKILL on a locked OS thread that stays alive through cmd.Wait().
// Pinning the thread prevents premature SIGKILL on Go M retirement while
// guaranteeing the kernel kills the adapter immediately if the host dies.
func startManagedProcess(cmd *exec.Cmd) (*managedProc, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
	cmd.SysProcAttr.Pdeathsig = syscall.SIGKILL

	started := make(chan error, 1)
	mp := &managedProc{
		cmd:  cmd,
		done: make(chan struct{}),
	}

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()

		if err := cmd.Start(); err != nil {
			started <- err
			close(mp.done)
			return
		}
		mp.pid = cmd.Process.Pid
		started <- nil

		err := cmd.Wait()
		mp.mu.Lock()
		mp.waitErr = err
		mp.mu.Unlock()
		close(mp.done)
	}()

	if err := <-started; err != nil {
		return nil, err
	}
	return mp, nil
}

func (p *managedProc) PID() int { return p.pid }

func (p *managedProc) Done() <-chan struct{} { return p.done }

func (p *managedProc) WaitErr() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.waitErr
}

func (p *managedProc) Kill() error {
	var firstErr error
	if p.pid > 0 {
		if err := syscall.Kill(-p.pid, syscall.SIGKILL); err != nil && err != syscall.ESRCH {
			firstErr = err
		}
	}
	if p.cmd != nil && p.cmd.Process != nil {
		if err := p.cmd.Process.Kill(); err != nil && !errors.Is(err, os.ErrProcessDone) && !errors.Is(err, syscall.ESRCH) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
