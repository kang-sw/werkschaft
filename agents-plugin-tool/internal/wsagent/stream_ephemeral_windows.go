//go:build windows

package wsagent

import (
	"fmt"
	"os/exec"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var resumeEphemeralProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// startEphemeralChild assigns the suspended root to a private job before
// any harness code can spawn descendants. os/exec closes the initial
// thread handle, so resume through the process handle used for assignment.
func startEphemeralChild(cmd *exec.Cmd) (func(), error) {
	if err := resumeEphemeralProcess.Find(); err != nil {
		return nil, fmt.Errorf("resolve NtResumeProcess: %w", err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create ephemeral job: %w", err)
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		_ = windows.CloseHandle(job)
		return nil, fmt.Errorf("configure ephemeral job: %w", err)
	}

	var attr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		attr = *cmd.SysProcAttr
	}
	attr.CreationFlags &^= windows.CREATE_BREAKAWAY_FROM_JOB
	attr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	attr.HideWindow = true
	cmd.SysProcAttr = &attr
	if err := cmd.Start(); err != nil {
		_ = windows.CloseHandle(job)
		return nil, err
	}

	fence := func() {
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
	}
	abort := func(cause error) (func(), error) {
		fence()
		// Assignment itself may have failed, leaving the suspended root
		// outside the job. Reap it before releasing the launcher's state.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return nil, cause
	}
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_SUSPEND_RESUME
	proc, err := windows.OpenProcess(access, false, uint32(cmd.Process.Pid))
	if err != nil {
		return abort(fmt.Errorf("open suspended process: %w", err))
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		return abort(fmt.Errorf("assign suspended process to ephemeral job: %w", err))
	}
	status, _, _ := resumeEphemeralProcess.Call(uintptr(proc))
	if code := windows.NTStatus(status); code != 0 {
		return abort(fmt.Errorf("resume ephemeral process: %w", code.Errno()))
	}
	return sync.OnceFunc(fence), nil
}
