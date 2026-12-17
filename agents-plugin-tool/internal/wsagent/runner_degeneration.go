package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
)

// degenerationAbortGrace is the independent L1 deadline started before the
// asynchronous abort write. Tests replace the variables below with a fake
// clock/timer.
var degenerationAbortGrace = 3 * time.Second
var newDegenerationTimer = func(d time.Duration) *time.Timer { return time.NewTimer(d) }

type degenerationPhase uint8

const (
	degenerationPhaseIdle degenerationPhase = iota
	degenerationPhaseL1
	degenerationPhaseL2
	degenerationPhaseRetry
)

const (
	degenerationResultL1 uint8 = iota + 1
	degenerationResultL2
	degenerationResultRetry
)

type degenerationResult struct {
	gen  uint64
	kind uint8
	err  error
}

type piMapperSeed struct {
	turnSeq   int
	msgSeq    int
	persisted map[string]bool
}

func capturePiMapperSeed(p *pirpcProcess) *piMapperSeed {
	if p == nil || p.m == nil {
		return nil
	}
	p.m.mu.Lock()
	defer p.m.mu.Unlock()
	seed := &piMapperSeed{turnSeq: p.m.turnSeq, msgSeq: p.m.msgSeq}
	if len(p.m.persisted) > 0 {
		seed.persisted = make(map[string]bool, len(p.m.persisted))
		for k, v := range p.m.persisted {
			seed.persisted[k] = v
		}
	}
	return seed
}

func (s *piMapperSeed) apply(m *pirpcMapper) {
	if s == nil || m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(s.persisted) > 0 {
		if m.persisted == nil {
			m.persisted = make(map[string]bool, len(s.persisted))
		}
		for k, v := range s.persisted {
			m.persisted[k] = v
		}
	}
	if m.turnSeq < s.turnSeq {
		m.turnSeq = s.turnSeq
	}
	if m.msgSeq < s.msgSeq {
		m.msgSeq = s.msgSeq
	}
}

type convDegeneration struct {
	gen               uint64
	phase             degenerationPhase
	trip              *degenerationTrip
	trips             int
	retryUsed         bool
	retrying          bool
	abortAck          bool
	settled           bool
	cancelled         bool
	toolLatched       bool
	dedicated         bool
	shard             bool
	l2Started         bool
	disposalConfirmed bool
	fence             bool
	stopErr           error
	procGone          bool
	originalText      string
	checkpoint        json.RawMessage
	checkpointOK      bool
	holderID          string
	shardKey          *wsholder.ShardKey
	shardHost         HolderHost
	oldProc           Process
	mapperSeed        *piMapperSeed
	timer             *time.Timer
	resultC           chan degenerationResult
	completed         bool
}

type shardSessionStopper interface {
	StopShardSession(id string) error
}

func (d *convDegeneration) aborting() bool {
	return d != nil && !d.completed && (d.phase == degenerationPhaseL1 || d.phase == degenerationPhaseL2)
}

func (d *convDegeneration) stopTimer() {
	if d != nil && d.timer != nil {
		d.timer.Stop()
		d.timer = nil
	}
}

func (c *conv) degenerationActive() *convDegeneration {
	if c.degeneration == nil || c.degeneration.completed {
		return nil
	}
	return c.degeneration
}

func (c *conv) degenerationTeardownActive() bool {
	d := c.degenerationActive()
	return d != nil && d.aborting()
}

func (c *conv) degenerationToolLatchedNow() bool {
	if c.proc == nil {
		return false
	}
	if pi, ok := c.proc.(*pirpcProcess); ok {
		return pi.m.degenerationToolStarted()
	}
	return false
}

func (c *conv) resetDegenerationForNewTurn() {
	if c.degeneration != nil && !c.degeneration.retrying {
		c.degeneration.stopTimer()
		c.degeneration = nil
		c.degenerationMailDiagnostic = ""
	}
}

func (c *conv) degenerationTimerChan() <-chan time.Time {
	d := c.degenerationActive()
	if d == nil || d.timer == nil {
		return nil
	}
	return d.timer.C
}

