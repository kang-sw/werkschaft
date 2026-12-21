package wsagent

import (
	"context"
	"sync/atomic"
)

// Transparent pi-rpc effort-fallback retry, owned by the conv actor.
//
// When a live pi turn ends with classified unsupported-effort evidence
// (Event.piEffortFailure, no emitted side effects), the runner intercepts
// the TurnEnd before endTurn/account-slot recovery can publish the failure
// or admit queued input onto the rejected level. It then runs, off the
// actor loop but gen-gated back onto it at every stage:
//
//	Restore (pre-prompt checkpoint) -> learn -> setLiveEffort -> re-send
//
// keeping the caller's saved effort intent untouched (setLiveEffort never
// writes it) and the fallback budget private to this state. Every stage
// re-vetoes on cancellation, process replacement, closing/released
// worktree, revoked silent ownership, prompt-revision change, or any side
// effect (including a degeneration trip earlier in the same logical turn),
// so a stale attempt can never re-send. Exhaustion or ineligibility
// surfaces the original TurnError; distinct terminal errors (auth, rate,
// ...) never produce piEffortFailure and keep their own routing.

type piEffortPhase uint8

const (
	piEffortPhaseIdle piEffortPhase = iota // retry in flight, awaiting its outcome
	piEffortPhaseRestore
	piEffortPhaseEffort
	piEffortPhaseSend
)

const (
	piEffortResultRestore uint8 = iota + 1
	piEffortResultEffort
	piEffortResultSend
	piEffortResultAbort
)

type piEffortResult struct {
	gen  uint64
	kind uint8
	err  error
}

type convPiEffort struct {
	backend         string
	gen             uint64
	phase           piEffortPhase
	proc            *pirpcProcess
	capture         piPromptCapture
	currentRevision uint64
	originalErr     string
	turnMark        uint64
	failure         *piEffortFailure
	target          string
	used            int
	explicitUsed    bool
	cancelled       bool
	sawSideEffects  bool
	// captureDead latches when a re-send's prompt receipt could not be
	// adopted (invalid, a newer unrelated revision, or different text):
	// no later attempt may restore from it, so the next classified
	// failure settles the original error instead of retrying.
	captureDead bool
	// Cancellation fence for a claimed re-send (piEffortPhaseSend):
	// cancelTurn vetoes the attempt and dispatches the abort
	// asynchronously, but neither the cancelled prompt's Send result
	// (stream.go returns on ctx cancel before the abort lands) nor an
	// early SDK TurnEnd may settle the logical turn until the abort
	// result is back. abortPending latches the single abort dispatch
	// (repeated cancellation must not launch a second one); sendDone /
	// abortDone record each result as the actor consumes it;
	// sdkStarted / sdkTurnEndSeen latch the re-sent turn's own
	// agent_start / TurnEnd when the actor observes them, so an abort
	// acknowledged around the start cannot complete the fence while
	// that SDK turn is still unsettled. Process exit, replacement and
	// loop shutdown release the fence through their existing
	// resetPiEffortForNewTurn paths (the abort targets only the exact
	// st.proc stream, so it can never hit a successor process).
	abortPending   bool
	abortDone      bool
	abortErr       error
	sendDone       bool
	sdkStarted     bool
	sdkTurnEndSeen bool
	// vetoed is read by the write-lock admission check off the actor; it
	// is the one field async closures may touch (atomically).
	vetoed         atomic.Bool
	ctx            context.Context
	cancel         context.CancelFunc
	resultC        chan piEffortResult
	pendingFailure *piEffortFailure
	pendingSide    bool
}

// piEffortTeardownActive reports whether a fallback attempt is between the
// intercepted TurnEnd and its re-send ack. Queued input stays unadmitted
// for the whole span.
func (c *conv) piEffortTeardownActive() bool {
	return c.piEffort != nil && c.piEffort.phase != piEffortPhaseIdle
}

func (c *conv) piEffortResultChan() chan piEffortResult {
	if st := c.piEffort; st != nil {
		return st.resultC
	}
	return nil
}

// At most one result of each kind is outstanding per attempt. Buffered
// results let retired callbacks finish after this logical turn lost its
// consumer, so the goroutines never block on a gone actor.
func (c *conv) piEffortAsync(st *convPiEffort, kind uint8, fn func() error) {
	ch, gen := st.resultC, st.gen
	go func() { ch <- piEffortResult{gen: gen, kind: kind, err: fn()} }()
}

