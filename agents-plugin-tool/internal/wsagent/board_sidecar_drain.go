package wsagent

import (
	"context"
	"errors"
	"sync"
	"time"
)

// boardSidecarDrainRetryInterval is the fallback recheck cadence while
// draining. Settlement wakes the wait immediately through settleC; the
// timer only covers busy residue that clears without a settlement
// (a writer finishing, debounce draining). It is a timer wait, never a
// spin: attempts are at most this frequent absent a wake channel.
const boardSidecarDrainRetryInterval = 20 * time.Millisecond

// boardDrainPin pins the exact predecessor identity captured on the
// loop before the soft interrupt. Force escalation revalidates every
// field on the loop, so a delayed stop can never land on a later turn,
// a new process, or a settled owner.
type boardDrainPin struct {
	owner   *OwnedTurn
	turnGen uint64
	proc    Process
	set     bool
}

// boardDrainAttempt fences one cancellable loop admission. abandoned is
// set by the waiting goroutine when ctx expires (or the loop ends)
// before the admitted function runs; published records that the guard
// CAS already won under mu, in which case the release stays returnable
// instead of leaking a held guard with no owner. Lock order: the loop
// function takes mu (attempt) inside c.mu/c.wmu; abandon takes mu alone
// and never touches conversation locks while holding it.
type boardDrainAttempt struct {
	mu        sync.Mutex
	abandoned bool
	published bool
	release   func()
}

func (a *boardDrainAttempt) abandon() (func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.abandoned = true
	return a.release, a.published
}

func (a *boardDrainAttempt) snapshot() (func(), bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.release, a.published
}

func (a *boardDrainAttempt) isAbandoned() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.abandoned
}

type boardDrainClass int

const (
	boardDrainRetry boardDrainClass = iota
	boardDrainGuarded
	boardDrainTerminal
	boardDrainAbandoned
)

type boardDrainOutcome struct {
	class    boardDrainClass
	release  func()
	guardErr error
	settleCh chan struct{}
}

type boardDrainDoResult int

const (
	boardDrainRan boardDrainDoResult = iota
	boardDrainLoopGone
	boardDrainAbandonedCtx
)

// doBoardDrain is c.do with ctx fencing on both admission and
// completion. c.do alone can block forever sending on reqs when the
// loop never selects, and a caller that unblocks some other way would
// leave the admitted function to mutate state after abandonment. Here
// a ctx expiry before admission admits nothing; after admission it
// sets abandoned under the attempt lock, and the loop function checks
// that fence before every mutation (interrupt, guard publication), so
// an abandoned attempt can neither interrupt late nor publish a guard
// nobody will release.
func (c *conv) doBoardDrain(ctx context.Context, att *boardDrainAttempt, fn func()) boardDrainDoResult {
	if c.silent != nil {
		return boardDrainLoopGone
	}
	ran := make(chan struct{})
	wrapper := func() { defer close(ran); defer c.syncLoopBusy(); fn() }
	select {
	case c.reqs <- wrapper:
	case <-c.done:
		att.abandon()
		return boardDrainLoopGone
	case <-ctx.Done():
		att.abandon()
		return boardDrainAbandonedCtx
	}
	select {
	case <-ran:
		return boardDrainRan
	case <-c.done:
		att.abandon()
		return boardDrainLoopGone
	case <-ctx.Done():
		att.abandon()
		return boardDrainAbandonedCtx
	}
}

type boardDrainWait int

const (
	boardDrainWaitRetry boardDrainWait = iota
	boardDrainWaitCtx
	boardDrainWaitForce
)

