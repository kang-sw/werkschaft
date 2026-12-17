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
	"unsafe"

	"golang.org/x/sys/windows"
)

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

	mu             sync.Mutex
	admitted       bool
	aborted        bool
	closed         bool
	payloadCmd     *exec.Cmd
	anchorExitCode int
	settled        chan struct{}
	settledOnce    sync.Once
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
		_, _ = windows.WaitForSingleObject(procHandle, windows.INFINITE)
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
		settled:         make(chan struct{}),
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

func (a *windowsAnchor) settle() {
	a.settledOnce.Do(func() {
		close(a.settled)
		a.mu.Lock()
		ev := a.wakeEvent
		a.mu.Unlock()
		if ev != 0 {
			_ = windows.SetEvent(ev)
		}
	})
}

func (a *windowsAnchor) Admit(ctx context.Context, p StartGatePayload) error {
	if err := ctx.Err(); err != nil {
		_ = a.Abort()
		return err
	}
	for key, value := range p.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, '\x00') || strings.EqualFold(key, startChannelEnv) {
			return errors.New("wslock: invalid supervisor environment")
		}
	}

	a.mu.Lock()
	if a.closed {
		a.mu.Unlock()
		return os.ErrClosed
	}
	if a.aborted {
		a.mu.Unlock()
		return errors.New("wslock: anchor already aborted")
	}
	if a.admitted {
		a.mu.Unlock()
		return errors.New("wslock: anchor already admitted")
	}
	a.admitted = true
	spec := a.spec
	subJob := a.subJob
	namedJob := a.job
	ecoQoSSupported := a.ecoQoSSupported
	a.mu.Unlock()

	env := mergeGateEnv(append([]string{}, spec.Env...), p.Env)

	resolved, err := resolveAnchorPath(spec.Argv[0], spec.Dir, env)
	if err != nil {
		if spec.Stderr != nil {
			_, _ = fmt.Fprintln(spec.Stderr, err)
		}
		if namedJob != 0 {
			_ = windows.TerminateJobObject(namedJob, 127)
		}
		a.mu.Lock()
		a.anchorExitCode = 127
		a.mu.Unlock()
		a.settle()
		return err
	}

	cmd := exec.Command(resolved, spec.Argv[1:]...)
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

	if err := cmd.Start(); err != nil {
		if namedJob != 0 {
			_ = windows.TerminateJobObject(namedJob, 126)
		}
		a.mu.Lock()
		a.anchorExitCode = 126
		a.mu.Unlock()
		a.settle()
		err = fmt.Errorf("wslock: start suspended payload: %w", err)
		if spec.Stderr != nil {
			fmt.Fprintln(spec.Stderr, err)
		}
		return &PayloadStartError{Err: err}
	}

	pid := uint32(cmd.Process.Pid)
	const procAccess = windows.PROCESS_SET_QUOTA |
		windows.PROCESS_SET_INFORMATION |
		windows.PROCESS_TERMINATE |
		windows.PROCESS_QUERY_LIMITED_INFORMATION |
		windows.SYNCHRONIZE |
		windows.PROCESS_SUSPEND_RESUME
	payloadHandle, err := windows.OpenProcess(procAccess, false, pid)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if namedJob != 0 {
			_ = windows.TerminateJobObject(namedJob, 126)
		}
		a.mu.Lock()
		a.anchorExitCode = 126
		a.mu.Unlock()
		a.settle()
		return fmt.Errorf("wslock: open suspended payload %d: %w", pid, err)
	}
	defer windows.CloseHandle(payloadHandle)

	if err := windows.AssignProcessToJobObject(subJob, payloadHandle); err != nil {
		_ = windows.TerminateProcess(payloadHandle, 1)
		_, _ = windows.WaitForSingleObject(payloadHandle, windows.INFINITE)
		_ = cmd.Wait()
		if namedJob != 0 {
			_ = windows.TerminateJobObject(namedJob, 126)
		}
		a.mu.Lock()
		a.anchorExitCode = 126
		a.mu.Unlock()
		a.settle()
		return fmt.Errorf("wslock: assign payload %d to sub-job: %w", pid, err)
	}

	if ecoQoSSupported {
		if ecoErr := disableEcoQoS(payloadHandle); ecoErr != nil {
			a.recordEcoQoSNotice(fmt.Sprintf("wslock: payload EcoQoS opt-out failed (%v); continuing fail-open", ecoErr))
		}
	}

	if err := resumeSuspendedProcess(pid, payloadHandle); err != nil {
		if namedJob != 0 {
			_ = windows.TerminateJobObject(namedJob, 126)
		}
		_, _ = windows.WaitForSingleObject(payloadHandle, windows.INFINITE)
		_ = cmd.Wait()
		a.mu.Lock()
		a.anchorExitCode = 126
		a.mu.Unlock()
		a.settle()
		return err
	}

	a.mu.Lock()
	a.payloadCmd = cmd
	a.mu.Unlock()
	a.settle()
	return nil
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

