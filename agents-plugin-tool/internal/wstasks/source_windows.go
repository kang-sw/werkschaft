package wstasks

import (
	"fmt"
	"os"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

var (
	taskKernel                       = windows.NewLazySystemDLL("kernel32.dll")
	taskGetActiveProcessorGroupCount = taskKernel.NewProc("GetActiveProcessorGroupCount")
	taskGetProcessHandleCount        = taskKernel.NewProc("GetProcessHandleCount")
	taskGetProcessIOCounters         = taskKernel.NewProc("GetProcessIoCounters")
	taskGetProcessMemoryInfo         = taskKernel.NewProc("K32GetProcessMemoryInfo")
	taskEnumPageFiles                = taskKernel.NewProc("K32EnumPageFilesW")

	taskNTDLL                      = windows.NewLazySystemDLL("ntdll.dll")
	taskNtQuerySystemInformationEx = taskNTDLL.NewProc("NtQuerySystemInformationEx")
	taskNtGetNextThread            = taskNTDLL.NewProc("NtGetNextThread")

	taskIPHelper     = windows.NewLazySystemDLL("iphlpapi.dll")
	taskGetIfTable2  = taskIPHelper.NewProc("GetIfTable2")
	taskFreeMibTable = taskIPHelper.NewProc("FreeMibTable")
)

// maxGroupCores is the Windows limit of logical processors in one group.
const maxGroupCores = 64

// PROCESS_MEMORY_COUNTERS from psapi.h.
type winMemoryCounters struct {
	cb, pageFaultCount                                 uint32
	peakWorkingSetSize, workingSetSize                 uintptr
	quotaPeakPagedPoolUsage, quotaPagedPoolUsage       uintptr
	quotaPeakNonPagedPoolUsage, quotaNonPagedPoolUsage uintptr
	pagefileUsage, peakPagefileUsage                   uintptr
}

// ENUM_PAGE_FILE_INFORMATION from psapi.h.
type winPagefileInfo struct {
	cb, reserved                     uint32
	totalSize, totalInUse, peakUsage uintptr
}

// The runtime never frees a callback, so all sources share this one.
var winPagefileCallback = sync.OnceValue(func() uintptr {
	return windows.NewCallback(func(sum *winPagefiles, info *winPagefileInfo, _ *uint16) uintptr {
		sum.add(uint64(info.totalSize), uint64(info.totalInUse))
		return 1 // continue
	})
})

// windowsSource holds no native handles between calls except the disk query of
// its sampler. The output fields stay here because system calls force every
// pointed-to value onto the heap.
type windowsSource struct {
	sampler wsostelemetry.Sampler
	closed  bool
	rows    int // size of the last process list

	group                        uint16
	groupCores                   [maxGroupCores * winCoreSize / 8]uint64
	returned                     uint32
	pagefiles                    winPagefiles
	interfaces                   unsafe.Pointer
	thread                       windows.Handle
	handleCount                  uint32
	entry                        windows.ProcessEntry32
	clock                        windows.Filetime
	creation, exit, kernel, user windows.Filetime
	memory                       winMemoryCounters
	io                           windows.IO_COUNTERS
}

func newSource() source {
	return &windowsSource{sampler: wsostelemetry.NewHostSampler()}
}

// available guards every direct call: LazyProc panics on a missing DLL or export.
func available(procs ...*windows.LazyProc) bool {
	for _, p := range procs {
		if p.Find() != nil {
			return false
		}
	}
	return true
}

func (s *windowsSource) host(now time.Time) hostReading {
	r := hostReading{aggregate: s.sampler.Sample(now, true)}
	if s.closed {
		return r
	}
	r.cores = s.readCores()
	r.swapTotal, r.swapUsed, r.swapOK = s.readPagefiles()
	r.rx, r.tx, r.networkOK = s.readNetwork()
	r.uptimeSeconds, r.uptimeOK = uint64(windows.DurationSinceBoot()/time.Second), true
	r.selfHandles, r.handlesOK = s.handles(windows.CurrentProcess())
	r.selfThreads, r.threadsOK = s.threads()
	return r
}

// readCores asks for each processor group, because the plain query covers only
// the group of the calling thread. A partial list would shift the core numbers,
// so any failure returns nil.
func (s *windowsSource) readCores() []cpuTicks {
	if !available(taskNtQuerySystemInformationEx, taskGetActiveProcessorGroupCount) {
		return nil
	}
	groups, _, _ := syscall.Syscall(taskGetActiveProcessorGroupCount.Addr(), 0, 0, 0, 0)
	var cores []cpuTicks
	for s.group = 0; uintptr(s.group) < groups&0xffff; s.group++ {
		s.returned = 0
		status, _, _ := syscall.Syscall6(taskNtQuerySystemInformationEx.Addr(), 6,
			windows.SystemProcessorPerformanceInformation,
			uintptr(unsafe.Pointer(&s.group)), unsafe.Sizeof(s.group),
			uintptr(unsafe.Pointer(&s.groupCores)), unsafe.Sizeof(s.groupCores),
			uintptr(unsafe.Pointer(&s.returned)))
		if uint32(status) != 0 || uintptr(s.returned) > unsafe.Sizeof(s.groupCores) {
			return nil
		}
		var ok bool
		if cores, ok = winCores(cores, unsafe.Slice((*byte)(unsafe.Pointer(&s.groupCores)), s.returned)); !ok {
			return nil
		}
	}
	return cores
}

// readPagefiles reads pagefile usage itself. The page file fields of
// GlobalMemoryStatusEx are the commit limit, which includes physical memory.
func (s *windowsSource) readPagefiles() (total, used uint64, ok bool) {
	if !available(taskEnumPageFiles) {
		return 0, 0, false
	}
	s.pagefiles = winPagefiles{}
	if r, _, _ := taskEnumPageFiles.Call(winPagefileCallback(), uintptr(unsafe.Pointer(&s.pagefiles))); r == 0 {
		return 0, 0, false
	}
	return s.pagefiles.bytes(uint64(os.Getpagesize()))
}

func (s *windowsSource) readNetwork() (rx, tx uint64, ok bool) {
	// Without the free call every table would leak.
	if !available(taskGetIfTable2, taskFreeMibTable) {
		return 0, 0, false
	}
	s.interfaces = nil
	status, _, _ := taskGetIfTable2.Call(uintptr(unsafe.Pointer(&s.interfaces)))
	if status != 0 || s.interfaces == nil {
		return 0, 0, false
	}
	count := *(*uint32)(s.interfaces)
	rx, tx, ok = winNetwork(unsafe.Slice((*byte)(s.interfaces), winIfTableHeader+uintptr(count)*winIfRowSize))
	taskFreeMibTable.Call(uintptr(s.interfaces))
	// Forget the freed address: the Go heap may reuse the range.
	s.interfaces = nil
	return rx, tx, ok
}

func (s *windowsSource) handles(process windows.Handle) (int, bool) {
	if !available(taskGetProcessHandleCount) {
		return 0, false
	}
	ok, _, _ := syscall.Syscall(taskGetProcessHandleCount.Addr(), 2, uintptr(process), uintptr(unsafe.Pointer(&s.handleCount)), 0)
	if ok == 0 {
		return 0, false
	}
	return int(s.handleCount), true
}

// threads walks only the threads of this process. Toolhelp would scan the whole
// host on every host sample to give the same number.
func (s *windowsSource) threads() (int, bool) {
	if !available(taskNtGetNextThread) {
		return 0, false
	}
	var current windows.Handle
	for n := 0; ; {
		s.thread = 0
		status, _, _ := syscall.Syscall6(taskNtGetNextThread.Addr(), 6, uintptr(windows.CurrentProcess()), uintptr(current),
			windows.SYNCHRONIZE, 0, 0, uintptr(unsafe.Pointer(&s.thread)))
		if current != 0 {
			_ = windows.CloseHandle(current)
		}
		if windows.NTStatus(status) == windows.STATUS_NO_MORE_ENTRIES {
			return n, n > 0
		}
		if uint32(status) != 0 || s.thread == 0 {
			return 0, false
		}
		current = s.thread
		// An ended thread stays listed while someone holds a handle to it.
		if event, _ := windows.WaitForSingleObject(current, 0); event == uint32(windows.WAIT_TIMEOUT) {
			n++
		}
	}
}

func (s *windowsSource) processes() ([]processReading, error) {
	if s.closed {
		return nil, os.ErrClosed
	}
	// The coarse clock never runs ahead of the creation time of a later process.
	windows.GetSystemTimeAsFileTime(&s.clock)
	listing := winFiletime(s.clock.HighDateTime, s.clock.LowDateTime)
	out, err := s.list()
	if err != nil {
		return nil, err
	}
	s.rows = len(out)
	for i := range out {
		s.readProcess(&out[i], listing)
	}
	return out, nil
}

// list returns the identity rows. It closes the snapshot before any metrics are
// read, so the snapshot does not count as one of our own handles.
func (s *windowsSource) list() ([]processReading, error) {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, fmt.Errorf("process snapshot: %w", err)
	}
	defer windows.CloseHandle(snapshot)
	out := make([]processReading, 0, s.rows+32)
	s.entry.Size = uint32(unsafe.Sizeof(s.entry))
	for err = windows.Process32First(snapshot, &s.entry); err == nil; err = windows.Process32Next(snapshot, &s.entry) {
		// Toolhelp has no process state. sid also stays unknown: a Windows
		// logon session is no Unix session and must not match one.
		out = append(out, processReading{
			pid:  int(s.entry.ProcessID),
			ppid: int(s.entry.ParentProcessID), // may name an ended or reused pid
			name: windows.UTF16ToString(s.entry.ExeFile[:]),
		})
	}
	if err != windows.ERROR_NO_MORE_FILES {
		return nil, fmt.Errorf("process list: %w", err)
	}
	return out, nil
}

