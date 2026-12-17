package wsagent

import (
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
)

// All state belongs to the conversation loop, not its disposable process.
// It deliberately has no recovery representation across daemon restarts.
type idleCompactionNudgeState struct {
	configLoaded    bool
	tokensThreshold int
	delaySeconds    int64

	snapshotTokens float64
	snapshotWindow float64
	snapshotValid  bool

	softAdvised           bool
	latched               bool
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
	if c.idleNudge.configLoaded && c.idleNudge.tokensThreshold > 0 && tokens < float64(c.idleNudge.tokensThreshold) {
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

func (c *conv) onIdleCompactionStart() {
	c.stopIdleCompactionNudgeTimer()
	c.idleNudge.eligibleForIdle, c.idleNudge.softAdvised = false, false
}

func (c *conv) onIdleCompactionEnd() {
	c.stopIdleCompactionNudgeTimer()
	// Completion alone cannot prove a useful reduction. Keep latched intact
	// until observed usage drops strictly below the idle threshold or a later
	// real external turn completes.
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
		if err := c.commitDurableRecord(func(rec *Record) {
			requeueDurableSteers(rec)
			finishActiveTurn(rec, c.r.opts.Now().UnixMilli())
			rec.TurnOpen, rec.DurableTurn = false, nil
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
	c.idleNudge.latched = false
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
	if !n.eligibleForIdle || n.latched || n.softAdvised || n.tokensThreshold <= 0 || n.delaySeconds <= 0 ||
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
			return c.proc.Send(prompt)
		}
		var err error
		committed, err = c.admitDurableTurn(prompt, c.rec.Queued, c.rec.TurnMark, c.r.opts.Now().UnixMilli(), false, false, false, false)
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
