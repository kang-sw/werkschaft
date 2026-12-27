package wstasks

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

const (
	// mach/processor_info.h and mach/machine.h.
	processorCPULoadInfo = 2
	cpuStateIdle         = 2
	cpuStateMax          = 4

	// sys/proc_info.h flavors and libproc.h RUSAGE_INFO_V2.
	procPIDListFDs     = 1
	procPIDTBSDInfo    = 3
	procPIDTaskInfo    = 4
	rusageInfoV2Flavor = 2

	// net/if_mib.h.
	ifDataGeneral = 1

	// net/if_types.h link types that carry the host's own traffic. Loopback,
	// tunnels, VLANs, bonds and bridges repeat bytes or never leave the host.
	ifTypeEther    = 0x06
	ifTypeIEEE1394 = 0x90
	ifTypeCellular = 0xff

	// struct ifmibdata (net/if_mib.h) is packed to 4 bytes, so its 64-bit
	// counters are misaligned and are decoded by offset.
	ifMIBSize     = 180
	ifMIBNameSize = 16
	ifMIBType     = 52
	ifMIBRxBytes  = 116
	ifMIBTxBytes  = 124

	minFDEntries = 1 << 10
	maxFDEntries = 1 << 18 // above the default kern.maxfilesperproc
)

// rusage_info_v2 from sys/resource.h.
type procRusage struct {
	uuid                                                                          [16]byte
	userTime, systemTime                                                          uint64
	pkgIdleWakeups, interruptWakeups, pageins                                     uint64
	wiredSize, residentSize, physFootprint                                        uint64
	procStartAbstime, procExitAbstime                                             uint64
	childUserTime, childSystemTime                                                uint64
	childPkgIdleWakeups, childInterruptWakeups, childPageins, childElapsedAbstime uint64
	diskIOBytesRead, diskIOBytesWritten                                           uint64
}

// proc_bsdinfo from sys/proc_info.h.
type procBSDInfo struct {
	flags, status, xstatus, pid, ppid          uint32
	uid, gid, ruid, rgid, svuid, svgid, _      uint32
	comm                                       [16]byte
	name                                       [32]byte
	nfiles, pgid, pjobc, ttyDev, ttyPgid, nice uint32
	startSec, startUsec                        uint64
}

// proc_taskinfo from sys/proc_info.h.
type procTaskInfo struct {
	virtualSize, residentSize                       uint64
	totalUser, totalSystem                          uint64
	threadsUser, threadsSystem                      uint64
	policy, faults, pageins, cowFaults              int32
	messagesSent, messagesReceived                  int32
	syscallsMach, syscallsUnix, contextSwitches     int32
	threadCount, runningThreadCount, threadPriority int32
}

// proc_fdinfo from sys/proc_info.h.
type procFDInfo struct {
	fd     int32
	fdType uint32
}

// darwinSource holds no native handles between calls. The scratch fields stay
// here because nativeCall forces every pointed-to value onto the heap.
type darwinSource struct {
	sampler wsostelemetry.Sampler
	tickHz  uint64
	closed  bool

	usage     procRusage
	bsd       procBSDInfo
	task      procTaskInfo
	fds       []procFDInfo
	coreInfo  unsafe.Pointer
	coreCount uint32
	infoCount uint32
}

func newSource() source {
	s := &darwinSource{sampler: wsostelemetry.NewHostSampler()}
	// The kernel reports process CPU in hardware timebase ticks. Under Rosetta
	// mach_timebase_info returns 1/1 while those ticks stay unconverted, so use
	// the frequency, which is right in both modes. Zero disables CPU readings.
	s.tickHz, _ = unix.SysctlUint64("hw.tbfrequency")
	return s
}

func (s *darwinSource) host(now time.Time) hostReading {
	r := hostReading{aggregate: s.sampler.Sample(now, true)}
	if s.closed {
		return r
	}
	r.cores = s.readCores()
	r.swapTotal, r.swapUsed, r.swapOK = readSwap()
	if b, err := unix.SysctlRaw("net.link.generic.ifalldata", 0, ifDataGeneral); err == nil {
		r.rx, r.tx, r.networkOK = sumInterfaces(b)
	}
	// The kernel moves kern.boottime with the wall clock, so compare it with the
	// real clock and not with the caller's.
	if boot, err := unix.SysctlTimeval("kern.boottime"); err == nil && boot.Sec > 0 {
		if up := time.Since(time.Unix(boot.Unix())); up >= 0 {
			r.uptimeSeconds, r.uptimeOK = uint64(up/time.Second), true
		}
	}
	pid := os.Getpid()
	if s.pidInfo(pid, procPIDTaskInfo, unsafe.Pointer(&s.task), unsafe.Sizeof(s.task)) {
		r.selfThreads, r.threadsOK = int(s.task.threadCount), true
	}
	r.selfHandles, r.handlesOK = s.fdCount(pid)
	return r
}

