package wslockremote

import (
	"encoding/json"
	"fmt"
	"slices"

	"github.com/kang-sw/devenv/internal/wslock"
)

// DeclaredLane is one entry of Control.DeclaredLanes: a remote host's declared
// lane capacity (and elastic base) from its sys_lock_profile.json.
type DeclaredLane = wslock.DeclaredLane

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
	// FeatureDiskGuard enables optional per-profile disk policy on start.
	FeatureDiskGuard = "disk_guard"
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
	// FeatureGuardWildcards adds opt-in process globs alongside literal guards.
	FeatureGuardWildcards = "guard_wildcards"
	// FeatureFetchFilter: serveTarPull honors ControlOpen Excludes and Includes.
	FeatureFetchFilter = "fetch_filter"
	// FeatureTransferZstd: tar_pull honors ControlOpen Codec/CodecLevel and
	// replies with the resolved ControlOpened Codec; tar_push honors a header
	// syncMessage Codec offer followed by one post-delta codec syncMessage; and
	// tar_pull emits ControlTransferStats only when ControlOpen.WantStats is set.
	FeatureTransferZstd = "transfer_zstd"
	// FeatureBulkMuxWindow: tar_pull honors ControlOpen.BulkWindow by raising
	// its own send window, and tar_push honors header syncMessage.BulkWindow by
	// granting the controller the extra receive credit.
	FeatureBulkMuxWindow = "bulk_mux_window"
	// FeatureTarLazyHash: the controller may clear tar_push ContentCheck and rely
	// on the (Size, Mtime) quick-check, the stateless 2 s racy-mtime wire bump,
	// and on-demand candidate hashing.
	FeatureTarLazyHash = "tar_lazy_hash"
	// FeatureLaneFallback: the worker resolves an undeclared start Lane to the
	// build host's declared "default" pool (wslock.Profile.ResolveLane) only
	// when the start control's Features carry this token, reports the effective
	// pool on state controls (Lane, RequestedLane, LaneFallback), and honors
	// start HoldEntries. Older controllers never opt in, so their wake lane
	// always names the directory a worker actually opened.
	FeatureLaneFallback = "lane_fallback"
	// FeatureResultRetained is a start-only opt-in, never advertised in hello.
	// A controller that sends it in start Features accepts a final
	// StateResultRetained control. Only a worker that received it may preserve
	// the payload result when cleanup stays unproven after proof-only churn;
	// without it the worker keeps failing closed with ControlError.
	FeatureResultRetained = "result_retained"
)

// StateResultRetained is the final ControlState a worker sends instead of
// ControlExit when the controller opted in with FeatureResultRetained and
// cleanup stays unproven: the payload result is settled and the transfer
// window has ended, but the domain was not proven empty. Code and Outcome repeat the
// payload result announced on the fetching state. It never acknowledges
// cleanup, and the worker sends no ControlExit after it.
const StateResultRetained = "result_retained"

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
	// ControlTransferStats carries sender-side tar_pull streaming metrics from
	// the worker. Workers emit it only for a ControlOpen with WantStats set;
	// OpenRouter.Route claims it unconditionally.
	ControlTransferStats = "transfer_stats"
)

// Transfer codecs carried in ControlOpen/ControlOpened.Codec (tar_pull) and
// syncMessage.Codec (tar_push). An empty reply codec (older worker) and
// CodecNone both mean an uncompressed tar stream.
const (
	CodecNone = "none"
	CodecZstd = "zstd"
)

// TransferStats is one sender-side streaming measurement. WireBytes and
// WireIONs count bytes written to, and time spent blocked in, the mux Channel
// (transport writes plus credit waits) beneath any encoder; RawBytes counts
// uncompressed tar bytes; StreamNs spans the whole streaming phase.
type TransferStats struct {
	WireBytes int64 `json:"wire_bytes"`
	RawBytes  int64 `json:"raw_bytes"`
	WireIONs  int64 `json:"wire_io_ns"`
	StreamNs  int64 `json:"stream_ns"`
}

// DiskGuardsConfigKey stays separate from the strictly written profile map.
const DiskGuardsConfigKey = "exec.lock_profile_disk_guards"

