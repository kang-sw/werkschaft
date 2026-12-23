package mcp

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kang-sw/devenv/internal/wsmailbox"
)

// Replace-executor recovery drain (261223): one cancellable budget
// covers reservation takeover and the runner replacement guard. The
// budget starts at the initial reserve attempt and ends when the
// guard is acquired; ordinary spawn and the 60s waiter keep the
// caller's original context.
const (
	boardReplaceDrainBudget = 15 * time.Second
	boardReplaceForceAfter  = 10 * time.Second
)

var (
	// errBoardReplaceDrainCause is the internal cancel cause for the
	// 15s budget stop; it is never rendered to callers.
	errBoardReplaceDrainCause = errors.New("whiteboard replace drain budget expired")
	// errBoardReplaceDrainStopped is the internal cancel cause when
	// the guard settles the drain early; never rendered.
	errBoardReplaceDrainStopped = errors.New("whiteboard replace drain stopped")
	// User-facing drain failures. Both render as the additive
	// retryable: true failed result (6834).
	errBoardReplaceTimeout   = errors.New("whiteboard executor did not drain within 15 seconds for replacement; retry")
	errBoardReplaceCancelled = errors.New("whiteboard executor replacement cancelled; retry")
)

func boardExecutorBusyError() error {
	return errors.New("whiteboard executor busy")
}

// boardReplacementWaiter is one pending replace_executor successor
// keyed by board key. done closes exactly once, under WhiteboardStores
// mu, when the reservation slot transfers to the successor (on the
// predecessor's release or a mode-change release). Abandonment deletes
// the waiter without closing done; the waiting goroutine is the one
// that observes its drain context instead.
type boardReplacementWaiter struct {
	successor *boardExecution
	done      chan struct{}
}

// boardReplaceDrain owns the single 15s budget from the initial
// reserve attempt through the runner replacement guard. Its timer
// goroutine closes force at 10s and escalates the exact pinned
// predecessor turn (force interrupt) when that predecessor is still
// unsettled at reservation level; after takeover the runner guard
// consumes the same force channel. Timers come from the Server fake
// clock seam so tests can stop at exactly 10s/15s causally.
type boardReplaceDrain struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	force  chan struct{}
	stopCh chan struct{}
	done   chan struct{}
	boards *WhiteboardStores
	key    string
	succ   *boardExecution
	timer  func(time.Duration) (<-chan time.Time, func())

	forceOnce sync.Once
	stopOnce  sync.Once
	// pred is the pinned reservation-level predecessor, stored once
	// at pending registration before any interrupt. Its turn field
	// is immutable (set before reservation), so the timer goroutine
	// may read it race-free.
	pred atomic.Pointer[boardExecution]
}