// readCores returns nil when the kernel refuses or returns an unexpected shape.
func (s *darwinSource) readCores() []cpuTicks {
	host, _, _ := nativeCall(taskMachHostSelf, 0, 0, 0, 0, 0, 0)
	if host == 0 {
		return nil
	}
	// Every mach_host_self call adds a send-right reference to release.
	defer nativeCall(taskMachPortDeallocate, uintptr(taskSelfPort()), host, 0, 0, 0, 0)

	s.coreInfo, s.coreCount, s.infoCount = nil, 0, 0
	code, _, _ := nativeCall(taskHostProcessorInfo, host, processorCPULoadInfo,
		uintptr(unsafe.Pointer(&s.coreCount)), uintptr(unsafe.Pointer(&s.coreInfo)), uintptr(unsafe.Pointer(&s.infoCount)), 0)
	if int32(code) != 0 || s.coreInfo == nil {
		s.coreInfo = nil
		return nil
	}
	var cores []cpuTicks
	if s.coreCount > 0 && s.infoCount == s.coreCount*cpuStateMax {
		cores = make([]cpuTicks, s.coreCount)
		for i, ticks := range unsafe.Slice((*[cpuStateMax]uint32)(s.coreInfo), s.coreCount) {
			for state, n := range ticks {
				cores[i].total += uint64(n)
				if state != cpuStateIdle {
					cores[i].busy += uint64(n)
				}
			}
		}
	}
	// The kernel mapped this array into our address space. Forget the address
	// after unmapping it: the Go heap may reuse the range.
	code, _, _ = nativeCall(taskVMDeallocate, uintptr(taskSelfPort()), uintptr(s.coreInfo), uintptr(s.infoCount)*4, 0, 0, 0)
	s.coreInfo = nil
	if int32(code) != 0 {
		return nil
	}
	return cores
}

// readSwap decodes struct xsw_usage (sys/sysctl.h).
func readSwap() (total, used uint64, ok bool) {
	b, err := unix.SysctlRaw("vm.swapusage")
	if err != nil || len(b) < 24 {
		return 0, 0, false
	}
	return binary.LittleEndian.Uint64(b), binary.LittleEndian.Uint64(b[16:]), true
}

// sumInterfaces adds the counters of a struct ifmibdata array. This MIB is used
// because NET_RT_IFLIST2 truncates byte counters to 32 bits for processes
// without a private Apple entitlement.
func sumInterfaces(b []byte) (rx, tx uint64, ok bool) {
	if len(b) == 0 || len(b)%ifMIBSize != 0 {
		return 0, 0, false
	}
	for ; len(b) > 0; b = b[ifMIBSize:] {
		switch b[ifMIBType] {
		case ifTypeEther, ifTypeIEEE1394, ifTypeCellular:
		default:
			continue
		}
		// Virtual Ethernet pairs repeat guest traffic that also crosses a
		// physical interface.
		name := unix.ByteSliceToString(b[:ifMIBNameSize])
		if strings.HasPrefix(name, "vmenet") || strings.HasPrefix(name, "feth") {
			continue
		}
		rx += binary.LittleEndian.Uint64(b[ifMIBRxBytes:])
		tx += binary.LittleEndian.Uint64(b[ifMIBTxBytes:])
	}
	return rx, tx, true
}

func (s *darwinSource) processes() ([]processReading, error) {
	if s.closed {
		return nil, os.ErrClosed
	}
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.all")
	if err != nil {
		return nil, fmt.Errorf("kern.proc.all: %w", err)
	}
	out := make([]processReading, len(procs))
	for i := range procs {
		s.readProcess(&out[i], &procs[i])
	}
	return out, nil
}

