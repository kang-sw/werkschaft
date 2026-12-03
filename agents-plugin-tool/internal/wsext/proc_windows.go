//go:build windows

package wsext

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

type managedProc struct {
	cmd  *exec.Cmd
	pid  int
	done chan struct{}

	mu      sync.Mutex
	job     windows.Handle
	waitErr error
}

// startManagedProcess launches cmd inside a kill-on-close Windows Job Object
// (JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE) with CREATE_NO_WINDOW so no adapter or
// descendant process can outlive the daemon, even on abrupt host termination.
func startManagedProcess(cmd *exec.Cmd) (*managedProc, error) {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create windows job object: %w", err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("configure kill-on-close job object: %w", err)
	}

	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW

	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	pid := cmd.Process.Pid
	procHandle, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("open adapter process handle: %w", err)
	}
	assignErr := windows.AssignProcessToJobObject(job, procHandle)
	_ = windows.CloseHandle(procHandle)
	if assignErr != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("assign adapter process to kill-on-close job: %w", assignErr)
	}

	mp := &managedProc{
		cmd:  cmd,
		pid:  pid,
		job:  job,
		done: make(chan struct{}),
	}
	go func() {
		err := cmd.Wait()
		mp.mu.Lock()
		mp.waitErr = err
		if mp.job != 0 {
			_ = windows.CloseHandle(mp.job)
			mp.job = 0
		}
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
	p.mu.Lock()
	job := p.job
	p.job = 0
	p.mu.Unlock()

	var firstErr error
	if job != 0 {
		if err := windows.TerminateJobObject(job, 1); err != nil {
			firstErr = err
		}
		_ = windows.CloseHandle(job)
	}
	if p.cmd != nil && p.cmd.Process != nil {
		if err := p.cmd.Process.Kill(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
