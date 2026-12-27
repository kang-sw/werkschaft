package wstasks

import (
	"encoding/binary"
	"math"
	"time"
)

// This file decodes Windows data without calling Windows, so its tests run on
// every host. The layouts are those of the 64-bit release targets.

const (
	// SYSTEM_PROCESSOR_PERFORMANCE_INFORMATION: IdleTime, KernelTime, UserTime,
	// DpcTime and InterruptTime, then a 32-bit count with padding.
	winCoreSize   = 48
	winCoreIdle   = 0
	winCoreKernel = 8
	winCoreUser   = 16

	// MIB_IF_TABLE2 is a 32-bit count, aligned to 8 bytes, and MIB_IF_ROW2 rows.
	winIfTableHeader = 8
	winIfRowSize     = 1352
	winIfType        = 1128
	winIfFlags       = 1152 // InterfaceAndOperStatusFlags
	winIfInOctets    = 1208
	winIfOutOctets   = 1280

	winIfHardware = 1 << 0 // HardwareInterface
	winIfFilter   = 1 << 1 // FilterInterface

	// ipifcons.h interface types.
	winIfEthernet = 6
	winIfWLAN     = 71
)

// winCores appends the processors of one processor group to cores.
func winCores(cores []cpuTicks, b []byte) ([]cpuTicks, bool) {
	if len(b) == 0 || len(b)%winCoreSize != 0 {
		return nil, false
	}
	for ; len(b) > 0; b = b[winCoreSize:] {
		idle := binary.LittleEndian.Uint64(b[winCoreIdle:])
		// Kernel time already contains idle, DPC and interrupt time.
		total := binary.LittleEndian.Uint64(b[winCoreKernel:]) + binary.LittleEndian.Uint64(b[winCoreUser:])
		if idle > total {
			return nil, false
		}
		cores = append(cores, cpuTicks{total: total, busy: total - idle})
	}
	return cores, true
}

// winNetwork adds the byte counters of the hardware interfaces. The table
// repeats their traffic for each NDIS filter layer, team, virtual switch and
// tunnel above them, so those rows are left out. Some virtual machines and
// containers have no hardware row. Their Ethernet and WLAN rows count instead.
// Without either kind the result is unavailable and not a measured zero.
func winNetwork(b []byte) (rx, tx uint64, ok bool) {
	if len(b) < winIfTableHeader {
		return 0, 0, false
	}
	count := uint64(binary.LittleEndian.Uint32(b))
	b = b[winIfTableHeader:]
	if uint64(len(b)) != count*winIfRowSize {
		return 0, 0, false
	}
	hardware := false
	for ; len(b) > 0; b = b[winIfRowSize:] {
		flags := b[winIfFlags]
		if flags&winIfFilter != 0 {
			continue
		}
		if flags&winIfHardware != 0 {
			if !hardware {
				// Drop the virtual rows added so far.
				rx, tx, hardware = 0, 0, true
			}
		} else {
			kind := binary.LittleEndian.Uint32(b[winIfType:])
			if hardware || kind != winIfEthernet && kind != winIfWLAN {
				continue
			}
		}
		rx += binary.LittleEndian.Uint64(b[winIfInOctets:])
		tx += binary.LittleEndian.Uint64(b[winIfOutOctets:])
		ok = true
	}
	return rx, tx, ok
}

// winPagefiles sums ENUM_PAGE_FILE_INFORMATION records, which count pages.
type winPagefiles struct {
	total, used uint64
}

func (p *winPagefiles) add(total, used uint64) {
	p.total += total
	p.used += used
}

// bytes reports a host without pagefiles as a measured zero.
func (p winPagefiles) bytes(pageSize uint64) (total, used uint64, ok bool) {
	if pageSize == 0 || p.used > p.total || p.total > math.MaxUint64/pageSize {
		return 0, 0, false
	}
	return p.total * pageSize, p.used * pageSize, true
}

// winFiletime joins the halves of a FILETIME, in units of 100 ns.
func winFiletime(high, low uint32) uint64 {
	return uint64(high)<<32 | uint64(low)
}

func winCPUTime(kernel, user uint64) (time.Duration, bool) {
	const limit = math.MaxInt64 / 100
	if kernel > limit || user > limit-kernel {
		return 0, false
	}
	return time.Duration(kernel+user) * 100, true
}

// winPIDReused reports whether the process opened for a snapshot row may be a
// later one that took over the pid. listing is the time just before the
// snapshot and now the time after the open. A creation time beyond now is not
// reuse: it means that the wall clock was set back while the process ran.
func winPIDReused(created, listing, now uint64) bool {
	return created >= listing && created <= now
}
