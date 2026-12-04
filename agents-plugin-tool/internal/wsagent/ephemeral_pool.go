package wsagent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wslive"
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
)

// ephemeralStartError adds a classification without altering existing text or
// the wrapped error chain used by callers (including context cancellation).
type ephemeralStartError struct{ err error }

func (e ephemeralStartError) Error() string        { return e.err.Error() }
func (e ephemeralStartError) Unwrap() error        { return e.err }
func (e ephemeralStartError) Is(target error) bool { return target == ErrEphemeralStartFailed }

// AcquireSpec identifies an exact warm slot and its rotation/idle policy.
type AcquireSpec struct {
	AccountSlotID string
	Harness       string
	Model         string
	Effort        string
	Provider      string
	Mode          AcquireMode
	MaxTurns      int   // BoundedRotation rotation cap (0 -> DefaultEphemeralMaxTurns)
	MaxTokens     int64 // BoundedRotation token cap (0 -> DefaultEphemeralMaxTokens)
	SystemPrompt  string
	IdleTTL       time.Duration // 0 -> DefaultEphemeralIdleTTL
}

// EphemeralRequest is one lightweight call executed by EphemeralPool.
type EphemeralRequest struct {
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
	// the caller's context. Both zero keeps today's single Timeout behavior,
	// including a synchronous Send.
	ResponseStartTimeout time.Duration
	InferenceTimeout     time.Duration
}

// EphemeralPoolOptions configures an EphemeralPool. Zero values use package
// defaults and builtin backend registrations.
type EphemeralPoolOptions struct {
	// Backends supplies harness backends by name (e.g. daemon-configured
	// backends with credentials or Command overrides, or fakes in tests).
	// Missing harnesses fall back to builtinRegistration(harness).Backend.
	Backends map[string]Backend
	// ResolveAccountSlot authenticates an explicit slot at process startup.
	// Empty slots preserve the backend's existing default environment.
	ResolveAccountSlot func(harness, slot string) (configDir string, err error)
	// ScratchRoot is the parent directory for pool-owned empty scratch cwds
	// and isolated ephemeral state trees. Empty uses os.TempDir().
	ScratchRoot string
	// IdleTTL overrides DefaultEphemeralIdleTTL when positive.
	IdleTTL time.Duration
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
	// Now overrides time.Now for deterministic tests.
	Now func() time.Time
}

type ephemeralSlotKey struct {
	accountSlotID string
	harness       string
	model         string
	effort        string
	provider      string
	mode          AcquireMode
	systemPrompt  string
}

