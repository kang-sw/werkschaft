//go:build darwin

package wsostelemetry

import (
	"fmt"
	"math/bits"
	"os"
	"time"
	"unsafe"
)

// rusage_info_v2 from libproc.h. Keep the full layout through disk I/O fields.
type selfRusageInfoV2 struct {
	uuid                                                                          [16]byte
	userTime, systemTime                                                          uint64
	pkgIdleWakeups, interruptWakeups, pageins                                     uint64
	wiredSize, residentSize, physFootprint                                        uint64
	procStartAbstime, procExitAbstime                                             uint64
	childUserTime, childSystemTime                                                uint64
	childPkgIdleWakeups, childInterruptWakeups, childPageins, childElapsedAbstime uint64
	diskIOBytesRead, diskIOBytesWritten                                           uint64
}

var (
	_ [160 - unsafe.Sizeof(selfRusageInfoV2{})]byte
	_ [unsafe.Sizeof(selfRusageInfoV2{}) - 160]byte
)

type darwinSelfCollector struct {
	pid          uintptr
	numer, denom uint32
	caps         SelfCapabilities
	closed       bool
}

// NewSelfCollector reads the Mach timebase once. Dynamic imports are linked at
// process start; Read uses only the already-resolved libSystem entry point.
func NewSelfCollector() SelfCollector {
	s := &darwinSelfCollector{pid: uintptr(os.Getpid())}
	var timebase struct{ numer, denom uint32 }
	code, _, _ := machCall(selfMachTimebaseInfo, uintptr(unsafe.Pointer(&timebase)), 0, 0, 0, 0, 0)
	if code == 0 && timebase.numer != 0 && timebase.denom != 0 {
		s.numer, s.denom = timebase.numer, timebase.denom
		s.caps.OSCPU = true
	}
	var info selfRusageInfoV2
	code, _, _ = machCall(selfProcPIDRusage, s.pid, 2, uintptr(unsafe.Pointer(&info)), 0, 0, 0)
	if code == 0 {
		s.caps.RSS, s.caps.OSIOBytes = true, true
		s.caps.IOBytesKind = IOBytesStorage
	} else {
		s.caps.OSCPU = false
	}
	return s
}

func (s *darwinSelfCollector) Capabilities() SelfCapabilities { return s.caps }

func (s *darwinSelfCollector) Read() (SelfReading, error) {
	if s.closed {
		return SelfReading{}, os.ErrClosed
	}
	if !s.caps.RSS {
		return SelfReading{}, nil
	}
	var info selfRusageInfoV2
	code, _, _ := machCall(selfProcPIDRusage, s.pid, 2, uintptr(unsafe.Pointer(&info)), 0, 0, 0)
	if code != 0 {
		return SelfReading{}, fmt.Errorf("proc_pid_rusage: %d", code)
	}
	r := SelfReading{RSSBytes: info.residentSize, ReadBytes: info.diskIOBytesRead, WriteBytes: info.diskIOBytesWritten}
	if s.caps.OSCPU {
		r.CPU = selfMachDuration(info.userTime+info.systemTime, s.numer, s.denom)
	}
	return r, nil
}

func selfMachDuration(ticks uint64, numer, denom uint32) time.Duration {
	// Multiply to 128 bits before division: Apple Silicon timebase numer can
	// exceed one, overflowing a 64-bit intermediate long before CPU duration.
	hi, lo := bits.Mul64(ticks, uint64(numer))
	if hi >= uint64(denom) {
		return time.Duration(1<<63 - 1)
	}
	ns, _ := bits.Div64(hi, lo, uint64(denom))
	if ns > 1<<63-1 {
		return time.Duration(1<<63 - 1)
	}
	return time.Duration(ns)
}

func (s *darwinSelfCollector) Close() error { s.closed = true; return nil }

//go:cgo_import_dynamic telemetry_proc_pid_rusage proc_pid_rusage "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic telemetry_mach_timebase_info mach_timebase_info "/usr/lib/libSystem.B.dylib"
var selfProcPIDRusage, selfMachTimebaseInfo uintptr
