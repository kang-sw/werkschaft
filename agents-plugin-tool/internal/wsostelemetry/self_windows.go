//go:build windows

package wsostelemetry

import (
	"os"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	selfGetProcessIOCounters = hostKernel.NewProc("GetProcessIoCounters")
	selfGetProcessMemoryInfo = hostKernel.NewProc("K32GetProcessMemoryInfo")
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
	// Read is serialized by SelfSampler. Retain syscall output buffers here
	// because syscall pointer arguments can escape to the heap. Keep the calls
	// below fixed-arity: Go 1.23's variadic SyscallN allocates its argument
	// slice on this hot path (Go 1.24+ has a noescape wrapper).
	creation, exit, kernel, user windows.Filetime
	counters                     windows.IO_COUNTERS
	mem                          selfProcessMemoryCounters
}

// NewSelfCollector uses the pseudo-handle and resolves every lazy binding here,
// including the x/sys GetProcessTimes wrapper via its first invocation.
func NewSelfCollector() SelfCollector {
	s := &windowsSelfCollector{process: windows.CurrentProcess()}
	s.caps.OSCPU = windows.GetProcessTimes(s.process, &s.creation, &s.exit, &s.kernel, &s.user) == nil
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
		if err := windows.GetProcessTimes(s.process, &s.creation, &s.exit, &s.kernel, &s.user); err != nil {
			return SelfReading{}, err
		}
		r.CPU = time.Duration(filetimeTicks(s.kernel)+filetimeTicks(s.user)) * 100
	}
	if s.caps.OSIOOps {
		ok, _, err := syscall.Syscall(selfGetProcessIOCounters.Addr(), 2, uintptr(s.process), uintptr(unsafe.Pointer(&s.counters)), 0)
		if ok == 0 {
			return SelfReading{}, err
		}
		r.ReadOps, r.WriteOps, r.OtherOps = s.counters.ReadOperationCount, s.counters.WriteOperationCount, s.counters.OtherOperationCount
		r.ReadBytes, r.WriteBytes, r.OtherBytes = s.counters.ReadTransferCount, s.counters.WriteTransferCount, s.counters.OtherTransferCount
	}
	if s.caps.RSS {
		s.mem.CB = uint32(unsafe.Sizeof(s.mem))
		ok, _, err := syscall.Syscall(selfGetProcessMemoryInfo.Addr(), 3, uintptr(s.process), uintptr(unsafe.Pointer(&s.mem)), uintptr(s.mem.CB))
		if ok == 0 {
			return SelfReading{}, err
		}
		r.RSSBytes = uint64(s.mem.WorkingSetSize)
	}
	return r, nil
}

func (s *windowsSelfCollector) Close() error {
	// CurrentProcess is a pseudo-handle; it must not be closed.
	s.closed = true
	return nil
}
