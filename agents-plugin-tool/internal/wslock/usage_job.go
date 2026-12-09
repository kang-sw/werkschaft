package wslock

import (
	"errors"
	"syscall"
)

// These Win32 ABI values live here so the pure decoding/growth rules can be
// tested on every host without loading native APIs.
func jobUsageReason(err error) string {
	const errorAccessDenied syscall.Errno = 5
	if errors.Is(err, errorAccessDenied) {
		return UsageAccessDenied
	}
	return UsageNoHandle
}

func jobUsageBreakaway(flags uint32) bool {
	const breakawayOK, silentBreakawayOK = 0x800, 0x1000
	return flags&(breakawayOK|silentBreakawayOK) != 0
}

// JobObjectBasicProcessIdList starts with two DWORD counts, then ULONG_PTR IDs.
func jobPIDBufferWords(current, assigned, pointerBytes int) int {
	return max(current*2, (8+assigned*pointerBytes+pointerBytes-1)/pointerBytes)
}