func slotKeyFor(spec AcquireSpec) ephemeralSlotKey {
	slot := spec.AccountSlotID
	if slot != "" {
		slot = wscred.NormalizeAccountSlotID(slot)
	}
	return ephemeralSlotKey{
		accountSlotID: slot,
		harness:       strings.TrimSpace(spec.Harness),
		model:         strings.TrimSpace(spec.Model),
		effort:        strings.TrimSpace(spec.Effort),
		provider:      strings.TrimSpace(spec.Provider),
		mode:          spec.Mode,
		systemPrompt:  strings.TrimSpace(spec.SystemPrompt),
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

	// Fields owned exclusively by the goroutine holding gate (or by pool
	// eviction/Close once removed from pool.slots with inUse == 0):
	// pendingSend is joined by recovery before gate ownership can be released.
	pendingSend <-chan error
	proc        Process
	controls    processControls
	lifecycle   LifecyclePolicy
	statePruner ephemeralStatePruner
	turns       int
	tokens      int64
	resets      int
	sessionID   string
	stateDir    string
	// epoch is the harness invalidation epoch the current proc was started
	// under; a proc whose epoch trails the pool's is never reused.
	epoch uint64
}

// EphemeralPool caches warm, non-persistent wsagent.Process slots keyed by
// exact (harness, accountSlotID, model, effort, provider, mode, systemPrompt) with lazy start,
// FIFO per-slot serialization, bounded rotation or per-call reset, idle TTL
// eviction, and bounded cleanup of isolated harness state directories.
type EphemeralPool struct {
	resolveAccountSlot func(harness, slot string) (string, error)
	backends           map[string]Backend
	scratchRoot        string
	defaultIdleTTL     time.Duration
	defaultTimeout     time.Duration
	startupTimeout     time.Duration
	recoveryTimeout    time.Duration
	maxStateSessions   int
	now                func() time.Time
	newPhaseTimer      func(time.Duration) ephemeralPhaseTimer

	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	callLog *EphemeralCallLog

	mu         sync.Mutex
	closed     bool
	slots      map[ephemeralSlotKey]*ephemeralSlot
	epochs     map[string]uint64 // per-harness invalidation epochs
	epochAll   uint64            // bumped by InvalidateHarness("")
	scratchCwd string
	stopSweep  chan struct{}
	sweepDone  chan struct{}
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
		resolveAccountSlot: opts.ResolveAccountSlot,
		backends:           backends,
		scratchRoot:        opts.ScratchRoot,
		defaultIdleTTL:     idleTTL,
		defaultTimeout:     defaultTimeout,
		startupTimeout:     startupTimeout,
		recoveryTimeout:    ephemeralRecoveryTimeout,
		maxStateSessions:   maxState,
		now:                nowFn,
		newPhaseTimer: func(d time.Duration) ephemeralPhaseTimer {
			return realEphemeralPhaseTimer{time.NewTimer(d)}
		},
		ctx:     ctx,
		cancel:  cancel,
		callLog: NewEphemeralCallLog(DefaultEphemeralLogCapacity, DefaultEphemeralLogMaxBodyBytes, nowFn),
		slots:   make(map[ephemeralSlotKey]*ephemeralSlot),
	}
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

func (p *EphemeralPool) backendFor(harness string) (Backend, error) {
	if b, ok := p.backends[harness]; ok && b != nil {
		return b, nil
	}
	if reg := builtinRegistration(harness); reg.Backend != nil {
		return reg.Backend, nil
	}
	return nil, fmt.Errorf("ephemeral pool: unknown harness %q", harness)
}

// SupportsHarness reports from memory whether harness has a backend registered
// in this pool or the built-in registrations.
func (p *EphemeralPool) SupportsHarness(harness string) bool {
	if p == nil {
		return false
	}
	harness = strings.TrimSpace(harness)
	if harness == "" {
		return false
	}
	_, err := p.backendFor(harness)
	return err == nil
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
	dir, err := os.MkdirTemp(p.scratchRoot, "ws-ephemeral-cwd-*")
	if err != nil {
		return "", fmt.Errorf("ephemeral pool: create scratch cwd: %w", err)
	}
	p.scratchCwd = dir
	return dir, nil
}

func (p *EphemeralPool) acquireSlotRef(spec AcquireSpec) (*ephemeralSlot, error) {
	key := slotKeyFor(spec)
	if key.harness == "" {
		return nil, errors.New("ephemeral pool: harness is required")
	}
	idleTTL := spec.IdleTTL
	if idleTTL <= 0 {
		idleTTL = p.defaultIdleTTL
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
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
	slot.inUse++
	p.wg.Add(1)
	return slot, nil
}

func (p *EphemeralPool) releaseSlotRef(slot *ephemeralSlot) {
	p.mu.Lock()
	slot.inUse--
	slot.lastUsed = p.now()
	p.mu.Unlock()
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

// Execute runs req on the exact slot matching req.Acquire, lazily starting the
// backend process on demand, serializing same-key calls FIFO, applying the
// PureOneShot or BoundedRotation reset policy, and optionally validating the
// JSON reply against req.ResponseSchema.
func (p *EphemeralPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	callID := p.callLog.begin(req)

	var schema map[string]any
	if len(bytes.TrimSpace(req.ResponseSchema)) > 0 {
		if err := json.Unmarshal(req.ResponseSchema, &schema); err != nil {
			outErr := fmt.Errorf("ephemeral pool: invalid response schema: %w", err)
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    EphemeralStatusFailed,
				errorCode: EphemeralErrInvalidSchema,
				errText:   outErr.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{outErr}
		}
	}
	backend, err := p.backendFor(strings.TrimSpace(req.Acquire.Harness))
	if err != nil {
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: EphemeralErrUnknownHarness,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	slot, err := p.acquireSlotRef(req.Acquire)
	if err != nil {
		code := EphemeralErrUnknownHarness
		if errors.Is(err, ErrEphemeralPoolClosed) {
			code = EphemeralErrPoolClosed
		}
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    EphemeralStatusFailed,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}

	handedOff := false
	defer func() {
		if !handedOff {
			p.releaseSlotRef(slot)
			p.wg.Done()
		}
	}()

	readyCtx, cancelReady := p.deriveCallContext(ctx, p.startupTimeout)
	defer cancelReady()

	if err := slot.gate.acquire(readyCtx); err != nil {
		err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}
	gateReleased := false
	defer func() {
		if !gateReleased && !handedOff {
			slot.gate.release()
		}
	}()

	// Gate handoff can win against cancellation, and the pool's AfterFunc
	// propagation is asynchronous. Check both sources before touching a process.
	err = ctx.Err()
	if err == nil {
		err = readyCtx.Err()
	}
	p.mu.Lock()
	closed := p.closed
	p.mu.Unlock()
	if err == nil && (closed || p.ctx.Err() != nil) {
		err = context.Canceled
	}
	if err != nil {
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status: st, errorCode: code, errText: err.Error(), hasError: true,
		})
		return "", ephemeralStartError{err}
	}

	if slot.proc != nil && p.slotStale(slot) {
		// The harness was invalidated while this slot was busy or queued; a
		// warm process from before the change must not serve a new call.
		slot.closeProcess()
	}
	if slot.proc != nil && slot.shouldReset(req.Acquire) {
		p.callLog.setStatus(callID, EphemeralStatusResetting)
		if err := slot.resetOrRestart(readyCtx, p.maxStateSessions); err != nil {
			err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
			st, code := classifyContextOutcome(readyCtx, err)
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    st,
				errorCode: code,
				errText:   err.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{err}
		}
	}
	if slot.proc == nil {
		p.callLog.setStatus(callID, EphemeralStatusStarting)
		if err := p.startSlot(readyCtx, slot, backend); err != nil {
			err = fmt.Errorf("ephemeral pool: startup: %w", err)
			st, code := EphemeralStatusFailed, EphemeralErrStartFailed
			if isContextError(err) {
				st, code = classifyContextOutcome(readyCtx, err)
			}
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    st,
				errorCode: code,
				errText:   err.Error(),
				hasError:  true,
			})
			return "", ephemeralStartError{err}
		}
	}
	if err := readyCtx.Err(); err != nil {
		// Context expired before Send: the warm process was not touched, so
		// keep it alive for the next caller instead of tearing it down.
		err = fmt.Errorf("ephemeral pool: queue/startup: %w", err)
		st, code := classifyContextOutcome(readyCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
		})
		return "", ephemeralStartError{err}
	}

	cancelReady()
	callCtx, cancelTurn := p.deriveTurnContext(ctx, req)
	defer cancelTurn()
	p.callLog.setStatus(callID, EphemeralStatusRunning)
	reply, usage, timedOut, err := p.runTurn(callCtx, slot, req)
	if timedOut {
		// Record terminal state immediately when caller returns, before the
		// async cleanup goroutine runs.
		st, code := classifyContextOutcome(callCtx, err)
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
			usage:     usage,
		})
		// Keep gate, slot ref and wg ownership until recovery completes. The
		// caller can fall back immediately; queued calls see only a reset or
		// fully closed process, never an interrupted conversation.
		handedOff = true
		gateReleased = true
		go func() {
			defer p.wg.Done()
			defer func() {
				slot.gate.release()
				p.releaseSlotRef(slot)
			}()
			p.reclaimTurn(slot)
		}()
		return "", err
	}
	if err != nil {
		slot.closeProcess()
		st, code := EphemeralStatusFailed, EphemeralErrTurnFailed
		if isContextError(err) {
			st, code = classifyContextOutcome(callCtx, err)
		}
		p.callLog.finish(callID, ephemeralFinishSpec{
			status:    st,
			errorCode: code,
			errText:   err.Error(),
			hasError:  true,
			usage:     usage,
		})
		return "", err
	}
	slot.turns++
	if p.slotStale(slot) {
		slot.closeProcess()
	}

	if schema != nil {
		cleaned, err := validateResponseJSON(reply, schema)
		if err != nil {
			code := EphemeralErrSchemaViolation
			if errors.Is(err, ErrInvalidJSONResponse) {
				code = EphemeralErrInvalidJSON
			}
			p.callLog.finish(callID, ephemeralFinishSpec{
				status:    EphemeralStatusFailed,
				errorCode: code,
				output:    reply,
				errText:   err.Error(),
				hasError:  true,
				usage:     usage,
				rejected:  true,
			})
			return "", err
		}
		p.callLog.finish(callID, ephemeralFinishSpec{
			status: EphemeralStatusSucceeded,
			output: cleaned,
			usage:  usage,
		})
		return cleaned, nil
	}
	p.callLog.finish(callID, ephemeralFinishSpec{
		status: EphemeralStatusSucceeded,
		output: reply,
		usage:  usage,
	})
	return reply, nil
}

