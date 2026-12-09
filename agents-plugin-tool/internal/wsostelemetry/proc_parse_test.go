package wsostelemetry

import (
	"fmt"
	"strings"
	"testing"
)

func TestParseProcCPU(t *testing.T) {
	for _, tc := range []struct {
		name, data  string
		total, busy uint64
		ok          bool
	}{
		{"aggregate", "intr 5\ncpu 100 20 30 400 50 10 10 0 99 99\ncpu0 1000 0 0 0", 620, 170, true},
		{"old fields", "cpu 1 2 3 4", 10, 6, true},
		{"tabs", "cpu\t1 2 3 4 5 6 7 8", 36, 27, true},
		{"missing", "cpu0 1 2 3 4", 0, 0, false},
		{"short", "cpu 1 2", 0, 0, false},
		{"invalid", "cpu 1 2 nope 4", 0, 0, false},
		{"negative", "cpu 1 2 3 -4", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total, busy, err := parseProcCPU(tc.data)
			if (err == nil) != tc.ok {
				t.Fatalf("err: %v", err)
			}
			if tc.ok && (total != tc.total || busy != tc.busy) {
				t.Fatalf("got %d/%d want %d/%d", total, busy, tc.total, tc.busy)
			}
		})
	}
}

func TestParseProcMemory(t *testing.T) {
	for _, tc := range []struct {
		name, data  string
		total, used uint64
		ok          bool
	}{
		{"normal", "MemTotal: 1000 kB\nMemFree: 200 kB\nMemAvailable: 400 kB\nCached: 100 kB", 1024000, 614400, true},
		{"reordered", "MemAvailable:\t0 kB\nMemTotal: 100 kB", 102400, 102400, true},
		{"missing total", "MemAvailable: 5 kB", 0, 0, false},
		{"missing available", "MemTotal: 5 kB", 0, 0, false},
		{"zero total", "MemTotal: 0 kB\nMemAvailable: 0 kB", 0, 0, false},
		{"over total", "MemTotal: 5 kB\nMemAvailable: 6 kB", 0, 0, false},
		{"bad number", "MemTotal: x kB\nMemAvailable: 0 kB", 0, 0, false},
		{"overflow", "MemTotal: 18446744073709551615 kB\nMemAvailable: 0 kB", 0, 0, false},
		{"bad unit", "MemTotal: 5 MB\nMemAvailable: 0 kB", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			total, used, err := parseProcMemory(tc.data)
			if (err == nil) != tc.ok {
				t.Fatalf("err: %v", err)
			}
			if tc.ok && (total != tc.total || used != tc.used) {
				t.Fatalf("got %d/%d want %d/%d", total, used, tc.total, tc.used)
			}
		})
	}
}

func diskLine(name string, read, write uint64) string {
	return fmt.Sprintf("8 0 %s 1 2 %d 4 5 6 %d 8 9 10 11", name, read, write)
}

func TestPhysicalDiskFilter(t *testing.T) {
	devices := map[string]struct{}{}
	for _, name := range []string{
		"sda", "sda1", "sda12",
		"nvme0n1", "nvme0n1p2", "nvme0n10", "nvme0n10p1",
		"mmcblk0", "mmcblk0p1", "mmcblk1", "mmcblk10", "mmcblk10p1",
		"vda", "vda1", "disk1", "disk12", "disk1p2",
	} {
		devices[name] = struct{}{}
	}
	for _, tc := range []struct {
		name     string
		physical bool
	}{
		{"sda", true}, {"sda1", false}, {"sda12", false},
		{"nvme0n1", true}, {"nvme0n1p2", false}, {"nvme0n10", true}, {"nvme0n10p1", false},
		{"mmcblk0", true}, {"mmcblk0p1", false}, {"mmcblk1", true}, {"mmcblk10", true}, {"mmcblk10p1", false},
		{"vda", true}, {"vda1", false},
		{"loop0", false}, {"ram1", false}, {"zram0", false}, {"dm-0", false},
		{"md0", false}, {"sr0", false}, {"fd0", false}, {"sdb2", true},
		{"disk1", true}, {"disk12", true}, {"disk1p2", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := physicalDisk(tc.name, devices); got != tc.physical {
				t.Fatalf("physical %v want %v", got, tc.physical)
			}
		})
	}
}

func TestParseProcDisks(t *testing.T) {
	fixture := strings.Join([]string{
		diskLine("sda1", 9999, 9999), // Parent appears later in the listing.
		diskLine("nvme0n1p2", 9999, 9999), diskLine("mmcblk0p1", 9999, 9999),
		diskLine("sda", 10, 20), diskLine("nvme0n1", 30, 40), diskLine("mmcblk0", 50, 60),
		diskLine("loop0", 9999, 9999), diskLine("ram0", 9999, 9999), diskLine("zram0", 9999, 9999),
		diskLine("dm-0", 9999, 9999), diskLine("md0", 9999, 9999), diskLine("sr0", 9999, 9999), diskLine("fd0", 9999, 9999),
	}, "\n")
	multiDigit := strings.Join([]string{
		diskLine("nvme0n1", 10, 20),
		diskLine("nvme0n10", 30, 40),
		diskLine("nvme0n10p1", 9999, 9999),
		diskLine("mmcblk1", 50, 60),
		diskLine("mmcblk10", 70, 80),
		diskLine("mmcblk10p1", 9999, 9999),
		diskLine("sda", 90, 100),
		diskLine("sda1", 9999, 9999),
		diskLine("sda12", 9999, 9999),
	}, "\n")
	for _, tc := range []struct {
		name, data  string
		read, write uint64
		ok          bool
	}{
		{"physical totals", fixture, 90 * 512, 120 * 512, true},
		{"multi-digit whole disks", multiDigit, 250 * 512, 300 * 512, true},
		{"empty", "\n", 0, 0, true},
		{"short", "8 0 sda 1", 0, 0, false},
		{"bad read", "8 0 sda 1 2 x 4 5 6 7 8 9 10 11", 0, 0, false},
		{"bad write", "8 0 sda 1 2 3 4 5 6 x 8 9 10 11", 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, w, err := parseProcDisks(tc.data)
			if (err == nil) != tc.ok {
				t.Fatalf("err: %v", err)
			}
			if tc.ok && (r != tc.read || w != tc.write) {
				t.Fatalf("got %d/%d want %d/%d", r, w, tc.read, tc.write)
			}
		})
	}
}
