package wsdashboard

import (
	"context"
	"time"

	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// LockMetricsPath is the local-viewer resource telemetry route for the
// execution locks UI. Non-local viewers receive 403.
const LockMetricsPath = "/api/locks/metrics"

// LockTelemetryPath is the machine-bearer ingestion route for telemetry frames
// a remote controller relays from an active remote job. It writes only that
// profile's ring and latest values; it never wakes the projector.
const LockTelemetryPath = "/locks/telemetry"

// Metrics scopes and the local host id in lockMetricsResponse.Hosts.
const (
	lockMetricsScopePill  = "pill"
	lockMetricsScopeModal = "modal"
	lockMetricsLocalHost  = "local"
)

// Host status values in lockMetricsHost.Status.
const (
	lockHostOK          = "ok"
	lockHostConnecting  = "connecting"
	lockHostUnavailable = "unavailable"
	lockHostError       = "error"
)

// lockMetricsResponse is the GET /api/locks/metrics answer. Hosts is omitted
// for scope=pill.
type lockMetricsResponse struct {
	StepMS      int64                       `json:"step_ms,omitempty"`
	CollectedAt time.Time                   `json:"collected_at"`
	Scope       string                      `json:"scope"`
	Local       lockMetricsLocal            `json:"local"`
	Hosts       map[string]*lockMetricsHost `json:"hosts,omitempty"`
}

// lockMetricsLocal is the local host summary. For scope=pill only status, CPU,
// and memory are populated; disk fields stay zero.
type lockMetricsLocal struct {
	Status                string  `json:"status"`
	CPUPct                float64 `json:"cpu_pct"`
	MemUsedBytes          uint64  `json:"mem_used_bytes"`
	MemTotalBytes         uint64  `json:"mem_total_bytes"`
	MemPct                float64 `json:"mem_pct"`
	DiskReadBps           float64 `json:"disk_read_bps"`
	DiskWriteBps          float64 `json:"disk_write_bps"`
	DiskUnavailableReason string  `json:"disk_unavailable_reason"`
}

// lockMetricsHost is one host in scope=modal. Slots keys match
// lockSlotView.Key from GET /api/locks. Series is ascending by TS.
type lockMetricsHost struct {
	Status                string                      `json:"status"`
	SampledAt             *time.Time                  `json:"sampled_at,omitempty"`
	CPUPct                float64                     `json:"cpu_pct"`
	MemUsedBytes          uint64                      `json:"mem_used_bytes"`
	MemTotalBytes         uint64                      `json:"mem_total_bytes"`
	MemPct                float64                     `json:"mem_pct"`
	DiskReadBps           float64                     `json:"disk_read_bps"`
	DiskWriteBps          float64                     `json:"disk_write_bps"`
	DiskUnavailableReason string                      `json:"disk_unavailable_reason,omitempty"`
	Error                 string                      `json:"error,omitempty"`
	Slots                 map[string]lockMetricsSlot  `json:"slots"`
	ExternalActive        []lockTimelineItem          `json:"external_active,omitempty"`
	Series                []wsostelemetry.SeriesPoint `json:"series"`
}

// lockMetricsSlot is one slot's live usage. CPUPct is per logical core (100 is
// one fully occupied core); MemBytes is summed working set or resident set.
type lockMetricsSlot struct {
	AttemptID         string  `json:"attempt_id"`
	CPUPct            float64 `json:"cpu_pct"`
	MemBytes          uint64  `json:"mem_bytes"`
	IOReadBps         float64 `json:"io_read_bps"`
	IOWriteBps        float64 `json:"io_write_bps"`
	Procs             int     `json:"procs"`
	Breakaway         bool    `json:"breakaway"`
	External          bool    `json:"external"`
	UnavailableReason string  `json:"unavailable_reason"`
}

// LockTelemetryBody is the POST /locks/telemetry request body.
type LockTelemetryBody struct {
	Profile string                      `json:"profile"`
	Frame   wslockremote.TelemetryFrame `json:"frame"`
}

// LockTelemetryCallbacks receives events serially on one remote stream.
// Hello is optional. It reports validated identity before the first sample,
// without implying that the OS sampler has produced usable metrics.
type LockTelemetryCallbacks struct {
	Hello func(fingerprint, queueID string, lanes map[string]wslockremote.DeclaredLane)
	Frame func(wslockremote.TelemetryFrame)
}

// LockTelemetryStreamer is an optional LockService capability. It runs one
// remote telemetry stream for profile until ctx ends or the stream fails,
// calling frame for each frame received, and returns why the stream ended.
// Cancelling ctx must terminate the transport child before it returns.
type LockTelemetryStreamer interface {
	StreamRemoteTelemetry(ctx context.Context, profile string, frame func(wslockremote.TelemetryFrame)) error
}