// Reset explicitly resets the warm slot matching spec if one is running.
// Returns nil when no slot exists yet or after resetting/closing the slot.
func (p *EphemeralPool) Reset(ctx context.Context, spec AcquireSpec) error {
	if ctx == nil {
		ctx = context.Background()
	}
	key := slotKeyFor(spec)
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return ErrEphemeralPoolClosed
	}
	slot, ok := p.slots[key]
	if !ok {
		p.mu.Unlock()
		return nil
	}
	slot.inUse++
	p.wg.Add(1)
	p.mu.Unlock()

	defer func() {
		p.releaseSlotRef(slot)
		p.wg.Done()
	}()

	resetTimeout := time.Duration(0)
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		resetTimeout = p.defaultTimeout
	}
	callCtx, cancel := p.deriveCallContext(ctx, resetTimeout)
	defer cancel()
	if err := slot.gate.acquire(callCtx); err != nil {
		return err
	}
	defer slot.gate.release()

	if slot.proc == nil {
		return nil
	}
	if p.slotStale(slot) {
		slot.closeProcess()
		return nil
	}
	return slot.resetOrRestart(callCtx, p.maxStateSessions)
}

// currentEpochLocked is the invalidation epoch a proc of harness must have
// been started under; it only ever grows. p.mu must be held.
func (p *EphemeralPool) currentEpochLocked(harness string) uint64 {
	return p.epochAll + p.epochs[harness]
}

func (p *EphemeralPool) currentEpoch(harness string) uint64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.currentEpochLocked(harness)
}

