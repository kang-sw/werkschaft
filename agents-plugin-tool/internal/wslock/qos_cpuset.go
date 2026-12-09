package wslock

import "encoding/binary"

const (
	cpuSetRecordHeaderSize = 8
	cpuSetEntryMinSize     = 20
	cpuSetTypeCPU          = 0
)

// parsePCoreCpuSetBuffer parses a Windows SYSTEM_CPU_SET_INFORMATION buffer
// without syscalls so hybrid P-core detection can be verified cross-platform.
//
// Each record has Size@0 (uint32) and Type@4 (uint32); records with Type == 0
// carry Group@12 (uint16), LogicalProcessorIndex@14 (uint8), and
// EfficiencyClass@18 (uint8). On hybrid single-group machines (<64 logical
// CPUs) it returns the bitmask of logical processors whose EfficiencyClass
// equals the observed maximum. Homogeneous CPUs return (0, false, "") so
// automatic affinity remains silent; multi-group, >=64 logical CPUs, or
// malformed buffers fail open with a non-empty reason.
func parsePCoreCpuSetBuffer(buf []byte) (mask uint64, hybrid bool, reason string) {
	if len(buf) == 0 {
		return 0, false, "empty CPU set buffer"
	}

	seen := false
	var logicalMask uint64
	minEff := 256
	maxEff := -1
	off := 0
	for off < len(buf) {
		if off+cpuSetRecordHeaderSize > len(buf) {
			return 0, false, "truncated CPU set buffer header"
		}
		size := binary.LittleEndian.Uint32(buf[off : off+4])
		recType := binary.LittleEndian.Uint32(buf[off+4 : off+8])
		if size < cpuSetRecordHeaderSize || uint64(off)+uint64(size) > uint64(len(buf)) {
			return 0, false, "malformed CPU set record size"
		}
		if recType == cpuSetTypeCPU {
			if size < cpuSetEntryMinSize {
				return 0, false, "truncated CPU set entry"
			}
			group := binary.LittleEndian.Uint16(buf[off+12 : off+14])
			lp := buf[off+14]
			eff := int(buf[off+18])
			if group != 0 || lp >= 64 {
				return 0, false, "multi-group or >=64 logical CPUs; skipping P-core affinity"
			}
			seen = true
			logicalMask |= uint64(1) << lp
			if eff > maxEff {
				maxEff = eff
			}
			if eff < minEff {
				minEff = eff
			}
		}
		off += int(size)
	}

	if !seen {
		return 0, false, "no CPU set entries found"
	}
	if maxEff == minEff {
		return 0, false, ""
	}
	if logicalMask == ^uint64(0) {
		return 0, false, "multi-group or >=64 logical CPUs; skipping P-core affinity"
	}

	off = 0
	for off < len(buf) {
		size := binary.LittleEndian.Uint32(buf[off : off+4])
		recType := binary.LittleEndian.Uint32(buf[off+4 : off+8])
		if recType == cpuSetTypeCPU {
			lp := buf[off+14]
			eff := int(buf[off+18])
			if eff == maxEff {
				mask |= uint64(1) << lp
			}
		}
		off += int(size)
	}
	if mask == 0 {
		return 0, false, "empty P-core affinity mask"
	}
	return mask, true, ""
}

// selectFirstNBits returns a bitmask containing up to n lowest-order set bits
// from base. Selecting bit-by-bit preserves non-contiguous CPU sets (such as
// upper-bit P-cores) and clamps cleanly when n exceeds popcount(base) or 64.
func selectFirstNBits(base uint64, n int) uint64 {
	if n <= 0 || base == 0 {
		return 0
	}
	var out uint64
	for i := 0; i < n && base != 0; i++ {
		lsb := base & -base
		out |= lsb
		base &^= lsb
	}
	return out
}

func capAffinityMask(base uint64, maxCPU int) uint64 {
	if maxCPU <= 0 || base == 0 {
		return base
	}
	return selectFirstNBits(base, maxCPU)
}
