// Package wsholdergo implements the independent v1 multiplexed holders.
// All child state is volatile. A client disconnect never stops a child.
package wsholdergo

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"

	"github.com/kang-sw/devenv/internal/cpubudget"
)

const (
	ProtocolVersion        = 1
	MaxFrameBytes          = 1 << 20
	MaxInputBytes          = 256 << 10
	DefaultIdleGrace       = 10 * time.Minute
	DefaultUnconsumedGrace = 24 * time.Hour
)

// Endpoint is an authenticated runtime identity. Discovery owns publication,
// process-creation identity and advisory locks; the runtime never reads files.
// Address must be a numeric IPv4 loopback endpoint. Never log Token.
type Endpoint struct {
	Address         string `json:"-"`
	ID              string `json:"id"`
	Kind            string `json:"kind"`
	ProtocolVersion int    `json:"protocol_version"`
	BinaryHash      string `json:"binary_hash"`
	Token           string `json:"-"`
}

type holderType string

const (
	holderCore              holderType = "core"
	holderPTY               holderType = "pty"
	holderShard             holderType = "shard"
	DefaultShardLiveEntries            = 8
	DefaultShardLifetime               = 64
	modePTY                            = "pty"
)

func holderKind(kind string) holderType {
	if kind == "" {
		return holderCore
	}
	return holderType(kind)
}
func (k holderType) isPTY() bool   { return k == holderPTY }
func (k holderType) isShard() bool { return k == holderShard }
func validKind(kind string) bool {
	k := holderType(kind)
	return k == holderCore || k == holderPTY || k == holderShard
}

func validHex(s string, n int) bool {
	if len(s) != n {
		return false
	}
	b, err := hex.DecodeString(s)
	return err == nil && hex.EncodeToString(b) == s
}

func (e Endpoint) validate(address bool) error {
	if !validHex(e.ID, 32) || !validHex(e.BinaryHash, 64) || !validHex(e.Token, 64) || !validKind(e.Kind) || e.ProtocolVersion != ProtocolVersion {
		return refusal("identity", "invalid holder identity")
	}
	if address {
		host, port, err := net.SplitHostPort(e.Address)
		if err != nil || host != "127.0.0.1" || port == "0" {
			return refusal("identity", "invalid loopback endpoint")
		}
		for _, c := range port {
			if c < '0' || c > '9' {
				return refusal("identity", "endpoint port must be numeric")
			}
		}
		p, err := strconv.Atoi(port)
		if err != nil || p <= 0 || p > 65535 {
			return refusal("identity", "invalid loopback endpoint")
		}
	}
	return nil
}

