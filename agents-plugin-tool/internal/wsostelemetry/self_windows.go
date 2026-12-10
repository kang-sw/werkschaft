//go:build windows

package wsostelemetry

import (
	"os"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	selfKernel               = windows.NewLazySystemDLL("kernel32.dll")
	selfGetProcessIOCounters = selfKernel.NewProc("GetProcessIoCounters")
	selfGetProcessMemoryInfo = selfKernel.NewProc("K32GetProcessMemoryInfo")
)

// PROCESS_MEMORY_COUNTERS uses pointer-sized SIZE_T fields on both Windows ABIs.
type selfProcessMemoryCounters struct {
	CB, PageFaultCount                                 uint32
	PeakWorkingSetSize, WorkingSetSize                 uintptr
	QuotaPeakPagedPoolUsage, QuotaPagedPoolUsage       uintptr
	QuotaPeakNonPagedPoolUsage, QuotaNonPagedPoolUsage uintptr
	PagefileUsage, PeakPagefileUsage                   uintptr
}

type windowsSelfCollector struct {
	process windows.Handle
	caps    SelfCapabilities
	closed  bool
}

// NewSelfCollector uses the pseudo-handle and resolves every lazy binding here,
// including the x/sys GetProcessTimes wrapper via its first invocation.
func NewSelfCollector() SelfCollector {
	s := &windowsSelfCollector{process: windows.CurrentProcess()}
	var creation, exit, kernel, user windows.Filetime
	s.caps.OSCPU = windows.GetProcessTimes(s.process, &creation, &exit, &kernel, &user) == nil
	if selfGetProcessIOCounters.Find() == nil {
		s.caps.OSIOOps, s.caps.OSIOOther, s.caps.OSIOBytes = true, true, true
		s.caps.IOBytesKind = IOBytesTransfer
	}
	s.caps.RSS = selfGetProcessMemoryInfo.Find() == nil
	return s
}

func (s *windowsSelfCollector) Capabilities() SelfCapabilities { return s.caps }

func (s *windowsSelfCollector) Read() (SelfReading, error) {
	if s.closed {
		return SelfReading{}, os.ErrClosed
	}
	var r SelfReading
	if s.caps.OSCPU {
		var creation, exit, kernel, user windows.Filetime
		if err := windows.GetProcessTimes(s.process, &creation, &exit, &kernel, &user); err != nil {
			return SelfReading{}, err
		}
		r.CPU = time.Duration(filetimeTicks(kernel)+filetimeTicks(user)) * 100
	}
	if s.caps.OSIOOps {
		var counters windows.IO_COUNTERS
		ok, _, err := selfGetProcessIOCounters.Call(uintptr(s.process), uintptr(unsafe.Pointer(&counters)))
		if ok == 0 {
			return SelfReading{}, err
		}
		r.ReadOps, r.WriteOps, r.OtherOps = counters.ReadOperationCount, counters.WriteOperationCount, counters.OtherOperationCount
		r.ReadBytes, r.WriteBytes, r.OtherBytes = counters.ReadTransferCount, counters.WriteTransferCount, counters.OtherTransferCount
	}
	if s.caps.RSS {
		var mem selfProcessMemoryCounters
		mem.CB = uint32(unsafe.Sizeof(mem))
		ok, _, err := selfGetProcessMemoryInfo.Call(uintptr(s.process), uintptr(unsafe.Pointer(&mem)), uintptr(mem.CB))
		if ok == 0 {
			return SelfReading{}, err
		}
		r.RSSBytes = uint64(mem.WorkingSetSize)
	}
	return r, nil
}

func (s *windowsSelfCollector) Close() error {
	// CurrentProcess is a pseudo-handle; it must not be closed.
	s.closed = true
	return nil
}
