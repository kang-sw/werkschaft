//go:build darwin

package cpubudget

import (
	"fmt"
	"math/bits"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// rusage_info_v2 from libproc.h, including CPU retained for reaped children.
type groupRusageInfoV2 struct {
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
	_ [160 - unsafe.Sizeof(groupRusageInfoV2{})]byte
	_ [unsafe.Sizeof(groupRusageInfoV2{}) - 160]byte
)

type ProcessGroupSampler struct {
	pgid         int
	numer, denom uint32
	info         groupRusageInfoV2 // single-owner scratch; no per-member heap allocation
}

func NewProcessGroupSampler(pgid int) (*ProcessGroupSampler, error) {
	if pgid <= 0 {
		return nil, fmt.Errorf("invalid process group")
	}
	var base struct{ numer, denom uint32 }
	code, _, _ := groupMachCall(groupMachTimebaseInfo, uintptr(unsafe.Pointer(&base)), 0, 0, 0, 0, 0)
	if code != 0 || base.numer == 0 || base.denom == 0 {
		return nil, ErrAccountingUnavailable
	}
	return &ProcessGroupSampler{pgid: pgid, numer: base.numer, denom: base.denom}, nil
}

func (s *ProcessGroupSampler) CPUTime() (time.Duration, error) {
	procs, err := unix.SysctlKinfoProcSlice("kern.proc.pgrp", s.pgid)
	if err != nil {
		return 0, err
	}
	if len(procs) == 0 {
		return 0, ErrTreeGone
	}
	var total uint64
	for _, p := range procs {
		code, _, _ := groupMachCall(groupProcPIDRusage, uintptr(p.Proc.P_pid), 2, uintptr(unsafe.Pointer(&s.info)), 0, 0, 0)
		if code != 0 {
			// A partial group is not a zero reading: retain the monitor's last
			// sample and let its bounded error allowance handle process races.
			return 0, ErrAccountingUnavailable
		}
		total += s.info.userTime + s.info.systemTime + s.info.childUserTime + s.info.childSystemTime
	}
	return groupMachDuration(total, s.numer, s.denom), nil
}

func groupMachDuration(ticks uint64, numer, denom uint32) time.Duration {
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

func NewCgroupSampler(path string) (Sampler, error) { return nil, ErrUnsupported }

//go:linkname groupMachCall syscall.syscall6
//go:uintptrescapes
func groupMachCall(fn, a1, a2, a3, a4, a5, a6 uintptr) (uintptr, uintptr, syscall.Errno)

//go:cgo_import_dynamic cpubudget_proc_pid_rusage proc_pid_rusage "/usr/lib/libSystem.B.dylib"
//go:cgo_import_dynamic cpubudget_mach_timebase_info mach_timebase_info "/usr/lib/libSystem.B.dylib"
var groupProcPIDRusage, groupMachTimebaseInfo uintptr
