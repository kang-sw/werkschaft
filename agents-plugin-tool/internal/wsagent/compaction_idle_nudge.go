package wsagent

import (
	"errors"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// All state belongs to the conversation loop, not its disposable process.
// The once-per-compaction-window fired marker is persisted on Record
// (CompactionEpoch / IdleNudgeFiredEpoch, effective window epoch+1) and
// restored before eligibility; latched remains a transient RAM latch for
// consent denials and the zero-post-cut-delta guard.
//
// errSendNotAccepted is explicit typed proof that a non-durable Send
// rejected the prompt before any write reached the backend (for example an
// unopened session). Only then may a non-durable reservation roll back; any
// other send error is ambiguous and stays consumed.
var errSendNotAccepted = errors.New("prompt not accepted before write")

// sendNotAcceptedError wraps a pre-write rejection without changing its
// message: Error() is exactly the wrapped error's text (non-nudge flows keep
// their historical status strings), Unwrap preserves errors.Is/As on the
// original cause, and Is additionally matches errSendNotAccepted.
type sendNotAcceptedError struct{ err error }

func (e *sendNotAcceptedError) Error() string { return e.err.Error() }
func (e *sendNotAcceptedError) Unwrap() error { return e.err }
func (e *sendNotAcceptedError) Is(target error) bool {
	return target == errSendNotAccepted
}

// sendNotAccepted marks err as proven prompt non-acceptance (idempotently).
func sendNotAccepted(err error) error {
	if err == nil {
		return nil
	}
	var typed *sendNotAcceptedError
	if errors.As(err, &typed) {
		return err
	}
	return &sendNotAcceptedError{err: err}
}

type idleCompactionNudgeState struct {
	configLoaded    bool
	tokensThreshold int
	delaySeconds    int64

	snapshotTokens float64
	snapshotWindow float64
	snapshotValid  bool

	softAdvised bool
	latched     bool
	// boundaryBlocked means a live compaction/reset boundary has been
	// staged but its epoch persist has not landed; no fresh window may be
	// published (or nudged) until the staged boundary commits.
	// pendingEpochTarget is the absolute CompactionEpoch that commit will
	// write: one increment per distinct live boundary staged since the
	// last commit, including boundaries that arrived while an earlier
	// persist was failing. pendingResetSeq is the highest staged reset
	// sequence not yet committed (0 when no reset is staged). Both are
	// loop-local and bounded; Record remains the source of truth for the
	// committed epoch, fired marker, and reset sequences.
	boundaryBlocked       bool
	pendingEpochTarget    int64
	pendingResetSeq       uint64
	nudgeTurn             bool
	continuationTurn      bool
	lastTurnInternal      bool
	lastTurnNonReportable bool
	eligibleForIdle       bool

	timerC    <-chan time.Time
	timerStop func()
}

func (c *conv) loadIdleCompactionNudgeConfig(r *wsconfig.Resolver) {
	v, _, err := r.Compaction(c.rec.WSKey, wsconfig.ItemCompactionIdleNudgeTokens, c.rec.Backend, "")
	if err == nil {
		c.idleNudge.tokensThreshold, err = wsconfig.ParseIdleNudgeTokens(v.Value)
	}
	if err != nil {
		c.idleNudge.tokensThreshold = wsconfig.DefaultCompactionIdleNudgeTokens
	}
	v, _, err = r.Compaction(c.rec.WSKey, wsconfig.ItemCompactionIdleNudgeSeconds, c.rec.Backend, "")
	if err == nil {
		c.idleNudge.delaySeconds, err = wsconfig.ParseIdleNudgeSeconds(v.Value)
	}
	if err != nil {
		c.idleNudge.delaySeconds = wsconfig.DefaultCompactionIdleNudgeSeconds
	}
	c.idleNudge.configLoaded = true
}

func (c *conv) ensureIdleCompactionNudgeConfig() {
	if !c.compactLoaded || !c.idleNudge.configLoaded {
		// Load the complete threshold set before advertising compactLoaded to
		// usageCompaction. Do not reset process-scoped usage as loadCompaction does.
		c.loadCompactionThresholds()
		c.compactLoaded = true
	} else {
		c.refreshCompaction()
	}
	if c.idleNudge.snapshotValid {
		c.maybeResetIdleCompactionLatch(c.idleNudge.snapshotTokens)
	}
}

func (c *conv) observeIdleCompactionUsage(tokens, window float64) {
	c.idleNudge.snapshotTokens, c.idleNudge.snapshotWindow = tokens, window
	c.idleNudge.snapshotValid = true
	c.maybeResetIdleCompactionLatch(tokens)
}

func (c *conv) maybeResetIdleCompactionLatch(tokens float64) {
	// A below-threshold sample clears only the transient latch. It must
	// never reopen a window whose persisted fired marker has landed.
	if c.idleNudge.configLoaded && c.idleNudge.tokensThreshold > 0 && tokens < float64(c.idleNudge.tokensThreshold) && !c.idleNudgeWindowFired() {
		c.idleNudge.latched = false
	}
}

func (c *conv) stopIdleCompactionNudgeTimer() {
	if stop := c.idleNudge.timerStop; stop != nil {
		stop()
	}
	c.idleNudge.timerC, c.idleNudge.timerStop = nil, nil
}

func (c *conv) resetIdleCompactionNudge() {
	c.stopIdleCompactionNudgeTimer()
	c.idleNudge.snapshotValid = false
	c.idleNudge.snapshotTokens, c.idleNudge.snapshotWindow = 0, 0
	c.idleNudge.softAdvised, c.idleNudge.latched = false, false
	c.idleNudge.nudgeTurn, c.idleNudge.continuationTurn, c.idleNudge.lastTurnInternal, c.idleNudge.lastTurnNonReportable, c.idleNudge.eligibleForIdle = false, false, false, false, false
}

// idleNudgeWindowFired reports the persisted once-per-window marker: the
// current effective window (epoch+1) has already admitted a nudge.
func (c *conv) idleNudgeWindowFired() bool {
	return c.rec.IdleNudgeFiredEpoch >= c.rec.CompactionEpoch+1
}

// restoreIdleNudgeEpochs hydrates persisted suppression directly from
// Record (the source of truth) at conversation restore, before any timer
// eligibility check. A source-assigned reset still pending in Record
// (minted at /clear, not yet committed with its epoch) re-blocks the
// boundary so the same reset is retried, never re-minted.
func (c *conv) restoreIdleNudgeEpochs() {
	if c.idleNudgeWindowFired() {
		c.idleNudge.latched = true
	}
	c.stagePendingResetFromRecord()
}

// stagePendingResetFromRecord stages the reset boundary whose sequence is
// pending in Record, unless committed state or a newer loop-local pending
// reset already supersedes it. It never clears a newer pending reset.
func (c *conv) stagePendingResetFromRecord() {
	seq := c.rec.CompactionResetPendingSeq
	if seq == 0 || seq <= c.rec.CompactionResetSeq || seq <= c.idleNudge.pendingResetSeq {
		return
	}
	c.idleNudge.pendingResetSeq = seq
	c.idleNudge.pendingEpochTarget = max(c.effectiveCompactionEpoch()+1, c.rec.IdleNudgeFiredEpoch)
	c.idleNudge.boundaryBlocked = true
}

// effectiveCompactionEpoch is the epoch a newly staged boundary builds on:
// the committed epoch, or the already-staged target when an earlier
// boundary persist is still pending.
func (c *conv) effectiveCompactionEpoch() int64 {
	if c.idleNudge.boundaryBlocked && c.idleNudge.pendingEpochTarget > c.rec.CompactionEpoch {
		return c.idleNudge.pendingEpochTarget
	}
	return c.rec.CompactionEpoch
}

func (c *conv) logIdleNudgeBoundary(kind string, err error) {
	if c.r != nil && c.r.opts.Log != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: persist idle compaction window on %s: %v\n", c.rec.ReplyID, kind, err)
	}
}

