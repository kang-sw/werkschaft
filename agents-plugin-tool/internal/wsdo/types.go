// Package wsdo executes plain JavaScript orchestration in a fresh, bounded Goja
// runtime. Host tools run synchronously, including inside Promise.all; callers
// provide authorization and dispatch through callbacks. It performs no file I/O.
package wsdo

import (
	"context"
	"errors"
	"reflect"
	"runtime/metrics"
	"time"
)

// Limits bounds one invocation. Zero fields select DefaultLimits values.
// Heap sampling is process-wide defense in depth, not a per-VM memory quota.
// Now and ReadHeapObjects must be safe for concurrent watchdog calls.
type Limits struct {
	MaxBlobBytes       int
	MaxBlobTotalBytes  int
	MaxBlobEntries     int
	MaxBlobKeyBytes    int
	MaxScriptBytes     int
	MaxCallStack       int
	MaxMainCalls       int
	MaxStateOps        int
	MaxCleanupStateOps int
	MaxCleanupCalls    int
	SoftDeadline       time.Duration
	HardDeadline       time.Duration
	CleanupGrace       time.Duration
	CPUSliceLimit      time.Duration
	HeapSamplePeriod   time.Duration
	HeapGrowthLimit    uint64
	MaxInnerArgBytes   int
	MaxReturnBytes     int
	MaxTotalBytes      int
	MaxStringBytes     int
	MaxArrayLen        int
	Now                func() time.Time
	ReadHeapObjects    func() uint64
}

// DefaultLimits returns the production budgets for one script.
func DefaultLimits() Limits {
	return Limits{MaxBlobBytes: 262144, MaxBlobTotalBytes: 1048576, MaxBlobEntries: 64, MaxBlobKeyBytes: StateMaxKeyBytes, MaxScriptBytes: 32768, MaxCallStack: 256, MaxMainCalls: 32,
		MaxCleanupCalls: 8, MaxStateOps: 128, MaxCleanupStateOps: 16, SoftDeadline: 110 * time.Second, HardDeadline: 120 * time.Second,
		CleanupGrace: 10 * time.Second, CPUSliceLimit: 2 * time.Second,
		HeapSamplePeriod: 50 * time.Millisecond, HeapGrowthLimit: 128 << 20,
		MaxInnerArgBytes: 262144, MaxReturnBytes: 49152, MaxTotalBytes: 65536,
		MaxStringBytes: DefaultCallPayloadBytes, MaxArrayLen: 100000, Now: time.Now, ReadHeapObjects: readHeapObjects}
}

func normalizeLimits(l Limits) Limits {
	d := DefaultLimits()
	v, defaults := reflect.ValueOf(&l).Elem(), reflect.ValueOf(d)
	for i := 0; i < v.NumField(); i++ {
		if v.Field(i).IsZero() {
			v.Field(i).Set(defaults.Field(i))
		}
	}
	return l
}

func readHeapObjects() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}

// ArgShape describes what a static checker can know about a call's arguments.
type ArgShape int

const (
	ArgNone           ArgShape = iota // Omitted arguments or literal undefined.
	ArgObjectLiteral                  // One object with static keys; values may be dynamic.
	ArgDynamic                        // An expression, spread, or computed property needs runtime checks.
	ArgInvalidLiteral                 // Multiple arguments or a literal other than an object.
)

// ToolCallSite is one direct ws call, in source order and user line coordinates.
// LiteralProps contains only recursively JSON-compatible literal values.
type ToolCallSite struct {
	Path                   string
	Line, ArgCount         int
	ArgShape               ArgShape
	HasSpread, HasComputed bool
	StaticKeys             []string
	LiteralProps           map[string]any
	ArgError               string
}

// OmissionProven reports whether absence from StaticKeys proves a key is
// omitted at runtime. For ArgNone and ArgObjectLiteral, it does, including
// pure JSON spreads and computed properties resolved by closedLiteralProps.
// LiteralProps alone is insufficient: statically named keys may have dynamic
// values, so their literal entries can be absent. ArgDynamic absence is
// inconclusive because runtime expressions may still supply the key.
func (site ToolCallSite) OmissionProven() bool {
	return site.ArgShape == ArgObjectLiteral || site.ArgShape == ArgNone
}

// InputSchema is corrective guidance for one canonical tool. Text is compact
// JSON or the host's marshal-failure notice. Keep it out of trace summaries.
type InputSchema struct {
	Tool, Text string
}

// ArgumentError separates the exact catchable JS message from the diagnostic
// used for bounded output. Wrapping the error preserves the schema on rethrow.
type ArgumentError struct {
	Problem string
	Message string
	Schema  *InputSchema
}

func (e *ArgumentError) Error() string { return e.Problem }

// Diagnostic reports a pre-execution refusal on a one-based user line.
type Diagnostic struct {
	Line    int
	Message string
	Schema  *InputSchema
}

