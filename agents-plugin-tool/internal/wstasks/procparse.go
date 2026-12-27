package wstasks

import (
	"bytes"
	"encoding/binary"
	"math"
	"strings"
	"time"
)

// This file decodes Linux /proc data without calling Linux, so its tests run on
// every host. The decoders keep no reference to the buffers they read.

// maxProcCores is above CONFIG_NR_CPUS of every mainline configuration.
const maxProcCores = 1 << 14

// procUint accepts only a plain decimal number.
func procUint(b []byte) (uint64, bool) {
	if len(b) == 0 {
		return 0, false
	}
	var n uint64
	for _, c := range b {
		d := uint64(c - '0')
		if d > 9 || n > (math.MaxUint64-d)/10 {
			return 0, false
		}
		n = n*10 + d
	}
	return n, true
}

// procField cuts the next field of a line. It is empty at the end of the line.
func procField(b []byte) (field, rest []byte) {
	b = bytes.TrimLeft(b, " \t\n")
	if end := bytes.IndexAny(b, " \t\n"); end >= 0 {
		return b[:end], b[end:]
	}
	return b, nil
}

// procCores reads the cpuN lines of /proc/stat. The index is the kernel's CPU
// number. Offline CPUs have no line, so they stay in the result with a zero
// total and do not shift the CPUs after them.
func procCores(b []byte, sizeHint int) []cpuTicks {
	cores := make([]cpuTicks, 0, sizeHint)
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		name, line := procField(line)
		number, ok := bytes.CutPrefix(name, []byte("cpu"))
		if !ok {
			break // the CPU lines come first
		}
		if len(number) == 0 {
			continue // sum of all CPUs
		}
		id, ok := procUint(number)
		if !ok || id >= maxProcCores {
			return nil
		}
		// user, nice, system, idle, iowait, irq, softirq and steal. The guest
		// fields after them are already part of user and nice.
		var c cpuTicks
		for i := 0; i < 8; i++ {
			var field []byte
			if field, line = procField(line); len(field) == 0 && i > 3 {
				break
			}
			n, ok := procUint(field)
			if !ok {
				return nil
			}
			c.total += n
			if i != 3 && i != 4 {
				c.busy += n
			}
		}
		if missing := int(id) + 1 - len(cores); missing > 0 {
			cores = append(cores, make([]cpuTicks, missing)...)
		}
		cores[id] = c
	}
	if len(cores) == 0 {
		return nil
	}
	return cores
}

// procSwap reads /proc/meminfo. A host without swap is a measured zero.
func procSwap(b []byte) (total, used uint64, ok bool) {
	var free uint64
	var totalOK, freeOK bool
	for len(b) > 0 && !(totalOK && freeOK) {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		name, line := procField(line)
		switch string(name) {
		case "SwapTotal:":
			total, totalOK = procKiB(line)
		case "SwapFree:":
			free, freeOK = procKiB(line)
		}
	}
	if !totalOK || !freeOK || free > total {
		return 0, 0, false
	}
	return total, total - free, true
}

func procKiB(b []byte) (uint64, bool) {
	value, rest := procField(b)
	unit, _ := procField(rest)
	n, ok := procUint(value)
	if !ok || string(unit) != "kB" || n > math.MaxUint64/1024 {
		return 0, false
	}
	return n * 1024, true
}

type linkKind uint8

const (
	linkVirtual  linkKind = iota // or unknown
	linkHardware                 // backed by a device
	linkCovered                  // its bytes are part of another hardware link
)

// procNetwork adds the byte counters of the hardware links in /proc/net/dev.
// Bridges, bonds, VLANs, tunnels and container links repeat the same traffic, so
// they are left out. A container normally has no hardware link. Its own uplink
// counts instead. Without either kind the result is unavailable and not a
// measured zero.
func procNetwork(b []byte, kindOf func(name []byte) linkKind) (rx, tx uint64, ok bool) {
	hardware := false
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		// Old kernels put no space after the colon. The two header lines have none.
		colon := bytes.LastIndexByte(line, ':')
		if colon < 0 {
			continue
		}
		name := bytes.TrimSpace(line[:colon])
		switch kindOf(name) {
		case linkCovered:
			continue
		case linkHardware:
			if !hardware {
				// Drop the virtual links added so far.
				rx, tx, hardware = 0, 0, true
			}
		default:
			if hardware || repeatsTraffic(name) {
				continue
			}
		}
		line = line[colon+1:]
		for i := 0; i <= 8; i++ {
			var field []byte
			field, line = procField(line)
			if i != 0 && i != 8 {
				continue
			}
			n, valid := procUint(field)
			if !valid {
				return 0, 0, false
			}
			if i == 0 {
				rx += n
			} else {
				tx += n
			}
		}
		ok = true
	}
	return rx, tx, ok
}

// Usual names of links whose bytes also cross another link, or never leave the
// host. tap is not here: it is the only uplink of many rootless containers.
var virtualLinks = []string{
	"bond", "br-", "cali", "cni", "docker", "dummy", "flannel", "ifb", "lxcbr", "lxdbr", "podman",
	"team", "tun", "veth", "virbr", "vlan", "vnet", "vxlan", "wg",
}

