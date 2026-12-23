package mcp

import (
	"context"
	"errors"
	"time"
)

// One cancellable budget covers reservation takeover and the runner
// replacement guard. Spawn and the post-admission waiter keep the
// caller's original context.
const (
	boardReplaceDrainBudget = 15 * time.Second
	boardReplaceForceAfter  = 10 * time.Second
)

var (
	errBoardReplaceTimeoutCause = errors.New("whiteboard replace drain budget expired")
	errBoardReplaceDoneCause    = errors.New("whiteboard replace drain finished")
	errBoardReplaceTimeout      = errors.New("whiteboard executor did not drain within 15 seconds for replacement; retry")
	errBoardReplaceCancelled    = errors.New("whiteboard executor replacement cancelled; retry")
)

func boardExecutorBusyError() error {
	return errors.New("whiteboard executor busy")
}

// boardReplacementWaiter is one pending replace_executor successor
// keyed by board key. done closes exactly once, under WhiteboardStores
// mu, when the reservation slot transfers to the successor.
type boardReplacementWaiter struct {
	successor *boardExecution
	done      chan struct{}
	// modeSlot reports this successor was counted in
	// WhiteboardStores.pendingModeSlots while waiting on a mode
	// holder. A successor behind an execution shares that
	// execution's slot and is never counted.
	modeSlot bool
}

// boardReplaceDrain owns the single 15s budget from the initial
// reserve attempt through the runner replacement guard. Both timers
// are armed synchronously at construction: at 10s force closes, and
// at 15s the context is cancelled with the timeout cause. The first
// cancel cause wins, so finish linearizes completion against expiry
// and failure reports whichever cause landed first.
type boardReplaceDrain struct {
	ctx        context.Context
	cancel     context.CancelCauseFunc
	force      chan struct{}
	stopForce  func()
	stopBudget func()
}

func (s *Server) newBoardReplaceDrain(parent context.Context) *boardReplaceDrain {
	ctx, cancel := context.WithCancelCause(parent)
	d := &boardReplaceDrain{ctx: ctx, cancel: cancel, force: make(chan struct{})}
	arm := func(dur time.Duration, fire func()) func() {
		if s != nil && s.whiteboardReplaceTimer != nil {
			return s.whiteboardReplaceTimer(dur, fire)
		}
		t := time.AfterFunc(dur, fire)
		return func() { t.Stop() }
	}
	d.stopForce = arm(boardReplaceForceAfter, func() { close(d.force) })
	d.stopBudget = arm(boardReplaceDrainBudget, func() { cancel(errBoardReplaceTimeoutCause) })
	return d
}

// stop disarms both timers and marks the drain finished without
// reporting. It is safe to call more than once.
func (d *boardReplaceDrain) stop() {
	if d == nil {
		return
	}
	d.cancel(errBoardReplaceDoneCause)
	d.stopForce()
	d.stopBudget()
}

// finish is the linearization point before spawn: it attempts the
// done cause, disarms the timers, and reports a retryable failure
// when the timeout or the parent context won the race instead.
func (d *boardReplaceDrain) finish() error {
	d.stop()
	return d.failure()
}

// failure maps the winning cancel cause to the retryable user-facing
// error, or nil when the drain is still running or finished cleanly.
func (d *boardReplaceDrain) failure() error {
	if d == nil || d.ctx.Err() == nil {
		return nil
	}
	switch cause := context.Cause(d.ctx); {
	case errors.Is(cause, errBoardReplaceDoneCause):
		return nil
	case errors.Is(cause, errBoardReplaceTimeoutCause):
		return errBoardReplaceTimeout
	default:
		return errBoardReplaceCancelled
	}
}

func isBoardReplaceDrainFailure(err error) bool {
	return errors.Is(err, errBoardReplaceTimeout) || errors.Is(err, errBoardReplaceCancelled)
}

// reserveBoardReplacement is reserveExecution for a
// replace_executor: true request. A free key reserves directly. A
// busy key (public predecessor, private route execution, or a mode
// change) registers this request as the single pending successor —
// admission stays closed to every third request, competing
// replacement, private route and mode change — interrupts an ordinary
// public predecessor exactly once (soft), and waits for the atomic
// slot transfer within the drain budget. Route and mode holders are
// waited on, never interrupted. A predecessor that is itself an
// undispatched replacement is refused busy, never interrupted.
//
// The returned waitOnly reports that an ordinary public predecessor
// held the slot and has now released it through the atomic transfer:
// the runner drain must then only retry its guard, never pin,
// interrupt or force-stop whatever unrelated turn may have started
// on the still-bound sidecar in the meantime. A mode or private
// route holder (and a free key) returns false, so the runner
// re-evaluates busy work normally.
func (b *WhiteboardStores) reserveBoardReplacement(p *boardExecution, drain *boardReplaceDrain) (bool, error) {
	key := p.boardKey
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return false, errWhiteboardDraining
	}
	if b.pendingReplacements[key] != nil {
		b.mu.Unlock()
		return false, boardExecutorBusyError()
	}
	pred := b.executions[key]
	mode := b.modeChanges[key]
	if pred != nil && pred.replaceExecutor && !pred.dispatched.Load() {
		b.mu.Unlock()
		return false, boardExecutorBusyError()
	}
	if pred == nil && !mode {
		err := b.reserveLocked(p)
		b.mu.Unlock()
		return false, err
	}
	// A successor behind a mode holder has no execution slot to
	// share: count it against the executions cap while it waits,
	// and refuse busy (without registering) when that cap is full.
	onMode := pred == nil && mode
	if onMode && len(b.executions)+b.pendingModeSlots >= maxBoardExecutions {
		b.mu.Unlock()
		return false, boardExecutorBusyError()
	}
	waiter := &boardReplacementWaiter{successor: p, done: make(chan struct{}), modeSlot: onMode}
	if b.pendingReplacements == nil {
		b.pendingReplacements = make(map[string]*boardReplacementWaiter)
	}
	b.pendingReplacements[key] = waiter
	if onMode {
		b.pendingModeSlots++
	}
	// If the drain already expired by the time the store lock was
	// acquired, never initiate the interrupt below.
	expired := drain.ctx.Err() != nil
	b.mu.Unlock()

	if pred != nil && pred.route == nil && pred.turn != nil && !expired && drain.ctx.Err() == nil {
		pred.turn.InterruptBoardSidecar(false)
	}
	force := drain.force
	for {
		select {
		case <-waiter.done:
			if err := drain.failure(); err != nil {
				b.releaseExecution(p)
				return false, err
			}
			return pred != nil && pred.route == nil, nil
		case <-force:
			force = nil
			if pred != nil && pred.route == nil && pred.turn != nil {
				b.mu.Lock()
				still := b.pendingReplacements[key] == waiter && b.executions[key] == pred && drain.ctx.Err() == nil
				b.mu.Unlock()
				if still && drain.ctx.Err() == nil {
					pred.turn.InterruptBoardSidecar(true)
				}
			}
		case <-drain.ctx.Done():
			b.releaseExecution(p)
			if err := drain.failure(); err != nil {
				return false, err
			}
			return false, errBoardReplaceCancelled
		}
	}
}