// Error separates definite pre-admission refusals from uncertain mutation
// outcomes. After Uncertain, query the same holder/child; never replay against
// another incarnation. Only a pre-admission draining refusal permits that retry.
type Error struct {
	Code         string `json:"code"`
	Message      string `json:"message"`
	Uncertain    bool   `json:"uncertain,omitempty"`
	PreAdmission bool   `json:"pre_admission,omitempty"`
	ChildID      string `json:"child_id,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
func refusal(code, message string) *Error {
	return &Error{Code: code, Message: message, PreAdmission: true}
}
func uncertain(code, message, child string) *Error {
	return &Error{Code: code, Message: message, Uncertain: true, ChildID: child}
}

// Limits bound both payload bytes and object counts. Zero fields select defaults.
// Stdin admission requires the per-child cap, the child's role cap (exec or
// non-exec, from the immutable spawn kind) and the aggregate StdinBytes cap.
type Limits struct {
	// LifetimeEntries bounds total shard reservations including expired ones.
	// Core and PTY holders have no lifetime limit.
	LifetimeEntries   uint64
	LiveEntries       int
	TerminalEntries   int
	MetadataBytes     int
	OutputBytes       int64
	StdinBytes        int
	ChildStdinBytes   int
	ExecStdinBytes    int
	NonExecStdinBytes int
	ConnectionBytes   int
	PendingCalls      int
	Connections       int
}

func (l Limits) normalized() (Limits, error) {
	defaults := Limits{LiveEntries: 4096, TerminalEntries: 4096, MetadataBytes: 64 << 20, OutputBytes: 256 << 20, StdinBytes: 16 << 20, ChildStdinBytes: 1 << 20, ExecStdinBytes: 8 << 20, NonExecStdinBytes: 8 << 20, ConnectionBytes: 4 << 20, PendingCalls: 128, Connections: 128}
	p := []*int{&l.LiveEntries, &l.TerminalEntries, &l.MetadataBytes, &l.StdinBytes, &l.ChildStdinBytes, &l.ExecStdinBytes, &l.NonExecStdinBytes, &l.ConnectionBytes, &l.PendingCalls, &l.Connections}
	d := []int{defaults.LiveEntries, defaults.TerminalEntries, defaults.MetadataBytes, defaults.StdinBytes, defaults.ChildStdinBytes, defaults.ExecStdinBytes, defaults.NonExecStdinBytes, defaults.ConnectionBytes, defaults.PendingCalls, defaults.Connections}
	for i := range p {
		if *p[i] == 0 {
			*p[i] = d[i]
		}
		if *p[i] < 1 {
			return l, refusal("invalid_limits", "limits must be positive")
		}
	}
	if l.OutputBytes == 0 {
		l.OutputBytes = defaults.OutputBytes
	}
	if l.OutputBytes < 1 || l.PendingCalls > 128 || l.ConnectionBytes > 4<<20 || l.ChildStdinBytes > 1<<20 || l.StdinBytes > 16<<20 || l.ExecStdinBytes > 8<<20 || l.NonExecStdinBytes > 8<<20 || l.LiveEntries > 4096 || l.TerminalEntries > 4096 || l.MetadataBytes > 64<<20 {
		return l, refusal("invalid_limits", "limits exceed protocol bounds")
	}
	return l, nil
}

// Clock callbacks may run concurrently, but must never run inline in AfterFunc.
// Stop need not join an already executing callback. Lifecycle generation fences
// make those callbacks harmless after a reset.
type Clock interface {
	Now() time.Time
	AfterFunc(time.Duration, func()) Timer
}
type Timer interface{ Stop() bool }
type wallClock struct{}

func (wallClock) Now() time.Time                            { return time.Now() }
func (wallClock) AfterFunc(d time.Duration, f func()) Timer { return time.AfterFunc(d, f) }

// Process represents one independently owned tree or one virtual session.
// For a virtual session, PID identifies its shared host, and SignalTree and
// Close act exclusively on the session. ShardStarter owns the shared tree. Exactly one runtime goroutine
// calls Wait. SignalTree must continue to cover descendants after root exit.
// Close joins/reaps remaining owned descendants and closes OS ownership handles.
// An error retains ownership and permits retry; it MUST NOT mean cleanup done.
// Start failures must unwind and wait any partially created process themselves.
type Process interface {
	PID() int
	Stdin() io.WriteCloser
	Stdout() io.ReadCloser
	Stderr() io.ReadCloser
	Wait() ExitStatus
	SignalTree(string) error
	Close() error
}

// PayloadPIDNotifier reports the local payload of an in-process controller.
// The channel receives at most one positive PID and closes before Wait returns,
// including when no payload was admitted. PID still identifies the controller.
type PayloadPIDNotifier interface {
	PayloadPIDs() <-chan int
}

// ProcessResizer is optional; pipe-only Process implementations need not resize.
type ProcessResizer interface{ Resize(rows, cols int) error }

// ProcessOutputFinisher closes the producer after root exit while readers drain.
// ConPTY requires this before its output pipe can reach EOF.
type ProcessOutputFinisher interface{ FinishOutput() }

type Starter interface {
	Start(context.Context, SpawnSpec) (Process, error)
}

// ShardStarter exposes a shared process as independent virtual pipes.
// SetDrain runs before the first Start. On host failure the adapter calls
// drain before publishing virtual exits. CloseHost joins the shared tree
// after all virtual children finish and must tolerate cleanup retries.
type ShardStarter interface {
	Starter
	SetDrain(drain func())
	CloseHost() error
}

// TenantPanicHandlerSetter optionally registers a tenant-only panic boundary.
// SetTenantPanicHandler runs before SetDrain and Start; nil unregisters it after
// host cleanup. Each adapter-owned goroutine must recover at its panic site,
// release adapter locks, call the handler synchronously without the panic value,
// then return. The handler captures function names (never values, arguments or
// file paths), fences admission and schedules real host cleanup. It must not be
// called while holding a lock needed by CloseHost. Standalone hosts receive no
// handler and retain their existing behavior.
type TenantPanicHandlerSetter interface {
	SetTenantPanicHandler(handler func())
}

// CleanupNotifier optionally signals when a failed Close can be retried without
// polling. Each call returns the next event (or nil). Stop/Shutdown also wake a
// failed cleanup. The child remains active until Close succeeds.
type CleanupNotifier interface{ CleanupReady() <-chan struct{} }
type StartFunc func(context.Context, SpawnSpec) (Process, error)

func (f StartFunc) Start(ctx context.Context, s SpawnSpec) (Process, error) { return f(ctx, s) }

type Hooks struct {
	// Ready runs after listener/state readiness and before accepting clients.
	// Publish the immutable record here, then signal private bootstrap readiness.
	Ready func(context.Context, Endpoint) error
	// Cleanup runs with no lifecycle lock, only after all owned children finish
	// Guarded-unlink here before successful shutdown replies and Serve return;
	// the caller then releases its owner lock. Failure leaves the holder draining.
	Cleanup              func(context.Context, Endpoint) error
	BeforeIdleFence      func()
	BeforeSpawnAdmission func()
	// WrapConn permits deterministic transport-stall tests. It must not block.
	WrapConn func(net.Conn) net.Conn
}

type Options struct {
	Endpoint         Endpoint
	IdleGrace        time.Duration
	UnconsumedGrace  time.Duration
	Limits           Limits
	Clock            Clock
	Starter          Starter
	ShardAdapters    ShardAdapterFactory
	ShardDiagnostics io.Writer
	ShardNeutralDir  string
	Hooks            Hooks
}

// SpawnSpec.Env MUST be non-nil. []string{} deliberately requests an empty
// environment and encodes as []; nil encodes as null and is rejected. Env is a
// complete KEY=value block, never inherited from the shared holder process.
type SpawnSpec struct {
	MonitorCPU bool `json:"monitor_cpu,omitempty"`

	Rows         int             `json:"rows,omitempty"`
	Cols         int             `json:"cols,omitempty"`
	ChildID      string          `json:"child_id"`
	Kind         string          `json:"kind"`
	Session      json.RawMessage `json:"session,omitempty"`
	Argv         []string        `json:"argv"`
	Cwd          string          `json:"cwd"`
	Env          []string        `json:"env"`
	Mode         string          `json:"mode,omitempty"`
	Input        []byte          `json:"input,omitempty"`
	InputEOF     bool            `json:"input_eof,omitempty"`
	RingBytes    int64           `json:"ring_bytes,omitempty"`
	RingSkip     string          `json:"ring_skip,omitempty"`
	RingPulse    string          `json:"ring_pulse,omitempty"`
	HTTP2Capture *HTTP2Capture   `json:"http2_capture,omitempty"`
	Coalesce     bool            `json:"coalesce,omitempty"`
}

type HTTP2Capture struct {
	Path     string `json:"path"`
	MaxBytes int64  `json:"max_bytes,omitempty"`
}

type ExitStatus struct {
	StoppedAt string `json:"stopped_at,omitempty"`
	Code      int    `json:"code"`
	Signal    string `json:"signal,omitempty"`
	Reason    string `json:"reason,omitempty"`
	// Detail is the optional explanation of Reason (a failed launch records
	// its Starter error here). Optional and additive: an absent Detail means
	// unknown, never empty-by-decision.
	Detail string `json:"detail,omitempty"`
}
type Totals struct {
	Stdout   uint64 `json:"stdout"`
	Stderr   uint64 `json:"stderr"`
	Combined uint64 `json:"combined"`
}
type Status struct {
	CPUAdvisory *cpubudget.Advisory `json:"cpu_advisory,omitempty"`

	StartedAt       string          `json:"started_at,omitempty"`
	Audit           int             `json:"audit,omitempty"`
	Acked           bool            `json:"acked,omitempty"`
	ChildID         string          `json:"child_id"`
	Kind            string          `json:"kind"`
	Session         json.RawMessage `json:"session,omitempty"`
	State           string          `json:"state"`
	PID             int             `json:"pid"`
	PayloadPID      int             `json:"payload_pid,omitempty"`
	AttachmentEpoch uint64          `json:"attachment_epoch"`
	InputClosed     bool            `json:"input_closed"`
	FirstSeq        uint64          `json:"first_seq"`
	NextSeq         uint64          `json:"next_seq"`
	Totals          Totals          `json:"totals"`
	Exit            *ExitStatus     `json:"exit,omitempty"`
}
type Fence struct {
	Status          Status `json:"status"`
	FirstSeq        uint64 `json:"first_seq"`
	NextSeq         uint64 `json:"next_seq"`
	AttachmentEpoch uint64 `json:"attachment_epoch"`
	// ReplyOrder is a client-local monotonic counter incremented each time
	// Client reads an RPC reply frame from the wire (never serialized). Since
	// the server activates a subscription only after writing the Attach/Replay
	// reply, events from this call arrive with Event.StreamOrder >= ReplyOrder,
	// whereas earlier events arrive with Event.StreamOrder < ReplyOrder.
	ReplyOrder uint64 `json:"-"`
}
type Event struct {
	CPUAdvisory *cpubudget.Advisory `json:"cpu_advisory,omitempty"`

	At              int64       `json:"at,omitempty"`
	Anchor          uint64      `json:"anchor,omitempty"`
	Index           uint64      `json:"index,omitempty"`
	Next            uint64      `json:"next,omitempty"`
	Through         uint64      `json:"through,omitempty"`
	Sent            uint64      `json:"tee_count_sent,omitempty"`
	Dropped         uint64      `json:"dropped_count,omitempty"`
	Final           bool        `json:"final,omitempty"`
	LostBefore      uint64      `json:"lost_before,omitempty"`
	Op              string      `json:"op"`
	PayloadPID      int         `json:"payload_pid,omitempty"`
	ChildID         string      `json:"child_id"`
	AttachmentEpoch uint64      `json:"attachment_epoch"`
	Seq             uint64      `json:"seq,omitempty"`
	Stream          string      `json:"stream,omitempty"`
	Data            []byte      `json:"data,omitempty"`
	StreamOffset    uint64      `json:"stream_offset,omitempty"`
	CombinedOffset  uint64      `json:"combined_offset,omitempty"`
	Partial         bool        `json:"partial,omitempty"`
	FromSeq         uint64      `json:"from_seq,omitempty"`
	ToSeq           uint64      `json:"to_seq,omitempty"`
	Totals          *Totals     `json:"totals,omitempty"`
	Exit            *ExitStatus `json:"exit,omitempty"`
	// StreamOrder is the client-local ReplyOrder at the moment Client decoded
	// this event from the wire (never serialized).
	StreamOrder uint64 `json:"-"`
}
type ListOptions struct {
	After string `json:"after,omitempty"`
	Limit int    `json:"limit,omitempty"`
}
type Inventory struct {
	Children []Status `json:"children"`
	Next     string   `json:"next,omitempty"`
	State    string   `json:"state"`
}
type ShutdownOptions struct {
	GraceMS *int64 `json:"grace_ms,omitempty"`
}
type Remaining struct {
	ChildID string `json:"child_id"`
	Error   string `json:"error"`
}
type ShutdownResult struct {
	ShuttingDown bool        `json:"shutting_down"`
	Stopped      []string    `json:"stopped"`
	Remaining    []Remaining `json:"remaining"`
}

func shutdownGrace(o ShutdownOptions) (time.Duration, error) {
	if o.GraceMS == nil {
		return 5 * time.Second, nil
	}
	if *o.GraceMS < 0 || *o.GraceMS > 30000 {
		return 0, refusal("validation", "grace_ms must be between 0 and 30000")
	}
	return time.Duration(*o.GraceMS) * time.Millisecond, nil
}
func bad(format string, args ...any) error {
	return refusal("validation", fmt.Sprintf(format, args...))
}
