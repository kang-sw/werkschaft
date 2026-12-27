package wstasks

import (
	"maps"
	"os"
	"testing"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// hostFixture is a complete reading of two CPUs.
func hostFixture() hostReading {
	return hostReading{
		aggregate: wsostelemetry.HostSample{
			Status: wsostelemetry.StatusOK, MemTotalBytes: 400, MemUsedBytes: 100, MemPct: 25, Disk: true,
		},
		cores:  []cpuTicks{{total: 1000, busy: 100}, {total: 1000, busy: 100}},
		swapOK: true, rx: 1000, tx: 2000, networkOK: true, uptimeSeconds: 9, uptimeOK: true,
		selfThreads: 7, threadsOK: true, selfHandles: 8, handlesOK: true,
	}
}

func hostStatuses(status string) map[string]string {
	out := map[string]string{}
	for _, key := range []string{"cpu", "cores", "memory", "swap", "disk", "network", "uptime", "threads", "handles"} {
		out[key] = status
	}
	return out
}

func wantHostStatus(t *testing.T, h Host, want map[string]string) {
	t.Helper()
	if !maps.Equal(h.Status, want) {
		t.Errorf("status %v, want %v", h.Status, want)
	}
}

func TestTaskHostRates(t *testing.T) {
	var rates hostRates
	r := hostFixture()
	r.aggregate.DiskUnavailableReason = wsostelemetry.DiskWarmingUp
	h := rates.build(epoch, "linux", r)
	want := hostStatuses(measured)
	want["cpu"], want["cores"], want["disk"], want["network"] = warming, warming, warming, warming
	wantHostStatus(t, h, want)
	if h.CPU != nil || h.DiskRead != nil || h.DiskWrite != nil || h.RX != nil || h.TX != nil || len(h.Cores) != 2 || h.Cores[0] != nil {
		t.Errorf("cold host %+v", h)
	}
	if h.OS != "linux" || h.CoreCount != 2 || h.DaemonPID != os.Getpid() || *h.DaemonThreads != 7 || *h.DaemonHandles != 8 ||
		*h.Uptime != 9 || *h.MemPct != 25 || *h.MemUsed != 100 || *h.MemTotal != 400 || h.TS != epoch.UnixMilli() {
		t.Errorf("cold host %+v", h)
	}
	// No swap space is a measured zero.
	if h.SwapTotal == nil || *h.SwapTotal != 0 || h.SwapUsed == nil || *h.SwapUsed != 0 {
		t.Errorf("swap %v of %v", h.SwapUsed, h.SwapTotal)
	}

	r = hostFixture()
	r.aggregate.CPUPct, r.aggregate.DiskReadBps = 12.5, 300
	r.cores = []cpuTicks{{total: 1300, busy: 200}, {total: 1300, busy: 100}}
	r.rx, r.tx = 5001, 2000
	h = rates.build(epoch.Add(2*second), "linux", r)
	wantHostStatus(t, h, hostStatuses(measured))
	if *h.CPU != 12.5 || *h.DiskRead != 300 || *h.DiskWrite != 0 || *h.Cores[0] != 33.33 || *h.Cores[1] != 0 || *h.RX != 2001 || *h.TX != 0 {
		t.Errorf("warm host %+v", h)
	}

	// Counters that went back start over instead of giving a rate.
	r.cores = []cpuTicks{{total: 100, busy: 100}, {total: 1400, busy: 150}}
	r.rx, r.tx = 10, 3000
	h = rates.build(epoch.Add(4*second), "linux", r)
	if h.Cores[0] != nil || *h.Cores[1] != 50 || h.RX != nil || h.TX != nil || h.Status["network"] != warming {
		t.Errorf("after a counter reset %+v", h)
	}
	r.cores = []cpuTicks{{total: 200, busy: 200}, {total: 1500, busy: 150}}
	r.rx = 30
	h = rates.build(epoch.Add(6*second), "linux", r)
	if *h.Cores[0] != 100 || *h.RX != 10 {
		t.Errorf("after the restart %+v", h)
	}
}

func TestTaskHostOfflineCores(t *testing.T) {
	var rates hostRates
	cores := func(ticks ...uint64) hostReading {
		r := hostFixture()
		r.cores = nil
		for _, n := range ticks {
			r.cores = append(r.cores, cpuTicks{total: n, busy: n / 2})
		}
		return r
	}
	rates.build(epoch, "linux", cores(100, 0, 100, 100))
	// CPU 1 comes online, CPU 2 goes offline.
	h := rates.build(epoch.Add(second), "linux", cores(200, 500, 0, 200))
	if h.CoreCount != 3 || len(h.Cores) != 4 || h.Cores[1] != nil || h.Cores[2] != nil || *h.Cores[0] != 50 || *h.Cores[3] != 50 {
		t.Errorf("hotplug %+v", h)
	}
	// The last CPU goes offline, so the list gets shorter.
	h = rates.build(epoch.Add(2*second), "linux", cores(300, 600))
	if h.CoreCount != 2 || len(h.Cores) != 2 || *h.Cores[1] != 50 || h.Status["cores"] != measured {
		t.Errorf("shorter list %+v", h)
	}
	// A failed reading keeps the known count and restarts the rates.
	h = rates.build(epoch.Add(3*second), "linux", cores())
	if h.CoreCount != 2 || h.Cores == nil || len(h.Cores) != 0 || h.Status["cores"] != failed {
		t.Errorf("failed cores %+v", h)
	}
	if h = rates.build(epoch.Add(4*second), "linux", cores(400, 700)); h.Status["cores"] != warming || h.Cores[0] != nil {
		t.Errorf("cores after a failure %+v", h)
	}
	// The list is capped. The count is not.
	if h = rates.build(epoch.Add(5*second), "linux", cores(make600()...)); len(h.Cores) != maxCores || h.CoreCount != 600 {
		t.Errorf("%d cores listed of %d", len(h.Cores), h.CoreCount)
	}
}

func make600() []uint64 {
	out := make([]uint64, 600)
	for i := range out {
		out[i] = 1000
	}
	return out
}

func TestTaskHostUnavailable(t *testing.T) {
	nothing := hostReading{aggregate: wsostelemetry.HostSample{
		Status: wsostelemetry.StatusUnavailable, Disk: true, DiskUnavailableReason: wsostelemetry.DiskOpenFailed,
	}}
	for _, tt := range []struct{ goos, reason, others, disk string }{
		{"windows", wsostelemetry.DiskOpenFailed, failed, failed},
		{"darwin", wsostelemetry.DiskUnsupported, failed, unsupported},
		{"freebsd", wsostelemetry.DiskUnsupported, unsupported, unsupported},
	} {
		var rates hostRates
		r := nothing
		r.aggregate.DiskUnavailableReason = tt.reason
		h := rates.build(epoch, tt.goos, r)
		want := hostStatuses(tt.others)
		want["disk"] = tt.disk
		wantHostStatus(t, h, want)
		if h.CoreCount != 0 || h.DaemonThreads != nil || h.DaemonHandles != nil || h.Uptime != nil || h.CPU != nil || h.MemPct != nil ||
			h.MemUsed != nil || h.MemTotal != nil || h.SwapUsed != nil || h.SwapTotal != nil || h.DiskRead != nil || h.DiskWrite != nil ||
			h.RX != nil || h.TX != nil || len(h.Cores) != 0 {
			t.Errorf("%s: unavailable metric has a value: %+v", tt.goos, h)
		}
	}

	// Memory can be read while CPU fails. CPU then starts cold.
	var rates hostRates
	r := hostFixture()
	r.aggregate.Status = wsostelemetry.StatusUnavailable
	if h := rates.build(epoch, "linux", r); h.CPU != nil || h.Status["cpu"] != failed || h.Status["memory"] != measured {
		t.Errorf("CPU failure: %v", h.Status)
	}
	if h := rates.build(epoch.Add(second), "linux", hostFixture()); h.CPU != nil || h.Status["cpu"] != warming {
		t.Errorf("first CPU reading: %v", h.Status)
	}
	if h := rates.build(epoch.Add(2*second), "linux", hostFixture()); h.CPU == nil || *h.CPU != 0 || h.Status["cpu"] != measured {
		t.Errorf("idle CPU is not a measured zero: %v", h.Status)
	}
}

func TestTaskHostCapabilities(t *testing.T) {
	for goos, want := range map[string]Capabilities{
		"darwin":  {Handles: "fd"},
		"linux":   {Disk: true, Handles: "fd"},
		"windows": {Disk: true, Handles: "handle"},
	} {
		if got := capabilities(goos); got != want {
			t.Errorf("%s: %+v, want %+v", goos, got, want)
		}
	}
}