// DrainBoardSidecarReplacement is ReserveBoardSidecarReplacement with a
// bounded drain for a busy predecessor. The caller must already hold
// the request reservation (MCP-side takeover); this function owns only
// the sidecar replacement guard, with the same release and sentinel
// semantics as Reserve: (release, nil) guards a live idle predecessor,
// (release, ErrBoardSidecarUnavailable) guards a live predecessor whose
// credential recovery failed closed, and no live conversation yields
// (nil, Err...) on the ordinary missing/closed path. Hold a non-nil
// release across render, spawn, binding CAS and retirement exactly as
// with Reserve.
//
// Unlike Reserve, busy is not an immediate refusal. The first busy
// attempt pins the predecessor identity (lineage, owner, turn
// generation, process), then interrupts it once through the
// delivery-preserving cancelPersistent path (or cancelTurn when no
// persistent owner is bound) and retries the guarded CAS within ctx.
// wmu contention and residual writer-busy state after settlement retry
// the same way. When force closes and the pinned predecessor is still
// active, its process is stopped; when ctx expires the function
// returns ctx.Err() (with the release if the guard had just published,
// which the caller must still release) without spawning anything. The
// default Reserve path is unchanged. When MCP already dispatched
// InterruptBoardSidecar on the pinned predecessor, Drain pins the same
// identity but does not issue a second interrupt.
func (r *Runner) DrainBoardSidecarReplacement(ctx context.Context, force <-chan struct{}, caller AgentCaller, childKey, prompt string, turn *OwnedTurn) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	c, check, err := r.boardSidecarOpen(caller, childKey, prompt, turn)
	if err != nil {
		return nil, err
	}

	var pin boardDrainPin
	interrupted := false
	forced := false
	forceCh := force

	lineage := func(rec Record) bool {
		return rec.BoardSidecarFor(caller.PolicyKey, childKey) &&
			rec.Parent != nil && *rec.Parent == caller.Parent
	}
	settleChOf := func() chan struct{} {
		c.mu.Lock()
		defer c.mu.Unlock()
		return c.settleC
	}
	// capturePin and interruptOnce run on the loop only; their results
	// are read by this goroutine after the admission's ran channel
	// closes, matching the outcome pattern of Reserve.
	capturePin := func(owner *OwnedTurn) {
		if pin.set {
			return
		}
		pin.set = true
		pin.owner = owner
		pin.turnGen = c.turnGen.Load()
		c.mu.Lock()
		pin.proc = c.proc
		c.mu.Unlock()
	}
	interruptOnce := func(att *boardDrainAttempt) {
		if interrupted || att.isAbandoned() {
			return
		}
		if owner := c.owned; owner.isPersistent() {
			capturePin(owner)
			interrupted = true
			// MCP may already have dispatched InterruptBoardSidecar on
			// this exact owner (sticky req, queued loop action). Pin
			// for force revalidation but do not interrupt twice.
			if owner.persistent.boardInterruptReq.Load() {
				return
			}
			c.cancelPersistent(owner)
			return
		}
		if c.turn {
			capturePin(nil)
			interrupted = true
			if _, err := c.cancelTurn(); err != nil {
				c.r.logf("whiteboard executor interrupt: %v", err)
				c.stopProcess("")
			}
		}
	}

	// escalateForce runs the one pinned process stop on the loop. It
	// reports done when Drain must return immediately (ctx expiry or
	// loop loss during admission), carrying the release if the force
	// admission itself published - it never publishes, so that is nil
	// in practice, but the attempt fence keeps the contract uniform.
	escalateForce := func() (bool, func(), error) {
		if forced {
			return false, nil, nil
		}
		forced = true
		att := &boardDrainAttempt{}
		res := c.doBoardDrain(ctx, att, func() {
			if att.isAbandoned() {
				return
			}
			rec := c.record()
			if c.closedMirror.Load() || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
				return
			}
			if !lineage(rec) {
				return
			}
			if !pin.set {
				capturePin(c.owned)
			} else {
				if pin.owner != nil {
					if c.owned != pin.owner {
						return
					}
				} else if c.owned != nil {
					return
				}
				if pin.turnGen != 0 && c.turnGen.Load() != pin.turnGen {
					return
				}
				if pin.proc != nil {
					c.mu.Lock()
					cur := c.proc
					c.mu.Unlock()
					if cur != pin.proc {
						return
					}
				}
			}
			if att.isAbandoned() || c.pendingSettlement != nil {
				return
			}
			if pin.owner != nil {
				if c.turn {
					c.stopProcess("")
				} else {
					c.cancelPersistent(pin.owner)
				}
				return
			}
			if c.turn {
				c.stopProcess("")
			}
		})
		switch res {
		case boardDrainAbandonedCtx:
			rel, pub := att.abandon()
			if pub {
				return true, rel, ctx.Err()
			}
			return true, nil, ctx.Err()
		case boardDrainLoopGone:
			rel, pub := att.abandon()
			if pub {
				return true, rel, conflict("whiteboard executor is transitioning")
			}
			return true, nil, conflict("whiteboard executor is transitioning")
		}
		return false, nil, nil
	}

	waitForRetry := func(settleCh, extra <-chan struct{}) boardDrainWait {
		timer := time.NewTimer(boardSidecarDrainRetryInterval)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return boardDrainWaitCtx
		case <-forceCh:
			forceCh = nil
			return boardDrainWaitForce
		case <-settleCh:
			return boardDrainWaitRetry
		case <-extra:
			return boardDrainWaitRetry
		case <-timer.C:
			return boardDrainWaitRetry
		case <-c.done:
			return boardDrainWaitRetry
		}
	}

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		att := &boardDrainAttempt{}
		out := boardDrainOutcome{class: boardDrainRetry}
		res := c.doBoardDrain(ctx, att, func() {
			if att.isAbandoned() {
				out.class = boardDrainAbandoned
				return
			}
			rec := c.record()
			if c.closedMirror.Load() || rec.ClosedAt != "" || rec.RetiredNonRecoverable {
				out.class = boardDrainTerminal
				out.guardErr = check(rec, true)
				return
			}
			// Busy first, exactly as Reserve: no check() (hence no
			// credential-recovery I/O) runs while busy. Lineage is
			// revalidated from the in-memory record before any
			// interrupt so a mismatched predecessor is never hit.
			if boardSidecarBusy(c, rec) || c.mailDebounce.armed.Load() || len(c.mailC) != 0 {
				if !lineage(rec) {
					out.class = boardDrainTerminal
					out.guardErr = badRequest("whiteboard executor does not match this lead")
					return
				}
				ch := settleChOf()
				interruptOnce(att)
				out.class = boardDrainRetry
				out.settleCh = ch
				return
			}
			checkErr := check(rec, true)
			if checkErr != nil && !errors.Is(checkErr, ErrBoardSidecarUnavailable) {
				out.class = boardDrainTerminal
				out.guardErr = checkErr
				return
			}
			c.mu.Lock()
			pageBefore := c.pageInputs
			c.mu.Unlock()
			// Never block the loop on wmu: contention counts as
			// retryable busy within the drain budget, not a refusal.
			if !c.wmu.TryLock() {
				out.class = boardDrainRetry
				out.settleCh = settleChOf()
				return
			}
			c.mu.Lock()
			if c.boardReplaceWriterBusyLocked(pageBefore) {
				// Residual busy (settlement residue, queued
				// signals, a raced writer): retry in budget.
				// Snapshot under mu, interrupt after unlocking,
				// because the withdraw path takes wmu itself.
				// Lineage already passed check() above on this
				// record snapshot.
				ch := c.settleC
				c.mu.Unlock()
				c.wmu.Unlock()
				interruptOnce(att)
				out.class = boardDrainRetry
				out.settleCh = ch
				return
			}
			g := &boardReplacement{childKey: childKey, done: make(chan struct{})}
			// Publish fence: abandonment and publication are
			// serialized on att.mu. If the drain already gave up,
			// nothing is published and no guard leaks.
			att.mu.Lock()
			if att.abandoned {
				att.mu.Unlock()
				c.mu.Unlock()
				c.wmu.Unlock()
				out.class = boardDrainAbandoned
				return
			}
			if !c.boardReplace.CompareAndSwap(nil, g) {
				ch := c.settleC
				att.mu.Unlock()
				c.mu.Unlock()
				c.wmu.Unlock()
				out.class = boardDrainRetry
				out.settleCh = ch
				return
			}
			att.release = c.boardReplacementRelease(g)
			att.published = true
			rel := att.release
			att.mu.Unlock()
			c.mu.Unlock()
			c.wmu.Unlock()
			out.class = boardDrainGuarded
			out.release = rel
			out.guardErr = checkErr
		})
		switch res {
		case boardDrainAbandonedCtx:
			rel, pub := att.abandon()
			if pub {
				return rel, ctx.Err()
			}
			return nil, ctx.Err()
		case boardDrainLoopGone:
			rel, pub := att.abandon()
			if pub {
				return rel, conflict("whiteboard executor is transitioning")
			}
			return nil, conflict("whiteboard executor is transitioning")
		}

		switch out.class {
		case boardDrainGuarded:
			return out.release, out.guardErr
		case boardDrainAbandoned:
			rel, pub := att.snapshot()
			if pub {
				if err := ctx.Err(); err != nil {
					return rel, err
				}
				return rel, conflict("whiteboard executor is transitioning")
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, conflict("whiteboard executor is transitioning")
		case boardDrainTerminal:
			// awaitRotation, but cancellable: a pending rotation
			// waits on its own done channel inside the same budget
			// instead of blocking past ctx like Reserve's plain
			// awaitRotation would.
			guardErr := out.guardErr
			for {
				p := rotationPending(guardErr)
				if p == nil {
					break
				}
				switch waitForRetry(nil, p.done) {
				case boardDrainWaitCtx:
					return nil, ctx.Err()
				case boardDrainWaitForce:
					if done, rel, ferr := escalateForce(); done {
						return rel, ferr
					}
				default:
					select {
					case <-p.done:
						guardErr = p.err
					default:
					}
				}
			}
			return nil, guardErr
		default: // boardDrainRetry
			switch waitForRetry(out.settleCh, nil) {
			case boardDrainWaitCtx:
				return nil, ctx.Err()
			case boardDrainWaitForce:
				if done, rel, ferr := escalateForce(); done {
					return rel, ferr
				}
			}
		}
	}
}
