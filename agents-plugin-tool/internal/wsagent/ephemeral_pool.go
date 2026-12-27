package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsredact"
)

// AcquireMode selects how an EphemeralPool slot manages conversation context
// across consecutive calls on the same key.
type AcquireMode int

const (
	// PureOneShot resets conversation context before every subsequent call on
	// the slot so each invocation runs with an uncontaminated context window.
	PureOneShot AcquireMode = iota
	// BoundedRotation keeps warm context across up to MaxTurns / MaxTokens
	// before resetting the slot.
	BoundedRotation
)

// Documented package defaults when callers leave AcquireSpec or pool option
// fields zero.
const (
	DefaultMaxIdleWarmSlots          = 8
	DefaultEphemeralIdleTTL          = 5 * time.Minute
	DefaultEphemeralMaxTurns         = 20
	DefaultEphemeralMaxTokens        = int64(0) // 0 = no token cap
	DefaultEphemeralTimeout          = 30 * time.Second
	DefaultEphemeralStartupTimeout   = 2 * time.Minute
	ephemeralRecoveryTimeout         = 5 * time.Second
	DefaultEphemeralMaxStateSessions = 4
)

var (
	// ErrEphemeralPoolClosed is returned when Execute or Reset is called after Close.
	ErrEphemeralPoolClosed = errors.New("ephemeral pool is closed")
	// ErrInvalidJSONResponse reports a non-JSON reply when ResponseSchema was requested.
	ErrInvalidJSONResponse = errors.New("ephemeral reply is not valid JSON")
	// ErrSchemaViolation reports a JSON reply that failed ResponseSchema validation.
	ErrSchemaViolation = errors.New("ephemeral reply violated response schema")
	// ErrResponseStartTimeout reports a two-phase call (see
	// EphemeralRequest.ResponseStartTimeout) whose backend emitted no
	// turn-activity event before the phase-1 budget, counted from the moment
	// Send was invoked. It matches context.DeadlineExceeded, so the call log
	// records it as timed_out/timeout.
	ErrResponseStartTimeout = fmt.Errorf("ephemeral pool: response start timeout (phase 1): %w", context.DeadlineExceeded)
	// ErrInferenceTimeout reports a two-phase call whose turn did not end
	// within EphemeralRequest.InferenceTimeout after its first turn-activity
	// event (phase 2). It matches context.DeadlineExceeded.
	ErrInferenceTimeout = fmt.Errorf("ephemeral pool: inference timeout (phase 2): %w", context.DeadlineExceeded)
	// ErrEphemeralStartFailed matches (errors.Is) every Execute failure that
	// happens before the prompt is sent: an invalid request schema, an unknown
	// harness, a closed pool, or a queue/reset/startup failure or timeout. The
	// returned error keeps its own text and its own errors.Is chain.
	ErrEphemeralStartFailed = errors.New("ephemeral pool: start failed")

	// EphemeralErrDisabledHarness is the call-log code for a global policy refusal.
	EphemeralErrDisabledHarness = "disabled_harness"
)

// ephemeralStartError adds a classification without altering existing text or
// the wrapped error chain used by callers (including context cancellation).
type ephemeralStartError struct{ err error }

func (e ephemeralStartError) Error() string        { return e.err.Error() }
func (e ephemeralStartError) Unwrap() error        { return e.err }
func (e ephemeralStartError) Is(target error) bool { return target == ErrEphemeralStartFailed }

// AcquireSpec identifies an exact warm slot and its rotation/idle policy.
type AcquireSpec struct {
	// A positive override gives the pre-router a queue budget and a separate
	// pool-owned launch budget of the same duration. Neither changes slot identity.
	startupTimeout time.Duration
	// summaryConsumer delegates output normalization to the compaction consumer only.
	summaryConsumer bool
	// A summary may already have pinned the inherited default before acquisition.
	implicitDefault bool
	AccountSlotID   string
	Harness         string
	Model           string
	Effort          string
	Provider        string
	Mode            AcquireMode
	MaxTurns        int   // BoundedRotation rotation cap (0 -> DefaultEphemeralMaxTurns)
	MaxTokens       int64 // BoundedRotation token cap (0 -> DefaultEphemeralMaxTokens)
	SystemPrompt    string
	// Lane separates callers of one otherwise equal spec onto their own slots,
	// so they run side by side. A caller bounds how many lanes it uses. Empty is
	// the shared slot.
	Lane    string
	IdleTTL time.Duration // 0 -> DefaultEphemeralIdleTTL
}

