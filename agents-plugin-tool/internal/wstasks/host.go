package wstasks

import (
	"math"
	"os"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

func capabilities(goos string) Capabilities {
	c := Capabilities{Disk: goos == "linux" || goos == "windows", Handles: "fd"}
	if goos == "windows" {
		c.Handles = "handle"
	}
	return c
}

// hostRates holds what the next host sample needs from the previous one. The
// zero value is ready. Calls are serialized by the caller.
type hostRates struct {
	at        time.Time
	cores     []cpuTicks
	online    int // last known count of online logical CPUs, 0 for unknown
	rx, tx    uint64
	networkOK bool
	cpuSeeded bool
}

// build turns a reading into a host sample and keeps its counters for the next
// one. Every value that was not measured is nil, and its status tells why. The
// result shares no memory with h or r.
func (h *hostRates) build(now time.Time, goos string, r hostReading) Host {
	absent := failed
	if goos != "darwin" && goos != "linux" && goos != "windows" {
		absent = unsupported
	}
	status := func(ok bool) string {
		if ok {
			return measured
		}
		return absent
	}

	a := &r.aggregate
	cpu, memOK := absent, a.MemTotalBytes > 0
	if a.Status == wsostelemetry.StatusOK {
		// The sampler reports its first reading, which has no rate yet, as zero.
		cpu = warming
		if h.cpuSeeded {
			cpu = measured
		}
		h.cpuSeeded = true
	}
	disk := absent
	switch {
	case a.DiskUnavailableReason == wsostelemetry.DiskUnsupported:
		disk = unsupported
	case a.DiskUnavailableReason == wsostelemetry.DiskWarmingUp:
		disk = warming
	case a.Disk && a.DiskUnavailableReason == "":
		disk = measured
	}
	cores, coreStatus := h.coreRates(r.cores, absent)
	rx, tx, network := h.networkRates(now, &r, absent)

	return Host{
		OS:            goos,
		CoreCount:     h.online,
		DaemonPID:     os.Getpid(),
		DaemonThreads: known(r.selfThreads, r.threadsOK),
		DaemonHandles: known(r.selfHandles, r.handlesOK),
		Uptime:        known(r.uptimeSeconds, r.uptimeOK),
		CPU:           known(a.CPUPct, cpu == measured),
		MemPct:        known(a.MemPct, memOK),
		MemUsed:       known(a.MemUsedBytes, memOK),
		MemTotal:      known(a.MemTotalBytes, memOK),
		SwapUsed:      known(r.swapUsed, r.swapOK),
		SwapTotal:     known(r.swapTotal, r.swapOK),
		DiskRead:      known(a.DiskReadBps, disk == measured),
		DiskWrite:     known(a.DiskWriteBps, disk == measured),
		LivePoint:     LivePoint{TS: now.UnixMilli(), Cores: cores, RX: rx, TX: tx},
		Status: map[string]string{
			"cpu":     cpu,
			"cores":   coreStatus,
			"memory":  status(memOK),
			"swap":    status(r.swapOK),
			"disk":    disk,
			"network": network,
			"uptime":  status(r.uptimeOK),
			"threads": status(r.threadsOK),
			"handles": status(r.handlesOK),
		},
	}
}

// coreRates keeps the position of every CPU. An offline one has no ticks and
// stays nil. Values are rounded to the precision that the history stores.
func (h *hostRates) coreRates(cores []cpuTicks, absent string) ([]*float64, string) {
	online := 0
	for i := range cores {
		if cores[i].total > 0 {
			online++
		}
	}
	cores = cores[:min(len(cores), maxCores)]
	prior := h.cores
	h.cores = cores
	if online == 0 {
		return []*float64{}, absent
	}
	h.online = online

	status := warming
	values, out := make([]float64, len(cores)), make([]*float64, len(cores))
	for i, c := range cores[:min(len(cores), len(prior))] {
		if p := prior[i]; p.total > 0 && c.total > p.total && c.busy >= p.busy {
			values[i] = math.Round(min(1, float64(c.busy-p.busy)/float64(c.total-p.total))*1e4) / 100
			out[i], status = &values[i], measured
		}
	}
	return out, status
}

// networkRates returns whole bytes per second.
func (h *hostRates) networkRates(now time.Time, r *hostReading, absent string) (rx, tx *float64, status string) {
	seconds := now.Sub(h.at).Seconds()
	status = warming
	switch {
	case !r.networkOK:
		status = absent
	case h.networkOK && seconds > 0 && r.rx >= h.rx && r.tx >= h.tx:
		rx = known(math.Round(float64(r.rx-h.rx)/seconds), true)
		tx = known(math.Round(float64(r.tx-h.tx)/seconds), true)
		status = measured
	}
	h.at, h.rx, h.tx, h.networkOK = now, r.rx, r.tx, r.networkOK
	return rx, tx, status
}

func known[T any](v T, ok bool) *T {
	if !ok {
		return nil
	}
	return &v
}
