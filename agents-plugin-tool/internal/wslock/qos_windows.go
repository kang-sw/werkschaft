//go:build windows

package wslock

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	processPowerThrottlingClass     = 4   // ProcessPowerThrottling
	processPowerThrottlingVersion   = 1   // PROCESS_POWER_THROTTLING_CURRENT_VERSION
	processPowerThrottlingExecSpeed = 0x1 // PROCESS_POWER_THROTTLING_EXECUTION_SPEED

	jobObjectMsgNewProcess = 6
	iocpJobKey             = uintptr(1)
	iocpStopKey            = uintptr(2)

	jobBreakawayNotice = "wslock: job_breakaway enabled for this run; broken-away child helpers are outside JobObject Empty() accounting"
)

var (
	procGetSystemCpuSetInformation = modKernel32.NewProc("GetSystemCpuSetInformation")
	procGetProcessAffinityMask     = modKernel32.NewProc("GetProcessAffinityMask")
	procSetProcessInformation      = modKernel32.NewProc("SetProcessInformation")
	procGetProcessInformation      = modKernel32.NewProc("GetProcessInformation")
)

type processPowerThrottlingState struct {
	Version     uint32
	ControlMask uint32
	StateMask   uint32
}

type jobObjectAssociateCompletionPort struct {
	CompletionKey  uintptr
	CompletionPort windows.Handle
}

// DetectPCoreMask queries Windows GetSystemCpuSetInformation and returns the
// processor-group-0 P-core affinity bitmask on hybrid CPUs. On homogeneous
// single-group CPUs it returns (0, false, "") so automatic affinity stays
// silent. Multi-group topologies, >=64 logical CPUs, or API errors fail open
// with a non-empty reason.
func DetectPCoreMask() (mask uintptr, hybrid bool, reason string) {
	if err := procGetSystemCpuSetInformation.Find(); err != nil {
		return 0, false, fmt.Sprintf("GetSystemCpuSetInformation unavailable: %v", err)
	}
	var needed uint32
	r0, _, e1 := procGetSystemCpuSetInformation.Call(
		0,
		0,
		uintptr(unsafe.Pointer(&needed)),
		0,
		0,
	)
	if needed == 0 {
		if r0 == 0 && e1 != nil && e1 != syscall.Errno(0) {
			return 0, false, fmt.Sprintf("GetSystemCpuSetInformation size query failed: %v", e1)
		}
		return 0, false, "GetSystemCpuSetInformation returned empty size"
	}

	var buf []byte
	var returned uint32
	for attempt := 0; attempt < 2; attempt++ {
		buf = make([]byte, needed)
		returned = 0
		r0, _, e1 = procGetSystemCpuSetInformation.Call(
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(len(buf)),
			uintptr(unsafe.Pointer(&returned)),
			0,
			0,
		)
		runtime.KeepAlive(buf)
		if r0 != 0 {
			break
		}
		if errors.Is(e1, windows.ERROR_INSUFFICIENT_BUFFER) && returned > needed {
			needed = returned
			continue
		}
		return 0, false, fmt.Sprintf("GetSystemCpuSetInformation failed: %v", e1)
	}
	if r0 == 0 {
		return 0, false, fmt.Sprintf("GetSystemCpuSetInformation failed: %v", e1)
	}
	if int(returned) > len(buf) {
		return 0, false, "GetSystemCpuSetInformation returned out-of-bounds length"
	}

	rawMask, isHybrid, parseReason := parsePCoreCpuSetBuffer(buf[:returned])
	if rawMask == 0 {
		return 0, isHybrid, parseReason
	}
	m := uintptr(rawMask)
	if uint64(m) != rawMask {
		return 0, isHybrid, "P-core affinity mask exceeds pointer width"
	}
	return m, isHybrid, ""
}

// disableEcoQoS opts proc out of Windows Efficiency Mode (EcoQoS) so
// BELOW_NORMAL threads are not demoted onto E-cores by the OS scheduler.
func disableEcoQoS(proc windows.Handle) error {
	if err := procSetProcessInformation.Find(); err != nil {
		return err
	}
	state := processPowerThrottlingState{
		Version:     processPowerThrottlingVersion,
		ControlMask: processPowerThrottlingExecSpeed,
		StateMask:   0,
	}
	r0, _, e1 := procSetProcessInformation.Call(
		uintptr(proc),
		uintptr(processPowerThrottlingClass),
		uintptr(unsafe.Pointer(&state)),
		uintptr(unsafe.Sizeof(state)),
	)
	runtime.KeepAlive(&state)
	if r0 == 0 {
		if e1 != nil && e1 != syscall.Errno(0) {
			return e1
		}
		return errors.New("SetProcessInformation(ProcessPowerThrottling) failed")
	}
	return nil
}