// EphemeralRequest is one lightweight call executed by EphemeralPool.
type EphemeralRequest struct {
	// Per-call hooks run synchronously in Execute, never on the reused slot.
	// Validation must complete before the terminal audit transition.
	validateReply func(string) error
	// routerVerdict belongs to this request alone. validateReply fills it
	// before returning nil; after a rejection it holds no verdict.
	routerVerdict *wsdashboard.RouterVerdict
	fold          *EphemeralFoldDiagnostics
	captureUsage  func(*EphemeralCallUsage)

	Acquire        AcquireSpec
	Prompt         string
	ResponseSchema json.RawMessage      // optional structured JSON output contract
	Timeout        time.Duration        // inference budget once ready (0 -> DefaultEphemeralTimeout)
	Attribution    EphemeralAttribution // optional caller attribution for the in-memory call log

	// ResponseStartTimeout and InferenceTimeout opt one call into a two-phase
	// turn budget. When either is positive, Timeout and the pool's default
	// timeout do not apply to the turn; queueing, reset and startup stay under
	// the pool's StartupTimeout either way.
	//
	// Phase 1 (ResponseStartTimeout) runs from the moment Send is invoked until
	// the first turn-activity event: TurnStart, ModelContent, Retry, a Live
	// event of any kind other than wslive.KindStatus, TurnEnd, or Fatal.
	// Metadata-only events (Harness, SessionID, bare TokenUsages, LineEnd) and
	// KindStatus Live events do not end it. Send itself is selected against
	// the phase-1 budget, so a blocked Send is cut there too. Expiry returns
	// ErrResponseStartTimeout.
	//
	// Phase 2 (InferenceTimeout) starts when phase 1 is satisfied and bounds
	// the rest of the turn. Expiry returns ErrInferenceTimeout.
	//
	// A zero field inside an opted-in call leaves that phase bounded only by
	// the caller's context. Both zero use a single Timeout including Send.
	ResponseStartTimeout time.Duration
	InferenceTimeout     time.Duration

	// OnTurnActivity, when non-nil, is invoked at most once on the first
	// turn-activity event (the same predicate that satisfies phase 1 of a
	// two-phase call). Setting it subscribes to proc.Events() before Send so
	// activity emitted before Send returns still triggers the callback promptly.
	OnTurnActivity func()
}

// EphemeralPoolOptions configures an EphemeralPool. Zero values use package
// defaults and builtin backend registrations.
type EphemeralPoolOptions struct {
	// Backends supplies harness backends by name (e.g. daemon-configured
	// backends with credentials or Command overrides, or fakes in tests).
	// Missing harnesses fall back to builtinRegistration(harness).Backend.
	Backends map[string]Backend
	// Config selects the global configuration whose disabled-harness policy
	// refuses new work before a slot starts or reuses a warm process.
	Config wsconfig.Options
	// OnTokenUsage receives one nonzero aggregate per model at turn completion,
	// including partial usage on failure. Calls have no session or project
	// identity. The callback must be fast and safe across concurrent slots.
	OnTokenUsage func(TokenUsageDelta)
	// ActiveAccountSlotID supplies the default slot for slot-less requests.
	ActiveAccountSlotID func(harness string) string
	// ResolveAccountSlot authenticates a resolved slot at process startup.
	// An empty slot denotes an implicit default on strict backends.
	ResolveAccountSlot func(harness, slot string) (configDir string, err error)
	// ScratchRoot is the parent directory for pool-owned empty scratch cwds
	// and isolated ephemeral state trees. Empty uses os.TempDir().
	ScratchRoot string
	// IdleTTL overrides DefaultEphemeralIdleTTL when positive.
	IdleTTL time.Duration
	// MaxIdleWarmSlots bounds retained idle slots. Nonpositive values use
	// DefaultMaxIdleWarmSlots. Active and queued calls do not count.
	MaxIdleWarmSlots int
	// DefaultTimeout overrides DefaultEphemeralTimeout when positive. Applied
	// whenever an EphemeralRequest leaves Timeout <= 0.
	DefaultTimeout time.Duration
	// StartupTimeout bounds queueing plus startup/reset separately from inference.
	// Zero uses DefaultEphemeralStartupTimeout.
	StartupTimeout time.Duration
	// SweepInterval controls how often idle slots are checked for eviction.
	// Zero derives a sensible interval from IdleTTL; negative disables the
	// background ticker (callers or tests can call SweepIdle explicitly).
	SweepInterval time.Duration
	// MaxStateSessions caps retained session artifacts in a backend's isolated
	// ephemeral state directory before bounded LRU pruning (0 -> DefaultEphemeralMaxStateSessions).
	MaxStateSessions int
	// LiveTokens supplies the live credentials masked by exact value in the
	// call log. Nil masks by pattern only.
	LiveTokens wsredact.LiveLookup
	// Now overrides time.Now for deterministic tests.
	Now func() time.Time
}

