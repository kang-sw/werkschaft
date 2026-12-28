// Package wstasks collects local host and process data on demand.
package wstasks

import (
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// A source belongs to one active viewing interval. Calls are serialized,
// including Close. Each reading transfers ownership of its slices to the caller.
type source interface {
	host(time.Time) hostReading
	processes() ([]processReading, error)
	Close() error
}

type cpuTicks struct {
	total, busy uint64
}

type hostReading struct {
	// From a private sampler, independent of the dashboard's live lock sampler.
	aggregate                wsostelemetry.HostSample
	cores                    []cpuTicks
	swapTotal, swapUsed      uint64
	swapOK                   bool
	rx, tx                   uint64 // cumulative bytes
	networkOK                bool
	uptimeSeconds            uint64
	uptimeOK                 bool
	selfThreads, selfHandles int
	threadsOK, handlesOK     bool
}

// start uses the native lock identity units (Linux clock ticks, Darwin
// microseconds, Windows FILETIME). Zero is unknown and cannot seed deltas.
type processReading struct {
	pid, ppid, sid                int
	start                         uint64
	name, state                   string
	cpu                           time.Duration
	rss, read, write              uint64 // bytes, I/O cumulative
	handles                       int
	cpuOK, rssOK, ioOK, handlesOK bool
}