func queryEcoQoSState(proc windows.Handle) (processPowerThrottlingState, error) {
	if err := procGetProcessInformation.Find(); err != nil {
		return processPowerThrottlingState{}, err
	}
	state := processPowerThrottlingState{Version: processPowerThrottlingVersion}
	r0, _, e1 := procGetProcessInformation.Call(
		uintptr(proc),
		uintptr(processPowerThrottlingClass),
		uintptr(unsafe.Pointer(&state)),
		uintptr(unsafe.Sizeof(state)),
	)
	runtime.KeepAlive(&state)
	if r0 == 0 {
		if e1 != nil && e1 != syscall.Errno(0) {
			return processPowerThrottlingState{}, e1
		}
		return processPowerThrottlingState{}, errors.New("GetProcessInformation(ProcessPowerThrottling) failed")
	}
	return state, nil
}

func currentProcessAffinityMask() (uintptr, error) {
	if err := procGetProcessAffinityMask.Find(); err != nil {
		return 0, fmt.Errorf("GetProcessAffinityMask unavailable: %w", err)
	}
	var procMask, sysMask uintptr
	r0, _, e1 := procGetProcessAffinityMask.Call(
		uintptr(windows.CurrentProcess()),
		uintptr(unsafe.Pointer(&procMask)),
		uintptr(unsafe.Pointer(&sysMask)),
	)
	if r0 == 0 {
		return 0, fmt.Errorf("GetProcessAffinityMask failed: %w", e1)
	}
	if procMask == 0 {
		return 0, errors.New("multi-group process affinity mask unavailable")
	}
	return procMask, nil
}

