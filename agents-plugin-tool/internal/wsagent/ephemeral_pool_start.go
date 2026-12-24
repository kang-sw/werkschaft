package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// ephemeralPendingStart indexes one in-flight pool-owned launch so
// InvalidateHarness can cancel it promptly without scanning hot slots.
type ephemeralPendingStart struct {
	harness       string
	attemptCancel context.CancelFunc
	procCancel    context.CancelFunc
}

func (s *ephemeralPendingStart) cancel() {
	s.attemptCancel()
	s.procCancel()
}

// ephemeralStartAttempt is one bounded launch. attempt is the standard
// timeout context bounding the launch itself; procCtx is the separate
// context handed to Backend.Start. The attempt is bound to the process
// context only until successful publication (stopBind), after which the
// process is governed by the pool context and the cancel func stored in
// its generation (called at retirement). No goroutine lingers per start:
// expiry, pool shutdown, and invalidation all act through context
// cancellation, and every waiter also selects on the attempt so a backend
// that ignores cancellation cannot hold the slot gate.
type ephemeralStartAttempt struct {
	slot          *ephemeralSlot
	epoch         uint64
	stateDir      string
	attempt       context.Context
	attemptCancel context.CancelFunc
	procCancel    context.CancelFunc
	stopBind      func() bool
	poolOwned     bool
	pending       *ephemeralPendingStart
}

func (a *ephemeralStartAttempt) cancel() {
	a.attemptCancel()
	a.procCancel()
}

func (a *ephemeralStartAttempt) generation(res ephemeralStartResult) ephemeralGeneration {
	return ephemeralGeneration{
		proc:       res.proc,
		childExits: res.childExits,
		stateDir:   a.stateDir,
		procCancel: a.procCancel,
	}
}

// registerPendingStartLocked indexes a pool-owned launch. p.mu must be held;
// capturing the epoch and registering under the same lock makes the pair
// atomic against InvalidateHarness, which bumps the epoch and collects
// pending launches under p.mu.
func (p *EphemeralPool) registerPendingStartLocked(harness string, attemptCancel, procCancel context.CancelFunc) *ephemeralPendingStart {
	if p.pendingStarts == nil {
		p.pendingStarts = map[*ephemeralPendingStart]struct{}{}
	}
	pending := &ephemeralPendingStart{harness: harness, attemptCancel: attemptCancel, procCancel: procCancel}
	p.pendingStarts[pending] = struct{}{}
	return pending
}

func (p *EphemeralPool) unregisterPendingStart(a *ephemeralStartAttempt) {
	if a == nil || a.pending == nil {
		return
	}
	p.mu.Lock()
	delete(p.pendingStarts, a.pending)
	p.mu.Unlock()
}

type ephemeralStartResult struct {
	proc       Process
	childExits []<-chan struct{}
	err        error
}

// publishStart is the single publication path for a finished start, used
// identically whether the caller is still present or a background finisher
// owns the launch. It installs the process as the slot generation only
// after revalidating the pool-owned conditions (pool open, slot identity,
// harness epoch current, attempt unexpired, harness enabled) under p.mu,
// and never pre-assigns slot fields. Ordinary launches keep their legacy
// scope: an epoch changed during Start still publishes under the captured
// epoch and is retired as stale by its first release. The attempt is
// unbound from the process context only here, on success.
func (p *EphemeralPool) publishStart(a *ephemeralStartAttempt, res ephemeralStartResult) bool {
	if res.err != nil || res.proc == nil {
		p.unregisterPendingStart(a)
		a.cancel()
		return false
	}
	if a.poolOwned {
		if err := disabledHarnessError(p.config, a.slot.key.harness); err != nil {
			p.unregisterPendingStart(a)
			a.cancel()
			return false
		}
	}
	p.mu.Lock()
	ok := a.attempt.Err() == nil && !p.closed && p.ctx.Err() == nil
	if ok && a.poolOwned {
		ok = p.slots[a.slot.key] == a.slot && a.epoch == p.currentEpochLocked(a.slot.key.harness)
	}
	if ok {
		// Unbind attempt expiry from the process context. If the attempt
		// already fired, the binding cannot be stopped and the process
		// (bound to the cancelled context) must not be trusted warm.
		ok = a.stopBind()
	}
	if ok {
		a.slot.proc = res.proc
		a.slot.childExits = res.childExits
		a.slot.stateDir = a.stateDir
		a.slot.epoch = a.epoch
		a.slot.controls = controlsFor(res.proc)
		a.slot.procCancel = a.procCancel
	}
	if a.pending != nil {
		delete(p.pendingStarts, a.pending)
	}
	p.mu.Unlock()
	if !ok {
		a.cancel()
		return false
	}
	a.attemptCancel()
	return true
}