// advanceCompactionEpochForCompactEnd stages one increment for a newly
// accepted live guarded CompactEnd and commits it. Callers keep the
// compacting guard, so duplicate ends never reach here; replay never
// advances. On failure the prior epoch and fired marker stand, the staged
// target stays pending, and a later distinct boundary stages one more
// increment on top of it instead of replacing it.
func (c *conv) advanceCompactionEpochForCompactEnd() {
	if c.replaying {
		return
	}
	c.idleNudge.pendingEpochTarget = c.effectiveCompactionEpoch() + 1
	c.idleNudge.boundaryBlocked = true
	hadReset := c.idleNudge.pendingResetSeq > 0
	if c.commitPendingCompactionBoundary("compact end") {
		if hadReset {
			// The staged reset committed together with this increment;
			// its transient idle state resets as a live reset would.
			c.resetIdleCompactionNudge()
		} else {
			c.idleNudge.latched = c.idleNudgeWindowFired()
		}
		// A source-assigned pending reset in Record remains its own
		// distinct boundary and stays blocked until it commits.
		c.stagePendingResetFromRecord()
	}
}

// advanceCompactionEpochForReset stages and commits a live reset boundary:
// the epoch advances past the fired marker, the highest source sequence
// becomes the committed CompactionResetSeq, and the matching pending
// sequence clears in the same Record transaction. Dedup happens before
// advancing: a sequence at or below the committed one, or superseded by a
// newer pending reset, changes nothing; redelivery of the staged pending
// sequence retries that same pending boundary. An unsequenced reset (0, no
// producer-assigned identity) never advances the epoch.
func (c *conv) advanceCompactionEpochForReset(seq uint64) {
	if c.replaying || seq == 0 {
		return
	}
	if seq <= c.rec.CompactionResetSeq {
		return
	}
	n := &c.idleNudge
	switch {
	case seq < n.pendingResetSeq:
		// Superseded by a newer pending reset; never clear or regress it.
		return
	case seq > n.pendingResetSeq:
		n.pendingResetSeq = seq
		n.pendingEpochTarget = max(c.effectiveCompactionEpoch()+1, c.rec.IdleNudgeFiredEpoch)
		n.boundaryBlocked = true
	case !n.boundaryBlocked:
		// Same sequence as staged but not blocked should not occur; stage
		// it so the commit below still dedups by target/sequence.
		n.pendingEpochTarget = max(c.effectiveCompactionEpoch()+1, c.rec.IdleNudgeFiredEpoch)
		n.boundaryBlocked = true
	}
	if c.commitPendingCompactionBoundary("reset") {
		c.resetIdleCompactionNudge()
		// A newer source-assigned pending reset may remain in Record.
		c.stagePendingResetFromRecord()
	}
}

