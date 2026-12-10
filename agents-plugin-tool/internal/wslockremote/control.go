package wslockremote

import (
	"encoding/json"
	"slices"
)

// Feature tokens advertised in ControlHello.Features. Every token is additive
// (T0): a controller checks the token before sending start and fails with an
// actionable remote_bin_path upgrade error, except sync drivers, which
// downgrade to the Wave 1 transport choice, and prune, which simply does not run.
const (
	FeatureDeadline      = "deadline"
	FeatureFetchAlways   = "fetch_always"
	FeatureWave2aOptions = "wave2a_options"
	FeatureHold          = "hold"
	FeatureSyncV2        = "sync_v2"
	FeatureSyncSftp      = "sync_sftp"
	FeatureProbe         = "probe"
	FeaturePrune         = "prune"
	// FeatureSyncLazyHash: serveSftpPush honors syncMessage.LazyHash, omitting
	// upfront remote SHA-256 and hashing only controller-named candidates.
	FeatureSyncLazyHash = "sync_lazy_hash"
	// FeatureSyncFile: tar_push, sftp_push and rsync_prepare accept a regular
	// file sync path opened at its parent directory. Controllers require it
	// before sending start for any regular-file sync entry.
	FeatureSyncFile = "sync_file"
	// FeatureRemoteLinks: worker honors Control.RemoteLinks in prepare().
	FeatureRemoteLinks = "remote_links"
	// FeatureMaxCPU: worker enforces Control.MaxCPUCount via Job Object affinity (Windows only).
	FeatureMaxCPU = "max_cpu_count"
	// FeatureGuard: worker enforces Control.GuardProcesses / GuardOverrideFile.
	FeatureGuard = "guard_processes"
	// FeatureFetchFilter: serveTarPull honors ControlOpen Excludes and Includes.
	FeatureFetchFilter = "fetch_filter"
)

// Control transports selectable through Profile.ControlTransport.
const (
	ControlTransportStdio  = "stdio"
	ControlTransportTunnel = "tunnel"
)

// HasFeature reports whether a hello advertised token.
func HasFeature(features []string, token string) bool { return slices.Contains(features, token) }

// Start modes carried in Control.Mode on start. Empty is ModeRun so Wave 2a
// controllers keep their behavior.
const (
	ModeRun   = "run"
	ModeHold  = "hold"
	ModeProbe = "probe"
)

// Sync modes carried in Control.SyncMode on start. Empty is incremental.
const (
	SyncModeIncremental = "incremental"
	SyncModeEphemeral   = "ephemeral"
)

// Sync drivers selectable through Profile.SyncDriver. Empty is SyncDriverAuto.
const (
	SyncDriverAuto     = "auto"
	SyncDriverRsync    = "rsync"
	SyncDriverSftp     = "sftp"
	SyncDriverTar      = "tar"
	SyncDriverNone     = "none"
	SyncDriverExternal = "external"
)

// Symlink policies selectable through Profile.SymlinkPolicy. Empty is
// SymlinkPreserve, which is the Wave 1 behavior: relative in-root links are
// recreated and escaping links fail the sync.
const (
	SymlinkPreserve = "preserve"
	SymlinkSkip     = "skip"
	SymlinkError    = "error"
)

// CircuitBreakerCPUBudget is the probe telemetry value for a CPU-budget trip.
const CircuitBreakerCPUBudget = "cpu_budget_exceeded"

// CircuitBreakerCPUAccounting fences a probe whose primary guard is unavailable.
const CircuitBreakerCPUAccounting = "cpu_budget_accounting_unavailable"

const (
	ControlHello    = "hello"
	ControlStart    = "start"
	ControlState    = "state"
	ControlNotice   = "notice"
	ControlError    = "error"
	ControlOpen     = "open"
	ControlOpened   = "opened"
	ControlExit     = "exit"
	ControlCancel   = "cancel"
	ControlFence    = "fence"
	ControlFenced   = "fenced"
	ControlRun      = "run"
	ControlFinish   = "finish"
	ControlSnapshot = "snapshot"
)

