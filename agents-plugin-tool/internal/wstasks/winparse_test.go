package wstasks

import (
	"encoding/binary"
	"math"
	"slices"
	"testing"
	"time"
)

func winCoreRow(idle, kernel, user, dpc, interrupt uint64, interrupts uint32) []byte {
	var b []byte
	for _, v := range []uint64{idle, kernel, user, dpc, interrupt} {
		b = binary.LittleEndian.AppendUint64(b, v)
	}
	b = binary.LittleEndian.AppendUint32(b, interrupts)
	return append(b, 0xcc, 0xcc, 0xcc, 0xcc) // padding is not zeroed
}

func TestTaskWinCores(t *testing.T) {
	first := append(
		winCoreRow(9_120_468_750, 9_437_031_250, 402_187_500, 21_406_250, 9_843_750, 8_214_551),
		winCoreRow(9_655_312_500, 9_655_312_500, 0, 0, 0, 1_022_340)...)
	cores, ok := winCores(nil, first)
	want := []cpuTicks{
		{total: 9_839_218_750, busy: 718_750_000},
		{total: 9_655_312_500},
	}
	if !ok || !slices.Equal(cores, want) {
		t.Fatalf("first group = %+v, %v, want %+v", cores, ok, want)
	}
	// A second processor group continues the same list.
	cores, ok = winCores(cores, winCoreRow(10, 30, 5, 1, 1, 1))
	want = append(want, cpuTicks{total: 35, busy: 25})
	if !ok || !slices.Equal(cores, want) {
		t.Fatalf("both groups = %+v, %v, want %+v", cores, ok, want)
	}
	for name, bad := range map[string][]byte{
		"empty":           nil,
		"cut row":         first[:len(first)-1],
		"idle over total": winCoreRow(100, 40, 50, 0, 0, 0),
	} {
		if got, ok := winCores(cores, bad); ok || got != nil {
			t.Errorf("%s: accepted as %+v", name, got)
		}
	}
}

type winIfFixture struct {
	alias  string
	kind   uint32
	flags  byte
	rx, tx uint64
}

func winIfTable(rows ...winIfFixture) []byte {
	b := binary.LittleEndian.AppendUint32(nil, uint32(len(rows)))
	b = append(b, 0xcc, 0xcc, 0xcc, 0xcc)
	for i, r := range rows {
		row := make([]byte, winIfRowSize)
		binary.LittleEndian.PutUint32(row[8:], uint32(i+1)) // InterfaceIndex
		for j, c := range r.alias {
			binary.LittleEndian.PutUint16(row[28+2*j:], uint16(c))
		}
		binary.LittleEndian.PutUint32(row[winIfType:], r.kind)
		row[winIfFlags] = r.flags
		binary.LittleEndian.PutUint64(row[1192:], 1_000_000_000) // TransmitLinkSpeed
		binary.LittleEndian.PutUint64(row[1200:], 1_000_000_000) // ReceiveLinkSpeed
		binary.LittleEndian.PutUint64(row[winIfInOctets:], r.rx)
		binary.LittleEndian.PutUint64(row[winIfInOctets+8:], r.rx/900) // InUcastPkts
		binary.LittleEndian.PutUint64(row[winIfOutOctets:], r.tx)
		binary.LittleEndian.PutUint64(row[winIfOutOctets+8:], r.tx/900) // OutUcastPkts
		b = append(b, row...)
	}
	return b
}