// commitPendingCompactionBoundary persists the staged target epoch and the
// highest staged reset sequence together. On failure the staged pending
// boundary is retained for a discrete-event retry. On success a Record
// pending sequence newer than the committed one is preserved and restaged.
func (c *conv) commitPendingCompactionBoundary(kind string) bool {
	n := &c.idleNudge
	target, seq := n.pendingEpochTarget, n.pendingResetSeq
	err := c.commitDurableRecord(func(rec *Record) {
		rec.CompactionEpoch = target
		if seq > rec.CompactionResetSeq {
			rec.CompactionResetSeq = seq
		}
		if rec.CompactionResetPendingSeq <= seq {
			rec.CompactionResetPendingSeq = 0
		}
	}, nil)
	if err != nil {
		n.boundaryBlocked = true
		c.logIdleNudgeBoundary(kind, err)
		return false
	}
	if n.pendingEpochTarget == target && n.pendingResetSeq == seq {
		n.pendingEpochTarget, n.pendingResetSeq, n.boundaryBlocked = 0, 0, false
	}
	return true
}

// retryBlockedCompactionBoundary commits a staged boundary whose persist
// failed (or a reset boundary restored from Record). It runs only on
// discrete events (external turn end, timer expiry, a fresh boundary),
// never from steady-state scans, and mints no new reset identity. The same
// staged target/sequence may retry until it commits.
func (c *conv) retryBlockedCompactionBoundary() {
	if c.replaying {
		return
	}
	if !c.idleNudge.boundaryBlocked {
		c.stagePendingResetFromRecord()
		if !c.idleNudge.boundaryBlocked {
			return
		}
	}
	kind := "compact end"
	if c.idleNudge.pendingResetSeq > 0 {
		kind = "reset"
	}
	if c.commitPendingCompactionBoundary(kind) {
		if kind == "reset" {
			c.resetIdleCompactionNudge()
		}
		c.stagePendingResetFromRecord()
	}
}