// DiskGuard is one profile's policy. An absent root floor is independent
// of the explicit floor on each backing mount.
type DiskGuard struct {
	MinFreeBytes       *int64              `json:"min_free_bytes,omitempty"`
	BackingMounts      []BackingMount      `json:"backing_mounts,omitempty"`
	RequireGuard       bool                `json:"require_guard,omitempty"`
	PostFetchCleanup   bool                `json:"post_fetch_cleanup,omitempty"`
	SharedCacheBudgets []SharedCacheBudget `json:"shared_cache_budgets,omitempty"`
}

// SharedCacheBudget applies only to a dedicated, managed cache directory.
type SharedCacheBudget struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes"`
}

type BackingMount struct {
	Path         string `json:"path"`
	MinFreeBytes int64  `json:"min_free_bytes"`
}

// Control is the version-1 message envelope. JSON decoding deliberately ignores
// unknown fields and preserves unknown Type values for the caller to handle.
// Code holds a string for error messages and an integer for exit messages.
type Control struct {
	QueueID string `json:"queue_id,omitempty"`
	// CapacityKnown summarizes DeclaredLanes; optional per-lane evidence is authoritative.
	CapacityKnown bool              `json:"capacity_known,omitempty"`
	Type          string            `json:"type"`
	Version       int               `json:"version,omitempty"`
	Release       string            `json:"release,omitempty"`
	OS            string            `json:"os,omitempty"`
	Arch          string            `json:"arch,omitempty"`
	Features      []string          `json:"features,omitempty"`
	TimeoutSec    int               `json:"timeout_sec,omitempty"`
	Outcome       string            `json:"outcome,omitempty"`
	HasRsync      bool              `json:"has_rsync,omitempty"`
	Lane          string            `json:"lane,omitempty"`
	Domain        string            `json:"domain,omitempty"`
	ETA           string            `json:"eta,omitempty"`
	Priority      string            `json:"priority,omitempty"`
	Owner         string            `json:"owner,omitempty"`
	Exclusive     bool              `json:"exclusive,omitempty"`
	JobBreakaway  bool              `json:"job_breakaway,omitempty"`
	Tier          string            `json:"tier,omitempty"`
	BaseCapacity  int               `json:"base_capacity,omitempty"`
	Capacity      int               `json:"capacity,omitempty"`
	Slot          int               `json:"slot,omitempty"`
	Slots         []int             `json:"slots,omitempty"`
	Project       string            `json:"project,omitempty"`
	WorktreeKey   string            `json:"worktree_key,omitempty"`
	RemoteRoot    string            `json:"remote_root,omitempty"`
	KeepaliveSec  int               `json:"keepalive_sec,omitempty"`
	Env           map[string]string `json:"env,omitempty"`
	Cwd           string            `json:"cwd,omitempty"`
	Shell         string            `json:"shell,omitempty"`
	Argv          []string          `json:"argv,omitempty"`
	StdinOpen     bool              `json:"stdin_open,omitempty"`
	Sync          []string          `json:"sync,omitempty"`
	Fetch         []string          `json:"fetch,omitempty"`
	Excludes      []string          `json:"excludes,omitempty"`
	Transport     string            `json:"transport,omitempty"`
	State         string            `json:"state,omitempty"`
	Position      int               `json:"position,omitempty"`
	Holder        json.RawMessage   `json:"holder,omitempty"`
	Lanes         json.RawMessage   `json:"lanes,omitempty"`
	Text          string            `json:"text,omitempty"`
	Code          any               `json:"code,omitempty"`
	Channel       uint32            `json:"channel,omitempty"`
	Kind          string            `json:"kind,omitempty"`
	Path          string            `json:"path,omitempty"`
	Signal        string            `json:"signal,omitempty"`
	Error         string            `json:"error,omitempty"`
	Attempt       string            `json:"attempt,omitempty"`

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
	GuardProcessGlobs []string          `json:"guard_process_globs,omitempty"` // start; requires FeatureGuard and FeatureGuardWildcards
	GuardOverrideFile string            `json:"guard_override_file,omitempty"` // start; gated by FeatureGuard
	Includes          []string          `json:"includes,omitempty"`            // open (tar_pull); gated by FeatureFetchFilter
	GuardReason       string            `json:"guard_reason,omitempty"`        // state/exit/notice; machine-readable guard cause
	GuardProcess      string            `json:"guard_process,omitempty"`       // state/exit/notice; matched guard process name

	// Additive telemetry frame (T0; see telemetry.go).
	Telemetry *TelemetryFrame `json:"telemetry,omitempty"` // telemetry

	// Shared remote Go build cache pruning (T0 additive; older peers ignore).
	PruneGocacheMaxBytes     int64 `json:"prune_gocache_max_bytes,omitempty"`     // start
	PruneGocacheProtectHours int   `json:"prune_gocache_protect_hours,omitempty"` // start

	// Transfer compression and bulk window (T0 additive; older peers ignore).
	Codec      string         `json:"codec,omitempty"`       // open (tar_pull offer) / opened (resolved); gated by FeatureTransferZstd
	CodecLevel string         `json:"codec_level,omitempty"` // open / opened: fastest|default|better
	BulkWindow int            `json:"bulk_window,omitempty"` // open (offered bytes) / opened (accepted); gated by FeatureBulkMuxWindow
	WantStats  bool           `json:"want_stats,omitempty"`  // open (tar_pull): opt in to ControlTransferStats
	Stats      *TransferStats `json:"stats,omitempty"`       // transfer_stats

	// Concurrent incremental promotion (T0 additive; older controllers ignore it
	// and still sync into WorkDir). Set only on the syncing state when the worker
	// promoted an incremental request to a private ephemeral workspace.
	EffectiveSyncMode string `json:"effective_sync_mode,omitempty"` // state "syncing": ephemeral

	// CLI unconfigured-lane fallback (T0 additive; older peers ignore them).
	// On state controls Lane carries the effective pool lane; on start it stays
	// the requested lane. RequestedLane/LaneFallback are set only for a fallback.
	RequestedLane string      `json:"requested_lane,omitempty"` // state: verbatim (normalized) requested lane
	LaneFallback  bool        `json:"lane_fallback,omitempty"`  // state: Lane is the "default" fallback pool
	HoldEntries   []HoldEntry `json:"hold_entries,omitempty"`   // start: active holds on this host and remote root

	// Declared lane table (T0 additive; older controllers and daemons ignore
	// it). The worker sends its host's sys_lock_profile.json lanes, keyed by
	// canonical lane name and always including "default", on state wakes
	// (queued and phase transitions) so the Locks view can size idle and
	// shrunk lanes without waiting for history to expire.
	DeclaredLanes map[string]DeclaredLane `json:"declared_lanes,omitempty"` // state

	// FetchSucceeded is an explicit controller acknowledgement on finish.
	// A bare finish, including one from an older peer, never grants cleanup.
	FetchSucceeded bool `json:"fetch_succeeded,omitempty"`

	// DiskGuard travels on start. On refusal, Path identifies the target
	// and a nil FreeBytes distinguishes query failure from zero bytes free.
	DiskGuard    *DiskGuard `json:"disk_guard,omitempty"`
	DiskStage    string     `json:"disk_stage,omitempty"`
	FreeBytes    *int64     `json:"free_bytes,omitempty"`
	MinFreeBytes int64      `json:"min_free_bytes,omitempty"`

	// Remote storage watermark, job-entry free-space warning, and idle-workspace
	// build-cache subpath budget (T0 additive; older workers ignore them and
	// zero/empty disables each). Validated by ValidateStart.
	PruneMinFreeBytes  int64    `json:"prune_min_free_bytes,omitempty"`  // start
	WarnFreeBytes      int64    `json:"warn_free_bytes,omitempty"`       // start
	PruneCacheSubpaths []string `json:"prune_cache_subpaths,omitempty"`  // start
	PruneCacheMaxBytes int64    `json:"prune_cache_max_bytes,omitempty"` // start
}

// UnmarshalJSON keeps unknown fields forward-compatible while rejecting null
// or invalid disk_guard and guard_process_globs values that encoding/json
// would otherwise coerce to zero values.
func (c *Control) UnmarshalJSON(data []byte) error {
	type controlAlias Control
	aux := struct {
		*controlAlias
		GuardProcessGlobs json.RawMessage `json:"guard_process_globs,omitempty"`
		DiskGuard         json.RawMessage `json:"disk_guard,omitempty"`
	}{controlAlias: (*controlAlias)(c)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.DiskGuard != nil {
		guard, err := decodeDiskGuard(aux.DiskGuard, false)
		if err != nil {
			return fmt.Errorf("%s disk_guard: %w", DiskGuardsConfigKey, err)
		}
		c.DiskGuard = &guard
	}
	if aux.GuardProcessGlobs == nil {
		return nil
	}
	globs, err := DecodeGuardProcessGlobsJSON(aux.GuardProcessGlobs)
	if err != nil {
		return err
	}
	c.GuardProcessGlobs = globs
	return nil
}
