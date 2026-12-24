//go:build windows

package wslock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// jobObjectName returns the strict R3 Global named Job Object path for id.
func jobObjectName(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `\/`+"\x00") {
		return "", fmt.Errorf("%w: invalid domain id %q", ErrProtocol, id)
	}
	return `Global\wslock-` + id, nil
}

// userOnlyJobDescriptor builds a protected DACL granting GENERIC_ALL strictly
// to the current user's SID (mapped by Windows to JOB_OBJECT_ALL_ACCESS).
func userOnlyJobDescriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("wslock: query current user SID: %w", err)
	}
	sddl := "D:P(A;;GA;;;" + user.User.Sid.String() + ")"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("wslock: build job security descriptor: %w", err)
	}
	return sd, nil
}

// createNamedJob creates a fresh Global\wslock-<id> Job Object with default
// options (user-SID DACL, KILL_ON_JOB_CLOSE, BELOW_NORMAL QoS, NO breakaway).
func createNamedJob(id string) (windows.Handle, error) {
	job, _, err := createNamedJobWithOptions(id, StartDomainOptions{})
	return job, err
}

// createNamedJobWithOptions creates a fresh Global\wslock-<id> Job Object with
// user-SID DACL, KILL_ON_JOB_CLOSE, paired BELOW_NORMAL + hybrid P-core limits
// (with fail-open fallback), and opt-in BREAKAWAY_OK when requested. Fails
// closed if the job already exists or if Global\ creation is denied.
func createNamedJobWithOptions(id string, opts StartDomainOptions) (windows.Handle, []string, error) {
	jobName, err := jobObjectName(id)
	if err != nil {
		return 0, nil, err
	}
	namePtr, err := windows.UTF16PtrFromString(jobName)
	if err != nil {
		return 0, nil, err
	}
	sd, err := userOnlyJobDescriptor()
	if err != nil {
		return 0, nil, err
	}
	sa := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
		InheritHandle:      0,
	}

	// Call CreateJobObjectW directly: x/sys/windows.CreateJobObject discards
	// ERROR_ALREADY_EXISTS when a non-zero handle is returned.
	r0, _, e1 := procCreateJobObjectW.Call(
		uintptr(unsafe.Pointer(&sa)),
		uintptr(unsafe.Pointer(namePtr)),
	)
	runtime.KeepAlive(sd)
	runtime.KeepAlive(namePtr)

	job := windows.Handle(r0)
	if job == 0 {
		return 0, nil, fmt.Errorf("wslock: create job object %s: %w", jobName, e1)
	}
	if errors.Is(e1, windows.ERROR_ALREADY_EXISTS) {
		_ = windows.CloseHandle(job)
		return 0, nil, fmt.Errorf("wslock: job object %s already exists: %w", jobName, windows.ERROR_ALREADY_EXISTS)
	}

	notices, err := applyJobLimits(opts, DetectPCoreMask, func(limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
		_, setErr := windows.SetInformationJobObject(
			job,
			windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&limits)),
			uint32(unsafe.Sizeof(limits)),
		)
		return setErr
	})
	if err != nil {
		_ = windows.CloseHandle(job)
		return 0, notices, fmt.Errorf("wslock: configure job object %s limits: %w", jobName, err)
	}
	return job, notices, nil
}

func openNamedJob(id string) (windows.Handle, error) {
	jobName, err := jobObjectName(id)
	if err != nil {
		return 0, err
	}
	namePtr, err := windows.UTF16PtrFromString(jobName)
	if err != nil {
		return 0, err
	}
	const access = jobObjectQuery | jobObjectTerminate | windows.SYNCHRONIZE
	r0, _, e1 := procOpenJobObjectW.Call(
		uintptr(access),
		0, // do not inherit
		uintptr(unsafe.Pointer(namePtr)),
	)
	runtime.KeepAlive(namePtr)
	job := windows.Handle(r0)
	if job == 0 {
		return 0, e1
	}
	return job, nil
}

func processCreationTime(h windows.Handle) (uint64, error) {
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0, err
	}
	return uint64(creation.HighDateTime)<<32 | uint64(creation.LowDateTime), nil
}

func jobActiveProcesses(job windows.Handle) (uint32, error) {
	var accounting struct {
		User, Kernel, PeriodUser, PeriodKernel int64
		PageFaults, Total, Active, Terminated  uint32
	}
	err := windows.QueryInformationJobObject(
		job,
		windows.JobObjectBasicAccountingInformation,
		uintptr(unsafe.Pointer(&accounting)),
		uint32(unsafe.Sizeof(accounting)),
		nil,
	)
	return accounting.Active, err
}

