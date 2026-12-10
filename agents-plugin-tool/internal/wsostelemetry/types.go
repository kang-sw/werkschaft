// Package wsostelemetry samples host CPU, memory, and disk throughput in
// process and keeps fixed-size, time-bucketed rings of host samples.
//
// Samplers hold their OS handles (Linux /proc files, Windows PDH queries) for
// their whole lifetime: a Sample call performs no file open. Linux re-reads its
// held /proc files with ReadAt at offset 0.
package wsostelemetry

import "time"

// Host status values reported in HostSample.Status.
const (
	StatusOK          = "ok"
	StatusUnavailable = "unavailable"
)

// Disk unavailability reasons reported in HostSample.DiskUnavailableReason.
const (
	DiskUnsupported = "unsupported_os"
	DiskOpenFailed  = "open_failed"
	DiskWarmingUp   = "warming_up"
)

// HostSample is one host reading. CPUPct is 0-100 of total host capacity
// (every logical CPU). Disk fields are zero unless the sample was taken with
// disk enabled; DiskUnavailableReason explains a missing disk reading.
type HostSample struct {
	At                    time.Time
	Status                string
	CPUPct                float64
	MemUsedBytes          uint64
	MemTotalBytes         uint64
	MemPct                float64
	Disk                  bool
	DiskReadBps           float64
	DiskWriteBps          float64
	DiskUnavailableReason string
}

// Sampler reads host CPU and memory, and optionally disk throughput. CPU and
// disk rates are deltas since the previous call that sampled them; a call
// sooner than the sampler's minimum interval returns the previous rates.
// Implementations are safe for concurrent use. Close releases held handles.
type Sampler interface {
	Sample(now time.Time, disk bool) HostSample
	Close() error
}

// SeriesPoint is one ring entry in the locked metrics JSON shape. TS is the
// sample time in Unix epoch milliseconds.
type SeriesPoint struct {
	// GapBefore marks a >20s raw-sample gap before this aggregate's first member.
	GapBefore    bool    `json:"gap_before,omitempty"`
	TS           int64   `json:"ts"`
	CPUPct       float64 `json:"cpu_pct"`
	MemPct       float64 `json:"mem_pct"`
	DiskReadBps  float64 `json:"disk_read_bps"`
	DiskWriteBps float64 `json:"disk_write_bps"`
}

// Ring sizing: one 5s bucket per entry over 24 hours.
const (
	RingBucket   = 5 * time.Second
	RingCapacity = 17280
	// SeriesMaxPoints caps one Window answer; larger windows are downsampled.
	SeriesMaxPoints = 720
)