func (p *EphemeralPool) slotStale(slot *ephemeralSlot) bool {
	return slot.epoch != p.currentEpoch(slot.key.harness)
}

// InvalidateHarness drops every warm process of harness, or of all harnesses
// when harness is empty, because something its processes bound at start (an
// account slot, a credential home, the runtime binary) changed. Idle slots are
// evicted and closed now and the count is returned. A busy slot finishes its
// in-flight call but is never reused afterward: the next call on it, queued or
// new, closes the stale process and starts a fresh one.
func (p *EphemeralPool) InvalidateHarness(harness string) int {
	if p == nil {
		return 0
	}
	harness = strings.TrimSpace(harness)
	var evicted []*ephemeralSlot
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return 0
	}
	if harness == "" {
		p.epochAll++
	} else {
		if p.epochs == nil {
			p.epochs = map[string]uint64{}
		}
		p.epochs[harness]++
	}
	for key, slot := range p.slots {
		if slot.inUse == 0 && (harness == "" || key.harness == harness) {
			delete(p.slots, key)
			evicted = append(evicted, slot)
		}
	}
	p.mu.Unlock()

	for _, slot := range evicted {
		slot.closeProcess()
	}
	return len(evicted)
}

func (p *EphemeralPool) deriveTurnContext(ctx context.Context, req EphemeralRequest) (context.Context, context.CancelFunc) {
	timeout := req.Timeout
	if req.ResponseStartTimeout > 0 || req.InferenceTimeout > 0 {
		timeout = 0
	} else if timeout <= 0 {
		timeout = p.defaultTimeout
	}
	return p.deriveCallContext(ctx, timeout)
}

func (p *EphemeralPool) deriveCallContext(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	merged, cancelMerged := context.WithCancel(ctx)
	stop := context.AfterFunc(p.ctx, cancelMerged)
	if timeout > 0 {
		tCtx, cancelTimeout := context.WithTimeout(merged, timeout)
		return tCtx, func() {
			cancelTimeout()
			stop()
			cancelMerged()
		}
	}
	return merged, func() {
		stop()
		cancelMerged()
	}
}

func (s *ephemeralSlot) shouldReset(spec AcquireSpec) bool {
	switch spec.Mode {
	case PureOneShot:
		return s.turns > 0
	case BoundedRotation:
		maxTurns := spec.MaxTurns
		if maxTurns <= 0 {
			maxTurns = DefaultEphemeralMaxTurns
		}
		if s.turns >= maxTurns {
			return true
		}
		maxTokens := spec.MaxTokens
		if maxTokens > 0 && s.tokens >= maxTokens {
			return true
		}
		return false
	default:
		return s.turns > 0
	}
}

func (s *ephemeralSlot) resetOrRestart(ctx context.Context, maxStateSessions int) error {
	if s.proc == nil {
		return nil
	}
	if err := s.controls.resetConversation(ctx); err != nil {
		// On ErrUnsupported or any reset error, close the process so the next
		// step starts a clean replacement for this exact slot.
		s.closeProcess()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return nil
	}
	s.didReset(maxStateSessions)
	return nil
}

func (s *ephemeralSlot) didReset(maxStateSessions int) {
	s.turns = 0
	s.tokens = 0
	s.resets++
	// Drain any buffered post-reset session id events without blocking so
	// isolated state-dir pruning preserves the newly opened session id.
	s.drainPendingEvents()
	if s.statePruner != nil && s.stateDir != "" && maxStateSessions > 0 && s.resets%maxStateSessions == 0 {
		s.statePruner.pruneEphemeralStateDir(s.stateDir, s.sessionID, maxStateSessions)
	}
}

// reclaimTurn owns slot.gate. Close unblocks Process controls on recovery
// expiry; join the control goroutine before releasing the gate or deleting state.
func (p *EphemeralPool) reclaimTurn(slot *ephemeralSlot) {
	if slot.pendingSend != nil {
		// The prompt may still be undelivered: Interrupt cannot guarantee a
		// TurnEnd. Close unblocks transport Send, then join it before either
		// deleting state or letting another caller use this slot.
		_ = slot.proc.Close()
		<-slot.pendingSend
		slot.pendingSend = nil
		slot.proc = nil
		slot.closeProcess()
		return
	}
	ctx, cancel := context.WithTimeout(p.ctx, p.recoveryTimeout)
	defer cancel()
	proc, controls := slot.proc, slot.controls
	done := make(chan error, 1)
	go func() {
		if err := proc.Interrupt(); err != nil {
			done <- err
			return
		}
		// Reset is a between-turn operation (Claude's /clear in particular).
		// Consume the interrupted turn's boundary before resetting, so a late
		// TurnEnd cannot be mistaken for the reset or the next inference.
		for {
			select {
			case ev, ok := <-proc.Events():
				if !ok || ev.Fatal != nil || ev.ModelFailure != "" {
					done <- io.ErrClosedPipe
					return
				}
				if ev.TurnEnd {
					done <- controls.resetConversation(ctx)
					return
				}
			case <-ctx.Done():
				done <- ctx.Err()
				return
			}
		}
	}()
	select {
	case err := <-done:
		if err == nil && ctx.Err() == nil && !p.slotStale(slot) && slot.drainPendingEvents() == nil {
			slot.didReset(p.maxStateSessions)
			return
		}
	case <-ctx.Done():
		// Interrupt has no context parameter. Closing the process also
		// releases any outstanding transport control wait.
		_ = proc.Close()
		<-done
		slot.proc = nil
		slot.closeProcess()
		return
	}
	slot.closeProcess()
}