// piEffortOwnsAt builds the write-lock admission predicate for one stage:
// the attempt must not be vetoed, the process prompt revision must still
// be the stage's revision, the daemon must not be stopping, the worktree
// must not be released, and a silent attempt must still own its router
// binding. It reads only atomics, mutex-guarded state and locals captured
// on the actor, so the stream write lock may consult it off the actor.
func (c *conv) piEffortOwnsAt(st *convPiEffort, revision uint64) func() bool {
	pi := st.proc
	if s := c.silent; s != nil {
		key, leadID := c.rec.WSKey, s.leadID
		return func() bool {
			return !st.vetoed.Load() && pi != nil && pi.promptSnapshot().revision == revision &&
				!c.r.stopping.Load() && c.released() == "" && c.r.routerExploreOwns(c.id, key, leadID)
		}
	}
	return func() bool {
		return !st.vetoed.Load() && pi != nil && pi.promptSnapshot().revision == revision &&
			!c.r.stopping.Load() && c.released() == ""
	}
}

// piEffortAdmissionContext derives the stage context whose Err re-checks
// admission at the stream write lock, exactly like the claimed prompt
// send: a Restore or effort change queued behind another RPC must not
// reach the SDK after cancellation, revocation, release or shutdown.
func piEffortAdmissionContext(ctx context.Context, owns func() bool) (context.Context, context.CancelFunc) {
	actx, cancel := context.WithCancel(ctx)
	return piPromptAdmissionContext{Context: actx, cancel: cancel, owns: owns}, cancel
}

// resetPiEffortForNewTurn drops any in-flight attempt: vetoed first so a
// write queued behind the process lock fails its admission check, then the
// stage contexts cancel, then the state goes. Runs at logical turn end and
// loop/process exit — never at SDK agent_start.
func (c *conv) resetPiEffortForNewTurn() {
	st := c.piEffort
	if st == nil {
		return
	}
	st.vetoed.Store(true)
	if st.cancel != nil {
		st.cancel()
	}
	c.piEffort = nil
}

func (c *conv) piEffortInterceptBookkeeping() {
	c.reply = ""
	c.disarmModelWait()
	c.stopCompactWatchdog()
	c.compactMilestoneDeferred = false
}

// piEffortRetryAllowed re-checks every veto on the actor. It runs before
// the Restore dispatch and again after each async stage lands.
func (c *conv) piEffortRetryAllowed(st *convPiEffort) bool {
	if c.rec.Backend != st.backend || c.closedMirror.Load() || c.hiddenMirror.Load() || c.quitting || c.replaying ||
		c.r.stopping.Load() || c.isForeign() || c.migrationHold.Load() || st.cancelled ||
		c.interruptAsked || !c.turn || c.turnMark != st.turnMark || c.pendingSettlement != nil ||
		c.boardRoute.Load() != nil || c.released() != "" || st.sawSideEffects {
		return false
	}
	if c.proc != st.proc || st.proc == nil {
		return false
	}
	if !st.capture.valid || st.capture.text == "" || !validPiCheckpoint(st.capture.checkpoint) {
		return false
	}
	if st.proc.promptSnapshot().revision != st.currentRevision || st.proc.m.running() {
		return false
	}
	// A degeneration trip earlier in this logical turn may already have
	// replayed the prompt once; checkpoint restoration for effort must
	// never replay again on top of it.
	if d := c.degeneration; d != nil && (d.retryUsed || d.toolLatched || d.phase != degenerationPhaseIdle) {
		return false
	}
	if s := c.silent; s != nil {
		return c.proc == st.proc && c.r.routerExploreOwns(c.id, c.rec.WSKey, s.leadID)
	}
	if len(c.steered) != 0 || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0 || c.hasGenuineSteerOrMail() {
		return false
	}
	if c.compacting || c.compactCommand || c.compactPending != nil || c.openCutCommand() ||
		c.compactResume || c.compactCutResume || c.compactCut.issued != nil || c.compactCut.recovered != nil {
		return false
	}
	return true
}

