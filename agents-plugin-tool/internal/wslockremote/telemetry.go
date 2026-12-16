package wslockremote

import "encoding/json"

// FeatureTelemetry is the start Features token that allows a worker to emit
// ControlTelemetry frames. A worker never emits one without it, so an older
// controller never receives a control type it does not know.
const FeatureTelemetry = "telemetry"

// ControlTelemetry carries one TelemetryFrame in Control.Telemetry. It is
// additive (T0): only peers that negotiated FeatureTelemetry, or the dedicated
// telemetry stream, send it.
const ControlTelemetry = "telemetry"

// Slot unavailability reason for remotes whose per-slot accounting is not
// sampled (a Windows remote does not open remote named job objects).
const SlotUnsupportedRemoteOS = "unsupported_remote_os"

// TelemetryFrame is one remote sample. Rates are computed on the remote host
// between its own ticks. SampledAt is Unix epoch milliseconds on the remote
// clock. Non-nil Lanes is a full-host view: slots and lane snapshots replace
// the previous host view, including an explicit empty {}. Lanes contains the
// JSON of map[lane]wslock.Snapshot, as in Control.Lanes. Absent Lanes denotes
// attempt-scoped worker piggyback: slots upsert into the cached host view and
// do not replace its independently expiring lane snapshot.
type TelemetryFrame struct {
	QueueID       string                  `json:"queue_id,omitempty"`
	DeclaredLanes map[string]DeclaredLane `json:"declared_lanes,omitempty"`
	// ProfileFingerprint is controller-owned; worker input is overwritten.
	ProfileFingerprint string `json:"profile_fingerprint,omitempty"`

	SampledAt int64           `json:"sampled_at"`
	OS        string          `json:"os,omitempty"`
	Host      TelemetryHost   `json:"host"`
	Slots     []TelemetrySlot `json:"slots,omitempty"`
	Lanes     json.RawMessage `json:"lanes,omitempty"`
}

// TelemetryHost is a remote host reading. CPUPct is 0-100 of total capacity.
type TelemetryHost struct {
	Status                string  `json:"status,omitempty"`
	CPUPct                float64 `json:"cpu_pct"`
	MemUsedBytes          uint64  `json:"mem_used_bytes"`
	MemTotalBytes         uint64  `json:"mem_total_bytes"`
	MemPct                float64 `json:"mem_pct"`
	DiskReadBps           float64 `json:"disk_read_bps"`
	DiskWriteBps          float64 `json:"disk_write_bps"`
	DiskUnavailableReason string  `json:"disk_unavailable_reason,omitempty"`
}

// TelemetrySlot is one remote attempt's usage. CPUPct is per logical core
// (100 is one fully occupied core and may exceed 100). Slot/Slots/Capacity
// mirror the attempt's slot metadata so the daemon can derive its slot key.
type TelemetrySlot struct {
	Lane              string  `json:"lane"`
	Attempt           string  `json:"attempt"`
	Slot              int     `json:"slot,omitempty"`
	Slots             []int   `json:"slots,omitempty"`
	Capacity          int     `json:"capacity,omitempty"`
	CPUPct            float64 `json:"cpu_pct"`
	MemBytes          uint64  `json:"mem_bytes"`
	IOReadBps         float64 `json:"io_read_bps"`
	IOWriteBps        float64 `json:"io_write_bps"`
	Procs             int     `json:"procs"`
	Breakaway         bool    `json:"breakaway,omitempty"`
	UnavailableReason string  `json:"unavailable_reason,omitempty"`
}