// sendIdleCompactionNudgePrompt is the non-durable pre-send reservation:
// persist the fired marker inside the release-checked admission callback
// before Send, roll back only on errSendNotAccepted proof of non-acceptance,
// and keep any ambiguous outcome consumed.
func (c *conv) sendIdleCompactionNudgePrompt(prompt string) error {
	epoch, window := c.rec.CompactionEpoch, c.rec.CompactionEpoch+1
	prevFired := c.rec.IdleNudgeFiredEpoch
	if err := c.commitDurableRecord(func(rec *Record) {
		epoch = rec.CompactionEpoch
		window = rec.CompactionEpoch + 1
		if rec.IdleNudgeFiredEpoch < window {
			rec.IdleNudgeFiredEpoch = window
		}
	}, nil); err != nil {
		return err
	}
	err := c.proc.Send(prompt)
	if err != nil && errors.Is(err, errSendNotAccepted) {
		if rbErr := c.commitDurableRecord(func(rec *Record) {
			if rec.CompactionEpoch == epoch && rec.IdleNudgeFiredEpoch == window {
				rec.IdleNudgeFiredEpoch = prevFired
			}
		}, nil); rbErr == nil {
			c.idleNudge.latched = false
		} else {
			c.logIdleNudgeBoundary("nudge rollback", rbErr)
		}
	}
	return err
}

func (c *conv) onIdleCompactionStart() {
	c.stopIdleCompactionNudgeTimer()
	c.idleNudge.eligibleForIdle, c.idleNudge.softAdvised = false, false
}

func (c *conv) onIdleCompactionEnd() {
	c.stopIdleCompactionNudgeTimer()
	// Completion alone cannot prove a useful reduction. Keep the transient
	// latch intact here; advanceCompactionEpochForCompactEnd has already
	// persisted the new epoch (when live) and cleared it, or blocked the
	// boundary on failure. The persisted fired marker gates the new window.
	c.idleNudge.eligibleForIdle, c.idleNudge.snapshotValid = false, false
}

func (c *conv) noteRegularSoftAdvisoryDelivered() {
	c.idleNudge.softAdvised, c.idleNudge.eligibleForIdle = true, false
	c.stopIdleCompactionNudgeTimer()
}

func (c *conv) markIdleCompactionContinuationTurn() {
	c.idleNudge.continuationTurn = true
	if !c.compactInternalTurn && !c.idleNudge.nudgeTurn {
		c.idleNudge.lastTurnNonReportable = false
	}
}

func (c *conv) onIdleCompactionTurnBegin() {
	c.stopIdleCompactionNudgeTimer()
	c.compactMilestoneDeferred = false
	if !c.compactInternalTurn && !c.idleNudge.nudgeTurn && !c.idleNudge.continuationTurn && !c.compactCommand && !c.compacting {
		c.idleNudge.softAdvised, c.idleNudge.eligibleForIdle, c.idleNudge.lastTurnInternal, c.idleNudge.lastTurnNonReportable = false, false, false, false
	} else if !c.compactInternalTurn && !c.idleNudge.nudgeTurn {
		c.idleNudge.lastTurnNonReportable = false
	}
}

