//go:build linux

package wslock

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

var usageClockTicks = sync.OnceValues(func() (uint64, error) {
	data, err := os.ReadFile("/proc/self/auxv")
	if err != nil {
		return 0, err
	}
	width := int(unsafe.Sizeof(uintptr(0)))
	for i := 0; i+2*width <= len(data); i += 2 * width {
		word := func(b []byte) uint64 {
			if width == 8 {
				return binary.NativeEndian.Uint64(b)
			}
			return uint64(binary.NativeEndian.Uint32(b))
		}
		if word(data[i:]) == 17 && word(data[i+width:]) > 0 { // AT_CLKTCK
			return word(data[i+width:]), nil
		}
	}
	return 0, errors.New("wslock: AT_CLKTCK unavailable")
})

func readUsage(peers []usagePeer, readings []UsageReading) {
	targets := make(map[int][]int)
	for i, p := range peers {
		if p.domain == nil {
			continue
		}
		d, ok := p.domain.(*linuxDomain)
		if !ok {
			readings[i].Unavailable = UsageUnsupported
			continue
		}
		d.mu.Lock()
		id, closed, uncertain := d.identity, d.closed, d.uncertain
		d.mu.Unlock()
		readings[i].Unavailable = UsageNoHandle
		if closed || uncertain {
			continue
		}
		st, err := linuxReadProcStat(id.PID)
		// Like scanLinuxProcPass, an absent leader can leave live session
		// members. A reused leader or an unreadable identity cannot be trusted.
		if err == nil && st.start != id.Start {
			continue
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, unix.ESRCH) {
			if errors.Is(err, os.ErrPermission) {
				readings[i].Unavailable = UsageAccessDenied
			}
			continue
		}
		targets[id.PID] = append(targets[id.PID], i)
	}
	if len(targets) == 0 {
		return
	}
	hz, err := usageClockTicks()
	if err != nil {
		return
	}
	proc, err := os.Open("/proc")
	if err != nil {
		return
	}
	names, err := directoryNames(proc)
	_ = proc.Close()
	if err != nil {
		return
	}
	sampleLinuxUsage(targets, readings, names, hz, unix.Getsid, os.ReadFile)
	// No pidfd is borrowed by the proc walk. If Close completed during it,
	// discard those counters rather than returning a live-looking closed peer.
	for _, indices := range targets {
		for _, i := range indices {
			d := peers[i].domain.(*linuxDomain)
			d.mu.Lock()
			if d.closed {
				readings[i] = UsageReading{Attempt: peers[i].attempt, Unavailable: UsageNoHandle}
			}
			d.mu.Unlock()
		}
	}
}

// sampleLinuxUsage consumes a single directory listing for every target session.
// Unlike the fencing scanner it neither retries nor proves emptiness: telemetry
// is approximate, and disappearing processes are simply omitted.
func sampleLinuxUsage(targets map[int][]int, readings []UsageReading, names []string, hz uint64,
	getsid func(int) (int, error), read func(string) ([]byte, error),
) {
	for _, name := range names {
		pid, err := strconv.Atoi(name)
		if err != nil || pid <= 0 {
			continue
		}
		sid, err := getsid(pid)
		indices := targets[sid]
		if err != nil || len(indices) == 0 {
			continue
		}
		data, err := read("/proc/" + name + "/stat")
		if err != nil {
			continue
		}
		st, cpu, rss, err := parseLinuxUsageStat(data, hz)
		if err != nil || st.sid != sid || st.isDead() {
			continue
		}
		var rb, wb uint64
		if data, err := read("/proc/" + name + "/io"); err == nil {
			rb, wb = parseLinuxUsageIO(data)
		}
		for _, i := range indices {
			r := &readings[i]
			r.Unavailable = ""
			r.CPU += cpu
			r.MemBytes += rss
			r.ReadBytes += rb
			r.WriteBytes += wb
			r.Procs++
		}
	}
}

func parseLinuxUsageStat(data []byte, hz uint64) (linuxProcStat, time.Duration, uint64, error) {
	st, err := parseLinuxProcStat(data)
	if err != nil {
		return st, 0, 0, err
	}
	fields := strings.Fields(string(data[bytes.LastIndexByte(data, ')')+1:]))
	if len(fields) <= 21 || hz == 0 {
		return st, 0, 0, errors.New("wslock: truncated usage stat or invalid clock")
	}
	var ticks uint64
	for _, index := range []int{11, 12, 13, 14} {
		v, err := strconv.ParseUint(fields[index], 10, 64)
		if err != nil {
			return st, 0, 0, err
		}
		ticks += v
	}
	rss, err := strconv.ParseInt(fields[21], 10, 64)
	if err != nil {
		return st, 0, 0, err
	}
	cpu := time.Duration(ticks/hz)*time.Second + time.Duration(ticks%hz)*time.Second/time.Duration(hz)
	return st, cpu, uint64(max(rss, 0)) * uint64(os.Getpagesize()), nil
}

func parseLinuxUsageIO(data []byte) (read, written uint64) {
	for _, line := range strings.Split(string(data), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		switch f[0] {
		case "read_bytes:":
			read, _ = strconv.ParseUint(f[1], 10, 64)
		case "write_bytes:":
			written, _ = strconv.ParseUint(f[1], 10, 64)
		}
	}
	return
}
