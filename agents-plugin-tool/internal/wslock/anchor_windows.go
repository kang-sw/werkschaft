//go:build windows

package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const anchorCleanupLimit = time.Second

var procIsProcessInJob = modKernel32.NewProc("IsProcessInJob")

func isProcessInJob(proc, job windows.Handle) (bool, error) {
	var inJob int32
	r0, _, e1 := procIsProcessInJob.Call(
		uintptr(proc),
		uintptr(job),
		uintptr(unsafe.Pointer(&inJob)),
	)
	if r0 == 0 {
		if e1 != nil && e1 != syscall.Errno(0) {
			return false, e1
		}
		return false, errors.New("IsProcessInJob failed")
	}
	return inJob != 0, nil
}

type windowsAnchor struct {
	*windowsDomain

	spec            AnchorSpec
	ecoQoSSupported bool
	subJob          windows.Handle
	wakeEvent       windows.Handle

	mu sync.Mutex
	// Close withdraws immediately. The last handle user performs the
	// physical close, so it never races a syscall or waits behind a launch.
	users          int
	admitting      bool
	admitted       bool
	aborted        bool
	closed         bool
	payloadCmd     *exec.Cmd
	anchorExitCode int
	pending        *os.Process // suspended and not yet known to be in the job

	// Per-anchor test barriers, installed before starting concurrent work.
	// Only afterResume runs under mu (between resume and PID publication).
	beforeStart  func()
	beforeOpen   func(pid uint32)
	beforeAssign func(pid uint32)
	afterAssign  func(pid uint32)
	beforeResume func(pid uint32)
	afterResume  func(pid uint32)
	beforeWait   func()
	beforeFence  func()
	cleanupWait  func(windows.Handle, uint32) (uint32, error)
}

func startAnchor(id string, spec AnchorSpec, opts StartDomainOptions) (Anchor, string, error) {
	boot, ns, err := bootIdentity()
	if err != nil {
		return nil, "", err
	}

	job, notices, err := createNamedJobWithOptions(id, opts)
	if err != nil {
		return nil, strings.Join(notices, "; "), err
	}

	subJob, err := createUnnamedAnchorSubJob(opts.JobBreakaway)
	if err != nil {
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), err
	}

	wakeEvent, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: create anchor wake event: %w", err)
	}

	d := &windowsDomain{
		job:     job,
		notices: make(chan string, 2),
	}
	ecoQoSSupported := true
	if findErr := procSetProcessInformation.Find(); findErr != nil {
		ecoQoSSupported = false
		notices = append(notices, fmt.Sprintf("wslock: SetProcessInformation unavailable (%v); continuing without EcoQoS opt-out", findErr))
	} else {
		watcher, watchErr := startJobEcoQoSWatcher(job, d.recordEcoQoSNotice)
		if watchErr != nil {
			notices = append(notices, fmt.Sprintf("wslock: descendant EcoQoS IOCP unavailable (%v); continuing fail-open", watchErr))
		} else {
			d.watcher = watcher
		}
	}

	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		_ = windows.CloseHandle(wakeEvent)
		_ = d.stopWatcher()
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: locate Windows system directory: %w", err)
	}
	cmdPath := filepath.Join(sysDir, "cmd.exe")
	appPtr, err := windows.UTF16PtrFromString(cmdPath)
	if err != nil {
		_ = windows.CloseHandle(wakeEvent)
		_ = d.stopWatcher()
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), err
	}
	cmdLinePtr, err := windows.UTF16PtrFromString(`"` + cmdPath + `" /d /c exit 125`)
	if err != nil {
		_ = windows.CloseHandle(wakeEvent)
		_ = d.stopWatcher()
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), err
	}

	var si windows.StartupInfo
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	const anchorCreationFlags = windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS
	if err := windows.CreateProcess(appPtr, cmdLinePtr, nil, nil, false, anchorCreationFlags, nil, nil, &si, &pi); err != nil {
		_ = windows.CloseHandle(wakeEvent)
		_ = d.stopWatcher()
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: start suspended anchor process: %w", err)
	}
	_ = windows.CloseHandle(pi.Thread)
	procHandle := pi.Process
	pid := int(pi.ProcessId)

	abortStartup := func(assignedNamed bool, cause error) (Anchor, string, error) {
		if assignedNamed {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = windows.TerminateProcess(procHandle, 1)
		}
		_, _ = windows.WaitForSingleObject(procHandle, uint32(anchorCleanupLimit/time.Millisecond))
		_ = windows.CloseHandle(procHandle)
		_ = windows.CloseHandle(wakeEvent)
		_ = d.stopWatcher()
		_ = windows.CloseHandle(subJob)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), cause
	}

	startTime, err := processCreationTime(procHandle)
	if err != nil || startTime == 0 {
		if err == nil {
			err = errors.New("zero process creation FILETIME")
		}
		return abortStartup(false, fmt.Errorf("wslock: read anchor %d creation time: %w", pid, err))
	}

	// Assign named Job FIRST, then unnamed kill-on-close sub-job, and verify both.
	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		return abortStartup(false, fmt.Errorf("wslock: assign anchor %d to named job: %w", pid, err))
	}
	if err := windows.AssignProcessToJobObject(subJob, procHandle); err != nil {
		return abortStartup(true, fmt.Errorf("wslock: assign anchor %d to sub-job: %w", pid, err))
	}

	inNamed, err := isProcessInJob(procHandle, job)
	if err != nil || !inNamed {
		if err == nil {
			err = errors.New("process not in named job")
		}
		return abortStartup(true, fmt.Errorf("wslock: verify anchor %d in named job: %w", pid, err))
	}
	inSub, err := isProcessInJob(procHandle, subJob)
	if err != nil || !inSub {
		if err == nil {
			err = errors.New("process not in sub-job")
		}
		return abortStartup(true, fmt.Errorf("wslock: verify anchor %d in sub-job: %w", pid, err))
	}

	d.identity = Identity{
		PID:       pid,
		Start:     startTime,
		Boot:      boot,
		Namespace: ns,
		Domain:    id,
	}
	d.proc = procHandle

	return &windowsAnchor{
		windowsDomain:   d,
		spec:            spec,
		ecoQoSSupported: ecoQoSSupported,
		subJob:          subJob,
		wakeEvent:       wakeEvent,
	}, strings.Join(notices, "; "), nil
}

