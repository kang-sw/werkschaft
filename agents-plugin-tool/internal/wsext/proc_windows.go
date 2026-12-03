//go:build windows

package wsext

import (
	"errors"
	"fmt"
	"os"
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

	mu         sync.Mutex
	job        windows.Handle
	waitErr    error
	terminated bool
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
		mp.terminated = true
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
	defer p.mu.Unlock()

	if p.terminated {
		return nil
	}
	job := p.job
	p.job = 0

	var firstErr error
	if job != 0 {
		err := windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		if err == nil {
			p.terminated = true
			return nil
		}
		firstErr = err
	}
	if p.cmd != nil && p.cmd.Process != nil {
		err := p.cmd.Process.Kill()
		if err == nil || isAlreadyExitedKillErr(p.pid, p.done, err) {
			p.terminated = true
			return nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// isAlreadyExitedKillErr reports whether a TerminateProcess error merely
// indicates the process is already gone or terminating. On Windows, calling
// TerminateProcess on an already-exited or terminating process returns
// ERROR_ACCESS_DENIED instead of os.ErrProcessDone.
func isAlreadyExitedKillErr(pid int, done <-chan struct{}, err error) bool {
	if errors.Is(err, os.ErrProcessDone) {
		return true
	}
	if done != nil {
		select {
		case <-done:
			return true
		default:
		}
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) || pid <= 0 {
		return false
	}
	h, openErr := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE, false, uint32(pid))
	if openErr != nil {
		return errors.Is(openErr, windows.ERROR_INVALID_PARAMETER)
	}
	defer windows.CloseHandle(h)
	state, waitErr := windows.WaitForSingleObject(h, 0)
	return waitErr == nil && state == uint32(windows.WAIT_OBJECT_0)
}
