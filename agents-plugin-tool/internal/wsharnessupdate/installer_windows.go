//go:build windows

package wsharnessupdate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/kang-sw/devenv/internal/execjob"
	"golang.org/x/sys/windows"
)

var resumeInstallProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

// launchInstall uses a private kill-on-close job as well as the existing
// updater's hidden-window and active-tree cancellation conventions. Assignment
// occurs while suspended, before any vendor code can create a descendant.
func launchInstall(ctx context.Context, c command, out io.Writer) (int, error) {
	if !filepath.IsAbs(c.Path) || !strings.EqualFold(filepath.Ext(c.Path), ".exe") ||
		len(c.Args) == 0 || c.Args[0] != c.Path || !filepath.IsAbs(c.Dir) {
		return -1, errNotAllowlisted
	}
	if err := resumeInstallProcess.Find(); err != nil {
		return -1, fmt.Errorf("resolve installer resume: %w", err)
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return -1, fmt.Errorf("create installer job: %w", err)
	}
	defer windows.CloseHandle(job)
	// Closing a job kills every member, including descendants of an exited root.
	defer windows.TerminateJobObject(job, 1)
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		return -1, fmt.Errorf("configure installer job: %w", err)
	}

	cmd := exec.CommandContext(ctx, c.Path, c.Args[1:]...)
	cmd.Dir, cmd.Env = c.Dir, c.Env
	cmd.Stdout, cmd.Stderr = out, out
	execjob.ConfigureCommand(cmd)
	cmd.SysProcAttr.CreationFlags &^= windows.CREATE_BREAKAWAY_FROM_JOB
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW
	cmd.SysProcAttr.HideWindow = true
	cmd.Cancel = func() error {
		treeErr := execjob.KillTree(cmd.Process.Pid)
		jobErr := windows.TerminateJobObject(job, 1)
		return errors.Join(treeErr, jobErr)
	}
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	abort := func(cause error) (int, error) {
		_ = windows.TerminateJobObject(job, 1)
		// Assignment failure can leave the suspended root outside the job.
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return -1, cause
	}
	const access = windows.PROCESS_SET_QUOTA | windows.PROCESS_TERMINATE | windows.PROCESS_SUSPEND_RESUME
	proc, err := windows.OpenProcess(access, false, uint32(cmd.Process.Pid))
	if err != nil {
		return abort(fmt.Errorf("open suspended installer: %w", err))
	}
	defer windows.CloseHandle(proc)
	if err := windows.AssignProcessToJobObject(job, proc); err != nil {
		return abort(fmt.Errorf("assign suspended installer: %w", err))
	}
	// os/exec closes the initial thread handle; resume through the process
	// handle, as the ephemeral harness launcher does.
	status, _, _ := resumeInstallProcess.Call(uintptr(proc))
	if code := windows.NTStatus(status); code != 0 {
		return abort(fmt.Errorf("resume installer: %w", code.Errno()))
	}
	err = cmd.Wait()
	if err == nil {
		return 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	// In particular, ErrWaitDelay is an installation failure, never success.
	return -1, err
}
