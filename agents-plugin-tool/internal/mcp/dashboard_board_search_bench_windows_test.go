//go:build timing && windows

package mcp

import (
	"golang.org/x/sys/windows"
	"testing"
	"unsafe"
)

// Win32 process-wide counters include SQLite's VFS, unlike wsstate wrappers.
// OtherOperationCount includes opens, closes, metadata and control operations;
// it cannot be interpreted as an exact open count or board-path attribution.
func boardSearchBenchProcess(b testing.TB) boardSearchBenchCounters {
	b.Helper()
	var io struct{ Read, Write, Other, ReadBytes, WriteBytes, OtherBytes uint64 }
	kernel := windows.NewLazySystemDLL("kernel32.dll")
	getIO := kernel.NewProc("GetProcessIoCounters")
	r, _, err := getIO.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&io)))
	if r == 0 {
		b.Fatalf("GetProcessIoCounters: %v", err)
	}
	var mem struct {
		Size, Faults                                                                                                     uint32
		PeakWorkingSet, WorkingSet, QuotaPeakPaged, QuotaPaged, QuotaPeakNonPaged, QuotaNonPaged, Pagefile, PeakPagefile uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	getMemory := windows.NewLazySystemDLL("psapi.dll").NewProc("GetProcessMemoryInfo")
	r, _, err = getMemory.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size))
	if r == 0 {
		b.Fatalf("GetProcessMemoryInfo: %v", err)
	}
	return boardSearchBenchCounters{rss: int64(mem.WorkingSet), readOps: io.Read, writeOps: io.Write, otherOps: io.Other, readBytes: io.ReadBytes, writeBytes: io.WriteBytes}
}