// startFailure maps an unpublished result to the error its caller observes.
func (p *EphemeralPool) startFailure(a *ephemeralStartAttempt, res ephemeralStartResult) error {
	if res.err != nil {
		return res.err
	}
	if err := a.attempt.Err(); err != nil {
		return err
	}
	if err := disabledHarnessError(p.config, a.slot.key.harness); err != nil {
		return err
	}
	return context.Canceled
}

// detachStartCleanup cleans an already-received result off-slot. The extra
// wg reference (taken while the caller or finisher still holds its own)
// retains the pool scratch lease until the child-exit barrier and state
// removal finish, without holding the gate.
func (p *EphemeralPool) detachStartCleanup(a *ephemeralStartAttempt, res ephemeralStartResult) <-chan struct{} {
	done := make(chan struct{})
	p.wg.Add(1)
	gen := a.generation(res)
	go func() {
		defer p.wg.Done()
		defer close(done)
		a.cancel()
		gen.cleanup()
	}()
	return done
}

// detachLateStartCleanup retains a wg reference for a launch whose result
// has not arrived yet (the backend ignored cancellation); the cleanup runs
// whenever Start eventually returns, however late.
func (p *EphemeralPool) detachLateStartCleanup(a *ephemeralStartAttempt, started <-chan ephemeralStartResult) {
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		res := <-started
		a.cancel()
		a.generation(res).cleanup()
	}()
}

// startSlot launches the backend for slot. startupTimeout is the effective
// budget for this attempt, counted from launch (not from queueing).
//
// Ordinary callers keep the legacy scope: caller cancellation cancels the
// attempt and the late result is cleaned up off-slot. Pool-owned callers
// (AcquireSpec.startupTimeout > 0, i.e. the pre-router, and EnsureWarm) are
// independent of caller presence: the caller may leave at any point and a
// background finisher completes the launch through the same publishStart
// path, publishing a still-valid success as the warm slot or cleaning up
// otherwise. The attempt deadline (launch + budget), pool Close, and
// InvalidateHarness all cancel the attempt and release the gate promptly
// even if the backend ignores cancellation; a detached cleanup retains
// the late result. handedOff reports that gate, slot reference and the
// caller's wg reference moved to the finisher.
func (p *EphemeralPool) startSlot(ctx context.Context, slot *ephemeralSlot, backend Backend, startupTimeout time.Duration, poolOwned bool) (bool, error) {
	if err := disabledHarnessError(p.config, slot.key.harness); err != nil {
		return false, err
	}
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
			return false, err
		}
		spec.Root = cwd
		spec.Cwd = cwd
	}
	if lifecycle.EphemeralIsolatedStateDir {
		ns, err := p.ensureScratchNamespace()
		if err != nil {
			return false, fmt.Errorf("ephemeral pool: create isolated state dir: %w", err)
		}
		stateDir, err := os.MkdirTemp(ns, "ws-ephemeral-state-*")
		if err != nil {
			return false, fmt.Errorf("ephemeral pool: create isolated state dir: %w", err)
		}
		spec.ephemeralStateDir = stateDir
	}
	effective := startupTimeout
	if effective <= 0 {
		effective = p.startupTimeout
	}
	attempt, attemptCancel := context.WithTimeout(p.ctx, effective)
	// No deferred attemptCancel here: a handed-off (pool-owned) attempt
	// outlives this call, and publishStart / the finisher cancel it at
	// their decision point. Every select path below reaches exactly one
	// of those owners before returning.
	procCtx, procCancel := context.WithCancel(p.ctx)
	stopBind := context.AfterFunc(attempt, procCancel)
	// Absolute launch deadline for ephemeral handshake steps. Non-ephemeral
	// launches leave this zero and keep their fixed step limits.
	spec.ephemeralStartupDeadline, _ = attempt.Deadline()
	at := &ephemeralStartAttempt{
		slot:          slot,
		stateDir:      spec.ephemeralStateDir,
		attempt:       attempt,
		attemptCancel: attemptCancel,
		procCancel:    procCancel,
		stopBind:      stopBind,
		poolOwned:     poolOwned,
	}
	// Captured before Start binds anything, atomically with pending-start
	// registration: an InvalidateHarness landing while the process starts
	// either is reflected in this epoch or cancels this pending launch.
	p.mu.Lock()
	at.epoch = p.currentEpochLocked(slot.key.harness)
	if poolOwned {
		at.pending = p.registerPendingStartLocked(slot.key.harness, attemptCancel, procCancel)
	}
	p.mu.Unlock()

	key := slot.key
	started := make(chan ephemeralStartResult, 1)
	go func() {
		if key.accountSlotID != "" {
			if !wscred.SupportedSlotHarness(key.harness) {
				started <- ephemeralStartResult{err: errors.New("ephemeral pool: account_slot_unsupported")}
				return
			}
			if p.resolveAccountSlot == nil {
				started <- ephemeralStartResult{err: errors.New("ephemeral pool: account slot resolver is unavailable")}
				return
			}
			requested := key.accountSlotID
			if key.implicitDefault {
				requested = ""
			}
			configDir, err := p.resolveAccountSlot(key.harness, requested)
			if err != nil {
				started <- ephemeralStartResult{err: err}
				return
			}
			if key.accountSlotID != wscred.DefaultAccountSlotID && strings.TrimSpace(configDir) == "" {
				started <- ephemeralStartResult{err: errors.New("ephemeral pool: account slot config directory is empty")}
				return
			}
			spec.AccountSlotID = key.accountSlotID
			spec.AccountConfigDir = configDir
		}
		if err := attempt.Err(); err != nil {
			started <- ephemeralStartResult{err: err}
			return
		}
		var exits []<-chan struct{}
		spec.ephemeralChildStarted = func(exited <-chan struct{}) {
			exits = append(exits, exited)
		}
		proc, err := backend.Start(procCtx, spec)
		started <- ephemeralStartResult{proc: proc, childExits: exits, err: err}
	}()

	select {
	case res := <-started:
		callerErr := ctx.Err()
		if poolOwned {
			// Publication is decided here even if the caller has just
			// left; a published process stays warm for the next caller.
			if p.publishStart(at, res) {
				return false, callerErr
			}
			p.detachStartCleanup(at, res)
			if callerErr != nil {
				return false, callerErr
			}
			return false, p.startFailure(at, res)
		}
		if callerErr == nil && p.publishStart(at, res) {
			return false, nil
		}
		if callerErr != nil {
			at.cancel()
		}
		done := p.detachStartCleanup(at, res)
		waitEphemeralCleanup(done, 1, p.recoveryTimeout)
		if callerErr != nil {
			return false, callerErr
		}
		return false, p.startFailure(at, res)
	case <-ctx.Done():
		callerErr := ctx.Err()
		if poolOwned {
			// Transfer ownership instead of cancelling the attempt: it
			// stays bounded by its own launch deadline.
			go p.completePoolOwnedStart(at, started)
			return true, callerErr
		}
		at.cancel()
		p.detachLateStartCleanup(at, started)
		return false, callerErr
	case <-attempt.Done():
		err := attempt.Err()
		if err == nil {
			err = context.Canceled
		}
		if poolOwned {
			go p.completePoolOwnedStart(at, started)
			return true, err
		}
		at.cancel()
		p.detachLateStartCleanup(at, started)
		return false, err
	}
}