// resumeSuspendedProcess resumes the suspended supervisor after job assignment.
// Primary path uses documented Toolhelp32 + OpenThread + ResumeThread; because
// the caller holds procHandle on the still-suspended process, PID cannot recycle.
// NtResumeProcess serves as fallback if thread enumeration finds nothing.
func resumeSuspendedProcess(pid uint32, procHandle windows.Handle) error {
	if resumed, err := resumeThreadsByToolhelp(pid); err == nil && resumed > 0 {
		return nil
	}
	if err := procNtResumeProcess.Find(); err != nil {
		return fmt.Errorf("wslock: resume supervisor %d: %w", pid, err)
	}
	r0, _, _ := procNtResumeProcess.Call(uintptr(procHandle))
	status := windows.NTStatus(r0)
	if status != 0 {
		return fmt.Errorf("wslock: NtResumeProcess(%d): %w", pid, status.Errno())
	}
	return nil
}

func resumeThreadsByToolhelp(pid uint32) (int, error) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPTHREAD, 0)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(snap)

	var te windows.ThreadEntry32
	te.Size = uint32(unsafe.Sizeof(te))
	if err := windows.Thread32First(snap, &te); err != nil {
		return 0, err
	}
	resumed := 0
	for {
		if te.OwnerProcessID == pid {
			th, openErr := windows.OpenThread(windows.THREAD_SUSPEND_RESUME, false, te.ThreadID)
			if openErr != nil {
				return resumed, openErr
			}
			_, resumeErr := windows.ResumeThread(th)
			_ = windows.CloseHandle(th)
			if resumeErr != nil {
				return resumed, resumeErr
			}
			resumed++
		}
		te.Size = uint32(unsafe.Sizeof(te))
		if err := windows.Thread32Next(snap, &te); err != nil {
			if errors.Is(err, windows.ERROR_NO_MORE_FILES) {
				break
			}
			return resumed, err
		}
	}
	return resumed, nil
}

// windowsDomain manages a named Windows Job Object containing a separately
// launched supervisor and all its descendants. The controller remains outside
// the job so it can publish done after proving ActiveProcesses == 0.
type windowsDomain struct {
	identity Identity

	// notices is an immutable buffered channel created before starting the
	// IOCP watcher on owned domains (nil on peer domains opened via openDomain).
	notices chan string

	mu               sync.Mutex
	job              windows.Handle
	proc             windows.Handle
	watcher          *jobEcoQoSWatcher
	ecoQoSNotice     string
	elasticQoSNotice string
	jobGone          bool
	jobErr           error
	procDead         bool
	procUnknown      bool
	closed           bool
	emptyProven      bool
}

// Notices returns the domain's asynchronous notice channel (nil for peer
// domains opened via OpenDomain).
func (d *windowsDomain) Notices() <-chan string {
	return d.notices
}

func (d *windowsDomain) recordEcoQoSNotice(msg string) {
	if msg == "" {
		return
	}
	d.mu.Lock()
	if d.ecoQoSNotice != "" {
		d.mu.Unlock()
		return
	}
	d.ecoQoSNotice = msg
	notices := d.notices
	d.mu.Unlock()
	if notices != nil {
		select {
		case notices <- msg:
		default:
		}
	}
}

// Kept separate from EcoQoS deduplication so either control can report a failure.
func (d *windowsDomain) recordElasticQoSNotice(msg string) {
	if msg == "" {
		return
	}
	d.mu.Lock()
	if d.elasticQoSNotice != "" {
		d.mu.Unlock()
		return
	}
	d.elasticQoSNotice = msg
	notices := d.notices
	d.mu.Unlock()
	if notices != nil {
		select {
		case notices <- msg:
		default:
		}
	}
}

func (d *windowsDomain) stopWatcher() error {
	d.mu.Lock()
	w := d.watcher
	d.watcher = nil
	d.mu.Unlock()
	return w.stop()
}

// startDomain creates the named Global Job Object with default options.
func startDomain(cmd *exec.Cmd, id string) (Domain, error) {
	d, _, err := startDomainWithOptions(cmd, id, StartDomainOptions{})
	return d, err
}

