package wsagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// ephemeralStartContext is the context passed to Backend.Start for a
// pool-owned launch attempt. It delegates values and (after detach) lifetime
// to the pool context, but its Done channel closes when the attempt expires
// or is cancelled while Start is still running. detach is called once Start
// has returned successfully: from then on attempt expiry can no longer close
// Done, because in-process backends bind their event loop to the context
// passed to Start and that process must outlive the attempt.
type ephemeralStartContext struct {
	parent     context.Context
	deadline   time.Time
	done       chan struct{}
	detachedCh chan struct{}

	mu       sync.Mutex
	detached bool
	expired  bool
	err      error
}

func newEphemeralStartContext(parent context.Context, timeout time.Duration) *ephemeralStartContext {
	c := &ephemeralStartContext{
		parent:     parent,
		deadline:   time.Now().Add(timeout),
		done:       make(chan struct{}),
		detachedCh: make(chan struct{}),
	}
	go func() {
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-timer.C:
			if c.expire(context.DeadlineExceeded) {
				return
			}
			// detach won the race: pool lifetime governs from here.
			<-parent.Done()
			c.expireFromParent()
		case <-parent.Done():
			c.expireFromParent()
		case <-c.detachedCh:
			<-parent.Done()
			c.expireFromParent()
		}
	}()
	return c
}

// expire closes Done unless the context already detached or expired. It
// reports whether it took effect.
func (c *ephemeralStartContext) expire(err error) bool {
	if err == nil {
		err = context.Canceled
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.detached || c.expired {
		return false
	}
	c.expired = true
	c.err = err
	close(c.done)
	return true
}

// expireFromParent closes Done on pool shutdown whether or not the context
// detached: a successful process still ends with the pool.
func (c *ephemeralStartContext) expireFromParent() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.expired {
		return
	}
	c.expired = true
	c.err = c.parent.Err()
	if c.err == nil {
		c.err = context.Canceled
	}
	close(c.done)
}

// detach reports whether this context may now govern a successful process:
// false when the attempt already expired, in which case the caller must
// treat the late success as a failed attempt and clean it up.
func (c *ephemeralStartContext) detach() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.expired {
		return false
	}
	if !c.detached {
		c.detached = true
		close(c.detachedCh)
	}
	return true
}

func (c *ephemeralStartContext) Deadline() (time.Time, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.detached {
		return c.parent.Deadline()
	}
	return c.deadline, true
}

func (c *ephemeralStartContext) Done() <-chan struct{} { return c.done }

func (c *ephemeralStartContext) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.detached {
		return c.parent.Err()
	}
	if c.expired {
		return c.err
	}
	if err := c.parent.Err(); err != nil {
		c.expired = true
		c.err = err
		close(c.done)
		return err
	}
	return nil
}

func (c *ephemeralStartContext) Value(key any) any { return c.parent.Value(key) }

type ephemeralStartResult struct {
	proc       Process
	childExits []<-chan struct{}
	err        error
}

