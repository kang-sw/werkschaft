package wstasks

import "github.com/kang-sw/devenv/internal/wsostelemetry"

const (
	maxRows       = 200
	maxCores      = 512
	maxNameBytes  = 128
	maxStateBytes = 24
	measured      = "ok"
	warming       = "warming"
	failed        = "failed"
	unsupported   = "unsupported"
)

type Capabilities struct {
	Disk    bool   `json:"disk"`
	GPU     bool   `json:"gpu"`
	VRAM    bool   `json:"vram"`
	Handles string `json:"handles"` // "fd" or "handle"
}

type Host struct {
	OS            string   `json:"os"`
	CoreCount     int      `json:"core_count"`
	DaemonPID     int      `json:"daemon_pid"`
	DaemonThreads *int     `json:"daemon_threads"`
	DaemonHandles *int     `json:"daemon_handles"`
	Uptime        *uint64  `json:"uptime_s"`
	CPU           *float64 `json:"cpu_pct"`
	MemPct        *float64 `json:"mem_pct"`
	MemUsed       *uint64  `json:"mem_used_bytes"`
	MemTotal      *uint64  `json:"mem_total_bytes"`
	SwapUsed      *uint64  `json:"swap_used_bytes"`
	SwapTotal     *uint64  `json:"swap_total_bytes"`
	DiskRead      *float64 `json:"disk_read_bps"`
	DiskWrite     *float64 `json:"disk_write_bps"`
	LivePoint
	Status map[string]string `json:"status"`
}

type LivePoint struct {
	TS    int64      `json:"ts"`
	Cores []*float64 `json:"core_pct"`
	RX    *float64   `json:"net_rx_bps"`
	TX    *float64   `json:"net_tx_bps"`
}

type History struct {
	Aggregate         []wsostelemetry.SeriesPoint `json:"aggregate"`
	StepMS            int64                       `json:"aggregate_step_ms"`
	DiskValidityKnown bool                        `json:"disk_validity_known"`
	Live              []LivePoint                 `json:"live"`
}

type ProcessStatus struct {
	CPU     string `json:"cpu"`
	RSS     string `json:"rss"`
	IO      string `json:"io"`
	Handles string `json:"handles"`
}

type Process struct {
	PID        int           `json:"pid"`
	PPID       int           `json:"ppid"`
	Root       bool          `json:"root,omitempty"` // no listed row is its parent, even one whose pid equals ppid
	Name       string        `json:"name"`
	State      string        `json:"state"`
	Role       string        `json:"role"`
	Summary    bool          `json:"summary"`
	ChildCount int           `json:"child_count"`
	CPU        *float64      `json:"cpu_pct"`
	RSS        *uint64       `json:"rss_bytes"`
	Read       *float64      `json:"io_read_bps"`
	Write      *float64      `json:"io_write_bps"`
	Handles    *int          `json:"handles"`
	Status     ProcessStatus `json:"status"`
}

type Tree struct {
	Processes   []Process `json:"processes"`
	Total       int       `json:"total_processes"`
	Truncated   bool      `json:"truncated"`
	Attribution string    `json:"attribution"`
	Status      string    `json:"process_status"`
	TS          int64     `json:"process_ts"`
}

type Snapshot struct {
	Capabilities Capabilities `json:"capabilities"`
	Host         Host         `json:"host"`
	*Tree
	History *History `json:"history,omitempty"`
}

// Attribution carries live identities only. It is never serialized.
type Attribution struct {
	Shared, Agents []int
	Jobs           []Job
	Degraded       bool
}

type Job struct {
	ID              string
	PID, PayloadPID int
	SessionID       int
	LeaderStart     uint64
	Members         map[int]uint64 // Windows Job Object PID to creation time, nil if unavailable
}