// startDomainWithOptions creates the named Global Job Object, attaches IOCP
// descendant EcoQoS opt-out, launches cmd suspended at BELOW_NORMAL priority so
// no child code executes before containment, assigns the supervisor to the job,
// opts the supervisor out of EcoQoS, captures its exact FILETIME creation
// stamp, and then resumes it.
func startDomainWithOptions(cmd *exec.Cmd, id string, opts StartDomainOptions) (Domain, string, error) {
	if cmd == nil {
		return nil, "", errors.New("wslock: nil supervisor command")
	}
	if cmd.Process != nil {
		return nil, "", errors.New("wslock: supervisor command already started")
	}
	boot, ns, err := bootIdentity()
	if err != nil {
		return nil, "", err
	}
	job, notices, err := createNamedJobWithOptions(id, opts)
	if err != nil {
		return nil, strings.Join(notices, "; "), err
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

	var sysAttr syscall.SysProcAttr
	if cmd.SysProcAttr != nil {
		sysAttr = *cmd.SysProcAttr
	}
	// Always keep the supervisor itself inside the Job Object even when
	// opt-in job_breakaway permits child helpers to break away.
	sysAttr.CreationFlags &^= windows.CREATE_BREAKAWAY_FROM_JOB
	sysAttr.CreationFlags |= windows.CREATE_SUSPENDED | windows.CREATE_NO_WINDOW | windows.BELOW_NORMAL_PRIORITY_CLASS
	sysAttr.HideWindow = true
	cmd.SysProcAttr = &sysAttr

	if err := cmd.Start(); err != nil {
		_ = d.stopWatcher()
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: start suspended supervisor: %w", err)
	}
	pid := cmd.Process.Pid

	const procAccess = windows.PROCESS_SET_QUOTA |
		windows.PROCESS_SET_INFORMATION |
		windows.PROCESS_TERMINATE |
		windows.PROCESS_QUERY_LIMITED_INFORMATION |
		windows.SYNCHRONIZE |
		windows.PROCESS_SUSPEND_RESUME
	procHandle, err := windows.OpenProcess(procAccess, false, uint32(pid))
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		_ = d.stopWatcher()
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), fmt.Errorf("wslock: open suspended supervisor %d: %w", pid, err)
	}

	abort := func(assigned bool, cause error) (Domain, string, error) {
		if assigned {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = windows.TerminateProcess(procHandle, 1)
		}
		_, _ = windows.WaitForSingleObject(procHandle, windows.INFINITE)
		_ = cmd.Wait()
		_ = d.stopWatcher()
		_ = windows.CloseHandle(procHandle)
		_ = windows.CloseHandle(job)
		return nil, strings.Join(notices, "; "), cause
	}

	startTime, err := processCreationTime(procHandle)
	if err != nil || startTime == 0 {
		if err == nil {
			err = errors.New("zero process creation FILETIME")
		}
		return abort(false, fmt.Errorf("wslock: read supervisor %d creation time: %w", pid, err))
	}

	if err := windows.AssignProcessToJobObject(job, procHandle); err != nil {
		return abort(false, fmt.Errorf("wslock: assign supervisor %d to job: %w", pid, err))
	}

	if ecoQoSSupported {
		if ecoErr := disableEcoQoS(procHandle); ecoErr != nil {
			notices = append(notices, fmt.Sprintf("wslock: supervisor EcoQoS opt-out failed (%v); continuing fail-open", ecoErr))
		}
	}

	if err := resumeSuspendedProcess(uint32(pid), procHandle); err != nil {
		return abort(true, err)
	}

	d.identity = Identity{
		PID:       pid,
		Start:     startTime,
		Boot:      boot,
		Namespace: ns,
		Domain:    id,
	}
	d.proc = procHandle
	return d, strings.Join(notices, "; "), nil
}

// openDomain attaches to an existing peer's named Global Job Object and opens a
// SYNCHRONIZE handle to its supervisor verified by exact raw FILETIME match.
func openDomain(identity Identity) (Domain, error) {
	if identity.PID <= 0 || identity.Start == 0 || identity.Domain == "" {
		return nil, fmt.Errorf("%w: incomplete Windows identity", ErrProtocol)
	}
	if _, err := jobObjectName(identity.Domain); err != nil {
		return nil, err
	}

	d := &windowsDomain{identity: identity}

	job, err := openNamedJob(identity.Domain)
	switch {
	case err == nil:
		d.job = job
	case errors.Is(err, windows.ERROR_FILE_NOT_FOUND):
		d.jobGone = true
	default:
		d.jobErr = err
	}

	proc, err := windows.OpenProcess(
		windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.SYNCHRONIZE,
		false,
		uint32(identity.PID),
	)
	switch {
	case err == nil:
		actualStart, timeErr := processCreationTime(proc)
		if timeErr != nil {
			_ = windows.CloseHandle(proc)
			d.procUnknown = true
		} else if actualStart != identity.Start {
			// PID recycled by an unrelated process; original supervisor is dead.
			_ = windows.CloseHandle(proc)
			d.procDead = true
		} else {
			d.proc = proc
		}
	case errors.Is(err, windows.ERROR_INVALID_PARAMETER):
		d.procDead = true
	default:
		d.procUnknown = true
	}

	return d, nil
}

