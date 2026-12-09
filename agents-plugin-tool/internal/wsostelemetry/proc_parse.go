package wsostelemetry

import (
	"fmt"
	"strconv"
	"strings"
)

// Guest counters duplicate user/nice time and must not be added again.
func parseProcCPU(data string) (total, busy uint64, err error) {
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || f[0] != "cpu" {
			continue
		}
		if len(f) < 5 {
			return 0, 0, fmt.Errorf("short aggregate cpu line")
		}
		var idle uint64
		for i := 1; i < len(f) && i <= 8; i++ {
			v, e := strconv.ParseUint(f[i], 10, 64)
			if e != nil {
				return 0, 0, e
			}
			total += v
			if i == 4 || i == 5 {
				idle += v
			}
		}
		return total, total - idle, nil
	}
	return 0, 0, fmt.Errorf("aggregate cpu line unavailable")
}

func parseProcMemory(data string) (total, used uint64, err error) {
	var available uint64
	var foundTotal, foundAvailable bool
	for _, line := range strings.Split(data, "\n") {
		f := strings.Fields(line)
		if len(f) == 0 || (f[0] != "MemTotal:" && f[0] != "MemAvailable:") {
			continue
		}
		if len(f) != 3 || f[2] != "kB" {
			return 0, 0, fmt.Errorf("invalid memory line")
		}
		v, e := strconv.ParseUint(f[1], 10, 64)
		if e != nil || v > ^uint64(0)/1024 {
			return 0, 0, fmt.Errorf("invalid memory value")
		}
		if f[0] == "MemTotal:" {
			total, foundTotal = v*1024, true
		} else {
			available, foundAvailable = v*1024, true
		}
	}
	if !foundTotal || !foundAvailable || total == 0 || available > total {
		return 0, 0, fmt.Errorf("memory totals unavailable")
	}
	return total, total - available, nil
}

// Count whole disks once. Partitions are names consisting of another listed
// device plus optional 'p' and digits (sda1, nvme0n1p2, mmcblk0p1). Exclude
// loop/ram/zram, device-mapper, RAID, optical and floppy devices; their traffic
// either duplicates backing disks or is not physical block disk traffic.
func physicalDisk(name string, devices map[string]struct{}) bool {
	for _, prefix := range []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd"} {
		if strings.HasPrefix(name, prefix) {
			return false
		}
	}
	end := len(name)
	for end > 0 && name[end-1] >= '0' && name[end-1] <= '9' {
		end--
	}
	if end == len(name) {
		return true
	}
	// Check every split in a digit suffix: a listed device may itself end
	// in digits. Parent presence, rather than a guessed device family, wins.
	for i := end; i < len(name); i++ {
		if _, ok := devices[name[:i]]; ok {
			return false
		}
	}
	if end > 0 && name[end-1] == 'p' {
		if _, ok := devices[name[:end-1]]; ok {
			return false
		}
	}
	return true
}

func parseProcDisks(data string) (read, write uint64, err error) {
	lines := strings.Split(data, "\n")
	devices := make(map[string]struct{}, len(lines))
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		if len(f) < 14 {
			return 0, 0, fmt.Errorf("short diskstats line")
		}
		devices[f[2]] = struct{}{}
	}
	for _, line := range lines {
		f := strings.Fields(line)
		if len(f) == 0 || !physicalDisk(f[2], devices) {
			continue
		}
		r, e := strconv.ParseUint(f[5], 10, 64)
		if e != nil {
			return 0, 0, e
		}
		w, e := strconv.ParseUint(f[9], 10, 64)
		if e != nil {
			return 0, 0, e
		}
		read += r * 512
		write += w * 512
	}
	return read, write, nil
}