type ephemeralSlotKey struct {
	implicitDefault bool
	accountSlotID   string
	harness         string
	model           string
	effort          string
	provider        string
	mode            AcquireMode
	systemPrompt    string
	lane            string
}

func slotKeyFor(spec AcquireSpec) ephemeralSlotKey {
	slot := spec.AccountSlotID
	if slot != "" {
		slot = wscred.NormalizeAccountSlotID(slot)
	}
	return ephemeralSlotKey{
		implicitDefault: spec.implicitDefault && slot == wscred.DefaultAccountSlotID,
		accountSlotID:   slot,
		harness:         strings.TrimSpace(spec.Harness),
		model:           strings.TrimSpace(spec.Model),
		effort:          strings.TrimSpace(spec.Effort),
		provider:        strings.TrimSpace(spec.Provider),
		mode:            spec.Mode,
		systemPrompt:    strings.TrimSpace(spec.SystemPrompt),
		lane:            strings.TrimSpace(spec.Lane),
	}
}

// fifoLock is a cancellable FIFO mutex so same-key acquisitions serialize in
// arrival order and respect per-call timeouts without opening a second process.
type fifoLock struct {
	mu      sync.Mutex
	locked  bool
	waiters []chan struct{}
}

func (l *fifoLock) acquire(ctx context.Context) error {
	l.mu.Lock()
	if !l.locked && len(l.waiters) == 0 {
		l.locked = true
		l.mu.Unlock()
		return nil
	}
	ch := make(chan struct{})
	l.waiters = append(l.waiters, ch)
	l.mu.Unlock()

	select {
	case <-ch:
		return nil
	case <-ctx.Done():
		l.mu.Lock()
		select {
		case <-ch:
			// Lock was handed to us concurrently with cancellation; pass it on.
			l.unlockLocked()
		default:
			for i, w := range l.waiters {
				if w == ch {
					l.waiters = append(l.waiters[:i], l.waiters[i+1:]...)
					break
				}
			}
		}
		l.mu.Unlock()
		return ctx.Err()
	}
}

func (l *fifoLock) release() {
	l.mu.Lock()
	l.unlockLocked()
	l.mu.Unlock()
}

func (l *fifoLock) unlockLocked() {
	if len(l.waiters) > 0 {
		next := l.waiters[0]
		l.waiters = l.waiters[1:]
		close(next)
		return
	}
	l.locked = false
}

// ephemeralPhaseTimer keeps phase budgets independent of context deadlines so
// tests can drive the response-start/inference handoff without elapsed time.
type ephemeralPhaseTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type realEphemeralPhaseTimer struct{ *time.Timer }

func (t realEphemeralPhaseTimer) C() <-chan time.Time { return t.Timer.C }

type ephemeralSlot struct {
	key  ephemeralSlotKey
	gate fifoLock

	// Fields protected by pool.mu:
	inUse    int
	lastUsed time.Time
	idleTTL  time.Duration
	// Idle LRU links: linked only while inUse == 0 and owned by p.slots.
	idlePrev   *ephemeralSlot
	idleNext   *ephemeralSlot
	idleListed bool

	// Owned by the gate holder, or by eviction after removal with inUse == 0.
	ephemeralGeneration
}