func (c *conv) degenerationResultChan() <-chan degenerationResult {
	d := c.degenerationActive()
	if d == nil || d.resultC == nil {
		return nil
	}
	return d.resultC
}

func (c *conv) sendDegenerationResult(ch chan degenerationResult, res degenerationResult) {
	if ch == nil {
		return
	}
	select {
	case ch <- res:
	case <-c.done:
	}
}

// handleDegenerationTrip latches the first trip of a logical attempt, clears
// failed-attempt reply output, captures the verified checkpoint state, and
// starts the independent L1 deadline before dispatching the async abort write.
func (c *conv) handleDegenerationTrip(trip *degenerationTrip) {
	if trip == nil || c.closed || c.quitting {
		return
	}
	d := c.degenerationActive()
	if d == nil {
		c.degenerationSeq++
		d = &convDegeneration{
			gen:     c.degenerationSeq,
			resultC: make(chan degenerationResult, 8),
		}
		c.degeneration = d
	}
	if d.phase == degenerationPhaseRetry || d.retrying {
		d.retrying = false
	}
	d.trips++
	d.trip = trip
	d.settled = false
	d.abortAck = false
	d.l2Started = false
	d.disposalConfirmed = false
	d.procGone = false
	d.toolLatched = d.toolLatched || c.degenerationToolLatchedNow()
	if pi, ok := c.proc.(*pirpcProcess); ok && pi != nil {
		if snap := pi.promptSnapshot(); snap.text != "" {
			d.originalText = snap.text
			d.checkpoint = clonePiCheckpoint(snap.checkpoint)
			d.checkpointOK = snap.valid
		}
	}
	// Failed-attempt output never becomes c.reply or a retry success message.
	c.reply = ""
	d.stopTimer()
	d.gen++
	d.phase = degenerationPhaseL1
	gen := d.gen
	pi, ok := c.proc.(*pirpcProcess)
	if !ok || pi == nil || pi.streamProcess == nil {
		c.settleDegeneration(d)
		return
	}
	// Start the independent timer before the asynchronous abort write.
	d.timer = newDegenerationTimer(degenerationAbortGrace)
	resultC := d.resultC
	go func() {
		err := pi.DegenerationAbort()
		c.sendDegenerationResult(resultC, degenerationResult{gen: gen, kind: degenerationResultL1, err: err})
	}()
}

func (c *conv) degenerationTimerFired() {
	d := c.degenerationActive()
	if d == nil || d.phase != degenerationPhaseL1 {
		return
	}
	d.timer = nil
	c.startDegenerationL2(d)
}

func (c *conv) degenerationResult(res degenerationResult) {
	d := c.degenerationActive()
	if d == nil || res.gen != d.gen {
		return // stale callback from a replaced attempt
	}
	switch res.kind {
	case degenerationResultL1:
		if res.err != nil {
			d.abortAck = false
			c.startDegenerationL2(d)
			return
		}
		d.abortAck = true
		c.maybeCompleteDegeneration()
	case degenerationResultL2:
		d.l2Started = false
		if res.err != nil {
			d.disposalConfirmed = false
			d.fence = true
			d.stopErr = res.err
			c.recordDegenerationStopError(d, res.err)
			c.degenerationDetachUnconfirmed(d)
			c.settleDegeneration(d)
			return
		}
		d.disposalConfirmed = true
		d.fence = false
		c.degenerationRecordDisposal(d)
		c.maybeCompleteDegeneration()
	case degenerationResultRetry:
		d.retrying = false
		if res.err != nil {
			d.phase = degenerationPhaseIdle
			c.settleDegeneration(d)
			return
		}
		d.phase = degenerationPhaseIdle
		d.trip = nil
		d.settled = false
		d.abortAck = false
		d.disposalConfirmed = false
		d.l2Started = false
		d.toolLatched = false
		c.startModelWait(c.r.opts.Now())
	}
}