func TestTaskWinNetwork(t *testing.T) {
	const (
		hardware  = winIfHardware | 1<<2 // with ConnectorPresent
		unplugged = hardware | 1<<4      // NotMediaConnected
	)
	// Every host has rows like these, and they never count.
	ignored := []winIfFixture{
		{"Loopback Pseudo-Interface 1", 24, 0, 7, 7},
		{"Teredo Tunneling Pseudo-Interface", 131, 0, 7, 7},
		{"Ethernet-WFP Native MAC Layer LightWeight Filter-0000", 6, winIfFilter, 5 << 32, 6 << 32},
		{"Ethernet-QoS Packet Scheduler-0000", 6, winIfFilter | winIfHardware, 5 << 32, 6 << 32},
	}
	// Virtual rows before and after the hardware rows must both lose.
	table := winIfTable(append(slices.Clone(ignored),
		winIfFixture{"vEthernet (WSL)", 6, 0, 3 << 32, 4 << 32},
		winIfFixture{"Ethernet", 6, hardware, 5 << 32, 6 << 32},
		winIfFixture{"Wi-Fi", 71, hardware, 1, 2},
		winIfFixture{"Ethernet 2", 6, unplugged, 0, 0},
		winIfFixture{"vEthernet (Default Switch)", 6, 0, 3 << 32, 4 << 32},
	)...)
	if rx, tx, ok := winNetwork(table); !ok || rx != 5<<32+1 || tx != 6<<32+2 {
		t.Errorf("sum = %d, %d, %v", rx, tx, ok)
	}
	// A guest whose adapters are not marked as hardware.
	guest := winIfTable(append(slices.Clone(ignored),
		winIfFixture{"vEthernet (nat)", 6, 0, 3 << 32, 4 << 32},
		winIfFixture{"Wi-Fi", 71, 0, 1, 2},
	)...)
	if rx, tx, ok := winNetwork(guest); !ok || rx != 3<<32+1 || tx != 4<<32+2 {
		t.Errorf("guest = %d, %d, %v", rx, tx, ok)
	}
	// Idle hardware still wins over busy virtual rows.
	idle := winIfTable(
		winIfFixture{"vEthernet (WSL)", 6, 0, 3 << 32, 4 << 32},
		winIfFixture{"Ethernet", 6, unplugged, 0, 0})
	if rx, tx, ok := winNetwork(idle); !ok || rx != 0 || tx != 0 {
		t.Errorf("idle hardware = %d, %d, %v", rx, tx, ok)
	}
	// An idle adapter is a measured zero.
	if rx, tx, ok := winNetwork(winIfTable(winIfFixture{"Ethernet", 6, unplugged, 0, 0})); !ok || rx != 0 || tx != 0 {
		t.Errorf("idle adapter = %d, %d, %v", rx, tx, ok)
	}
	for name, bad := range map[string][]byte{
		"nil":              nil,
		"empty table":      winIfTable(),
		"loopback only":    winIfTable(ignored[0]),
		"tunnel only":      winIfTable(ignored[1]),
		"nothing eligible": winIfTable(ignored...),
		"cut row":          table[:len(table)-1],
		"count over rows":  table[:len(table)-winIfRowSize],
		"rows over count":  append(slices.Clone(table), make([]byte, winIfRowSize)...),
		"header cut short": table[:4],
	} {
		if rx, tx, ok := winNetwork(bad); ok || rx != 0 || tx != 0 {
			t.Errorf("%s: got %d, %d, %v", name, rx, tx, ok)
		}
	}
}

func TestTaskWinPagefiles(t *testing.T) {
	var none winPagefiles
	if total, used, ok := none.bytes(4096); !ok || total != 0 || used != 0 {
		t.Errorf("no pagefile = %d, %d, %v", total, used, ok)
	}
	// An 8 GiB system pagefile and a 4 GiB one on a second drive.
	var two winPagefiles
	two.add(2_097_152, 33_024)
	two.add(1_048_576, 0)
	if total, used, ok := two.bytes(4096); !ok || total != 12<<30 || used != 129<<20 {
		t.Errorf("two pagefiles = %d, %d, %v", total, used, ok)
	}
	for name, tt := range map[string]struct {
		p    winPagefiles
		page uint64
	}{
		"used over total": {winPagefiles{total: 1, used: 2}, 4096},
		"overflow":        {winPagefiles{total: math.MaxUint64 / 2}, 4096},
		"page size":       {winPagefiles{total: 1}, 0},
	} {
		if total, used, ok := tt.p.bytes(tt.page); ok || total != 0 || used != 0 {
			t.Errorf("%s: got %d, %d, %v", name, total, used, ok)
		}
	}
}

func TestTaskWinTimes(t *testing.T) {
	// 2026-12-27T00:00:00Z.
	if got := winFiletime(0x01dd9595, 0x37370000); got != 134_428_032_000_000_000 {
		t.Errorf("filetime = %d", got)
	}
	for _, tt := range []struct {
		kernel, user uint64
		want         time.Duration
		ok           bool
	}{
		{0, 0, 0, true},
		{156_250, 312_500, 46_875 * time.Microsecond, true},
		{365 * 24 * 36_000_000_000, 0, 365 * 24 * time.Hour, true},
		{math.MaxInt64 / 100, 1, 0, false},
		{math.MaxUint64, 1, 0, false},
	} {
		if got, ok := winCPUTime(tt.kernel, tt.user); got != tt.want || ok != tt.ok {
			t.Errorf("winCPUTime(%d, %d) = %v, %v", tt.kernel, tt.user, got, ok)
		}
	}
}

func TestTaskWinPIDReuse(t *testing.T) {
	const (
		second  = 10_000_000
		listing = uint64(134_428_032_000_000_000)
		now     = listing + second/100
	)
	for _, tt := range []struct {
		name    string
		created uint64
		want    bool
	}{
		{"long running", listing - 3600*second, false},
		{"just before the snapshot", listing - 1, false},
		{"same clock tick", listing, true},
		{"after the snapshot", listing + second/1000, true},
		{"at the open", now, true},
		{"clock set back an hour", now + 3600*second, false},
	} {
		if got := winPIDReused(tt.created, listing, now); got != tt.want {
			t.Errorf("%s: reused = %v", tt.name, got)
		}
	}
}