// EphemeralPool caches warm, non-persistent wsagent.Process slots keyed by
// exact (harness, accountSlotID, model, effort, provider, mode, systemPrompt, lane) with lazy start,
// FIFO per-slot serialization, bounded rotation or per-call reset, idle TTL
// eviction, and bounded cleanup of isolated harness state directories.
type EphemeralPool struct {
	onTokenUsage        func(TokenUsageDelta)
	activeAccountSlotID func(harness string) string
	resolveAccountSlot  func(harness, slot string) (string, error)
	config              wsconfig.Options
	backends            map[string]Backend
	scratchRoot         string
	defaultIdleTTL      time.Duration
	defaultTimeout      time.Duration
	startupTimeout      time.Duration
	recoveryTimeout     time.Duration
	shutdownTimeout     time.Duration
	maxStateSessions    int
	maxIdleWarmSlots    int
	now                 func() time.Time
	newPhaseTimer       func(time.Duration) ephemeralPhaseTimer

	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	callLog *EphemeralCallLog
	windows wscompact.WindowCache

	mu     sync.Mutex
	closed bool
	slots  map[ephemeralSlotKey]*ephemeralSlot
	// pendingStarts indexes in-flight pool-owned launches by handle so
	// InvalidateHarness can promptly cancel them without scanning slots.
	// Bounded by the number of launches actually in flight.
	pendingStarts    map[*ephemeralPendingStart]struct{}
	idleIndex        ephemeralIdleIndex
	epochs           map[string]uint64 // per-harness invalidation epochs
	epochAll         uint64            // bumped by InvalidateHarness("")
	scratchCwd       string
	scratchNamespace string
	scratchLease     *ephemeralNamespaceLease
	stopSweep        chan struct{}
	sweepDone        chan struct{}
}

// NewEphemeralPool creates a new EphemeralPool. Call Close on daemon shutdown
// to terminate cached processes and remove temporary scratch/agy directories.
func NewEphemeralPool(opts EphemeralPoolOptions) *EphemeralPool {
	idleTTL := opts.IdleTTL
	if idleTTL <= 0 {
		idleTTL = DefaultEphemeralIdleTTL
	}
	defaultTimeout := opts.DefaultTimeout
	if defaultTimeout <= 0 {
		defaultTimeout = DefaultEphemeralTimeout
	}
	startupTimeout := opts.StartupTimeout
	if startupTimeout <= 0 {
		startupTimeout = DefaultEphemeralStartupTimeout
	}
	maxState := opts.MaxStateSessions
	if maxState <= 0 {
		maxState = DefaultEphemeralMaxStateSessions
	}
	maxIdleWarm := opts.MaxIdleWarmSlots
	if maxIdleWarm <= 0 {
		maxIdleWarm = DefaultMaxIdleWarmSlots
	}
	nowFn := opts.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	backends := make(map[string]Backend, len(opts.Backends))
	for k, v := range opts.Backends {
		if v != nil {
			backends[k] = v
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &EphemeralPool{
		onTokenUsage:        opts.OnTokenUsage,
		activeAccountSlotID: opts.ActiveAccountSlotID,
		resolveAccountSlot:  opts.ResolveAccountSlot,
		config:              opts.Config,
		backends:            backends,
		scratchRoot:         opts.ScratchRoot,
		defaultIdleTTL:      idleTTL,
		defaultTimeout:      defaultTimeout,
		startupTimeout:      startupTimeout,
		recoveryTimeout:     ephemeralRecoveryTimeout,
		shutdownTimeout:     ephemeralShutdownTimeout,
		maxStateSessions:    maxState,
		maxIdleWarmSlots:    maxIdleWarm,
		now:                 nowFn,
		newPhaseTimer: func(d time.Duration) ephemeralPhaseTimer {
			return realEphemeralPhaseTimer{time.NewTimer(d)}
		},
		ctx:     ctx,
		cancel:  cancel,
		callLog: NewEphemeralCallLog(DefaultEphemeralLogCapacity, DefaultEphemeralLogMaxBodyBytes, nowFn),
		slots:   make(map[ephemeralSlotKey]*ephemeralSlot),
	}
	p.callLog.liveTokens = opts.LiveTokens
	sweepStaleEphemeralNamespaces(opts.ScratchRoot)
	sweep := opts.SweepInterval
	if sweep == 0 {
		sweep = min(idleTTL/2, 30*time.Second)
		if sweep < time.Second {
			sweep = time.Second
		}
	}
	if sweep > 0 {
		p.stopSweep = make(chan struct{})
		p.sweepDone = make(chan struct{})
		go p.sweepLoop(sweep)
	}
	return p
}

func (p *EphemeralPool) sweepLoop(interval time.Duration) {
	defer close(p.sweepDone)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			p.SweepIdle()
		case <-p.stopSweep:
			return
		}
	}
}

