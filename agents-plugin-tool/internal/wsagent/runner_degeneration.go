package wsagent

import (
	"context"
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

var degenerationAbortGrace = 3 * time.Second

// A fake channel and no-op stop function can exercise expiry without a real
// timer. The deadline starts before even the abort write is dispatched.
var newDegenerationTimer = func(d time.Duration) (<-chan time.Time, func()) {
	t := time.NewTimer(d)
	return t.C, func() { t.Stop() }
}

type degenerationPhase uint8

const (
	degenerationPhaseIdle degenerationPhase = iota // retry running, budget retained
	degenerationPhaseL1
	degenerationPhaseL2
	degenerationPhaseRestore
	degenerationPhaseSend
)

const (
	degenerationResultL1 uint8 = iota + 1
	degenerationResultL2
	degenerationResultRestore
	degenerationResultSend
)

type degenerationResult struct {
	gen  uint64
	kind uint8
	err  error
}

// Only counters cross a replacement; copying the accumulated persisted reply
// set would make retry memory grow with conversation history.
type piMapperSeed struct {
	turnSeq, msgSeq int
	batchSeq        int64
	epoch           string
}

func capturePiMapperSeed(p *pirpcProcess) piMapperSeed {
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	return piMapperSeed{p.m.turnSeq, p.m.msgSeq, p.m.batches.seq, p.m.batches.epoch}
}

func (s piMapperSeed) apply(m *pirpcMapper) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.turnSeq = max(m.turnSeq, s.turnSeq)
	m.msgSeq = max(m.msgSeq, s.msgSeq)
	m.batches.seq = max(m.batches.seq, s.batchSeq)
	m.batches.epoch = s.epoch
}

type convDegeneration struct {
	backend                           string
	gen                               uint64
	phase                             degenerationPhase
	trip                              *degenerationTrip
	retryUsed, cancelled, toolLatched bool
	abortAck, settled                 bool
	proc                              *pirpcProcess
	capture                           piPromptCapture
	revision                          uint64
	seed                              piMapperSeed
	timerC                            <-chan time.Time
	timerStop                         func()
	cancel                            context.CancelFunc
	resultC                           chan degenerationResult
}

type shardSessionStopper interface {
	StopShardSession(id string) error
}

func (d *convDegeneration) aborting() bool {
	return d != nil && (d.phase == degenerationPhaseL1 || d.phase == degenerationPhaseL2)
}

func (d *convDegeneration) stopTimer() {
	if d.timerStop != nil {
		d.timerStop()
	}
	d.timerC, d.timerStop = nil, nil
}

// Recovery owns the process's writes until restoration and prompt admission
// finish. Ordinary turn events remain consumable while the send awaits its ack.
func (c *conv) degenerationTeardownActive() bool {
	return c.degeneration != nil && c.degeneration.phase != degenerationPhaseIdle
}

func (c *conv) degenerationToolLatchedNow() bool {
	pi, ok := c.proc.(*pirpcProcess)
	return ok && pi.m.degenerationToolStarted()
}

func (c *conv) resetDegenerationForNewTurn() {
	if d := c.degeneration; d != nil {
		d.stopTimer()
		if d.cancel != nil {
			d.cancel()
		}
		if d.proc != nil {
			d.proc.degenerationHold.Store(false)
		}
		c.degeneration = nil
	}
	if c.pendingSettlement == nil {
		c.degenerationMailDiagnostic = ""
	}
}

func (c *conv) degenerationTimerChan() <-chan time.Time {
	if d := c.degeneration; d != nil {
		return d.timerC
	}
	return nil
}

func (c *conv) degenerationResultChan() <-chan degenerationResult {
	if d := c.degeneration; d != nil {
		return d.resultC
	}
	return nil
}

// At most one result of each kind is outstanding per attempt. Buffered results
// also let retired callbacks finish after this logical turn lost its consumer.
func (c *conv) degenerationAsync(d *convDegeneration, kind uint8, fn func() error) {
	ch, gen := d.resultC, d.gen
	go func() { ch <- degenerationResult{gen: gen, kind: kind, err: fn()} }()
}