// boardReplaceTimer resolves the drain clock seam: the dedicated
// replace timer, else the execute timer (existing test fixtures wire
// that one clock), else a real timer.
func (s *Server) boardReplaceTimer(d time.Duration) (<-chan time.Time, func()) {
	if s != nil && s.whiteboardReplaceTimer != nil {
		return s.whiteboardReplaceTimer(d)
	}
	if s != nil && s.whiteboardExecuteTimer != nil {
		return s.whiteboardExecuteTimer(d)
	}
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

func (s *Server) newBoardReplaceDrain(parent context.Context, boards *WhiteboardStores, p *boardExecution) *boardReplaceDrain {
	ctx, cancel := context.WithCancelCause(parent)
	d := &boardReplaceDrain{
		ctx: ctx, cancel: cancel,
		force: make(chan struct{}), stopCh: make(chan struct{}), done: make(chan struct{}),
		boards: boards, key: p.boardKey, succ: p, timer: s.boardReplaceTimer,
	}
	go d.run()
	return d
}

func (d *boardReplaceDrain) run() {
	defer close(d.done)
	forceC, stopForce := d.timer(boardReplaceForceAfter)
	defer stopForce()
	budgetC, stopBudget := d.timer(boardReplaceDrainBudget)
	defer stopBudget()
	select {
	case <-forceC:
		d.forceOnce.Do(func() { close(d.force) })
		if pred := d.pred.Load(); pred != nil {
			// Detached: the loop dispatch can block on an
			// unresponsive predecessor loop, and stop must never
			// join that. The runner guard fences its own force
			// admission by context; this dispatch unblocks when
			// the loop (or its close) moves.
			go d.boards.escalateBoardReplacement(d.key, d.succ, pred)
		}
		select {
		case <-budgetC:
			d.cancel(errBoardReplaceDrainCause)
		case <-d.ctx.Done():
		case <-d.stopCh:
		}
	case <-budgetC:
		d.cancel(errBoardReplaceDrainCause)
	case <-d.ctx.Done():
	case <-d.stopCh:
	}
}

// stop ends the budget and joins the timer goroutine. It is
// idempotent: the dispatch and handler defers may both call it.
func (d *boardReplaceDrain) stop() {
	if d == nil {
		return
	}
	d.stopOnce.Do(func() {
		close(d.stopCh)
		d.cancel(errBoardReplaceDrainStopped)
	})
	<-d.done
}

// boardReplaceDrainFailure classifies a done drain context as the
// retryable timeout or cancelled failure.
func boardReplaceDrainFailure(d *boardReplaceDrain) error {
	if d != nil && errors.Is(context.Cause(d.ctx), errBoardReplaceDrainCause) {
		return errBoardReplaceTimeout
	}
	return errBoardReplaceCancelled
}

func isBoardReplaceDrainFailure(err error) bool {
	return errors.Is(err, errBoardReplaceTimeout) || errors.Is(err, errBoardReplaceCancelled)
}

// escalateBoardReplacement force-interrupts the exact pinned public
// predecessor at the 10s stop, but only while it is still the
// registered predecessor for this pending successor. Route (private)
// predecessors and undispatched pending replacements are never
// interrupted. It never holds the store mutex across the interrupt
// dispatch and never touches the predecessor's request mutex.
func (b *WhiteboardStores) escalateBoardReplacement(key string, succ, pred *boardExecution) {
	if b == nil || pred == nil {
		return
	}
	b.mu.Lock()
	waiter := b.pendingReplacements[key]
	still := waiter != nil && waiter.successor == succ && b.executions[key] == pred
	b.mu.Unlock()
	if !still || pred.route != nil || pred.turn == nil || !pred.dispatched.Load() {
		return
	}
	pred.turn.InterruptBoardSidecar(true)
}

// reserveBoardReplacement is reserveExecution for a
// replace_executor: true request. A free key reserves directly. A
// busy key (public predecessor, private route execution, or a mode
// change) registers this request as the single pending successor —
// admission stays closed to every third request, competing
// replacement, private route and mode change — interrupts a
// dispatched public predecessor exactly once (soft), and waits for
// the atomic slot transfer within the drain budget. Route and mode
// holders are waited on, never interrupted.
func (b *WhiteboardStores) reserveBoardReplacement(p *boardExecution, drain *boardReplaceDrain) error {
	key := p.boardKey
	b.mu.Lock()
	if b.closed {
		b.mu.Unlock()
		return errWhiteboardDraining
	}
	if b.pendingReplacements[key] != nil {
		b.mu.Unlock()
		return boardExecutorBusyError()
	}
	pred := b.executions[key]
	mode := b.modeChanges[key]
	if pred == nil && !mode {
		if len(b.executions)+len(b.pendingReplacements) >= maxBoardExecutions {
			b.mu.Unlock()
			return boardExecutorBusyError()
		}
		if b.executions == nil {
			b.executions = make(map[string]*boardExecution)
		}
		b.executions[key] = p
		if b.executionReplies == nil {
			b.executionReplies = make(map[string]int)
		}
		b.executionReplies[wsmailbox.ReplyID(key)]++
		b.mu.Unlock()
		return nil
	}
	// A predecessor transfer reuses its slot; only a mode-only wait
	// needs a future free slot, counted against capacity now so no
	// later direct reserve can take it.
	if pred == nil && len(b.executions)+len(b.pendingReplacements) >= maxBoardExecutions {
		b.mu.Unlock()
		return boardExecutorBusyError()
	}
	waiter := &boardReplacementWaiter{successor: p, done: make(chan struct{})}
	if b.pendingReplacements == nil {
		b.pendingReplacements = make(map[string]*boardReplacementWaiter)
	}
	b.pendingReplacements[key] = waiter
	if pred != nil {
		drain.pred.Store(pred)
	}
	b.mu.Unlock()

	if pred != nil && pred.route == nil && pred.turn != nil && pred.dispatched.Load() {
		pred.turn.InterruptBoardSidecar(false)
	}
	select {
	case <-waiter.done:
		if drain.ctx.Err() != nil {
			b.abandonBoardReplacement(p)
			return boardReplaceDrainFailure(drain)
		}
		return nil
	case <-drain.ctx.Done():
		b.abandonBoardReplacement(p)
		return boardReplaceDrainFailure(drain)
	}
}

// abandonBoardReplacement resolves a pending successor whose drain
// ended without dispatch: it deletes the pending waiter, or — when
// the slot already transferred — releases the transferred slot
// exactly like a final release (reply count and released callback).
// A predecessor still holding the key is untouched.
func (b *WhiteboardStores) abandonBoardReplacement(p *boardExecution) {
	p.mu.Lock()
	p.sealLocked()
	p.mu.Unlock()
	replyID := wsmailbox.ReplyID(p.boardKey)
	b.mu.Lock()
	var released func(string)
	if waiter := b.pendingReplacements[p.boardKey]; waiter != nil && waiter.successor == p {
		delete(b.pendingReplacements, p.boardKey)
	} else if b.executions[p.boardKey] == p {
		if waiter := b.pendingReplacements[p.boardKey]; waiter != nil {
			// A further successor is already queued on this slot:
			// transfer exactly like releaseExecution.
			delete(b.pendingReplacements, p.boardKey)
			b.executions[p.boardKey] = waiter.successor
			close(waiter.done)
		} else {
			delete(b.executions, p.boardKey)
			if b.executionReplies[replyID] <= 1 {
				delete(b.executionReplies, replyID)
			} else {
				b.executionReplies[replyID]--
			}
			released = b.executionReleased
		}
	}
	b.mu.Unlock()
	if released != nil {
		released(replyID)
	}
}