// applyJobLimits executes the unified Windows JobObject fail-open ladder:
//  1. base + BELOW_NORMAL_PRIORITY_CLASS + CPU AFFINITY (P-core and/or max_cpu_count)
//  2. base + BELOW_NORMAL_PRIORITY_CLASS (emitting a notice if affinity fell back)
//  3. base only (KILL_ON_JOB_CLOSE plus opt-in BREAKAWAY_OK; emitting a notice)
//
// KILL_ON_JOB_CLOSE is never dropped, and SILENT_BREAKAWAY_OK is never set.
func applyJobLimits(
	opts StartDomainOptions,
	detectMask func() (uintptr, bool, string),
	setInfo func(windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error,
) ([]string, error) {
	return applyJobLimitsWithBaseMask(opts, detectMask, currentProcessAffinityMask, setInfo)
}

func applyJobLimitsWithBaseMask(
	opts StartDomainOptions,
	detectMask func() (uintptr, bool, string),
	baseMaskFn func() (uintptr, error),
	setInfo func(windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error,
) ([]string, error) {
	var notices []string

	// R3: KILL_ON_JOB_CLOSE is mandatory; BREAKAWAY_OK is opt-in only;
	// SILENT_BREAKAWAY_OK is never set.
	baseFlags := uint32(windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE)
	if opts.JobBreakaway {
		baseFlags |= windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
		notices = append(notices, jobBreakawayNotice)
	}

	mode := opts.CPUAffinity
	if mode == "" {
		mode = CPUAffinityAuto
	}
	switch mode {
	case CPUAffinityAuto, CPUAffinityPCores, CPUAffinityAll:
	default:
		notices = append(notices, fmt.Sprintf("wslock: invalid cpu_affinity %q; falling back to %q", mode, CPUAffinityAuto))
		mode = CPUAffinityAuto
	}

	maxCPUs := opts.MaxCPUCount
	var affinityMask uintptr
	if mode != CPUAffinityAll {
		mask, _, reason := detectMask()
		if mask != 0 {
			affinityMask = mask
		} else if reason != "" {
			if maxCPUs > 0 {
				notices = append(notices, fmt.Sprintf("wslock: P-core affinity unavailable (%s); falling back to process affinity for max_cpu_count=%d", reason, maxCPUs))
			} else {
				notices = append(notices, fmt.Sprintf("wslock: P-core affinity unavailable (%s); continuing without CPU affinity limit", reason))
			}
		} else if mode == CPUAffinityPCores {
			if maxCPUs > 0 {
				notices = append(notices, fmt.Sprintf("wslock: cpu_affinity=p_cores requested on homogeneous CPU; falling back to process affinity for max_cpu_count=%d", maxCPUs))
			} else {
				notices = append(notices, "wslock: cpu_affinity=p_cores requested on homogeneous CPU; continuing without CPU affinity limit")
			}
		}
	}

	if maxCPUs > 0 {
		if affinityMask == 0 {
			if baseMaskFn == nil {
				baseMaskFn = currentProcessAffinityMask
			}
			baseMask, baseErr := baseMaskFn()
			if baseErr == nil && baseMask != 0 {
				affinityMask = baseMask
			} else {
				reason := "zero process affinity mask"
				if baseErr != nil {
					reason = baseErr.Error()
				}
				notices = append(notices, fmt.Sprintf("wslock: max_cpu_count=%d affinity unavailable (%s); continuing without CPU affinity limit", maxCPUs, reason))
			}
		}
		if affinityMask != 0 {
			affinityMask = uintptr(capAffinityMask(uint64(affinityMask), maxCPUs))
		}
	}

	if affinityMask != 0 {
		var withAff windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
		withAff.BasicLimitInformation.LimitFlags = baseFlags |
			windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS |
			windows.JOB_OBJECT_LIMIT_AFFINITY
		withAff.BasicLimitInformation.PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS
		withAff.BasicLimitInformation.Affinity = affinityMask
		if err := setInfo(withAff); err == nil {
			return notices, nil
		} else if maxCPUs > 0 {
			notices = append(notices, fmt.Sprintf("wslock: job CPU affinity limit failed (%v); retrying without affinity", err))
		} else {
			notices = append(notices, fmt.Sprintf("wslock: job P-core affinity limit failed (%v); retrying without affinity", err))
		}
	}

	var withPrio windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	withPrio.BasicLimitInformation.LimitFlags = baseFlags | windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
	withPrio.BasicLimitInformation.PriorityClass = windows.BELOW_NORMAL_PRIORITY_CLASS
	if err := setInfo(withPrio); err == nil {
		return notices, nil
	} else {
		notices = append(notices, fmt.Sprintf("wslock: job BELOW_NORMAL priority limit failed (%v); retrying with base limits only", err))
	}

	var baseOnly windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	baseOnly.BasicLimitInformation.LimitFlags = baseFlags
	if err := setInfo(baseOnly); err != nil {
		return notices, err
	}
	return notices, nil
}

// jobEcoQoSWatcher listens on a JobObject I/O Completion Port for
// JOB_OBJECT_MSG_NEW_PROCESS notifications and opts each spawned descendant out
// of Windows EcoQoS (ProcessPowerThrottling is not inherited across CreateProcess).
type jobEcoQoSWatcher struct {
	port       windows.Handle
	done       chan struct{}
	stopOnce   sync.Once
	disableFn  func(windows.Handle) error
	noticeOnce sync.Once
	onNotice   func(string)
}

func startJobEcoQoSWatcher(job windows.Handle, onNotice func(string)) (*jobEcoQoSWatcher, error) {
	return startJobEcoQoSWatcherWith(job, onNotice, disableEcoQoS)
}

func startJobEcoQoSWatcherWith(job windows.Handle, onNotice func(string), disableFn func(windows.Handle) error) (*jobEcoQoSWatcher, error) {
	if disableFn == nil {
		disableFn = disableEcoQoS
	}
	port, err := windows.CreateIoCompletionPort(windows.InvalidHandle, 0, 0, 1)
	if err != nil {
		return nil, fmt.Errorf("CreateIoCompletionPort: %w", err)
	}
	assoc := jobObjectAssociateCompletionPort{
		CompletionKey:  iocpJobKey,
		CompletionPort: port,
	}
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectAssociateCompletionPortInformation,
		uintptr(unsafe.Pointer(&assoc)),
		uint32(unsafe.Sizeof(assoc)),
	); err != nil {
		_ = windows.CloseHandle(port)
		return nil, fmt.Errorf("JobObjectAssociateCompletionPortInformation: %w", err)
	}
	runtime.KeepAlive(&assoc)

	w := &jobEcoQoSWatcher{
		port:      port,
		done:      make(chan struct{}),
		disableFn: disableFn,
		onNotice:  onNotice,
	}
	go w.run()
	return w, nil
}

func (w *jobEcoQoSWatcher) emitOnce(msg string) {
	if w.onNotice == nil || msg == "" {
		return
	}
	w.noticeOnce.Do(func() {
		w.onNotice(msg)
	})
}

func (w *jobEcoQoSWatcher) run() {
	defer close(w.done)
	for {
		var msg uint32
		var key uintptr
		var overlapped *windows.Overlapped
		if err := windows.GetQueuedCompletionStatus(w.port, &msg, &key, &overlapped, windows.INFINITE); err != nil {
			return
		}
		if key == iocpStopKey {
			return
		}
		if key != iocpJobKey || msg != jobObjectMsgNewProcess {
			continue
		}
		pid := uint32(uintptr(unsafe.Pointer(overlapped)))
		if pid == 0 {
			continue
		}
		w.optOutDescendant(pid)
	}
}

func (w *jobEcoQoSWatcher) optOutDescendant(pid uint32) {
	proc, err := windows.OpenProcess(windows.PROCESS_SET_INFORMATION, false, pid)
	if err != nil {
		if errors.Is(err, windows.ERROR_INVALID_PARAMETER) {
			// Short-lived child exited before OpenProcess; benign.
			return
		}
		w.emitOnce(fmt.Sprintf("wslock: descendant EcoQoS OpenProcess(%d) failed (%v); continuing fail-open", pid, err))
		return
	}
	defer windows.CloseHandle(proc)
	if err := w.disableFn(proc); err != nil {
		w.emitOnce(fmt.Sprintf("wslock: descendant EcoQoS opt-out failed (%v); continuing fail-open", err))
	}
}

// stop deterministically unblocks the IOCP goroutine, waits for it to exit, and
// closes the completion port handle. Safe to call multiple times.
func (w *jobEcoQoSWatcher) stop() error {
	if w == nil {
		return nil
	}
	var closeErr error
	w.stopOnce.Do(func() {
		if err := windows.PostQueuedCompletionStatus(w.port, 0, iocpStopKey, nil); err != nil {
			closeErr = windows.CloseHandle(w.port)
			w.port = 0
			<-w.done
			return
		}
		<-w.done
		closeErr = windows.CloseHandle(w.port)
		w.port = 0
	})
	return closeErr
}

// x/sys/windows v0.30.0 defines the information class but not its payload.
// Value is the union's Weight (1..9) or CpuRate (percent * 100).
type jobObjectCPURateControlInformation struct {
	ControlFlags uint32
	Value        uint32
}

// Query before changing the class so containment, breakaway, affinity and every
// other existing limit survive. Each control is attempted independently.
func applyElasticJobQoS(
	plan elasticQoSPlan,
	query func(*windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error,
	setLimits func(windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error,
	setRate func(jobObjectCPURateControlInformation) error,
) error {
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	priorityErr := query(&limits)
	if priorityErr == nil {
		limits.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
		limits.BasicLimitInformation.PriorityClass = plan.priorityClass
		priorityErr = setLimits(limits)
	}
	if priorityErr != nil {
		priorityErr = fmt.Errorf("job priority class: %w", priorityErr)
	}
	rateErr := setRate(jobObjectCPURateControlInformation{plan.rateFlags, plan.rateValue})
	if rateErr != nil {
		rateErr = fmt.Errorf("job CPU rate: %w", rateErr)
	}
	return errors.Join(priorityErr, rateErr)
}

func (d *windowsDomain) applyElasticQoS(plan elasticQoSPlan) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	// Close may run before the holder monitor joins. Never use a stale handle:
	// Windows can reuse its numeric value for an unrelated object immediately.
	if d.closed || d.job == 0 {
		return nil
	}
	return applyElasticJobQoS(plan,
		func(limits *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			return windows.QueryInformationJobObject(d.job, windows.JobObjectExtendedLimitInformation,
				uintptr(unsafe.Pointer(limits)), uint32(unsafe.Sizeof(*limits)), nil)
		},
		func(limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
			_, err := windows.SetInformationJobObject(d.job, windows.JobObjectExtendedLimitInformation,
				uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
			return err
		},
		func(rate jobObjectCPURateControlInformation) error {
			_, err := windows.SetInformationJobObject(d.job, windows.JobObjectCpuRateControlInformation,
				uintptr(unsafe.Pointer(&rate)), uint32(unsafe.Sizeof(rate)))
			return err
		})
}