func (c *conv) recordDegenerationStopError(d *convDegeneration, err error) {
	if d == nil {
		return
	}
	if pi, ok := d.oldProc.(*pirpcProcess); ok && pi != nil && pi.streamProcess != nil && pi.holder != nil {
		pi.holder.recordStopError(err)
		return
	}
	if pi, ok := c.proc.(*pirpcProcess); ok && pi != nil && pi.streamProcess != nil && pi.holder != nil {
		pi.holder.recordStopError(err)
	}
}

func (c *conv) startDegenerationL2(d *convDegeneration) {
	if d == nil || d.completed || d.phase == degenerationPhaseL2 {
		return
	}
	d.stopTimer()
	d.phase = degenerationPhaseL2
	d.l2Started = true
	d.gen++
	gen := d.gen
	proc := c.proc
	if proc == nil {
		d.procGone = true
		d.disposalConfirmed = true
		d.fence = true
		d.stopErr = errors.New("degeneration teardown: process unavailable")
		c.settleDegeneration(d)
		return
	}
	d.oldProc = proc
	pi, _ := proc.(*pirpcProcess)
	if pi != nil {
		d.mapperSeed = capturePiMapperSeed(pi)
		if pi.m.degenerationToolStarted() {
			d.toolLatched = true
		}
	}
	if pi != nil && pi.streamProcess != nil {
		if id, host, key, ok := pi.shardSessionInfo(); ok {
			d.shard = true
			d.holderID = id
			d.shardKey = key
			d.shardHost = host
			stopper, has := host.(shardSessionStopper)
			if !has {
				d.fence = true
				d.stopErr = errors.New("shard session disposal unavailable")
				c.recordDegenerationStopError(d, d.stopErr)
				c.degenerationDetachUnconfirmed(d)
				c.settleDegeneration(d)
				return
			}
			resultC := d.resultC
			keyCopy := *key
			go func() {
				err := stopper.StopShardSession(id)
				if errors.Is(err, wsholder.ErrShardCloseExpired) {
					if sh, ok := host.(wsholder.ShardHost); ok {
						sh.DrainShards(BackendPiRPC, keyCopy.Slot, 0)
					}
				}
				c.sendDegenerationResult(resultC, degenerationResult{gen: gen, kind: degenerationResultL2, err: err})
			}()
			return
		}
	}
	// Dedicated 1:1 non-sharded process: per-process stop is the safe L2.
	d.dedicated = true
	resultC := d.resultC
	sp := pi.streamProcess
	go func() {
		err := sp.stopDedicatedForDegeneration()
		c.sendDegenerationResult(resultC, degenerationResult{gen: gen, kind: degenerationResultL2, err: err})
	}()
}

// degenerationRecordDisposal completes local teardown after positive disposal
// evidence (or a dedicated process exit). It clears the old binding and
// preserves the mapper's reply-source watermarks for the fresh process.
func (c *conv) degenerationRecordDisposal(d *convDegeneration) {
	if d == nil {
		return
	}
	proc := d.oldProc
	if proc != nil {
		if pi, ok := proc.(*pirpcProcess); ok && pi != nil {
			if pi.m.degenerationToolStarted() {
				d.toolLatched = true
			}
			if d.mapperSeed == nil {
				d.mapperSeed = capturePiMapperSeed(pi)
			}
		}
	}
	if proc != nil {
		if pi, ok := proc.(*pirpcProcess); ok && pi != nil && pi.streamProcess != nil && d.shard {
			pi.closeAfterShardDisposal()
		}
	}
	if c.proc == proc && proc != nil {
		c.events = nil
		c.setStatus(func() { c.proc = nil })
	}
	if proc != nil {
		if pi, ok := proc.(*pirpcProcess); ok && pi != nil && pi.holder != nil {
			pi.holder.recordStopError(nil)
		}
		c.releaseHolder(proc)
	}
	d.procGone = true
}

// degenerationDetachUnconfirmed removes the local transport reference without
// releasing or clearing the holder record, retaining the stop error fence.
func (c *conv) degenerationDetachUnconfirmed(d *convDegeneration) {
	if d == nil {
		return
	}
	if d.oldProc == nil {
		d.oldProc = c.proc
	}
	if c.proc != nil && (d.oldProc == nil || c.proc == d.oldProc) {
		c.events = nil
		c.setStatus(func() { c.proc = nil })
	}
	d.procGone = true
}