func (c *conv) handleDegenerationTrip(trip *degenerationTrip) {
	if trip == nil || c.closedMirror.Load() || c.quitting {
		return
	}
	pi, ok := c.proc.(*pirpcProcess)
	if !ok {
		return
	}
	d := c.degeneration
	if d == nil {
		d = &convDegeneration{backend: c.rec.Backend, resultC: make(chan degenerationResult, 8)}
		c.degeneration = d
	} else if d.aborting() {
		return
	}
	if d.cancel != nil {
		d.cancel()
	}
	d.gen++
	d.phase, d.trip, d.proc = degenerationPhaseL1, trip, pi
	d.abortAck, d.settled = false, false
	d.toolLatched = d.toolLatched || pi.m.degenerationToolStarted()
	if !d.retryUsed {
		d.capture = pi.promptSnapshot()
	}
	pi.degenerationHold.Store(true)
	c.reply = ""
	c.disarmModelWait()
	c.stopCompactWatchdog()
	c.compactMilestoneDeferred = false
	d.stopTimer()
	d.timerC, d.timerStop = newDegenerationTimer(degenerationAbortGrace)
	c.degenerationAsync(d, degenerationResultL1, pi.Interrupt)
}

func (c *conv) degenerationTimerFired() {
	if d := c.degeneration; d != nil && d.phase == degenerationPhaseL1 {
		c.startDegenerationL2(d)
	}
}

func (c *conv) degenerationResult(res degenerationResult) {
	d := c.degeneration
	if d == nil || res.gen != d.gen {
		return
	}
	switch res.kind {
	case degenerationResultL1:
		if d.phase != degenerationPhaseL1 {
			return
		}
		if res.err != nil {
			c.startDegenerationL2(d)
			return
		}
		d.abortAck = true
		c.maybeCompleteDegeneration()
	case degenerationResultL2:
		if d.phase != degenerationPhaseL2 {
			return
		}
		c.retireDegenerationProcess(d, res.err)
		if res.err != nil {
			c.settleDegeneration(d)
			return
		}
		c.maybeCompleteDegeneration()
	case degenerationResultRestore:
		if d.phase != degenerationPhaseRestore {
			return
		}
		// An interrupt/inbox wake can be queued alongside this result. Drain
		// it before authorizing replay, using the normal cancellation flow.
		if c.silent == nil {
			c.checkInterrupt()
			c.refreshHeld()
		}
		if res.err != nil || !c.degenerationRetryAllowed(d) || c.proc != d.proc ||
			d.proc.promptSnapshot().revision != d.revision || d.proc.m.running() ||
			capturePiMapperSeed(d.proc).turnSeq != d.seed.turnSeq {
			c.settleDegeneration(d)
			return
		}
		d.phase = degenerationPhaseSend
		d.cancel()
		ctx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		pi, text := d.proc, d.capture.text
		var owns func() bool
		if s := c.silent; s != nil {
			key := c.rec.WSKey
			owns = func() bool {
				return !pi.m.degenerationToolStarted() && c.r.routerExploreOwns(c.id, key, s.leadID)
			}
		}
		c.degenerationAsync(d, degenerationResultSend, func() (err error) {
			if checkout := c.admitInput(func() {
				if owns != nil {
					err = pi.sendDegenerationPrompt(ctx, text, owns)
				} else {
					err = pi.sendPrompt(ctx, text, true)
				}
			}); checkout != "" {
				return &inputReleasedError{checkout: checkout}
			}
			return err
		})
	case degenerationResultSend:
		if d.phase != degenerationPhaseSend {
			return
		}
		if res.err != nil {
			c.startDegenerationL2(d)
			return
		}
		d.phase = degenerationPhaseIdle
		d.proc.degenerationHold.Store(false)
		// A fast retry can have already completed, cleared d, and admitted
		// successor input before this response. The identity/phase gate above
		// prevents a late ack from arming a completed turn's watchdog.
		if c.silent == nil && c.turn && !d.cancelled && !c.interruptAsked {
			c.startModelWait(c.r.opts.Now())
		}
		c.signalInbox()
	}
}