func createUnnamedAnchorSubJob(jobBreakaway bool) (windows.Handle, error) {
	subJob, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, fmt.Errorf("wslock: create anchor sub-job: %w", err)
	}
	flags := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE)
	if jobBreakaway {
		flags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = flags
	if _, err := windows.SetInformationJobObject(
		subJob,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&limits)),
		uint32(unsafe.Sizeof(limits)),
	); err != nil {
		_ = windows.CloseHandle(subJob)
		return 0, fmt.Errorf("wslock: configure anchor sub-job limits: %w", err)
	}
	return subJob, nil
}

// admissionErrorLocked checks the state again at each OS boundary. A
// successful resume is the only transition that hands cmd to Wait.
func (a *windowsAnchor) admissionErrorLocked(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a.closed || a.aborted {
		return os.ErrClosed
	}
	return nil
}

func (a *windowsAnchor) admissionError(ctx context.Context) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.admissionErrorLocked(ctx)
}

func (a *windowsAnchor) Admit(ctx context.Context, p StartGatePayload) (result error) {
	if err := ctx.Err(); err != nil {
		_ = a.Abort()
		return err
	}

	a.mu.Lock()
	if a.closed || a.aborted {
		a.mu.Unlock()
		return os.ErrClosed
	}
	if a.admitting || a.admitted {
		a.mu.Unlock()
		return errors.New("wslock: anchor admission already attempted")
	}
	a.admitting = true
	a.users++
	a.mu.Unlock()
	defer a.releaseHandles()

	var cmd *exec.Cmd
	var payload windows.Handle
	code := supervisorAbortExit
	defer func() {
		if payload != 0 {
			defer windows.CloseHandle(payload)
		}
		a.mu.Lock()
		a.admitting = false
		a.pending = nil
		if a.admitted {
			a.mu.Unlock()
			return
		}
		if err := a.admissionErrorLocked(ctx); err != nil {
			result, code = err, supervisorAbortExit
		}
		err := a.withdrawLocked(code)
		a.mu.Unlock()
		if cmd != nil && cmd.Process != nil {
			err = errors.Join(err, a.discardSuspended(ctx, cmd, payload))
		}
		// Preserve a clean ctx.Err() verbatim for remote hold cancellation.
		if err != nil {
			result = errors.Join(result, err)
		}
	}()

	for key, value := range p.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') || strings.EqualFold(key, startChannelEnv) {
			return errors.New("wslock: invalid supervisor environment")
		}
	}
	spec := a.spec
	env := mergeGateEnv(append([]string{}, spec.Env...), p.Env)
	if err := a.admissionError(ctx); err != nil {
		return err
	}
	resolved, err := resolveAnchorPath(spec.Argv[0], spec.Dir, env)
	if err != nil {
		code = 127
		if spec.Stderr != nil && a.admissionError(ctx) == nil {
			_, _ = fmt.Fprintln(spec.Stderr, err)
		}
		return err
	}

	cmd = exec.Command(resolved, spec.Argv[1:]...)
	cmd.Dir = spec.Dir
	cmd.Env = env
	if spec.Stdin != nil {
		cmd.Stdin = spec.Stdin
	}
	if spec.Stdout != nil {
		cmd.Stdout = spec.Stdout
	}
	if spec.Stderr != nil {
		cmd.Stderr = spec.Stderr
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{
		CreationFlags: windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS,
	}

	if a.beforeStart != nil {
		a.beforeStart()
	}
	if err := a.admissionError(ctx); err != nil {
		return err
	}
	code = 126
	if err := cmd.Start(); err != nil {
		err = fmt.Errorf("wslock: start suspended payload: %w", err)
		if spec.Stderr != nil && a.admissionError(ctx) == nil {
			_, _ = fmt.Fprintln(spec.Stderr, err)
		}
		return &PayloadStartError{Err: err}
	}

	a.mu.Lock()
	a.pending = cmd.Process
	a.mu.Unlock()
	pid := uint32(cmd.Process.Pid)
	if a.beforeOpen != nil {
		a.beforeOpen(pid)
	}
	if err := a.admissionError(ctx); err != nil {
		return err
	}
	const procAccess = windows.PROCESS_SET_QUOTA |
		windows.PROCESS_SET_INFORMATION |
		windows.PROCESS_TERMINATE |
		windows.PROCESS_QUERY_LIMITED_INFORMATION |
		windows.SYNCHRONIZE |
		windows.PROCESS_SUSPEND_RESUME
	payload, err = windows.OpenProcess(procAccess, false, pid)
	if err != nil {
		return fmt.Errorf("wslock: open suspended payload %d: %w", pid, err)
	}

	if a.beforeAssign != nil {
		a.beforeAssign(pid)
	}
	if err := a.admissionError(ctx); err != nil {
		return err
	}
	if err := windows.AssignProcessToJobObject(a.subJob, payload); err != nil {
		return fmt.Errorf("wslock: assign payload %d to sub-job: %w", pid, err)
	}
	a.mu.Lock()
	a.pending = nil
	a.mu.Unlock()
	if a.afterAssign != nil {
		a.afterAssign(pid)
	}
	if err := a.admissionError(ctx); err != nil {
		return err
	}
	if a.ecoQoSSupported {
		if ecoErr := disableEcoQoS(payload); ecoErr != nil {
			a.recordEcoQoSNotice(fmt.Sprintf("wslock: payload EcoQoS opt-out failed (%v); continuing fail-open", ecoErr))
		}
	}

	// os/exec closes the initial thread handle. Use the existing process
	// resume primitive directly so the commit is one syscall, with no
	// thread enumeration or partial resume between the check and handoff.
	if err := procNtResumeProcess.Find(); err != nil {
		return fmt.Errorf("wslock: resolve NtResumeProcess: %w", err)
	}
	if a.beforeResume != nil {
		a.beforeResume(pid)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// A peer can fence the named job without taking our mutex.
	if a.Probe() != Alive {
		return errors.New("wslock: anchor no longer alive")
	}
	if err := a.admissionErrorLocked(ctx); err != nil {
		return err
	}
	status, _, _ := procNtResumeProcess.Call(uintptr(payload))
	if st := windows.NTStatus(status); st != 0 {
		return fmt.Errorf("wslock: resume suspended payload %d: %w", pid, st.Errno())
	}
	if a.afterResume != nil {
		a.afterResume(pid)
	}
	a.payloadCmd = cmd
	a.admitted = true
	a.admitting = false
	_ = windows.SetEvent(a.wakeEvent)
	return nil
}

// discardSuspended is the sole owner of a failed launch. The job may
// have been terminated before assignment, or assignment may have failed.
// Kill the process independently, keeping cmd.Process alive to pin its PID.
func (a *windowsAnchor) discardSuspended(ctx context.Context, cmd *exec.Cmd, payload windows.Handle) error {
	// No copy goroutines, pipes or command context exist. Release the
	// Windows process handle directly: even Process.Wait waits indefinitely.
	defer func() {
		_ = cmd.Process.Release()
		cmd.Process = nil
	}()
	if payload == 0 {
		// OpenProcess failed or cancellation won before it. Request only
		// cleanup rights and fall back to the original launch handle.
		var err error
		payload, err = windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
		if err != nil {
			return cmd.Process.Kill()
		}
		defer windows.CloseHandle(payload)
	}
	// Terminating an already dead process can return access denied. A
	// signaled handle below proves cleanup even in that case.
	killErr := windows.TerminateProcess(payload, 1)
	budget := anchorCleanupLimit
	if deadline, ok := ctx.Deadline(); ok {
		budget = max(0, min(budget, time.Until(deadline)))
	}
	// A cancelled caller gets only a short rundown grace period. The
	// controller separately fences and proves the domain empty.
	if ctx.Err() != nil {
		budget = min(budget, 100*time.Millisecond)
	}
	wait := windows.WaitForSingleObject
	if a.cleanupWait != nil {
		wait = a.cleanupWait
	}
	state, err := wait(payload, uint32(budget/time.Millisecond))
	if err == nil && state == windows.WAIT_OBJECT_0 {
		return nil
	}
	if err == nil {
		err = context.DeadlineExceeded
	}
	return fmt.Errorf("wslock: suspended payload cleanup: %w", errors.Join(err, killErr))
}

// PayloadPID returns the admitted payload process PID once Admit has resumed
// and recorded payloadCmd, or 0 when payloadCmd (or its Process) is nil.
// Unlike POSIX, this never returns the suspended anchor stub's Identity().PID.
func (a *windowsAnchor) PayloadPID() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.payloadCmd == nil || a.payloadCmd.Process == nil {
		return 0
	}
	return a.payloadCmd.Process.Pid
}