func (a *windowsAnchor) Abort() error {
	a.mu.Lock()
	if a.admitted || a.closed || a.aborted {
		a.mu.Unlock()
		return nil
	}
	a.aborted = true
	a.anchorExitCode = supervisorAbortExit
	a.mu.Unlock()

	a.windowsDomain.mu.Lock()
	job := a.windowsDomain.job
	a.windowsDomain.mu.Unlock()

	var err error
	if job != 0 {
		err = windows.TerminateJobObject(job, supervisorAbortExit)
		if err != nil {
			empty, emptyErr := a.Empty()
			if emptyErr == nil && empty {
				err = nil
			}
		}
	}
	a.settle()
	return classifyAccessDenied(err)
}

func (a *windowsAnchor) Wait() error {
	select {
	case <-a.settled:
	default:
		a.windowsDomain.mu.Lock()
		proc := a.windowsDomain.proc
		a.windowsDomain.mu.Unlock()
		a.mu.Lock()
		ev := a.wakeEvent
		a.mu.Unlock()

		if proc != 0 && ev != 0 {
			handles := [2]windows.Handle{proc, ev}
			state, err := windows.WaitForMultipleObjects(handles[:], false, windows.INFINITE)
			if err != nil {
				return err
			}
			if state == windows.WAIT_OBJECT_0 {
				a.mu.Lock()
				admitted := a.admitted
				a.mu.Unlock()
				if !admitted {
					var code uint32
					if getErr := windows.GetExitCodeProcess(proc, &code); getErr != nil {
						return getErr
					}
					return &AnchorExitError{Code: int(code)}
				}
			}
		}
		<-a.settled
	}

	a.mu.Lock()
	cmd := a.payloadCmd
	fallbackCode := a.anchorExitCode
	a.mu.Unlock()

	if cmd != nil {
		return cmd.Wait()
	}

	a.windowsDomain.mu.Lock()
	proc := a.windowsDomain.proc
	a.windowsDomain.mu.Unlock()
	if proc != 0 {
		_, _ = windows.WaitForSingleObject(proc, windows.INFINITE)
		var code uint32
		if err := windows.GetExitCodeProcess(proc, &code); err == nil {
			return &AnchorExitError{Code: int(code)}
		}
	}
	return &AnchorExitError{Code: fallbackCode}
}

func (a *windowsAnchor) Close() error {
	a.mu.Lock()
	alreadyClosed := a.closed
	a.closed = true
	subJob := a.subJob
	a.subJob = 0
	wakeEvent := a.wakeEvent
	a.wakeEvent = 0
	a.mu.Unlock()

	var firstErr error
	if subJob != 0 {
		if err := windows.CloseHandle(subJob); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if !alreadyClosed {
		if wakeEvent != 0 {
			_ = windows.SetEvent(wakeEvent)
		}
		a.settle()
	}
	if wakeEvent != 0 {
		if err := windows.CloseHandle(wakeEvent); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if err := a.windowsDomain.Close(); err != nil && firstErr == nil {
		firstErr = err
	}
	return firstErr
}