func (s *darwinSource) readProcess(p *processReading, k *unix.KinfoProc) {
	*p = processReading{
		pid:   int(k.Proc.P_pid),
		ppid:  int(k.Eproc.Ppid),
		start: startMicros(k.Proc.P_starttime.Sec, int64(k.Proc.P_starttime.Usec)),
		name:  processName(k.Proc.P_comm[:]),
		state: processState(k.Proc.P_stat),
	}
	// Pid 0 is kernel_task, but the per-process calls read it as the caller.
	if p.pid <= 0 {
		return
	}
	base := *p
	// The kernel hides e_sess, so getsid is the only session query. It also
	// works for other users' processes. Zero means unknown.
	if sid, err := unix.Getsid(p.pid); err == nil {
		p.sid = sid
	}
	code, _, _ := nativeCall(taskProcPIDRusage, uintptr(p.pid), rusageInfoV2Flavor, uintptr(unsafe.Pointer(&s.usage)), 0, 0, 0)
	if int32(code) != 0 {
		// Another user's process, or one that just exited. The remaining
		// calls apply the same access check.
		return
	}
	p.cpu, p.cpuOK = ticksToDuration(s.usage.userTime, s.usage.systemTime, s.tickHz)
	p.rss, p.rssOK = s.usage.residentSize, true
	p.read, p.write, p.ioOK = s.usage.diskIOBytesRead, s.usage.diskIOBytesWritten, true
	p.handles, p.handlesOK = s.fdCount(p.pid)

	// Read the identity last: an unchanged start time proves that the calls
	// above did not reach a new process that reused the pid.
	if !s.pidInfo(p.pid, procPIDTBSDInfo, unsafe.Pointer(&s.bsd), unsafe.Sizeof(s.bsd)) {
		return
	}
	if startMicros(int64(s.bsd.startSec), int64(s.bsd.startUsec)) != p.start {
		*p = base
		return
	}
	// p_comm stops at 16 bytes. This is the same executable name, up to 32.
	if name := processName(s.bsd.name[:]); name != "" {
		p.name = name
	}
}

// pidInfo reports whether proc_pidinfo filled the whole fixed-size struct.
func (s *darwinSource) pidInfo(pid, flavor int, p unsafe.Pointer, size uintptr) bool {
	n, _, _ := nativeCall(taskProcPIDInfo, uintptr(pid), uintptr(flavor), 0, uintptr(p), size, 0)
	return int32(n) == int32(size)
}

// fdCount counts open descriptors. pbi_nfiles is only the table's high-water
// mark, so list the entries and grow until the kernel leaves room to spare.
func (s *darwinSource) fdCount(pid int) (int, bool) {
	const entry = unsafe.Sizeof(procFDInfo{})
	if s.fds == nil {
		s.fds = make([]procFDInfo, minFDEntries)
	}
	for {
		size := uintptr(len(s.fds)) * entry
		n, _, _ := nativeCall(taskProcPIDInfo, uintptr(pid), procPIDListFDs, 0, uintptr(unsafe.Pointer(&s.fds[0])), size, 0)
		got := int32(n)
		if got <= 0 {
			// libproc returns zero for both a refusal and an empty table. The
			// size query is padded, so only a refusal makes it zero as well.
			n, _, _ = nativeCall(taskProcPIDInfo, uintptr(pid), procPIDListFDs, 0, 0, 0, 0)
			return 0, int32(n) > 0
		}
		if uintptr(got) < size {
			return int(uintptr(got) / entry), true
		}
		if len(s.fds) >= maxFDEntries {
			return 0, false
		}
		s.fds = make([]procFDInfo, 2*len(s.fds))
	}
}

func (s *darwinSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	s.fds = nil
	return s.sampler.Close()
}

// startMicros matches the lock identity unit. Zero is unknown.
func startMicros(sec, usec int64) uint64 {
	if sec <= 0 || usec < 0 {
		return 0
	}
	return uint64(sec)*1_000_000 + uint64(usec)
}

// ticksToDuration widens to 128 bits: tick counts times 1e9 overflow 64 bits
// after minutes of CPU time.
func ticksToDuration(user, system, hz uint64) (time.Duration, bool) {
	if hz == 0 {
		return 0, false
	}
	hi, lo := bits.Mul64(user+system, uint64(time.Second))
	if hi >= hz {
		return 0, false
	}
	ns, _ := bits.Div64(hi, lo, hz)
	if ns > 1<<63-1 {
		return 0, false
	}
	return time.Duration(ns), true
}

// processName drops a rune that the kernel's fixed-size buffer cut in half.
func processName(b []byte) string {
	return strings.ToValidUTF8(unix.ByteSliceToString(b), "")
}

// processState maps p_stat (sys/proc.h). XNU reports SRUN for nearly every live
// process, including those whose threads are all waiting.
func processState(stat int8) string {
	switch stat {
	case 1:
		return "idle"
	case 2:
		return "running"
	case 3:
		return "sleeping"
	case 4:
		return "stopped"
	case 5:
		return "zombie"
	}
	return ""
}

// Release builds use the runtime libSystem bridge without cgo.
//
//go:linkname nativeCall syscall.syscall6
//go:uintptrescapes
func nativeCall(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)
func taskSelfPort() uint32

//go:cgo_import_dynamic tasks_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_mach_port_deallocate mach_port_deallocate "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_host_processor_info host_processor_info "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_vm_deallocate vm_deallocate "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_proc_pid_rusage proc_pid_rusage "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_proc_pidinfo proc_pidinfo "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic tasks_mach_task_self_ mach_task_self_ "/usr/lib/libSystem.B.dylib"
var taskMachHostSelf, taskMachPortDeallocate, taskHostProcessorInfo, taskVMDeallocate, taskProcPIDRusage, taskProcPIDInfo uintptr