func (c *conv) maybeCompleteDegeneration() {
	d := c.degenerationActive()
	if d == nil || d.completed {
		return
	}
	switch d.phase {
	case degenerationPhaseL1:
		if !d.abortAck || !d.settled {
			return
		}
	case degenerationPhaseL2:
		if !d.disposalConfirmed {
			return
		}
	case degenerationPhaseIdle, degenerationPhaseRetry:
		return
	}
	if c.degenerationCanRetry(d) {
		c.startDegenerationRetry(d)
		return
	}
	c.settleDegeneration(d)
}

func (c *conv) degenerationPermissionLevel() (PermissionLevel, bool) {
	if c.workerPermissionLevel != "" {
		return c.workerPermissionLevel, true
	}
	if c.rec.Lead {
		level, _, err := c.r.leadPermission(c.record(), c.dir)
		if err != nil {
			return "", false
		}
		return level, true
	}
	return "", false
}

func (c *conv) degenerationCanRetry(d *convDegeneration) bool {
	if d == nil || d.completed || d.retryUsed || d.trips != 1 || d.trip == nil {
		return false
	}
	if c.rec.Backend != BackendPiRPC || c.closed || c.quitting || d.cancelled || c.interruptAsked {
		return false
	}
	if d.toolLatched || c.degenerationToolLatchedNow() {
		return false
	}
	if len(c.steered) != 0 || len(c.pendingSteerClaims) != 0 || len(c.pendingSteerLive) != 0 {
		return false
	}
	if c.compacting || c.compactCommand || c.compactPending != nil || c.openCutCommand() ||
		c.compactCut.issued != nil || c.compactCut.recovered != nil {
		return false
	}
	level, ok := c.degenerationPermissionLevel()
	if !ok || (level != PermissionReadOnly && level != PermissionWorkdirWrite) {
		return false
	}
	if d.originalText == "" || !d.checkpointOK || !validPiCheckpoint(d.checkpoint) {
		return false
	}
	if d.phase == degenerationPhaseL2 && !d.disposalConfirmed {
		return false
	}
	return true
}

func (c *conv) startDegenerationRetry(d *convDegeneration) {
	if d == nil || d.completed || d.retrying {
		return
	}
	d.retryUsed = true
	d.retrying = true
	d.phase = degenerationPhaseRetry
	d.stopTimer()
	d.gen++
	gen := d.gen
	original := d.originalText
	checkpoint := clonePiCheckpoint(d.checkpoint)
	resultC := d.resultC
	if d.shard || d.dedicated {
		// L2: obtain a fresh process through normal admission after disposal
		// evidence, then restore and resend once.
		if c.proc != nil {
			c.degenerationDetachUnconfirmed(d)
		}
		if err := c.startProcess(); err != nil {
			d.retrying = false
			d.phase = degenerationPhaseIdle
			c.settleDegeneration(d)
			return
		}
		pi, ok := c.proc.(*pirpcProcess)
		if !ok || pi == nil {
			d.retrying = false
			d.phase = degenerationPhaseIdle
			c.settleDegeneration(d)
			return
		}
		if d.mapperSeed != nil {
			d.mapperSeed.apply(pi.m)
		}
		go func() {
			err := pi.RestoreAndSendDegeneration(original, checkpoint)
			c.sendDegenerationResult(resultC, degenerationResult{gen: gen, kind: degenerationResultRetry, err: err})
		}()
		return
	}
	pi, ok := c.proc.(*pirpcProcess)
	if !ok || pi == nil {
		d.retrying = false
		d.phase = degenerationPhaseIdle
		c.settleDegeneration(d)
		return
	}
	go func() {
		err := pi.RestoreAndSendDegeneration(original, checkpoint)
		c.sendDegenerationResult(resultC, degenerationResult{gen: gen, kind: degenerationResultRetry, err: err})
	}()
}