func (d *windowsDomain) Identity() Identity {
	return d.identity
}

func (d *windowsDomain) Probe() Liveness {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.probeLocked()
}

func (d *windowsDomain) probeLocked() Liveness {
	if d.procDead {
		return Dead
	}
	if d.closed || d.procUnknown || d.proc == 0 {
		return Unknown
	}
	state, err := windows.WaitForSingleObject(d.proc, 0)
	if err != nil {
		return Unknown
	}
	switch state {
	case uint32(windows.WAIT_TIMEOUT):
		return Alive
	case uint32(windows.WAIT_OBJECT_0):
		d.procDead = true
		return Dead
	default:
		return Unknown
	}
}

func (d *windowsDomain) Empty() (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.emptyProven {
		return true, nil
	}
	if d.closed {
		return false, os.ErrClosed
	}
	if d.job != 0 {
		active, err := jobActiveProcesses(d.job)
		if err != nil {
			return false, err
		}
		return active == 0, nil
	}
	if d.jobErr != nil {
		return false, d.jobErr
	}
	if d.jobGone && d.probeLocked() == Dead {
		d.emptyProven = true
		return true, nil
	}
	return false, ErrDomainNotEmpty
}

func (d *windowsDomain) Fence(ctx context.Context) error {
	return d.fence(ctx, windows.TerminateJobObject, d.Empty)
}

// fence keeps the kernel operations injectable so both rundown orderings can
// be exercised deterministically without changing process identity state.
func (d *windowsDomain) fence(ctx context.Context, terminate func(windows.Handle, uint32) error, emptyJob func() (bool, error)) (result error) {
	defer func() { result = classifyAccessDenied(result) }()
	if ctx == nil {
		ctx = context.Background()
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return os.ErrClosed
	}
	if d.job == 0 {
		jobErr := d.jobErr
		jobGone := d.jobGone
		live := d.probeLocked()
		// Latch emptyProven only on proven exit (mirroring Darwin/Linux proveEmpty)
		// so a late Lease.ReleaseContext after Close reuses the proof.
		if jobErr == nil && jobGone && live == Dead {
			d.emptyProven = true
		}
		d.mu.Unlock()
		if jobErr != nil {
			return jobErr
		}
		if jobGone && live == Dead {
			_ = d.stopWatcher()
			return nil
		}
		return fmt.Errorf("wslock: cannot fence domain %s without job handle: %w", d.identity.Domain, ErrDomainNotEmpty)
	}
	termErr := terminate(d.job, 1)
	d.mu.Unlock()

	if termErr != nil {
		empty, emptyErr := emptyJob()
		if emptyErr != nil || !empty {
			return fmt.Errorf("wslock: terminate job %s: %w", d.identity.Domain, termErr)
		}
	}

	// Job accounting and process signaling can settle in either order. Verify
	// both on held handles; zero accounting alone does not prove Probe is Dead.
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		empty, err := emptyJob()
		if err != nil {
			return err
		}
		d.mu.Lock()
		if d.closed {
			d.mu.Unlock()
			return os.ErrClosed
		}
		exited := true
		proven := d.procDead
		if d.proc != 0 {
			state, waitErr := windows.WaitForSingleObject(d.proc, 0)
			if waitErr != nil {
				d.mu.Unlock()
				return waitErr
			}
			exited = state == windows.WAIT_OBJECT_0
			if exited {
				proven = true
			}
		}
		// Latch emptyProven only when both empty and supervisor exit are proven
		// (mirroring Darwin/Linux proveEmpty) so a late Lease.ReleaseContext after
		// Close reuses the proof without trusting bare exited=true when proc==0.
		if empty && proven {
			d.emptyProven = true
		}
		d.mu.Unlock()
		if empty && exited {
			_ = d.stopWatcher()
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d *windowsDomain) Close() error {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return nil
	}
	d.closed = true
	proc := d.proc
	d.proc = 0
	job := d.job
	d.job = 0
	watcher := d.watcher
	d.watcher = nil
	d.mu.Unlock()

	var firstErr error
	if watcher != nil {
		if err := watcher.stop(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if proc != 0 {
		if err := windows.CloseHandle(proc); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if job != 0 {
		if err := windows.CloseHandle(job); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