func (s *ephemeralSlot) drainPendingEvents() error {
	if s.proc == nil {
		return nil
	}
	events := s.proc.Events()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return io.ErrClosedPipe
			}
			if ev.Fatal != nil {
				return ev.Fatal
			}
			if ev.ModelFailure != "" {
				return errors.New(ev.ModelFailure)
			}
			if ev.SessionID != "" {
				s.sessionID = ev.SessionID
			}
		default:
			return nil
		}
	}
}

func (s *ephemeralSlot) closeProcess() {
	if s.proc != nil {
		_ = s.proc.Close()
		s.proc = nil
	}
	s.controls = processControls{}
	s.turns = 0
	s.tokens = 0
	s.sessionID = ""
	if s.stateDir != "" {
		_ = os.RemoveAll(s.stateDir)
		s.stateDir = ""
	}
}

func (p *EphemeralPool) startSlot(ctx context.Context, slot *ephemeralSlot, backend Backend) error {
	// Captured before Start binds anything: an InvalidateHarness that lands
	// while the process starts leaves it stale rather than silently current.
	epoch := p.currentEpoch(slot.key.harness)
	reg := builtinRegistration(slot.key.harness)
	lifecycle := reg.Lifecycle
	slot.lifecycle = lifecycle
	if pruner, ok := backend.(ephemeralStatePruner); ok {
		slot.statePruner = pruner
	} else if pruner, ok := reg.Backend.(ephemeralStatePruner); ok {
		slot.statePruner = pruner
	} else {
		slot.statePruner = nil
	}
	spec := StartSpec{
		Ephemeral:       true,
		Model:           slot.key.model,
		Effort:          slot.key.effort,
		Provider:        slot.key.provider,
		PermissionLevel: PermissionReadOnly,
		SystemPrompt:    slot.key.systemPrompt,
		Env:             environ(),
	}
	if lifecycle.EphemeralNoScratchCwd {
		// Keep in-process ephemeral slots completely off disk (no scratch mkdir).
		spec.Root = os.TempDir()
		spec.Cwd = spec.Root
	} else {
		cwd, err := p.ensureScratchCwd()
		if err != nil {
			return err
		}
		spec.Root = cwd
		spec.Cwd = cwd
	}
	if lifecycle.EphemeralIsolatedStateDir {
		stateDir, err := os.MkdirTemp(p.scratchRoot, "ws-ephemeral-state-*")
		if err != nil {
			return fmt.Errorf("ephemeral pool: create isolated state dir: %w", err)
		}
		slot.stateDir = stateDir
		spec.ephemeralStateDir = stateDir
	}
	// Start the long-lived process with the pool's lifetime context (p.ctx), not
	// the per-call ctx, because in-process backends bind their event loop
	// lifetime to the context passed to Start. Still honor call ctx
	// cancellation/timeout while Start is in progress.
	type startResult struct {
		proc Process
		err  error
	}
	started := make(chan startResult, 1)
	go func() {
		if slot.key.accountSlotID != "" {
			if !wscred.SupportedSlotHarness(slot.key.harness) {
				started <- startResult{err: errors.New("ephemeral pool: account_slot_unsupported")}
				return
			}
			if p.resolveAccountSlot == nil {
				started <- startResult{err: errors.New("ephemeral pool: account slot resolver is unavailable")}
				return
			}
			configDir, err := p.resolveAccountSlot(slot.key.harness, slot.key.accountSlotID)
			if err != nil {
				started <- startResult{err: err}
				return
			}
			if slot.key.accountSlotID != wscred.DefaultAccountSlotID && strings.TrimSpace(configDir) == "" {
				started <- startResult{err: errors.New("ephemeral pool: account slot config directory is empty")}
				return
			}
			spec.AccountSlotID = slot.key.accountSlotID
			spec.AccountConfigDir = configDir
		}
		if err := ctx.Err(); err != nil {
			started <- startResult{err: err}
			return
		}
		proc, err := backend.Start(p.ctx, spec)
		started <- startResult{proc: proc, err: err}
	}()
	select {
	case res := <-started:
		if res.err != nil {
			if slot.stateDir != "" {
				_ = os.RemoveAll(slot.stateDir)
				slot.stateDir = ""
			}
			return res.err
		}
		if ctx.Err() != nil {
			_ = res.proc.Close()
			if slot.stateDir != "" {
				_ = os.RemoveAll(slot.stateDir)
				slot.stateDir = ""
			}
			return ctx.Err()
		}
		slot.proc = res.proc
		slot.epoch = epoch
		slot.controls = controlsFor(res.proc)
		slot.turns = 0
		slot.tokens = 0
		slot.resets = 0
		return nil
	case <-ctx.Done():
		stateDir := slot.stateDir
		slot.stateDir = ""
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			res := <-started
			if res.proc != nil {
				_ = res.proc.Close()
			}
			if stateDir != "" {
				_ = os.RemoveAll(stateDir)
			}
		}()
		return ctx.Err()
	}
}