// withdrawLocked settles exactly once. A Start already in progress can
// still produce a suspended process. Admit owns its final cleanup.
func (a *windowsAnchor) withdrawLocked(code int) error {
	if a.admitted || a.aborted {
		return nil
	}
	a.aborted = true
	a.anchorExitCode = code
	if a.pending != nil {
		_ = a.pending.Kill()
		a.pending = nil
	}
	err := windows.TerminateJobObject(a.job, uint32(code))
	if err != nil {
		if empty, emptyErr := a.Empty(); emptyErr == nil && empty {
			err = nil
		}
	}
	_ = windows.SetEvent(a.wakeEvent)
	return classifyAccessDenied(err)
}

func (a *windowsAnchor) Abort() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.withdrawLocked(supervisorAbortExit)
}

// Fence can be called directly by a force stop, even with an already
// cancelled context. Exclude a later resume before proving the job empty.
func (a *windowsAnchor) Fence(ctx context.Context) error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return os.ErrClosed
	}
	a.users++
	_ = a.withdrawLocked(supervisorAbortExit)
	a.mu.Unlock()
	defer a.releaseHandles()
	if a.beforeFence != nil {
		a.beforeFence()
	}
	return a.windowsDomain.Fence(ctx)
}

func (a *windowsAnchor) Wait() error {
	a.mu.Lock()
	if a.closed || a.admitted {
		cmd, code := a.payloadCmd, a.anchorExitCode
		a.mu.Unlock()
		if cmd != nil {
			return cmd.Wait()
		}
		return &AnchorExitError{Code: code}
	}
	a.users++
	proc, ev := a.proc, a.wakeEvent
	a.mu.Unlock()

	if a.beforeWait != nil {
		a.beforeWait()
	}
	// Queue wait is intentionally unbounded. A peer fence signals proc
	// without access to the private event. All local outcomes set ev.
	state, err := windows.WaitForMultipleObjects([]windows.Handle{proc, ev}, false, windows.INFINITE)
	if err != nil {
		a.releaseHandles()
		return err
	}
	a.mu.Lock()
	cmd := a.payloadCmd
	a.mu.Unlock()
	if cmd != nil {
		// Drop the reference before waiting for the payload: closing the
		// kill-on-close sub-job may be what makes this wait complete.
		a.releaseHandles()
		return cmd.Wait()
	}
	defer a.releaseHandles()
	if state != windows.WAIT_OBJECT_0 {
		state, err = windows.WaitForSingleObject(proc, uint32(anchorCleanupLimit/time.Millisecond))
		if err != nil {
			return err
		}
		if state != windows.WAIT_OBJECT_0 {
			return fmt.Errorf("wslock: anchor termination: %w", context.DeadlineExceeded)
		}
	}
	var code uint32
	if err := windows.GetExitCodeProcess(proc, &code); err != nil {
		return err
	}
	return &AnchorExitError{Code: int(code)}
}

func (a *windowsAnchor) releaseHandles() {
	a.mu.Lock()
	a.users--
	last := a.closed && a.users == 0
	a.mu.Unlock()
	if last {
		_ = a.closeHandles()
	}
}

func (a *windowsAnchor) Close() error {
	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return nil
	}
	a.closed = true
	err := a.withdrawLocked(supervisorAbortExit)
	inUse := a.users != 0
	if inUse && a.admitted {
		// Kill now even if a concurrent Wait or Fence still needs a handle.
		_ = windows.TerminateJobObject(a.subJob, 1)
	}
	a.mu.Unlock()
	if inUse {
		return err
	}
	return errors.Join(err, a.closeHandles())
}

// No new users can enter after closed is set. Exactly one of Close and
// the last release owns the job handles, stub process and wake event.
func (a *windowsAnchor) closeHandles() error {
	a.mu.Lock()
	sub, ev := a.subJob, a.wakeEvent
	a.subJob, a.wakeEvent = 0, 0
	a.mu.Unlock()
	return errors.Join(
		windows.CloseHandle(sub),
		windows.CloseHandle(ev),
		a.windowsDomain.Close(),
	)
}