func (c *conv) startDegenerationL2(d *convDegeneration) {
	if d.phase == degenerationPhaseL2 {
		return
	}
	d.stopTimer()
	if d.cancel != nil {
		d.cancel()
	}
	d.phase = degenerationPhaseL2
	d.gen++
	pi := d.proc
	if id, host, key, sharded := pi.shardSessionInfo(); sharded {
		stopper, ok := host.(shardSessionStopper)
		if !ok {
			c.retireDegenerationProcess(d, errors.New("shard session disposal unavailable"))
			c.settleDegeneration(d)
			return
		}
		harness, slot := key.Harness, key.Slot
		c.degenerationAsync(d, degenerationResultL2, func() error {
			err := stopper.StopShardSession(id)
			if errors.Is(err, wsholder.ErrShardCloseExpired) {
				if sh, ok := host.(wsholder.ShardHost); ok {
					sh.DrainShards(harness, slot, 0)
				}
			}
			return err
		})
		return
	}
	c.degenerationAsync(d, degenerationResultL2, pi.stopDedicatedForDegeneration)
}

func (c *conv) retireDegenerationProcess(d *convDegeneration, err error) {
	pi := d.proc
	d.toolLatched = d.toolLatched || pi.m.degenerationToolStarted()
	if pi.holder != nil {
		pi.holder.recordStopError(err)
	}
	pi.retireDegenerationTransport()
	d.toolLatched = d.toolLatched || pi.m.degenerationToolStarted()
	d.seed = capturePiMapperSeed(pi)
	// Retire the old event epoch completely, including its final LineEnd,
	// before a replacement installs a holder with sequences starting at zero.
	for ev := range pi.Events() {
		if ev.LineEnd && c.silent == nil {
			c.lineEnd(ev.Seq)
		}
		if ev.toolStarted {
			d.toolLatched = true
		}
		if len(ev.TokenUsages) > 0 && !ev.Replay {
			c.emitTokenUsages(ev.Seq, ev.TokenUsages)
		}
	}
	if c.proc == pi {
		c.events = nil
		c.setStatus(func() { c.proc = nil })
		c.lineOpen, c.eventSeq = 0, 0
	}
	if err != nil {
		c.degenerationFenced = true
		return
	}
	c.releaseHolder(pi)
	c.seq = 0
}

func (c *conv) maybeCompleteDegeneration() {
	d := c.degeneration
	if d == nil {
		return
	}
	if d.phase == degenerationPhaseL1 && (!d.abortAck || !d.settled) {
		return
	}
	if d.phase != degenerationPhaseL1 && d.phase != degenerationPhaseL2 {
		return
	}
	// Private routers use --no-session. Disposal loses their in-memory
	// checkpoint, so L2 must never admit a replacement or fresh conversation.
	if c.silent != nil && d.phase == degenerationPhaseL2 {
		c.settleDegeneration(d)
		return
	}
	if d.retryUsed || !c.degenerationRetryAllowed(d) {
		c.settleDegeneration(d)
		return
	}
	d.stopTimer()
	d.retryUsed = true
	if d.phase == degenerationPhaseL2 {
		// Resume the verified original SDK file, never a new session or the
		// missing-session recovery path. Restore additionally verifies its ID.
		if d.proc.sessionFile == "" {
			c.settleDegeneration(d)
			return
		}
		if err := c.update(func(rec *Record) { rec.SessionFile = d.proc.sessionFile }); err != nil {
			c.settleDegeneration(d)
			return
		}
		if err := c.startProcessOnce(); err != nil {
			c.settleDegeneration(d)
			return
		}
		pi, ok := c.proc.(*pirpcProcess)
		if !ok {
			c.settleDegeneration(d)
			return
		}
		expectedFile := d.proc.sessionFile
		d.proc = pi
		pi.degenerationHold.Store(true)
		if pi.sessionFile != expectedFile {
			d.phase = degenerationPhaseRestore
			c.startDegenerationL2(d)
			return
		}
		d.seed.apply(pi.m)
	}
	d.phase = degenerationPhaseRestore
	d.gen++
	d.revision = d.proc.promptSnapshot().revision
	d.seed = capturePiMapperSeed(d.proc)
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	pi, checkpoint := d.proc, clonePiCheckpoint(d.capture.checkpoint)
	c.degenerationAsync(d, degenerationResultRestore, func() error { return pi.restoreDegeneration(ctx, checkpoint) })
}