func (p *EphemeralPool) ensureScratchCwd() (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return "", ErrEphemeralPoolClosed
	}
	if p.scratchCwd != "" {
		return p.scratchCwd, nil
	}
	ns, err := p.ensureScratchNamespaceLocked()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(ns, "ws-ephemeral-cwd-*")
	if err != nil {
		return "", fmt.Errorf("ephemeral pool: create scratch cwd: %w", err)
	}
	p.scratchCwd = dir
	return dir, nil
}

// startupBudgetFor resolves the readiness (queue/reset/startup) budget for a
// spec. A positive AcquireSpec.startupTimeout overrides the pool default for
// that call only (the pre-router sets it); it never changes slot identity or
// the pool default other callers observe.
func (p *EphemeralPool) startupBudgetFor(spec AcquireSpec) time.Duration {
	if spec.startupTimeout > 0 {
		return spec.startupTimeout
	}
	return p.startupTimeout
}

func (p *EphemeralPool) acquireSlotRef(spec AcquireSpec) (*ephemeralSlot, error) {
	key := p.resolveSlotKey(spec)
	if key.harness == "" {
		return nil, errors.New("ephemeral pool: harness is required")
	}
	idleTTL := spec.IdleTTL
	if idleTTL <= 0 {
		idleTTL = p.defaultIdleTTL
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, ErrEphemeralPoolClosed
	}
	slot, ok := p.slots[key]
	if !ok {
		slot = &ephemeralSlot{
			key:      key,
			lastUsed: p.now(),
			idleTTL:  idleTTL,
		}
		p.slots[key] = slot
	} else if spec.IdleTTL > 0 {
		slot.idleTTL = spec.IdleTTL
	}
	p.unindexIdleLocked(slot)
	slot.inUse++
	p.wg.Add(1)
	evicted := p.trimIdleLocked()
	p.mu.Unlock()
	if len(evicted) > 0 {
		p.closeEvicted(evicted)
	}
	return slot, nil
}

func (p *EphemeralPool) releaseSlotRef(slot *ephemeralSlot) {
	p.mu.Lock()
	slot.inUse--
	slot.lastUsed = p.now()
	var evicted []*ephemeralSlot
	if slot.inUse == 0 {
		if p.closed {
			p.wg.Add(1)
			evicted = append(evicted, slot)
		} else if slot.proc != nil && p.slotStaleLocked(slot) {
			// Invalidated after publication but before this last release:
			// never idle a stale process for a later caller to reuse.
			if p.slots[slot.key] == slot {
				delete(p.slots, slot.key)
			}
			p.wg.Add(1)
			evicted = append(evicted, slot)
		} else {
			p.indexIdleLocked(slot)
			evicted = p.trimIdleLocked()
		}
	}
	p.mu.Unlock()
	if len(evicted) > 0 {
		p.closeEvicted(evicted)
	}
}

// CallLog returns the pool's in-memory audit call log, or nil when p is nil.
func (p *EphemeralPool) CallLog() *EphemeralCallLog {
	if p == nil {
		return nil
	}
	return p.callLog
}

// SlotCount reports the number of currently tracked slots in the pool.
func (p *EphemeralPool) SlotCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.slots)
}

func classifyContextOutcome(callCtx context.Context, err error) (EphemeralCallStatus, string) {
	ctxErr := callCtx.Err()
	if ctxErr == nil {
		ctxErr = err
	}
	if errors.Is(ctxErr, context.DeadlineExceeded) {
		return EphemeralStatusTimedOut, EphemeralErrTimeout
	}
	return EphemeralStatusCancelled, EphemeralErrCancelled
}

func isContextError(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
