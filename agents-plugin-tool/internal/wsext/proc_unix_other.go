//go:build !windows && !linux

package wsext

import (
	"errors"
	"os"
	"os/exec"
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

// startManagedProcess launches cmd in its own process group (Setpgid) so Kill
// terminates the adapter and every descendant cleanly on stop/host exit.
func startManagedProcess(cmd *exec.Cmd) (*managedProc, error) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true

	if err := cmd.Start(); err != nil {
		return nil, err
	}
	mp := &managedProc{
		cmd:  cmd,
		pid:  cmd.Process.Pid,
		done: make(chan struct{}),
	}
	go func() {
		err := cmd.Wait()
		mp.mu.Lock()
		mp.waitErr = err
		mp.mu.Unlock()
		close(mp.done)
	}()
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