// ephemeralTurnActivity excludes startup/reset metadata and independent status
// traffic; only turn-scoped activity starts the inference completion budget.
func ephemeralTurnActivity(ev Event) bool {
	return ev.TurnStart || ev.ModelContent || ev.Retry != nil ||
		(ev.Live != nil && ev.Live.Kind != wslive.KindStatus) || ev.TurnEnd || ev.Fatal != nil
}

func (p *EphemeralPool) runTurn(ctx context.Context, slot *ephemeralSlot, req EphemeralRequest) (string, *EphemeralCallUsage, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", nil, false, ephemeralStartError{err}
	}
	// Clear any trailing buffered events from a prior turn (including
	// BoundedRotation turns where Reset did not run) before sending.
	slot.drainPendingEvents()
	twoPhase := req.ResponseStartTimeout > 0 || req.InferenceTimeout > 0
	var phaseTimer ephemeralPhaseTimer
	var phaseC <-chan time.Time
	phaseStarted := false
	armPhase := func(d time.Duration) {
		if phaseTimer != nil {
			phaseTimer.Stop()
		}
		phaseC = nil
		if d > 0 {
			phaseTimer = p.newPhaseTimer(d)
			phaseC = phaseTimer.C()
		}
	}
	defer func() {
		if phaseTimer != nil {
			phaseTimer.Stop()
		}
	}()
	var sent <-chan error
	if twoPhase {
		// Count from invocation, including time blocked in the transport. Read
		// events alongside Send: activity can precede the transport's return.
		armPhase(req.ResponseStartTimeout)
		done := make(chan error, 1)
		proc := slot.proc
		slot.pendingSend = done
		sent = done
		go func() { done <- proc.Send(req.Prompt) }()
	} else if err := slot.proc.Send(req.Prompt); err != nil {
		return "", nil, false, err
	}
	var finalParts []string
	var lastPartial string
	var usage EphemeralCallUsage
	var hasUsage bool
	usagePtr := func() *EphemeralCallUsage {
		if !hasUsage {
			return nil
		}
		cp := usage
		return &cp
	}
	events := slot.proc.Events()
	terminal := false
	var terminalReply string
	var terminalErr error
	for {
		if terminal && sent == nil {
			return terminalReply, usagePtr(), false, terminalErr
		}
		select {
		case err := <-sent:
			sent = nil
			slot.pendingSend = nil
			if err != nil {
				return "", usagePtr(), false, err
			}
		case <-phaseC:
			if phaseStarted {
				return "", usagePtr(), true, ErrInferenceTimeout
			}
			return "", usagePtr(), true, ErrResponseStartTimeout
		case ev, ok := <-events:
			if !ok {
				terminal, terminalErr, events = true, io.ErrClosedPipe, nil
				continue
			}
			if twoPhase && !phaseStarted && ephemeralTurnActivity(ev) {
				phaseStarted = true
				armPhase(req.InferenceTimeout)
			}
			if ev.SessionID != "" {
				slot.sessionID = ev.SessionID
			}
			for _, delta := range ev.TokenUsages {
				if norm, ok := normalizeTokenUsageDelta(delta); ok {
					usage.Input += norm.Input
					usage.Output += norm.Output
					usage.CacheRead += norm.CacheRead
					usage.CacheWrite += norm.CacheWrite
					hasUsage = true
				}
			}
			if ev.Live != nil {
				switch ev.Live.Kind {
				case wslive.KindReply:
					if ev.Live.Final {
						if t := strings.TrimSpace(ev.Live.Text); t != "" {
							finalParts = append(finalParts, t)
						}
					} else if t := strings.TrimSpace(ev.Live.Text); t != "" {
						lastPartial = t
					}
				case wslive.KindStatus:
					if ev.Live.Context != nil && ev.Live.Context.Tokens != nil {
						slot.tokens = *ev.Live.Context.Tokens
					}
				}
			}
			if ev.Fatal != nil {
				terminal, terminalErr, events = true, ev.Fatal, nil
				continue
			}
			if ev.TurnEnd {
				terminal, events = true, nil
				switch {
				case ev.TurnError != "":
					terminalErr = errors.New(ev.TurnError)
				case ev.ModelFailure != "":
					terminalErr = errors.New(ev.ModelFailure)
				case len(finalParts) > 0:
					terminalReply = strings.Join(finalParts, "\n")
				default:
					terminalReply = lastPartial
				}
			}
		case <-ctx.Done():
			return "", usagePtr(), true, ctx.Err()
		}
	}
}