func (c *conv) settleDegeneration(d *convDegeneration) {
	if d == nil || d.completed {
		return
	}
	d.completed = true
	d.stopTimer()
	d.retrying = false
	if d.fence {
		c.degenerationFenced = true
	}
	c.degenerationMailDiagnostic = piDegenerationDiagnostic(d.trip)
	wasTurn := c.turn
	c.degenerationSettling = true
	c.reply = ""
	if wasTurn {
		c.endTurn(degenerationAbortedError, false)
	} else {
		c.settleOrRetry(TurnFailed, degenerationAbortedError, c.turnMark)
	}
	c.degenerationSettling = false
	c.degeneration = nil
	if d.procGone && c.proc == nil {
		c.processEnded()
	}
}

// degenerationConsumeTurnEnd intercepts a tripped TurnEnd before native
// compaction attribution or generic error handling.
func (c *conv) degenerationConsumeTurnEnd(ev Event) bool {
	d := c.degenerationActive()
	if d == nil || d.trip == nil || d.completed {
		return false
	}
	d.settled = true
	if ev.TurnError != degenerationAbortedError {
		// A tripped run is always degeneration_aborted, never a normal abort or
		// generic provider error.
	}
	if pi, ok := c.proc.(*pirpcProcess); ok && pi != nil && pi.m.degenerationToolStarted() {
		d.toolLatched = true
	}
	c.maybeCompleteDegeneration()
	return true
}

// degenerationProcessExit handles EOF/exit races during teardown without
// letting processEnded settle the turn as a generic backend exit.
func (c *conv) degenerationProcessExit() bool {
	d := c.degenerationActive()
	if d == nil || d.completed {
		return false
	}
	proc := c.proc
	if pi, ok := proc.(*pirpcProcess); ok && pi != nil && pi.m.degenerationToolStarted() {
		d.toolLatched = true
	}
	if d.phase == degenerationPhaseRetry {
		d.procGone = true
		d.retrying = false
		d.phase = degenerationPhaseIdle
		c.events = nil
		c.setStatus(func() { c.proc = nil })
		c.settleDegeneration(d)
		return true
	}
	if d.phase == degenerationPhaseIdle {
		return false
	}
	if d.phase == degenerationPhaseL1 {
		d.stopTimer()
		sharded := false
		if pi, ok := proc.(*pirpcProcess); ok && pi != nil && pi.streamProcess != nil {
			_, _, _, sharded = pi.shardSessionInfo()
		}
		if sharded {
			// EOF is not disposal proof for a shared shard vchild; escalate to
			// the exact StopShardSession path and let its result decide.
			c.startDegenerationL2(d)
			c.events = nil
			c.setStatus(func() { c.proc = nil })
			d.procGone = true
			return true
		}
		c.events = nil
		c.setStatus(func() { c.proc = nil })
		d.procGone = true
		// A dedicated process that exited has confirmed per-process disposal;
		// enter L2 completion without relying on L1 agent_settled.
		d.phase = degenerationPhaseL2
		d.dedicated = true
		d.disposalConfirmed = true
		d.oldProc = proc
		c.degenerationRecordDisposal(d)
		c.maybeCompleteDegeneration()
		return true
	}
	c.events = nil
	c.setStatus(func() { c.proc = nil })
	d.procGone = true
	if d.phase == degenerationPhaseL2 {
		if d.dedicated {
			d.disposalConfirmed = true
			c.degenerationRecordDisposal(d)
			c.maybeCompleteDegeneration()
		}
		// Sharded: keep waiting for the exact StopShardSession result; EOF is
		// not disposal evidence.
		return true
	}
	return true
}

func (c *conv) degenerationSettleFromProcessEnded() {
	d := c.degenerationActive()
	if d == nil || d.completed {
		return
	}
	d.completed = true
	d.stopTimer()
	d.cancelled = true
	d.procGone = true
	if d.fence {
		c.degenerationFenced = true
	}
	c.degenerationMailDiagnostic = piDegenerationDiagnostic(d.trip)
	c.degeneration = nil
}

func (c *conv) degenerationDiagnosticText() string {
	if c.degeneration == nil || c.degeneration.trip == nil {
		return ""
	}
	return fmt.Sprintf("%s", piDegenerationDiagnostic(c.degeneration.trip))
}