func (c *conv) onIdleCompactionTurnEnd(ran, wasInternal, compactCommand, wasCompacting bool) {
	// Internal turns skip completeTurn, but a durable nudge still owns a
	// journaled input. Retire it without publishing a user result; otherwise
	// kick would resume the completed background suggestion as new work.
	if c.idleNudge.nudgeTurn && !c.turn && c.r.durableProcess(c.rec.Backend) && c.rec.DurableTurn != nil {
		// Advisory retirement is nonterminal: sample waits first and settle
		// the union segment in this write only when none remain.
		waitsActive, waitsKnown := c.sampleActivityUnion(true)
		nowMs := c.r.opts.Now().UnixMilli()
		if err := c.commitDurableRecord(func(rec *Record) {
			requeueDurableSteers(rec)
			finishActiveTurn(rec, nowMs)
			rec.TurnOpen, rec.DurableTurn = false, nil
			settleActivityIfWaitsInactive(rec, nowMs, waitsActive, waitsKnown)
		}, func() { c.parkedReports = 0 }); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: retire idle compaction advisory: %v\n", c.rec.ReplyID, err)
		}
	}
	nonReportable := wasInternal || c.idleNudge.nudgeTurn
	internal := nonReportable || c.idleNudge.continuationTurn || compactCommand || wasCompacting
	if ran || internal {
		c.idleNudge.lastTurnInternal = internal
		c.idleNudge.lastTurnNonReportable = nonReportable
	}
	c.idleNudge.nudgeTurn, c.idleNudge.continuationTurn = false, false
	if internal || !ran {
		return
	}
	c.retryBlockedCompactionBoundary()
	if !c.idleNudgeWindowFired() {
		c.idleNudge.latched = false
	}
	if c.compactUsageFresh {
		c.observeIdleCompactionUsage(c.compactTokens, c.compactWindow)
	}
	c.idleNudge.eligibleForIdle = true
}

func (c *conv) idleNudgeEligibleLead() bool {
	return c.rec.Lead && c.rec.CompanionRole != companionRoleBody &&
		!c.closed && !c.hidden && !c.quitting && !c.replaying && !c.isForeign() &&
		c.released() == "" && c.compactUnsupported() == ""
}

// canArmIdleCompactionNudge uses only memory in the steady state. In
// particular, queued mail and input already owned by the loop take priority.
func (c *conv) canArmIdleCompactionNudge() bool {
	if !c.idleNudgeEligibleLead() {
		return false
	}
	c.ensureIdleCompactionNudgeConfig()
	n := &c.idleNudge
	if !n.eligibleForIdle || n.latched || n.boundaryBlocked || c.idleNudgeWindowFired() || n.softAdvised || n.tokensThreshold <= 0 || n.delaySeconds <= 0 ||
		!n.snapshotValid || n.snapshotTokens < float64(n.tokensThreshold) {
		return false
	}
	c.mu.Lock()
	held := c.held
	c.mu.Unlock()
	return !c.turnAlarmCheckOnly && !c.alarmCheckPending && !c.alarmNudgeSuppressed &&
		c.canKick() && c.compactPending == nil && !c.compactResume && c.summaryPending == nil &&
		!(c.compactNudge.standalone && c.compactNudge.level > 0) &&
		!c.wrapHold && len(c.approvals) == 0 && len(c.steered) == 0 &&
		!c.hasQuotaContinuation() && c.modelWaitBackoffC == nil &&
		held == 0 && len(c.rec.Queued) == 0 && len(c.rec.Mail) == 0 &&
		(len(c.rec.Reports) == 0 || c.reportsParked()) && c.rec.DurableTurn == nil
}

func (c *conv) maybeArmIdleCompactionNudge() {
	if c.idleNudge.timerC != nil {
		if !c.idleNow() || !c.canArmIdleCompactionNudge() {
			c.stopIdleCompactionNudgeTimer()
		}
		return
	}
	if !c.canArmIdleCompactionNudge() || !c.idleNow() {
		return
	}
	delay := time.Duration(c.idleNudge.delaySeconds) * time.Second
	if c.idleNudge.delaySeconds > wsconfig.MaxCompactionIdleNudgeSeconds || delay <= 0 {
		delay = time.Duration(wsconfig.DefaultCompactionIdleNudgeSeconds) * time.Second
	}
	c.idleNudge.timerC, c.idleNudge.timerStop = c.r.opts.Timer(delay)
}

// Consent is checked before waking as well as immediately before durable
// admission. A denial consumes this idle stretch without creating a user error
// or adding a refused background prompt to the model history.
func (c *conv) idleCompactionNudgeConsent() bool {
	if c.rec.Lead && c.rec.Provider == string(wscred.ProviderOpenAI) {
		if backend, ok := c.r.opts.Backends[c.rec.Backend].Backend.(interface {
			withPlanBackgroundConsent(func(bool))
		}); ok {
			allowed := false
			backend.withPlanBackgroundConsent(func(v bool) { allowed = v })
			if !allowed {
				c.idleNudge.latched, c.idleNudge.eligibleForIdle = true, false
				return false
			}
		}
	}
	return true
}