// readProcess adds the start time and metrics to a snapshot row. The row stays
// as it is when Windows refuses access or the process has ended.
func (s *windowsSource) readProcess(p *processReading, listing uint64) {
	if p.pid == 0 {
		return // the idle process cannot be opened
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(p.pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	if windows.GetProcessTimes(h, &s.creation, &s.exit, &s.kernel, &s.user) != nil {
		return
	}
	created := winFiletime(s.creation.HighDateTime, s.creation.LowDateTime)
	if created >= listing {
		windows.GetSystemTimePreciseAsFileTime(&s.clock)
		if winPIDReused(created, listing, winFiletime(s.clock.HighDateTime, s.clock.LowDateTime)) {
			return
		}
	}
	p.start = created
	p.cpu, p.cpuOK = winCPUTime(
		winFiletime(s.kernel.HighDateTime, s.kernel.LowDateTime),
		winFiletime(s.user.HighDateTime, s.user.LowDateTime))
	if available(taskGetProcessMemoryInfo) {
		s.memory.cb = uint32(unsafe.Sizeof(s.memory))
		if ok, _, _ := syscall.Syscall(taskGetProcessMemoryInfo.Addr(), 3, uintptr(h), uintptr(unsafe.Pointer(&s.memory)), uintptr(s.memory.cb)); ok != 0 {
			p.rss, p.rssOK = uint64(s.memory.workingSetSize), true
		}
	}
	// Windows counts file, network and device transfers together. It has no
	// per-process counter for disk bytes alone.
	if available(taskGetProcessIOCounters) {
		if ok, _, _ := syscall.Syscall(taskGetProcessIOCounters.Addr(), 2, uintptr(h), uintptr(unsafe.Pointer(&s.io)), 0); ok != 0 {
			p.read, p.write, p.ioOK = s.io.ReadTransferCount, s.io.WriteTransferCount, true
		}
	}
	p.handles, p.handlesOK = s.handles(h)
}

func (s *windowsSource) Close() error {
	if s.closed {
		return nil
	}
	s.closed = true
	return s.sampler.Close()
}