// SweepIdle evicts and closes all idle slots whose IdleTTL has elapsed.
func (p *EphemeralPool) SweepIdle() int {
	now := p.now()
	var evicted []*ephemeralSlot
	p.mu.Lock()
	for key, slot := range p.slots {
		if slot.inUse == 0 && now.Sub(slot.lastUsed) >= slot.idleTTL {
			delete(p.slots, key)
			evicted = append(evicted, slot)
		}
	}
	p.mu.Unlock()

	for _, slot := range evicted {
		slot.closeProcess()
	}
	return len(evicted)
}

// Close stops idle sweeping, cancels in-flight calls, closes every cached
// process, and deletes all temporary isolated state and scratch cwd trees.
func (p *EphemeralPool) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	stopSweep := p.stopSweep
	sweepDone := p.sweepDone
	p.mu.Unlock()

	if stopSweep != nil {
		close(stopSweep)
		<-sweepDone
	}

	p.cancel()
	p.wg.Wait()

	p.mu.Lock()
	slots := make([]*ephemeralSlot, 0, len(p.slots))
	for key, slot := range p.slots {
		slots = append(slots, slot)
		delete(p.slots, key)
	}
	scratchCwd := p.scratchCwd
	p.scratchCwd = ""
	p.mu.Unlock()

	for _, slot := range slots {
		slot.closeProcess()
	}
	if scratchCwd != "" {
		_ = os.RemoveAll(scratchCwd)
	}
	return nil
}

// decodeSingleJSON accepts exactly one complete JSON value.
func decodeSingleJSON(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var value, trailing any
	if dec.Decode(&value) != nil {
		return nil, false
	}
	return value, dec.Decode(&trailing) == io.EOF
}

// extractJSONReply prefers direct JSON, then a unique valid fenced block,
// then a unique balanced object or array in surrounding prose.
func extractJSONReply(reply string) (string, error) {
	s := strings.TrimSpace(reply)
	if _, ok := decodeSingleJSON(s); ok {
		return s, nil
	}
	var found string
	count := 0
	lines := strings.Split(s, "\n")
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		n := len(line) - len(strings.TrimLeft(line, "`"))
		if n < 3 || strings.Contains(line[n:], "`") {
			continue
		}
		for j := i + 1; j < len(lines); j++ {
			close := strings.TrimSpace(lines[j])
			if len(close) < n || strings.Trim(close, "`") != "" {
				continue
			}
			body := strings.TrimSpace(strings.Join(lines[i+1:j], "\n"))
			if _, ok := decodeSingleJSON(body); ok {
				found = body
				count++
				if count > 1 {
					return "", ErrInvalidJSONResponse
				}
			}
			i = j
			break
		}
	}
	if count == 1 {
		return found, nil
	}
	for i := 0; i < len(s); i++ {
		if s[i] == '"' {
			if end, ok := findQuotedLiteralEnd(s, i); ok {
				i = end
				continue
			}
		}
		if s[i] != '{' && s[i] != '[' {
			continue
		}
		end, ok := findBalancedJSONSpan(s, i)
		if !ok {
			return "", ErrInvalidJSONResponse
		}
		candidate := s[i : end+1]
		if _, ok := decodeSingleJSON(candidate); ok {
			found = candidate
			count++
			if count > 1 {
				return "", ErrInvalidJSONResponse
			}
		}
		i = end
	}
	if count == 1 {
		return found, nil
	}
	return "", ErrInvalidJSONResponse
}

// findBalancedJSONSpan scans one top-level balanced {...} or [...] span
// starting at start while respecting JSON string literals and escapes.
func findBalancedJSONSpan(s string, start int) (int, bool) {
	var stack []byte
	quoted, escaped := false, false
	for i := start; i < len(s); i++ {
		c := s[i]
		if quoted {
			if escaped {
				escaped = false
			} else if c == '\\' {
				escaped = true
			} else if c == '"' {
				quoted = false
			}
			continue
		}
		switch c {
		case '"':
			quoted = true
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if len(stack) == 0 || stack[len(stack)-1] != c {
				return 0, false
			}
			stack = stack[:len(stack)-1]
		}
		if len(stack) == 0 {
			return i, true
		}
	}
	return 0, false
}

// findQuotedLiteralEnd returns the inclusive closing quote index of a
// single-line quoted literal starting at start, unless an unmatched prose
// quote would swallow the start of a valid balanced JSON span extending past
// that closing quote.
func findQuotedLiteralEnd(s string, start int) (int, bool) {
	escaped := false
	end := -1
	for j := start + 1; j < len(s); j++ {
		c := s[j]
		if c == '\n' || c == '\r' {
			return 0, false
		}
		if escaped {
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			end = j
			break
		}
	}
	if end < 0 {
		return 0, false
	}
	for k := start + 1; k < end; k++ {
		if s[k] != '{' && s[k] != '[' {
			continue
		}
		if spanEnd, ok := findBalancedJSONSpan(s, k); ok && spanEnd > end {
			if _, valid := decodeSingleJSON(s[k : spanEnd+1]); valid {
				return 0, false
			}
		}
	}
	return end, true
}