func (c *conv) drainIdleNudgePendingSignals() {
	select {
	case <-c.inboxC:
		c.inboxChanged()
	default:
	}
	select {
	case <-c.mailC:
		c.mailChanged()
	default:
	}
}

func (c *conv) idleCompactionNudgeTimedOut() {
	c.idleNudge.timerC, c.idleNudge.timerStop = nil, nil
	if !c.idleNudgeEligibleLead() {
		return
	}
	c.drainIdleNudgePendingSignals()
	c.ensureIdleCompactionNudgeConfig()
	c.retryBlockedCompactionBoundary()
	if !c.canArmIdleCompactionNudge() || !c.idleNow() || !c.idleCompactionNudgeConsent() {
		return
	}
	// D4 item 2: gate live idle compaction nudges at timer expiry (keeping
	// canArmIdleCompactionNudge 100% memory-only) on HasPostCutDelta when below
	// hard cap so zero-delta sessions latch without waking the process.
	if !c.aboveCompactHard() {
		if _, _, hasDelta := c.ringPostCutState(); !hasDelta {
			c.idleNudge.latched, c.idleNudge.eligibleForIdle = true, false
			return
		}
	}
	woke := false
	if c.proc == nil {
		if c.rec.HolderID != "" && !c.r.scanDone() {
			return
		}
		if err := c.startProcess(); err != nil {
			fmt.Fprintf(c.r.opts.Log, "agent %s: idle compaction wake: %v\n", c.rec.ReplyID, err)
			return
		}
		woke = true
	}
	if woke {
		// startProcess may block while new user input, mail, config changes,
		// or child/exec activity arrive. Revalidate before admitting the nudge
		// so background advice never overtakes real work.
		c.drainIdleNudgePendingSignals()
		c.ensureIdleCompactionNudgeConfig()
		if c.proc == nil || !c.canArmIdleCompactionNudge() || !c.idleNow() {
			c.kick()
			if c.proc != nil && !c.turn {
				c.armIdle()
			}
			return
		}
	}
	durable := c.r.durableProcess(c.rec.Backend)
	if (woke || durable) && !c.idleCompactionNudgeConsent() {
		if woke && c.proc != nil && !c.turn {
			c.armIdle()
		}
		return
	}
	if !c.syncPiCompactionPolicy() {
		return
	}
	prompt := c.idleCompactionNudgePrompt()
	committed := false
	if c.refreshHolding() {
		c.watched()
	}
	err := c.sendStandalonePrompt(false, func() error {
		if !durable {
			return c.sendIdleCompactionNudgePrompt(prompt)
		}
		var err error
		committed, err = c.admitDurableTurnIdleNudge(prompt, c.rec.Queued, c.rec.TurnMark, c.r.opts.Now().UnixMilli())
		return err
	})
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: idle compaction advisory: %v\n", c.rec.ReplyID, err)
	}
	if err == nil || committed {
		c.idleNudge.latched, c.idleNudge.eligibleForIdle = true, false
		c.idleNudge.nudgeTurn, c.compactInternalTurn = true, true
		if err == nil {
			c.beginTurn(false)
		} else {
			c.retryDurableTurn()
		}
	} else if woke && c.proc != nil && !c.turn {
		c.armIdle()
	}
}

func (c *conv) idleCompactionNudgePrompt() string {
	seconds := c.idleNudge.delaySeconds
	duration := fmt.Sprintf("%ds", seconds)
	if seconds%60 == 0 {
		duration = fmt.Sprintf("%d minutes", seconds/60)
		if seconds == 60 {
			duration = "1 minute"
		}
	} else if seconds > 60 {
		duration = fmt.Sprintf("%dm %ds", seconds/60, seconds%60)
	}
	return fmt.Sprintf("Context usage is around %s tokens and this session has been idle for %s. This is a light suggestion, not a requirement: if nothing active needs the raw history, you may want to compact via ws/compact before the next task. Otherwise, feel free to ignore this and end your turn.", compactTokenCount(c.idleNudge.snapshotTokens), duration)
}