// beginPiEffortAttempt spends one budget unit and dispatches the Restore
// stage. The caller has already gate-checked; the result handler gates
// again before authorizing each following stage.
func (c *conv) beginPiEffortAttempt(st *convPiEffort, failure *piEffortFailure) bool {
	_, _, available := st.proc.effortSnapshot()
	target, ok := piEffortRetryTarget(failure, available, st.used, st.explicitUsed)
	if !ok {
		return false
	}
	st.used++
	if failure.supported != nil {
		st.explicitUsed = true
	}
	st.failure, st.target = failure, target
	st.phase = piEffortPhaseRestore
	st.abortPending, st.abortDone, st.abortErr = false, false, nil
	st.sendDone, st.sdkStarted, st.sdkTurnEndSeen = false, false, false
	st.gen++
	st.pendingFailure, st.pendingSide = nil, false
	if st.cancel != nil {
		st.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.ctx, st.cancel = ctx, cancel
	checkpoint := clonePiCheckpoint(st.capture.checkpoint)
	pi := st.proc
	owns := c.piEffortOwnsAt(st, st.currentRevision)
	c.piEffortAsync(st, piEffortResultRestore, func() error {
		actx, cancel := piEffortAdmissionContext(ctx, owns)
		defer cancel()
		return pi.restoreDegeneration(actx, checkpoint)
	})
	return true
}

// settlePiEffortOriginal surfaces the first failure's TurnError through
// the normal settlement for this conv shape (silent receipt / endTurn).
func (c *conv) settlePiEffortOriginal(st *convPiEffort) {
	if c.piEffort != st {
		return
	}
	errText, mark := st.originalErr, st.turnMark
	c.resetPiEffortForNewTurn()
	if mark != c.turnMark {
		// A newer logical turn owns the conv now; publishing the stale
		// failure would end the wrong turn.
		return
	}
	c.reply = ""
	c.disarmModelWait()
	c.stopCompactWatchdog()
	c.compactMilestoneDeferred = false
	// The logical turn ends here: lift the interrupt evidence exactly as
	// the TurnEnd path does once no retry is in flight (a wrapped cut
	// keeps its evidence for its attributor).
	if !c.wrapHold || c.compactCutAttributor() == nil || c.rec.Parent == nil {
		c.interruptAsked = false
	}
	if c.silent != nil {
		c.settleRouterTurn(TurnResult{ID: c.id, Status: TurnFailed, Error: errText, mark: mark})
		return
	}
	if c.turn {
		c.endTurn(errText, false)
	} else {
		c.settleOrRetry(TurnFailed, errText, mark)
	}
}

// piEffortAbortFenceComplete reports whether a cancelled claimed
// re-send is fully settled on the SDK side: the prompt Send result and
// the async abort result have both landed, and any SDK turn the actor
// observed starting has also ended. A failed abort completes the fence
// immediately — its settlement retires the exact process instead.
func (st *convPiEffort) piEffortAbortFenceComplete() bool {
	if !st.abortPending || !st.sendDone || !st.abortDone {
		return false
	}
	return st.abortErr != nil || !st.sdkStarted || st.sdkTurnEndSeen
}

// piEffortFenceSDKTurnEnded latches the SDK-settlement leg of the
// cancellation fence for TurnEnds consumed by the degeneration path
// (which returns before the effort interceptor runs). Settlement
// still goes through settlePiEffortCancelledSend, whose already-
// settled guard keeps the degeneration settlement single.
func (c *conv) piEffortFenceSDKTurnEnded() {
	st := c.piEffort
	if st == nil || st.phase != piEffortPhaseSend || !st.abortPending {
		return
	}
	st.sdkTurnEndSeen = true
	if st.piEffortAbortFenceComplete() {
		c.settlePiEffortCancelledSend(st)
	}
}

// settlePiEffortCancelledSend releases a completed cancellation fence.
// A failed abort leaves the SDK turn's state uncertain, so the exact
// process is retired first (stopProcess settles through processEnded,
// exactly as the synchronous interrupt failure path does) and no
// successor is admitted onto it; the abort already finished, so it
// cannot land on a successor either. The same retirement applies when
// no SDK TurnEnd was observed: buffered start/end events could still
// reach a successor on this process. Any other outcome surfaces the
// original TurnError through the normal settlement.
func (c *conv) settlePiEffortCancelledSend(st *convPiEffort) {
	if c.piEffort != st {
		return
	}
	if (st.abortErr != nil || !st.sdkTurnEndSeen) && st.proc != nil && c.proc == st.proc {
		c.resetPiEffortForNewTurn()
		c.stopProcess("")
		return
	}
	if !c.turn && !c.record().TurnOpen {
		// A Fatal/process-exit path already settled this turn through
		// processEnded; dropping the state is all that remains.
		c.resetPiEffortForNewTurn()
		return
	}
	c.settlePiEffortOriginal(st)
}

// interceptPiEffortFailure consumes a live TurnEnd carrying classified
// effort evidence. True means the failure was suppressed: either a retry
// attempt is now in flight, or the original error was settled here.
// False leaves the event to the normal endTurn/account-recovery flow
// with its own TurnError.
func (c *conv) interceptPiEffortFailure(ev Event) bool {
	failure := ev.piEffortFailure
	if ev.Replay {
		return false
	}
	if st := c.piEffort; st != nil && st.phase == piEffortPhaseSend && st.turnMark == c.turnMark {
		// The re-sent prompt settled (perhaps before its send ack
		// returned): latch the SDK settlement and stash any classified
		// outcome for the ack handler (rapid settlement). A cancelled
		// re-send is fenced: every TurnEnd — classified or not — is
		// consumed here so the normal endTurn path cannot drop the
		// attempt and admit a successor before the async abort lands;
		// the fence settles once send+abort results are both in.
		st.sdkTurnEndSeen = true
		if failure != nil {
			st.pendingFailure, st.pendingSide = failure, ev.piSideEffects
		}
		if st.abortPending {
			if st.piEffortAbortFenceComplete() {
				c.settlePiEffortCancelledSend(st)
			}
			return true
		}
		return failure != nil
	}
	if failure == nil {
		return false
	}
	if st := c.piEffort; st != nil {
		switch st.phase {
		case piEffortPhaseRestore, piEffortPhaseEffort:
			// A turn ended before any re-send: this attempt is vetoed
			// and the newer end owns settlement.
			c.resetPiEffortForNewTurn()
			return false
		}
		if st.turnMark != c.turnMark {
			// Stale evidence from a finished logical turn: never reuse.
			c.resetPiEffortForNewTurn()
		} else {
			if ev.piSideEffects || st.sawSideEffects {
				// The retry attempt emitted output before failing; the
				// normal endTurn settles this attempt as-is.
				c.resetPiEffortForNewTurn()
				return false
			}
			if st.captureDead && !st.cancelled && !c.interruptAsked {
				// The last re-send's receipt was never adoptable, so no
				// further retry exists: surface the first error.
				// Cancellation keeps the normal interrupted routing.
				c.settlePiEffortOriginal(st)
				return true
			}
			if !c.piEffortRetryAllowed(st) {
				c.resetPiEffortForNewTurn()
				return false
			}
			if c.beginPiEffortAttempt(st, failure) {
				c.piEffortInterceptBookkeeping()
				return true
			}
			// Budget exhausted: surface the original error, not this
			// attempt's.
			c.settlePiEffortOriginal(st)
			return true
		}
	}
	pi, ok := c.proc.(*pirpcProcess)
	if !ok || pi == nil {
		return false
	}
	capture := pi.promptSnapshot()
	st := &convPiEffort{
		backend:         c.rec.Backend,
		phase:           piEffortPhaseIdle,
		proc:            pi,
		capture:         capture,
		currentRevision: capture.revision,
		originalErr:     ev.TurnError,
		turnMark:        c.turnMark,
		resultC:         make(chan piEffortResult, 8),
	}
	if ev.piSideEffects || !c.piEffortRetryAllowed(st) {
		return false
	}
	if !c.beginPiEffortAttempt(st, failure) {
		return false
	}
	c.piEffort = st
	c.piEffortInterceptBookkeeping()
	return true
}

// adoptPiEffortResendCapture replaces the attempt's capture with the
// receipt of the re-send just acknowledged. Each prompt advances the
// host checkpoint candidate, so the next attempt must restore from the
// NEW verified capture — never the first prompt's. Adoption is strict:
// the snapshot must be a valid receipt at exactly the claimed revision
// (expected+1) carrying the identical prompt text. Anything else — an
// invalid receipt, a newer unrelated revision, or different text — is
// never adopted; the capture dies so no later attempt can restore from
// it, and the next classified failure settles the original error.
func (c *conv) adoptPiEffortResendCapture(st *convPiEffort) bool {
	snap := st.proc.promptSnapshot()
	if snap.valid && snap.revision == st.currentRevision+1 && snap.text == st.capture.text &&
		snap.text != "" && validPiCheckpoint(snap.checkpoint) {
		st.capture = snap
		st.currentRevision = snap.revision
		return true
	}
	st.capture = piPromptCapture{revision: snap.revision}
	st.currentRevision = snap.revision
	st.captureDead = true
	return false
}

func (c *conv) piEffortResult(res piEffortResult) {
	st := c.piEffort
	if st == nil || res.gen != st.gen {
		return
	}
	switch res.kind {
	case piEffortResultRestore:
		if st.phase != piEffortPhaseRestore {
			return
		}
		// An interrupt can be queued alongside this result; drain it
		// before authorizing the effort change.
		if c.silent == nil {
			c.checkInterrupt()
			c.refreshHeld()
		}
		if c.piEffort != st {
			return
		}
		if res.err != nil || !c.piEffortRetryAllowed(st) {
			c.settlePiEffortOriginal(st)
			return
		}
		if efforts := st.proc.backend.efforts; efforts != nil {
			efforts.learn(st.failure.key, st.failure.level, st.failure.supported)
		}
		st.phase = piEffortPhaseEffort
		st.gen++
		ctx, target, pi := st.ctx, st.target, st.proc
		owns := c.piEffortOwnsAt(st, st.currentRevision)
		c.piEffortAsync(st, piEffortResultEffort, func() error {
			actx, cancel := piEffortAdmissionContext(ctx, owns)
			defer cancel()
			return pi.setLiveEffort(actx, target)
		})
	case piEffortResultEffort:
		if st.phase != piEffortPhaseEffort {
			return
		}
		if c.silent == nil {
			c.checkInterrupt()
			c.refreshHeld()
		}
		if c.piEffort != st {
			return
		}
		// setLiveEffort adopts the SDK's clamped level as live; a
		// clamped result that differs from the chosen target fails
		// closed rather than re-sending at an unchosen level.
		_, live, _ := st.proc.effortSnapshot()
		if res.err != nil || live != st.target || !c.piEffortRetryAllowed(st) {
			c.settlePiEffortOriginal(st)
			return
		}
		st.phase = piEffortPhaseSend
		st.gen++
		st.abortPending, st.abortDone, st.abortErr = false, false, nil
		st.sendDone, st.sdkStarted, st.sdkTurnEndSeen = false, false, false
		if st.cancel != nil {
			st.cancel()
		}
		ctx, cancel := context.WithCancel(context.Background())
		st.ctx, st.cancel = ctx, cancel
		pi, text, expected := st.proc, st.capture.text, st.currentRevision
		owns := c.piEffortOwnsAt(st, expected+1)
		c.piEffortAsync(st, piEffortResultSend, func() (err error) {
			if checkout := c.admitInput(func() {
				err = pi.sendPromptClaimed(ctx, text, expected, owns)
			}); checkout != "" {
				return &inputReleasedError{checkout: checkout}
			}
			return err
		})
	case piEffortResultSend:
		if st.phase != piEffortPhaseSend {
			return
		}
		if st.abortPending {
			// Cancelled claimed re-send: the ack (or its ctx-cancel
			// error) settles only this leg of the fence. Settlement
			// waits for the async abort result (and any started SDK
			// turn's TurnEnd); a late ack must not adopt a capture or
			// go Idle on a turn the user already cancelled.
			st.sendDone = true
			if st.piEffortAbortFenceComplete() {
				c.settlePiEffortCancelledSend(st)
			}
			return
		}
		if res.err == nil {
			// Adopt only the verified receipt of this re-send (revision
			// expected+1, identical text) as the next attempt's capture;
			// any other snapshot kills the capture instead of being
			// adopted — including on the rapid-settlement path below.
			c.adoptPiEffortResendCapture(st)
		}
		if pending := st.pendingFailure; pending != nil {
			side := st.pendingSide
			st.pendingFailure, st.pendingSide = nil, false
			st.phase = piEffortPhaseIdle
			if res.err == nil && !side && !st.sawSideEffects && c.piEffortRetryAllowed(st) &&
				c.beginPiEffortAttempt(st, pending) {
				c.piEffortInterceptBookkeeping()
				return
			}
			c.settlePiEffortOriginal(st)
			return
		}
		if res.err != nil {
			c.settlePiEffortOriginal(st)
			return
		}
		st.phase = piEffortPhaseIdle
		if c.silent == nil && c.turn && !st.cancelled && !c.interruptAsked && c.turnMark == st.turnMark {
			c.startModelWait(c.r.opts.Now())
		}
	case piEffortResultAbort:
		// The async abort dispatched by cancelTurn for a claimed send.
		// It completes only the abort leg of the cancellation fence:
		// settlement (or, on abort failure, retiring the exact
		// process) waits until the prompt Send result has also landed
		// and any started SDK turn has ended, so the abort can neither
		// be dropped nor hit a successor. Results for attempts that
		// are no longer current keep their own settlement (gen/
		// identity checked above); a duplicate dispatch never happens
		// (abortPending latches in cancelTurn).
		if st.phase != piEffortPhaseSend || !st.abortPending || st.abortDone {
			return
		}
		st.abortDone, st.abortErr = true, res.err
		if st.piEffortAbortFenceComplete() {
			c.settlePiEffortCancelledSend(st)
		}
	}
}