// StaticCheckFunc checks tool visibility, authorization, and literal arguments
// without side effects. Every call is checked before execution starts.
// Validate fills each returned Diagnostic's Line from the call site, so
// checkers leave Line zero; a checker that returns diagnostics for a site
// owns that site's refusal (including any ArgInvalidLiteral ArgError).
type StaticCheckFunc func(site ToolCallSite) []Diagnostic

// CallRequest is a synchronous inner dispatch. Args is always non-nil. Line and
// Step are one-based. Finally denotes cleanup-grace mode, not a syntactic block.
// PauseTimer/ResumeTimer exclude interactive approval waits from wall budgets.
// They may be called from another goroutine and must be balanced.
type CallRequest struct {
	Path                    string
	Args                    map[string]any
	Line, Step              int
	Finally                 bool
	HasBudget               bool
	RemainingBudget         time.Duration
	PauseTimer, ResumeTimer func()
}

// CallResult provides a native JS-compatible result and a compact trace summary.
// Err becomes a catchable JS Error at the host boundary.
type CallResult struct {
	HasWarning bool // Successful host result carries diagnostics that must remain visible.
	Value      any
	Summary    string
	Err        error
	// SplitBaseRefusal, when non-empty, is the exact split-base refusal text
	// carried (typed, never substring-derived) alongside Err. When that error
	// escapes as the run's primary failure, Result.SplitBaseRefusal carries
	// the same text and formatting emits it verbatim.
	SplitBaseRefusal string
}

// InvokeFunc dispatches a host tool. Implementations must honor ctx cancellation;
// Goja cannot interrupt a Go callback that ignores its context.
type InvokeFunc func(ctx context.Context, req CallRequest) CallResult

// TraceEntry describes an executed inner call, including failures.
type TraceEntry struct {
	Step, Line  int
	Tool        string
	OK, Finally bool
	HasWarning  bool
	DurationMS  int64
	Summary     string
}

// RunOptions supplies script source, bindable dotted tool paths, and host hooks.
// ToolPaths may contain aliases; StaticCheck must apply caller policy to both.
type RunOptions struct {
	// Trace includes the call trace even on clean success with a returned value.
	Trace         bool
	Blobs         map[string]string
	StateBridge   StateBridge
	Code          string
	ToolPaths     []string
	StaticCheck   StaticCheckFunc
	Invoke        InvokeFunc
	// Sanitize masks caller-known secrets in model-facing error, cleanup,
	// diagnostic, and trace summary text before payload elision and truncation.
	// When nil, wsdo falls back to wsredact.DoCredentials; payload elision
	// always runs. Never applied to in-script values, catch messages,
	// successful return values, spill files, schema appendices, or split-base
	// refusals.
	Sanitize      func(string) string
	Limits        Limits
	confirmHeapGC func()
}

// Result is a completed invocation. Err is non-nil for any refused or failed
// invocation. PrimaryErr survives a secondary uncaught finally failure.
type Result struct {
	Value                                any
	HasValue                             bool
	Trace                                []TraceEntry
	TotalMS                              int64
	StaticDiagnostics                    []Diagnostic
	Err, PrimaryErr, SecondaryFinallyErr error
	StaticRefused                        bool
	Formatted                            string
	// SplitBaseRefusal is the exact refusal text when the primary failure is
	// a typed split-base refusal (see CallResult.SplitBaseRefusal); empty
	// otherwise. Formatted then holds the text verbatim.
	SplitBaseRefusal string
	// sanitize retains RunOptions.Sanitize so FormatResult applies the same
	// secret-masking hook when re-formatting a finished Run (including spilled
	// returns with trace summaries) without changing FormatResult's signature.
	sanitize func(string) string
}

// State scopes and strict JSON graph bounds are shared with injected bridges.
const (
	StateScopeLocal           = "local"
	StateScopeGlobal          = "global"
	StateMaxKeyBytes          = 256
	StateMaxDepth             = 64
	StateDefaultUpdateRetries = 16
	StateMaxUpdateRetries     = 64
)

// ErrStateCASConflict is returned by conditional writes when the revision moved.
var ErrStateCASConflict = errors.New("cas_conflict")

// StateAuthority is checked before execution and again at every host boundary.
type StateAuthority struct {
	LocalRead   bool
	LocalWrite  bool
	GlobalRead  bool
	GlobalWrite bool
}

// StateBridge supplies synchronous storage without coupling this runner to I/O.
// Implementations must honor cancellation and wrap ErrStateCASConflict on CAS
// mismatch. JSON payloads are validated before writes; revisions are monotonic.
type StateBridge interface {
	Authority() StateAuthority
	Get(ctx context.Context, scope, key string) (valueJSON string, rev int64, found bool, err error)
	Set(ctx context.Context, scope, key, valueJSON string, expectedRev *int64) (newRev int64, err error)
	Delete(ctx context.Context, scope, key string, expectedRev *int64) (deleted bool, err error)
	Keys(ctx context.Context, scope, prefix string) ([]string, error)
	Clear(ctx context.Context, scope string) (int64, error)
}