// Control is the version-1 message envelope. JSON decoding deliberately ignores
// unknown fields and preserves unknown Type values for the caller to handle.
// Code holds a string for error messages and an integer for exit messages.
type Control struct {
	Type         string            `json:"type"`
	Version      int               `json:"version,omitempty"`
	Release      string            `json:"release,omitempty"`
	OS           string            `json:"os,omitempty"`
	Arch         string            `json:"arch,omitempty"`
	Features     []string          `json:"features,omitempty"`
	TimeoutSec   int               `json:"timeout_sec,omitempty"`
	Outcome      string            `json:"outcome,omitempty"`
	HasRsync     bool              `json:"has_rsync,omitempty"`
	Lane         string            `json:"lane,omitempty"`
	Domain       string            `json:"domain,omitempty"`
	ETA          string            `json:"eta,omitempty"`
	Priority     string            `json:"priority,omitempty"`
	Exclusive    bool              `json:"exclusive,omitempty"`
	JobBreakaway bool              `json:"job_breakaway,omitempty"`
	Tier         string            `json:"tier,omitempty"`
	BaseCapacity int               `json:"base_capacity,omitempty"`
	Capacity     int               `json:"capacity,omitempty"`
	Slot         int               `json:"slot,omitempty"`
	Slots        []int             `json:"slots,omitempty"`
	Project      string            `json:"project,omitempty"`
	WorktreeKey  string            `json:"worktree_key,omitempty"`
	RemoteRoot   string            `json:"remote_root,omitempty"`
	KeepaliveSec int               `json:"keepalive_sec,omitempty"`
	Env          map[string]string `json:"env,omitempty"`
	Cwd          string            `json:"cwd,omitempty"`
	Shell        string            `json:"shell,omitempty"`
	Argv         []string          `json:"argv,omitempty"`
	StdinOpen    bool              `json:"stdin_open,omitempty"`
	Sync         []string          `json:"sync,omitempty"`
	Fetch        []string          `json:"fetch,omitempty"`
	Excludes     []string          `json:"excludes,omitempty"`
	Transport    string            `json:"transport,omitempty"`
	State        string            `json:"state,omitempty"`
	Position     int               `json:"position,omitempty"`
	Holder       json.RawMessage   `json:"holder,omitempty"`
	Lanes        json.RawMessage   `json:"lanes,omitempty"`
	Text         string            `json:"text,omitempty"`
	Code         any               `json:"code,omitempty"`
	Channel      uint32            `json:"channel,omitempty"`
	Kind         string            `json:"kind,omitempty"`
	Path         string            `json:"path,omitempty"`
	Signal       string            `json:"signal,omitempty"`
	Error        string            `json:"error,omitempty"`
	Attempt      string            `json:"attempt,omitempty"`

	// Wave 2b additive fields (T0; older peers ignore them).
	Mode              string  `json:"mode,omitempty"`                 // start: run|hold|probe
	HoldLeaseID       string  `json:"hold_lease_id,omitempty"`        // state "held"
	SyncMode          string  `json:"sync_mode,omitempty"`            // start: incremental|ephemeral
	SyncDriver        string  `json:"sync_driver,omitempty"`          // start: requested profile driver; Transport is the negotiated driver
	WorkDir           string  `json:"work_dir,omitempty"`             // syncing: worker-resolved absolute workspace, shared by every driver
	SymlinkPolicy     string  `json:"symlink_policy,omitempty"`       // start: preserve|skip|error
	ProbeCPUPercent   int     `json:"probe_cpu_percent,omitempty"`    // start (probe)
	ProbeCPUWindowSec int     `json:"probe_cpu_window_sec,omitempty"` // start (probe)
	CircuitBreaker    string  `json:"circuit_breaker,omitempty"`      // exit (probe)
	CPUPercent        float64 `json:"cpu_percent,omitempty"`          // exit (probe trip)
	WindowSec         int     `json:"window_sec,omitempty"`           // exit (probe trip)
	ElapsedMs         int64   `json:"elapsed_ms,omitempty"`           // exit (probe trip)
	PruneTTLHours     int     `json:"prune_ttl_hours,omitempty"`      // start
	PruneMaxBytes     int64   `json:"prune_max_bytes,omitempty"`      // start

	// Wave 2d additive fields (T0; older peers ignore them).
	RemoteLinks       map[string]string `json:"remote_links,omitempty"`        // start; gated by FeatureRemoteLinks
	MaxCPUCount       int               `json:"max_cpu_count,omitempty"`       // start; gated by FeatureMaxCPU
	GuardProcesses    []string          `json:"guard_processes,omitempty"`     // start; gated by FeatureGuard
	GuardOverrideFile string            `json:"guard_override_file,omitempty"` // start; gated by FeatureGuard
	Includes          []string          `json:"includes,omitempty"`            // open (tar_pull); gated by FeatureFetchFilter
	GuardReason       string            `json:"guard_reason,omitempty"`        // state/exit/notice; machine-readable guard cause
	GuardProcess      string            `json:"guard_process,omitempty"`       // state/exit/notice; matched guard process name

	// Additive telemetry frame (T0; see telemetry.go).
	Telemetry *TelemetryFrame `json:"telemetry,omitempty"` // telemetry

	// Shared remote Go build cache pruning (T0 additive; older peers ignore).
	PruneGocacheMaxBytes     int64 `json:"prune_gocache_max_bytes,omitempty"`     // start
	PruneGocacheProtectHours int   `json:"prune_gocache_protect_hours,omitempty"` // start
}
