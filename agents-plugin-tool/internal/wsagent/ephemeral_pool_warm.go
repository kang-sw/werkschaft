package wsagent

import (
	"context"
	"fmt"
	"strings"
)

// EnsureWarm makes the exact warm slot for spec resident without submitting
// a prompt, resetting a warm conversation, or recording a call-log turn. It
// satisfies routerWarmer for the pre-router: toggle-on and enabled-session
// initialization call it fire-and-forget, and a failed or cancelled warm-up
// never becomes a classification failure — the later classification uses the
// normal bounded Execute path.
//
// The launch is always pool-owned: if ctx ends while Start is in flight the
// caller returns immediately and the background finisher publishes the proc
// as the warm slot (or cleans it up) under the usual closed/identity/epoch
// checks. The budget is AcquireSpec.startupTimeout when positive, otherwise
// the pool default, counted from launch for the attempt itself and from the
// call for queueing.
func (p *EphemeralPool) EnsureWarm(ctx context.Context, spec AcquireSpec) error {
	if p == nil {
		return ephemeralStartError{ErrEphemeralPoolClosed}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	harness := strings.TrimSpace(spec.Harness)
	backend, err := p.backendFor(harness)
	if err != nil {
		return ephemeralStartError{err}
	}
	if err := disabledHarnessError(p.config, harness); err != nil {
		p.InvalidateHarness(harness)
		return ephemeralStartError{err}
	}
	slot, err := p.acquireSlotRef(spec)
	if err != nil {
		return ephemeralStartError{err}
	}
	handedOff := false
	defer func() {
		if !handedOff {
			p.releaseSlotRef(slot)
			p.wg.Done()
		}
	}()

	budget := p.startupBudgetFor(spec)
	readyCtx, cancelReady := p.deriveCallContext(ctx, budget)
	defer cancelReady()

	if err := slot.gate.acquire(readyCtx); err != nil {
		return ephemeralStartError{fmt.Errorf("ephemeral pool: queue/startup: %w", err)}
	}
	gateReleased := false
	defer func() {
		if !gateReleased && !handedOff {
			slot.gate.release()
		}
	}()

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
		return ephemeralStartError{err}
	}
	if err := disabledHarnessError(p.config, slot.key.harness); err != nil {
		p.retire(slot)
		return ephemeralStartError{err}
	}
	if slot.proc != nil && p.slotStale(slot) {
		p.retire(slot)
	}
	if slot.proc != nil {
		// Already warm and current. No reset and no turn: the next
		// Execute applies its own reset/rotation policy.
		return nil
	}
	startedHandedOff, err := p.startSlot(readyCtx, slot, backend, budget, true)
	if startedHandedOff {
		handedOff = true
		gateReleased = true
	}
	if err != nil {
		return ephemeralStartError{fmt.Errorf("ephemeral pool: startup: %w", err)}
	}
	return nil
}