func validateResponseJSON(reply string, schema map[string]any) (string, error) {
	cleaned, err := extractJSONReply(reply)
	if err != nil {
		return "", err
	}
	value, ok := decodeSingleJSON(cleaned)
	if !ok {
		return "", ErrInvalidJSONResponse
	}
	if err := validateSchemaValue(value, schema, "$"); err != nil {
		return "", fmt.Errorf("%w: %v", ErrSchemaViolation, err)
	}
	return cleaned, nil
}

func validateSchemaValue(value any, schema map[string]any, path string) error {
	if schema == nil {
		return nil
	}
	if typ, ok := schema["type"]; ok {
		if err := validateSchemaType(value, typ, path); err != nil {
			return err
		}
	}
	if rawEnum, ok := schema["enum"].([]any); ok {
		matched := false
		for _, candidate := range rawEnum {
			if jsonValuesEqual(value, candidate) {
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("%s: value %v is not in enum", path, value)
		}
	}
	if constVal, ok := schema["const"]; ok {
		if !jsonValuesEqual(value, constVal) {
			return fmt.Errorf("%s: value %v does not match const %v", path, value, constVal)
		}
	}
	switch v := value.(type) {
	case map[string]any:
		if reqs, ok := schema["required"].([]any); ok {
			for _, r := range reqs {
				name, _ := r.(string)
				if name != "" {
					if _, exists := v[name]; !exists {
						return fmt.Errorf("%s: missing required property %q", path, name)
					}
				}
			}
		}
		props, _ := schema["properties"].(map[string]any)
		for k, propVal := range v {
			if propSchema, exists := props[k]; exists {
				if sm, ok := propSchema.(map[string]any); ok {
					if err := validateSchemaValue(propVal, sm, path+"."+k); err != nil {
						return err
					}
				}
				continue
			}
			if addl, hasAddl := schema["additionalProperties"]; hasAddl {
				switch a := addl.(type) {
				case bool:
					if !a {
						return fmt.Errorf("%s: unexpected property %q", path, k)
					}
				case map[string]any:
					if err := validateSchemaValue(propVal, a, path+"."+k); err != nil {
						return err
					}
				}
			}
		}
	case []any:
		if minItems, ok := schemaNumber(schema["minItems"]); ok && float64(len(v)) < minItems {
			return fmt.Errorf("%s: array length %d < minItems %v", path, len(v), minItems)
		}
		if maxItems, ok := schemaNumber(schema["maxItems"]); ok && float64(len(v)) > maxItems {
			return fmt.Errorf("%s: array length %d > maxItems %v", path, len(v), maxItems)
		}
		if itemSchema, ok := schema["items"].(map[string]any); ok {
			for i, item := range v {
				if err := validateSchemaValue(item, itemSchema, fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case string:
		if minLen, ok := schemaNumber(schema["minLength"]); ok && float64(len([]rune(v))) < minLen {
			return fmt.Errorf("%s: string length < minLength %v", path, minLen)
		}
		if maxLen, ok := schemaNumber(schema["maxLength"]); ok && float64(len([]rune(v))) > maxLen {
			return fmt.Errorf("%s: string length > maxLength %v", path, maxLen)
		}
	case json.Number:
		if n, err := v.Float64(); err == nil {
			if minVal, ok := schemaNumber(schema["minimum"]); ok && n < minVal {
				return fmt.Errorf("%s: value %v < minimum %v", path, n, minVal)
			}
			if maxVal, ok := schemaNumber(schema["maximum"]); ok && n > maxVal {
				return fmt.Errorf("%s: value %v > maximum %v", path, n, maxVal)
			}
		}
	}
	return nil
}

func validateSchemaType(value any, rawType any, path string) error {
	var allowed []string
	switch t := rawType.(type) {
	case string:
		allowed = []string{t}
	case []any:
		for _, item := range t {
			if s, ok := item.(string); ok {
				allowed = append(allowed, s)
			}
		}
	default:
		return nil
	}
	for _, kind := range allowed {
		if matchesSchemaType(value, kind) {
			return nil
		}
	}
	return fmt.Errorf("%s: expected type %v", path, allowed)
}

func matchesSchemaType(value any, kind string) bool {
	switch kind {
	case "null":
		return value == nil
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "string":
		_, ok := value.(string)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "number":
		_, ok := value.(json.Number)
		return ok
	case "integer":
		num, ok := value.(json.Number)
		if !ok {
			return false
		}
		f, err := num.Float64()
		return err == nil && math.Trunc(f) == f
	}
	return false
}

func schemaNumber(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	}
	return 0, false
}

func jsonValuesEqual(a, b any) bool {
	ab, err1 := json.Marshal(a)
	bb, err2 := json.Marshal(b)
	if err1 != nil || err2 != nil {
		return false
	}
	return bytes.Equal(ab, bb)
}
