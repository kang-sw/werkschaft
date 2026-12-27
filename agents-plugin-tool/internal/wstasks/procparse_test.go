package wstasks

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestTaskLinuxCores(t *testing.T) {
	// CPU 1 and 3 are offline. CPU 2 ran a guest: its 5000 guest ticks are part
	// of user already, and 300 guest_nice ticks are part of nice.
	stat := "cpu  17000 700 2300 81000 900 30 70 100 5000 300\n" +
		"cpu0 10000 300 2000 40000 500 20 50 0 0 0\n" +
		"cpu2 7000 400 300 41000 400 10 20 100 5000 300\n" +
		"cpu4 1 2 3 4\n" + // the fields of the first kernels
		"intr 9203847 0 9 0\nctxt 1990473\nbtime 1766793600\ncpu9 1 1 1 1\n"
	want := []cpuTicks{
		{total: 52870, busy: 12370},
		{},
		{total: 49230, busy: 7830},
		{},
		{total: 10, busy: 6},
	}
	if got := procCores([]byte(stat), 0); !slices.Equal(got, want) {
		t.Errorf("cores = %+v, want %+v", got, want)
	}
	for name, bad := range map[string]string{
		"empty":          "",
		"aggregate only": "cpu  1 2 3 4\nintr 1\n",
		"short line":     "cpu0 1 2 3\n",
		"bad value":      "cpu0 1 2 x 4\n",
		"bad number":     "cpux 1 2 3 4\n",
		"huge number":    "cpu4294967295 1 2 3 4\n",
	} {
		if got := procCores([]byte(bad), 0); got != nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}

func TestTaskLinuxSwap(t *testing.T) {
	for _, tt := range []struct {
		name, data  string
		total, used uint64
		ok          bool
	}{
		{"used", "MemTotal: 16000 kB\nSwapCached: 7 kB\nSwapTotal:       8388604 kB\nSwapFree:        8000000 kB\nDirty: 1 kB\n", 8388604 << 10, 388604 << 10, true},
		{"no swap", "SwapTotal: 0 kB\nSwapFree: 0 kB\n", 0, 0, true},
		{"missing", "MemTotal: 16000 kB\n", 0, 0, false},
		{"free missing", "SwapTotal: 10 kB\n", 0, 0, false},
		{"free over total", "SwapTotal: 10 kB\nSwapFree: 11 kB\n", 0, 0, false},
		{"unit", "SwapTotal: 10 MB\nSwapFree: 1 MB\n", 0, 0, false},
		{"overflow", "SwapTotal: 18446744073709551615 kB\nSwapFree: 0 kB\n", 0, 0, false},
	} {
		if total, used, ok := procSwap([]byte(tt.data)); total != tt.total || used != tt.used || ok != tt.ok {
			t.Errorf("%s: got %d, %d, %v", tt.name, total, used, ok)
		}
	}
}

const netDevHeader = "Inter-|   Receive                                                |  Transmit\n" +
	" face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed\n"

func TestTaskLinuxNetwork(t *testing.T) {
	kinds := map[string]linkKind{
		"enp3s0": linkHardware, "wlan0": linkHardware, "idle0": linkHardware, "vf0": linkCovered,
	}
	kindOf := func(name []byte) linkKind { return kinds[string(name)] }
	const (
		loopback = "    lo:     700       7    0    0    0     0          0         0      700       7    0    0    0     0       0          0\n"
		uplink   = "  eth0: 4000000000    11    1    0    0     0          0        12 9000000000    13    0    0    0     0       0          0\n"
		tap      = "  tap0:      30       1    0    0    0     0          0         0       40       1    0    0    0     0       0          0\n"
	)
	ignored := loopback
	for _, name := range []string{"docker0", "br-0a1b", "veth12", "eth0.100", "bond0", "wg0", "tun0"} {
		ignored += name + ": 50 1 0 0 0 0 0 0 60 1 0 0 0 0 0 0\n"
	}
	for _, tt := range []struct {
		name, data string
		rx, tx     uint64
		ok         bool
	}{
		// Virtual links lose on both sides of the hardware links.
		{"hardware", ignored + uplink +
			"enp3s0:21474836480 1 0 0 0 0 0 9 25769803776 1 0 0 0 0 0 0\n" + // no space
			" wlan0: 1 1 0 0 0 0 0 0 2 1 0 0 0 0 0 0\n" +
			"   vf0: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0\n" + tap, 21474836481, 25769803778, true},
		{"idle hardware", uplink + " idle0: 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0 0\n" + tap, 0, 0, true},
		{"container", ignored + uplink, 4000000000, 9000000000, true},
		{"rootless container", loopback + tap, 30, 40, true},
		{"no uplink", ignored, 0, 0, false},
		{"no links", "", 0, 0, false},
		{"cut line", uplink + " wlan0: 1 1 0 0\n", 0, 0, false},
		{"bad value", uplink + " wlan0: x 1 0 0 0 0 0 0 2 1 0 0 0 0 0 0\n", 0, 0, false},
	} {
		if rx, tx, ok := procNetwork([]byte(netDevHeader+tt.data), kindOf); rx != tt.rx || tx != tt.tx || ok != tt.ok {
			t.Errorf("%s: got %d, %d, %v", tt.name, rx, tx, ok)
		}
	}
}

// linuxStat builds a stat line with a distinct value in every unused field.
func linuxStat(name, sid string) string {
	return "4242 (" + name + ") S 17 4242 " + sid + " 34816 -1 4194560 901 902 903 904 " +
		"1500 250 70000 80000 20 0 12 0 987654 1073741824 2560 18446744073709551615 1 2 3 4 5 0 0 0 0 0 0 17 3 0 0 0 600 700\n"
}

func TestTaskLinuxStat(t *testing.T) {
	want := procStat{state: "sleeping", ppid: 17, sid: 4100, threads: 12, cpuTicks: 1750, start: 987654, rssPages: 2560}
	for raw, name := range map[string]string{
		"ws-mcp":            "ws-mcp",
		"tmux: (a) S 1 2":   "tmux: (a) S 1 2",
		") R 1\n(x":         ") R 1\n(x",
		"":                  "",
		"abcdefghijklm\xc3": "abcdefghijklm", // cut rune
	} {
		want.name = name
		if got, ok := parseProcStat([]byte(linuxStat(raw, "4100"))); !ok || got != want {
			t.Errorf("%q = %+v, %v, want %+v", raw, got, ok, want)
		}
	}
	if got, ok := parseProcStat([]byte(linuxStat("gone", "-1"))); !ok || !got.released || got.sid != 0 {
		t.Errorf("released process = %+v, %v", got, ok)
	}
	good := linuxStat("a", "1")
	for name, bad := range map[string]string{
		"empty":     "",
		"no name":   "1 S 1 1 1",
		"cut":       good[:strings.Index(good, " 2560")],
		"bad start": strings.Replace(good, "987654", "-5", 1),
		"bad ppid":  strings.Replace(good, "S 17", "S x", 1),
		"huge ppid": strings.Replace(good, "S 17", "S 18446744073709551615", 1),
	} {
		if got, ok := parseProcStat([]byte(bad)); ok {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}

func TestTaskLinuxCPUTime(t *testing.T) {
	for _, tt := range []struct {
		ticks, hz uint64
		want      time.Duration
		ok        bool
	}{
		{0, 100, 0, true},
		{1750, 100, 17500 * time.Millisecond, true},
		{1750, 1000, 1750 * time.Millisecond, true},
		{100 * 86400 * 36500, 100, 36500 * 24 * time.Hour, true},
		{1, 0, 0, false},
		{math.MaxUint64, 100, 0, false},
		{1, math.MaxUint64, 0, false},
	} {
		if got, ok := procCPUTime(tt.ticks, tt.hz); got != tt.want || ok != tt.ok {
			t.Errorf("procCPUTime(%d, %d) = %v, %v", tt.ticks, tt.hz, got, ok)
		}
	}
}

func TestTaskLinuxIO(t *testing.T) {
	const transfers = "rchar: 900\nwchar: 901\nsyscr: 9\nsyscw: 8\n"
	if read, write, ok := procIO([]byte(transfers + "read_bytes: 4096\nwrite_bytes: 12288\ncancelled_write_bytes: 5\n")); !ok || read != 4096 || write != 12288 {
		t.Errorf("io = %d, %d, %v", read, write, ok)
	}
	if read, write, ok := procIO([]byte("read_bytes: 0\nwrite_bytes: 0\n")); !ok || read != 0 || write != 0 {
		t.Errorf("idle = %d, %d, %v", read, write, ok)
	}
	// Kernels without storage accounting list only the transfers.
	for _, bad := range []string{"", transfers, transfers + "read_bytes: 1\n", "read_bytes: x\nwrite_bytes: 1\n"} {
		if read, write, ok := procIO([]byte(bad)); ok || read != 0 || write != 0 {
			t.Errorf("%q: got %d, %d, %v", bad, read, write, ok)
		}
	}
}

func linuxDirents(names ...string) []byte {
	var b []byte
	for i, name := range names {
		size := (direntName + len(name) + 1 + 7) &^ 7
		e := make([]byte, size)
		binary.NativeEndian.PutUint64(e, uint64(i+1))
		binary.NativeEndian.PutUint64(e[8:], uint64(i+2))
		binary.NativeEndian.PutUint16(e[direntLength:], uint16(size))
		e[18] = 4 // DT_DIR
		copy(e[direntName:], name)
		b = append(b, e...)
	}
	return b
}

func TestTaskLinuxDirents(t *testing.T) {
	b := linuxDirents(".", "..", "acpi", "1", "0", "self", "4194304", "12x", "99999999999", "77")
	want := []processReading{{pid: 5}, {pid: 1}, {pid: 4194304}, {pid: 77}}
	if got := direntPIDs([]processReading{{pid: 5}}, b); !slices.Equal(got, want) {
		t.Errorf("pids = %+v, want %+v", got, want)
	}
	if got := direntCount(linuxDirents(".", "..", "0", "1", "255")); got != 3 {
		t.Errorf("descriptors = %d, want 3", got)
	}
	// Neither a cut buffer nor a zero record length may loop or panic.
	if got := direntCount(linuxDirents("0", "1")[:30]); got != 1 {
		t.Errorf("cut buffer = %d, want 1", got)
	}
	if got := direntCount(make([]byte, 64)); got != 0 {
		t.Errorf("zero length = %d, want 0", got)
	}
}

// A process pass may allocate one name per row and nothing else for decoding.
func TestTaskLinuxDecodeAllocs(t *testing.T) {
	stat := []byte("cpu  3 3 3 3\ncpu0 1 1 1 1\ncpu1 2 2 2 2\nintr 1\n")
	network := []byte(netDevHeader + "  eth0: 1 1 0 0 0 0 0 0 2 1 0 0 0 0 0 0\n")
	swap := []byte("SwapTotal: 10 kB\nSwapFree: 5 kB\n")
	process := []byte(linuxStat("ws-mcp", "4100"))
	counters := []byte("read_bytes: 1\nwrite_bytes: 2\n")
	for _, tt := range []struct {
		name string
		max  float64
		run  func() bool
	}{
		{"cores", 1, func() bool { return len(procCores(stat, 2)) == 2 }},
		{"network", 0, func() bool {
			_, _, ok := procNetwork(network, func([]byte) linkKind { return linkHardware })
			return ok
		}},
		{"swap", 0, func() bool { _, _, ok := procSwap(swap); return ok }},
		{"stat", 1, func() bool { _, ok := parseProcStat(process); return ok }},
		{"io", 0, func() bool { _, _, ok := procIO(counters); return ok }},
	} {
		ok := true
		if got := testing.AllocsPerRun(100, func() { ok = tt.run() && ok }); got > tt.max || !ok {
			t.Errorf("%s: %v allocations, want at most %v (ok=%v)", tt.name, got, tt.max, ok)
		}
	}
}
