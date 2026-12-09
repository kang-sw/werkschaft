package wsostelemetry

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	hostCPULoadInfo      = 3
	hostCPULoadInfoCount = 4
	hostVMInfo64         = 4
	// HOST_VM_INFO64_REV1_COUNT in mach/host_info.h. Revision 2 adds
	// swapped_count; request the stable revision 1 prefix explicitly.
	hostVMInfo64Count = 38
)

// mach/vm_statistics.h revision 1. natural_t is uint32 on both architectures.
type vmStatistics64 struct {
	free, active, inactive, wired                                                        uint32
	zeroFill, reactivations, pageins, pageouts, faults, cowFaults, lookups, hits, purges uint64
	purgeable, speculative                                                               uint32
	decompressions, compressions, swapins, swapouts                                      uint64
	compressed, throttled, external, internal                                            uint32
	totalUncompressed                                                                    uint64
}

func NewHostSampler() Sampler { return &darwinHostSampler{read: readDarwinHost} }
func readDarwinHost() (r darwinHostReading, err error) {
	total, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return r, err
	}
	r.total, r.pageSize = total, uint64(os.Getpagesize())
	host, _, _ := machCall(machHostSelf, 0, 0, 0, 0, 0, 0)
	if host == 0 {
		return r, fmt.Errorf("mach_host_self returned null")
	}
	// Every call acquires a send-right reference, even for an unchanged name.
	// Balance it on every success and error path.
	defer func() {
		code, _, _ := machCall(machPortDeallocate, uintptr(machTaskSelf()), host, 0, 0, 0, 0)
		if code != 0 {
			err = fmt.Errorf("mach_port_deallocate: %d", code)
		}
	}()
	count := uint32(hostCPULoadInfoCount)
	code, _, _ := machCall(machHostStatistics, host, hostCPULoadInfo, uintptr(unsafe.Pointer(&r.ticks)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if code != 0 || count != hostCPULoadInfoCount {
		return r, fmt.Errorf("host_statistics: %d (count %d)", code, count)
	}
	var vm vmStatistics64
	count = hostVMInfo64Count
	code, _, _ = machCall(machHostStatistics64, host, hostVMInfo64, uintptr(unsafe.Pointer(&vm)), uintptr(unsafe.Pointer(&count)), 0, 0)
	if code != 0 || count != hostVMInfo64Count {
		return r, fmt.Errorf("host_statistics64: %d (count %d)", code, count)
	}
	r.internal, r.purgeable, r.wired, r.compressed = vm.internal, vm.purgeable, vm.wired, vm.compressed
	return r, nil
}

// Release builds use the runtime libSystem bridge without cgo.
//
//go:linkname machCall syscall.syscall6
//go:uintptrescapes
func machCall(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)
func machTaskSelf() uint32

//go:cgo_import_dynamic telemetry_mach_host_self mach_host_self "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic telemetry_host_statistics host_statistics "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic telemetry_host_statistics64 host_statistics64 "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic telemetry_mach_port_deallocate mach_port_deallocate "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic telemetry_mach_task_self_ mach_task_self_ "/usr/lib/libSystem.B.dylib"
var machHostSelf, machHostStatistics, machHostStatistics64, machPortDeallocate uintptr