func (c *conv) degenerationRetryAllowed(d *convDegeneration) bool {
	if c.rec.Backend != d.backend || c.closedMirror.Load() || c.hiddenMirror.Load() || c.quitting || c.replaying ||
		c.r.stopping.Load() || c.isForeign() || c.migrationHold.Load() || d.cancelled || c.interruptAsked ||
		!c.turn || c.pendingSettlement != nil || c.boardRoute.Load() != nil || c.released() != "" ||
		c.degenerationFenced || d.toolLatched || c.degenerationToolLatchedNow() {
		return false
	}
	if !d.capture.valid || d.capture.text == "" || !validPiCheckpoint(d.capture.checkpoint) {
		return false
	}
	if !d.retryUsed && d.proc.promptSnapshot().revision != d.capture.revision {
		return false
	}
	if s := c.silent; s != nil {
		return c.proc == d.proc && c.r.routerExploreOwns(c.id, c.rec.WSKey, s.leadID)
	}
	if len(c.steered) != 0 || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0 || c.hasGenuineSteerOrMail() {
		return false
	}
	if c.compacting || c.compactCommand || c.compactPending != nil || c.openCutCommand() ||
		c.compactResume || c.compactCutResume || c.compactCut.issued != nil || c.compactCut.recovered != nil {
		return false
	}
	var level PermissionLevel
	var err error
	rec := c.record()
	if rec.Lead {
		level, _, err = c.r.leadPermission(rec, c.dir)
	} else {
		rp, resolveErr := c.r.resolve(rec.Profile, rec.Root)
		if resolveErr != nil || rp.Definition.Backend != rec.Backend {
			return false
		}
		level, _, err = c.r.childAdmission(rec, rp.Definition)
		if level != c.workerPermissionLevel {
			return false
		}
	}
	if err != nil {
		return false
	}
	if level != PermissionReadOnly && level != PermissionWorkdirWrite {
		return false
	}
	return c.r.admitWorkerRecord(c.record()) == nil
}

func (c *conv) settleDegeneration(d *convDegeneration) {
	if c.degeneration != d {
		return
	}
	diagnostic := piDegenerationDiagnostic(d.trip)
	if c.silent != nil {
		c.reply = ""
		c.settleRouterTurn(TurnResult{ID: c.id, Status: TurnFailed, Error: degenerationAbortedError, diagnostic: diagnostic, mark: c.turnMark})
		return
	}
	c.resetDegenerationForNewTurn()
	c.degenerationMailDiagnostic = diagnostic
	c.reply = ""
	c.disarmModelWait()
	// Use the normal failed-turn reconcile path after dropping this task's
	// continuation. A stale cut must never acknowledge degeneration or replay
	// the task after its failure has been delivered.
	c.dropTaskContinuation()
	c.compactCut = compactTurnCut{}
	c.compactCutResume, c.compactCutRetried = false, false
	c.compactHardInterrupt, c.compactHardAbort, c.compactHardForce = false, false, false
	if c.turn {
		c.endTurn(degenerationAbortedError, false)
	} else {
		c.settleOrRetry(TurnFailed, degenerationAbortedError, c.turnMark)
	}
	if c.proc == nil {
		c.processEnded()
	}
}

func (c *conv) degenerationConsumeTurnEnd(ev Event) bool {
	d := c.degeneration
	if d == nil || !d.aborting() {
		return false
	}
	d.settled = true
	d.toolLatched = d.toolLatched || c.degenerationToolLatchedNow()
	if d.phase == degenerationPhaseL1 {
		c.maybeCompleteDegeneration()
	}
	return true
}

// EOF is a transport observation, never disposal proof. Even a dedicated
// process uses its stop/Wait path; a shared vchild always uses StopShardSession.
func (c *conv) degenerationProcessExit() bool {
	d := c.degeneration
	if d == nil || d.phase == degenerationPhaseIdle {
		return false
	}
	c.events = nil
	c.startDegenerationL2(d)
	return true
}