// startSlot launches the backend for slot. startupTimeout is the effective
// budget for this attempt, counted from launch (not from queueing).
//
// Ordinary callers keep the legacy scope: caller cancellation cancels the
// attempt and the late result is cleaned up off-slot. Pool-owned callers
// (AcquireSpec.startupTimeout > 0, i.e. the pre-router, and EnsureWarm)
// instead transfer gate, slot reference and the caller's wg reference to a
// background finisher on caller cancellation, so the caller returns at once
// while the single-flight attempt finishes. The finisher publishes a valid
// late success as the warm slot, or cleans it up when the pool closed, the
// slot identity changed, the harness was invalidated, or the attempt
// expired. handedOff reports that transfer.
func (p *EphemeralPool) startSlot(ctx context.Context, slot *ephemeralSlot, backend Backend, startupTimeout time.Duration, poolOwned bool) (bool, error) {
	if err := disabledHarnessError(p.config, slot.key.harness); err != nil {
		return false, err
	}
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
	attempt := newEphemeralStartContext(p.ctx, effective)
	// Absolute launch deadline for ephemeral handshake steps. Non-ephemeral
	// launches leave this zero and keep their fixed step limits.
	spec.ephemeralStartupDeadline = attempt.deadline
	stateDir := spec.ephemeralStateDir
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
		proc, err := backend.Start(attempt, spec)
		started <- ephemeralStartResult{proc: proc, childExits: exits, err: err}
	}()
	select {
	case res := <-started:
		if res.err == nil && !attempt.detach() {
			// The attempt expired as Start returned: the process binds to
			// the cancelled attempt context, so it cannot be trusted warm.
			slot.proc = res.proc
			slot.childExits = res.childExits
			slot.stateDir = stateDir
			p.retire(slot)
			err := attempt.Err()
			if err == nil {
				err = context.DeadlineExceeded
			}
			return false, err
		}
		attempt.detach()
		slot.proc = res.proc
		slot.childExits = res.childExits
		slot.stateDir = stateDir
		if res.err != nil {
			// A handshake failure may return no Process while a launched
			// child still has the state directory open.
			p.retire(slot)
			return false, res.err
		}
		if err := ctx.Err(); err != nil {
			if poolOwned {
				// The caller is gone; the detached success is published
				// or cleaned up by the background finisher, which now
				// owns the gate, slot reference and wg reference.
				go p.completePoolOwnedStart(slot, res, attempt, epoch, stateDir)
				return true, err
			}
			p.retire(slot)
			return false, err
		}
		slot.epoch = epoch
		slot.controls = controlsFor(res.proc)
		return false, nil
	case <-ctx.Done():
		callerErr := ctx.Err()
		if poolOwned {
			// Transfer ownership instead of cancelling the attempt: it
			// stays bounded by its own launch deadline.
			go func() {
				res := <-started
				p.completePoolOwnedStart(slot, res, attempt, epoch, stateDir)
			}()
			return true, callerErr
		}
		// Ordinary scope (legacy): cancel the attempt and clean up the
		// late result off-slot on a fresh wg reference.
		attempt.expire(callerErr)
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			res := <-started
			gen := ephemeralGeneration{proc: res.proc, childExits: res.childExits, stateDir: stateDir}
			gen.cleanup()
		}()
		return false, callerErr
	}
}

// completePoolOwnedStart finishes a pool-owned attempt whose caller has left.
// It owns the slot gate, the slot reference and one wg reference, each
// released here exactly once. A successful, still-current start is published
// as the warm slot; anything else (start failure, attempt expiry, pool
// closed, slot no longer registered for its key, harness invalidated or
// disabled) is cleaned up without installing.
func (p *EphemeralPool) completePoolOwnedStart(slot *ephemeralSlot, res ephemeralStartResult, attempt *ephemeralStartContext, epoch uint64, stateDir string) {
	defer p.wg.Done()
	published := false
	alive := attempt.detach()
	if res.err == nil && alive && disabledHarnessError(p.config, slot.key.harness) == nil {
		p.mu.Lock()
		// Publication is checked under p.mu against the captured epoch,
		// so an invalidation landing during Start cannot leave this
		// process current. slot.epoch is still unset here, so compare
		// the captured epoch with the current one directly.
		if !p.closed && p.slots[slot.key] == slot && epoch == p.currentEpochLocked(slot.key.harness) {
			slot.proc = res.proc
			slot.childExits = res.childExits
			slot.stateDir = stateDir
			slot.epoch = epoch
			slot.controls = controlsFor(res.proc)
			published = true
		}
		p.mu.Unlock()
	}
	if !published {
		// Detach the cleanup so a hung Close cannot hold the gate; the
		// extra wg reference (taken while this finisher still holds its
		// transferred one) retains the pool scratch lease until the
		// child exit barrier and state removal finish.
		p.wg.Add(1)
		gen := ephemeralGeneration{proc: res.proc, childExits: res.childExits, stateDir: stateDir}
		go func() {
			defer p.wg.Done()
			gen.cleanup()
		}()
	}
	slot.gate.release()
	p.releaseSlotRef(slot)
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