// completePoolOwnedStart finishes a pool-owned attempt whose caller has
// left. It owns the slot gate, the slot reference and one wg reference,
// each released here exactly once. It never blocks past the attempt: on
// expiry, pool Close, or invalidation it cancels the launch, detaches the
// late cleanup, and releases the gate even if the backend ignores
// cancellation and never returns.
func (p *EphemeralPool) completePoolOwnedStart(at *ephemeralStartAttempt, started <-chan ephemeralStartResult) {
	defer p.wg.Done()
	select {
	case res := <-started:
		if !p.publishStart(at, res) {
			p.detachStartCleanup(at, res)
		}
	case <-at.attempt.Done():
		at.cancel()
		p.unregisterPendingStart(at)
		p.detachLateStartCleanup(at, started)
	}
	at.slot.gate.release()
	p.releaseSlotRef(at.slot)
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

func (p *EphemeralPool) resolveSlotKey(spec AcquireSpec) ephemeralSlotKey {
	harness := strings.TrimSpace(spec.Harness)
	omitted := strings.TrimSpace(spec.AccountSlotID) == ""
	if !wscred.SupportedSlotHarness(harness) {
		return slotKeyFor(spec)
	}
	if omitted && p.activeAccountSlotID != nil {
		spec.AccountSlotID = p.activeAccountSlotID(harness)
	}
	// Only strict defaults need separate warm processes. Named slots always
	// require the same admission, regardless of how they were selected.
	if (omitted || spec.implicitDefault) && wscred.NormalizeAccountSlotID(spec.AccountSlotID) == wscred.DefaultAccountSlotID {
		backend, _ := p.backendFor(harness)
		a, ok := backend.(strictSlotAdmitter)
		spec.implicitDefault = ok && a.strictSlotAdmission()
		if spec.implicitDefault && p.resolveAccountSlot != nil {
			spec.AccountSlotID = wscred.DefaultAccountSlotID
		}
	}
	return slotKeyFor(spec)
}
