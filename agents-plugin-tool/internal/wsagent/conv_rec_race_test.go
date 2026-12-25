package wsagent

import (
	"fmt"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsflowmode"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Race regressions for ticket 261225-bug-wsagent-conv-rec-unsynchronized-read-race.
// Runner.Send and DeliverCron stamp c.rec.Sends / c.rec.LastActiveAt from
// outside the conversation actor under c.mu, so every actor-side whole-record
// read must go through c.record(). Each test parks the actor at a start
// barrier, then overlaps a burst of actor-side Class C reads with a burst of
// outside-actor writes. A bare c.rec copy at any exercised site reports a
// DATA RACE under -race with high probability, not certainty: detection
// depends on scheduling (revert proof in commit 913bb7013e: 5/5 processes
// for compaction_events.go:302, first iteration for compaction.go:109 and
// compaction_events.go:234). Under the fixed code every run passes.

// convRecRaceWrites is the default outside-actor write burst size. The actor
// keeps repeating its step until the burst ends, so the two always overlap.
const convRecRaceWrites = 64

// convRecCompactEndWrites is larger: on the CompactEnd path the intent read
// sits right after appendRestoreInstructions' own c.mu snapshot, so a bare
// read there races only a Send that takes c.mu inside a narrow window.
const convRecCompactEndWrites = 256

// convRecRaceMinSteps keeps the actor stepping even if the burst ends first.
const convRecRaceMinSteps = 8

// runConvRecRace parks c's actor inside one c.do request, releases it and the
// writer goroutine through a shared start barrier, and repeats step on the
// actor until writer has run writes times. finish runs on the
// actor after the last step (copy assertions out there). It returns the
// number of actor steps taken.
func runConvRecRace(t *testing.T, c *conv, writes int, writer func(i int) error, step func(), finish func()) int {
	t.Helper()
	parked := make(chan struct{})
	start := make(chan struct{})
	writerDone := make(chan struct{})
	actorDone := make(chan struct{})
	var parkOnce, startOnce sync.Once
	release := func() { startOnce.Do(func() { close(start) }) }
	var stop atomic.Bool
	var writeErr error
	var steps int
	var ran bool

	go func() {
		defer close(writerDone)
		defer stop.Store(true)
		<-start
		for i := 0; i < writes; i++ {
			if err := writer(i); err != nil {
				writeErr = fmt.Errorf("write %d: %w", i, err)
				return
			}
		}
	}()
	go func() {
		defer close(actorDone)
		defer parkOnce.Do(func() { close(parked) })
		ran = c.do(func() {
			parkOnce.Do(func() { close(parked) })
			<-start
			for steps < convRecRaceMinSteps || !stop.Load() {
				step()
				steps++
			}
			finish()
		})
	}()
	// A failed wait below must still release and join both goroutines
	// before the runner's own cleanup closes the conversation.
	t.Cleanup(func() {
		release()
		<-writerDone
		<-actorDone
	})

	wstestutil.WaitSignal(t, "actor parked at the start barrier", parked)
	release()
	wstestutil.WaitSignal(t, "outside-actor write burst finished", writerDone)
	wstestutil.WaitSignal(t, "actor step burst finished", actorDone)
	if !ran {
		t.Fatal("conversation actor refused the race request")
	}
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	return steps
}

// stageConvRecWorkflowIntent stores an accepted (vanilla) apply intent on the
// record so workflowModeIntentOf evaluates to non-nil at every Class C site.
func stageConvRecWorkflowIntent(t *testing.T, c *conv) {
	t.Helper()
	var err error
	if !c.do(func() {
		err = c.update(func(rec *Record) {
			rec.PendingWorkflowMode = &workflowModeIntent{Target: wsflowmode.ModeVanilla, ForceRotate: true, TriggerPath: workflowModeApplyTriggerPath}
		})
	}) {
		t.Fatal("conversation actor refused the intent setup")
	}
	if err != nil {
		t.Fatal(err)
	}
}

// clearConvRecWorkflowIntent runs on the actor: it drops the staged intent
// and any request a step queued so the conversation settles quietly after
// the assertions were copied out.
func clearConvRecWorkflowIntent(c *conv) error {
	c.compactPending = nil
	c.compacting = false
	err := c.update(func(rec *Record) { rec.PendingWorkflowMode = nil })
	c.publishCompaction(false)
	return err
}

// The reported site: compactEvent(CompactEnd) on a durable lead with an
// accepted apply intent snapshots the record (compaction_events.go
// `rec := c.record(); workflowModeIntentOf(rec)`) and, on the same path,
// appendRestoreInstructions and recordDurableCutCheckpoint read the intent
// again, all while Runner.Send stamps Sends/LastActiveAt under c.mu.
func TestConvRecCompactEndWorkflowIntentRacesSend(t *testing.T) {
	runner, _, c, id, _, _ := durableWorkflowLead(t)
	stageConvRecWorkflowIntent(t, c)
	sendsBefore := c.record().Sends

	var queued, wrongTarget int
	var finishErr error
	steps := runConvRecRace(t, c, convRecCompactEndWrites,
		func(i int) error {
			_, err := runner.Send(id, fmt.Sprintf("race input %d", i))
			return err
		},
		func() {
			c.compactPending = nil
			c.compactRotated = false
			c.compacting = true
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
			if req := c.compactPending; req != nil && req.workflowDurableRestart {
				queued++
				if req.workflowModeTarget != wsflowmode.ModeVanilla {
					wrongTarget++
				}
			}
		},
		func() { finishErr = clearConvRecWorkflowIntent(c) },
	)
	if finishErr != nil {
		t.Fatal(finishErr)
	}
	if queued != steps || wrongTarget != 0 {
		t.Fatalf("CompactEnd queued %d durable restarts (%d with a wrong target) over %d steps, want one vanilla restart per step", queued, wrongTarget, steps)
	}
	rec := c.record()
	if got := rec.Sends - sendsBefore; got != convRecCompactEndWrites {
		t.Fatalf("Sends advanced by %d during the race, want %d accepted sends", got, convRecCompactEndWrites)
	}
	if rec.PendingCompaction == nil || rec.PendingCompaction.Stage != compactStageCompleted {
		t.Fatalf("durable cut checkpoint mirror = %+v, want completed", rec.PendingCompaction)
	}
}

// Sibling site compaction.go restorePendingCompaction: a queued durable
// mirror carrying an accepted intent restores a forced workflow rotation.
// Both outside-actor writers (Runner.Send and DeliverCron) stamp the record
// during the burst.
func TestConvRecRestorePendingCompactionRacesSendAndCron(t *testing.T) {
	runner, _, c, id, _, _ := durableWorkflowLead(t)
	stageConvRecWorkflowIntent(t, c)
	sendsBefore := c.record().Sends

	pc := &PendingCompaction{Stage: compactStageQueued, Origin: wslive.TriggerManual}
	var restored, wrong int
	var finishErr error
	runConvRecRace(t, c, convRecRaceWrites,
		func(i int) error {
			if i%2 == 0 {
				_, err := runner.Send(id, fmt.Sprintf("race input %d", i))
				return err
			}
			accepted, err := runner.DeliverCron(id, wsinbox.Cron{ID: fmt.Sprintf("cron-%d", i), Name: "race", At: "2026-12-25T00:00:00Z"}, fmt.Sprintf("race cron %d", i))
			if err == nil && !accepted {
				err = fmt.Errorf("cron delivery refused")
			}
			return err
		},
		func() {
			c.compactPending = nil
			c.restorePendingCompaction(pc)
			req := c.compactPending
			if req == nil {
				wrong++
				return
			}
			restored++
			if req.workflowModeTarget != wsflowmode.ModeVanilla || !req.forceRotate || !req.rotate || req.resume || req.triggerPath != workflowModeApplyTriggerPath {
				wrong++
			}
		},
		func() { finishErr = clearConvRecWorkflowIntent(c) },
	)
	if finishErr != nil {
		t.Fatal(finishErr)
	}
	if restored == 0 || wrong != 0 {
		t.Fatalf("restorePendingCompaction restored %d forced workflow rotations with %d wrong, want every step restored correctly", restored, wrong)
	}
	if got := c.record().Sends - sendsBefore; got != convRecRaceWrites {
		t.Fatalf("Sends advanced by %d during the race, want %d accepted sends and crons", got, convRecRaceWrites)
	}
}

// Sibling site compaction_events.go compactEvent(CompactFailed): a native
// (not daemon-dispatched) failure reads the intent without consuming it, so
// the queued apply survives every failure while Runner.Send stamps the record.
func TestConvRecCompactFailedKeepsQueuedIntentWhileSendRaces(t *testing.T) {
	runner, _, c, id, _, _ := durableWorkflowLead(t)
	stageConvRecWorkflowIntent(t, c)
	sendsBefore := c.record().Sends

	var stillCompacting int
	var intentLost bool
	var finishErr error
	steps := runConvRecRace(t, c, convRecRaceWrites,
		func(i int) error {
			_, err := runner.Send(id, fmt.Sprintf("race input %d", i))
			return err
		},
		func() {
			c.turnDaemonInternal = false
			c.compacting = true
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			if c.compacting {
				stillCompacting++
			}
		},
		func() {
			intentLost = workflowModeIntentOf(c.record()) == nil
			finishErr = clearConvRecWorkflowIntent(c)
		},
	)
	if finishErr != nil {
		t.Fatal(finishErr)
	}
	if stillCompacting != 0 {
		t.Fatalf("%d of %d CompactFailed steps left the conversation compacting", stillCompacting, steps)
	}
	if intentLost {
		t.Fatal("a native CompactFailed consumed the queued workflow apply intent")
	}
	if got := c.record().Sends - sendsBefore; got != convRecRaceWrites {
		t.Fatalf("Sends advanced by %d during the race, want %d accepted sends", got, convRecRaceWrites)
	}
}