func repeatsTraffic(name []byte) bool {
	// VLANs are usually named after their parent, like eth0.100.
	if string(name) == "lo" || bytes.IndexByte(name, '.') >= 0 {
		return true
	}
	for _, prefix := range virtualLinks {
		if len(name) >= len(prefix) && string(name[:len(prefix)]) == prefix {
			return true
		}
	}
	return false
}

// procStat holds the used fields of /proc/<pid>/stat.
type procStat struct {
	name               string
	state              string
	ppid, sid, threads int
	cpuTicks, start    uint64 // in USER_HZ
	rssPages           uint64
	released           bool // the kernel already dropped the process's accounting
}

func parseProcStat(b []byte) (procStat, bool) {
	// The name may contain spaces, parentheses and line breaks.
	open, end := bytes.IndexByte(b, '('), bytes.LastIndexByte(b, ')')
	if open < 0 || end < open {
		return procStat{}, false
	}
	st := procStat{}
	rest := b[end+1:]
	for field := 3; field <= 24; field++ {
		var value []byte
		value, rest = procField(rest)
		switch field {
		case 3:
			if len(value) != 1 {
				return procStat{}, false
			}
			st.state = procState(value[0])
			continue
		case 6:
			// A process that is being reaped has session -1 and zero counters.
			if string(value) == "-1" {
				st.released = true
				continue
			}
		case 4, 14, 15, 20, 22, 24:
		default:
			continue
		}
		n, ok := procUint(value)
		if !ok || field <= 20 && n > math.MaxInt64 {
			return procStat{}, false
		}
		switch field {
		case 4:
			st.ppid = int(n)
		case 6:
			st.sid = int(n)
		case 14, 15:
			// User time already contains guest time. The children's time in
			// the next fields belongs to other processes.
			st.cpuTicks += n
		case 20:
			st.threads = int(n)
		case 22:
			st.start = n
		case 24:
			st.rssPages = n
		}
	}
	st.name = strings.ToValidUTF8(string(b[open+1:end]), "")
	return st, true
}

// procState maps the state letter (fs/proc/array.c).
func procState(c byte) string {
	switch c {
	case 'R':
		return "running"
	case 'S':
		return "sleeping"
	case 'D':
		return "disk sleep"
	case 'T', 't':
		return "stopped"
	case 'Z':
		return "zombie"
	case 'X', 'x':
		return "dead"
	case 'I':
		return "idle"
	case 'P':
		return "parked"
	}
	return ""
}

func procCPUTime(ticks, hz uint64) (time.Duration, bool) {
	const limit = math.MaxInt64/uint64(time.Second) - 1
	if hz == 0 || hz > uint64(time.Second) || ticks/hz > limit {
		return 0, false
	}
	return time.Duration(ticks/hz*uint64(time.Second) + ticks%hz*uint64(time.Second)/hz), true
}

// procIO reads the storage counters of /proc/<pid>/io. rchar and wchar are not
// used because they include pipes, terminals and the page cache.
func procIO(b []byte) (read, write uint64, ok bool) {
	var readOK, writeOK bool
	for len(b) > 0 {
		var line []byte
		line, b, _ = bytes.Cut(b, []byte{'\n'})
		name, line := procField(line)
		value, _ := procField(line)
		switch string(name) {
		case "read_bytes:":
			read, readOK = procUint(value)
		case "write_bytes:":
			write, writeOK = procUint(value)
		}
	}
	if !readOK || !writeOK {
		return 0, 0, false
	}
	return read, write, true
}

// Offsets in struct linux_dirent64, the same on every architecture.
const (
	direntLength = 16
	direntName   = 19
)

// nextDirent cuts one entry name from a getdents64 buffer. ok is false at the
// end of the buffer.
func nextDirent(b []byte) (name, rest []byte, ok bool) {
	if len(b) < direntName {
		return nil, nil, false
	}
	size := int(binary.NativeEndian.Uint16(b[direntLength:]))
	if size < direntName || size > len(b) {
		return nil, nil, false
	}
	name = b[direntName:size]
	if end := bytes.IndexByte(name, 0); end >= 0 {
		name = name[:end]
	}
	return name, b[size:], true
}

// direntPIDs appends a row for each process directory in a /proc listing.
func direntPIDs(out []processReading, b []byte) []processReading {
	for {
		name, rest, ok := nextDirent(b)
		if !ok {
			return out
		}
		if pid, ok := procUint(name); ok && pid > 0 && pid <= math.MaxInt32 {
			out = append(out, processReading{pid: int(pid)})
		}
		b = rest
	}
}

// direntCount counts the numeric names, which are the open descriptors in a
// /proc/<pid>/fd listing.
func direntCount(b []byte) (n int) {
	for {
		name, rest, ok := nextDirent(b)
		if !ok {
			return n
		}
		if _, ok := procUint(name); ok {
			n++
		}
		b = rest
	}
}
