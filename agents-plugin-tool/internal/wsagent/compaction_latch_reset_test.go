package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// latchAboveHard puts an idle conversation at fresh usage above hard with the
// hard-cap latches that survived fe146aa04a (issued/steered/handled) set.
func latchAboveHard(c *conv) {
	c.compactHard = wsconfig.Threshold{Tokens: 200_000}
	c.compactTokens, c.compactWindow, c.compactUsageFresh = 300_000, 320_000, true
	c.compactHardHandled, c.compactHardIssued, c.compactHardSteered = true, true, true
	c.compactHardSteerID = "stale-steer"
}

// idleRotationWorker is a ws-mode worker whose first turn has ended.
func idleRotationWorker(t *testing.T) (*Runner, *wsCompactBackend, *conv) {
	t.Helper()
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.do(func() { c.handle(Event{TurnEnd: true}) })
	wstestutil.Wait(t, "first worker turn ended", func() (bool, string) {
		turn := true
		c.do(func() { turn = c.turn })
		return !turn, fmt.Sprintf("turn=%v", turn)
	})
	return r, b, c
}

func countContaining(texts []string, needle string) int {
	n := 0
	for _, text := range texts {
		if strings.Contains(text, needle) {
			n++
		}
	}
	return n
}

// Genuine parent input to a session latched at or above hard compacts first
// and lands on the compacted session; the floor check survives the reset.
// The cap_abort case is (2933): a worker stopped by the rotation cap still
// rotates before genuine recovery input.
func TestPreTurnHardCompactionRotatesBeforeGenuineInput(t *testing.T) {
	for _, capAborted := range []bool{false, true} {
		name := "latched"
		if capAborted {
			name = "cap_abort"
		}
		t.Run(name, func(t *testing.T) {
			r, b, c := idleRotationWorker(t)
			old := b.latest()
			c.do(func() {
				latchAboveHard(c)
				if capAborted {
					c.compactTurnRotations = compactTurnRotationCap
				}
			})
			const followUp = "parent follow-up after the latch"
			if _, err := r.Send(c.record().ReplyID, followUp); err != nil {
				t.Fatal(err)
			}
			wstestutil.Wait(t, "follow-up delivered on the rotated session", func() (bool, string) {
				starts, _, _ := b.snapshot()
				sends, _ := b.latest().sent()
				return len(starts) == 2 && countContaining(sends, followUp) == 1, fmt.Sprintf("starts=%d sends=%q", len(starts), sends)
			})
			if sends, _ := old.sent(); countContaining(sends, followUp) != 0 {
				t.Fatalf("follow-up reached the overflowed session: %q", sends)
			}
			sends, _ := b.latest().sent()
			if !strings.Contains(sends[0], followUp) {
				t.Fatalf("follow-up was not the compacted session's first input: %q", sends)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if c.compactFloorCheck != compactionFloorAwaitUsage {
					failf("floor check after delivery = %d, want await usage", c.compactFloorCheck)
				}
				if c.compactPreTurnStaged || c.compactHardHandled || c.compactHardIssued || c.compactHardSteered || c.compactHardSteerID != "" {
					failf("latches after delivery: staged=%v handled=%v issued=%v steered=%v id=%q",
						c.compactPreTurnStaged, c.compactHardHandled, c.compactHardIssued, c.compactHardSteered, c.compactHardSteerID)
				}
				if len(c.rec.Queued) != 0 || !c.turn {
					failf("queued=%d turn=%v", len(c.rec.Queued), c.turn)
				}
			})
		})
	}
}

// With compaction unavailable, the pre-turn path delivers genuine input once
// on the current session rather than re-queueing it (one-shot, (2933)).
func TestPreTurnHardCompactionUnavailableDeliversOnce(t *testing.T) {
	r, b, c := idleRotationWorker(t)
	c.do(func() {
		latchAboveHard(c)
		c.compactTurnRotations = compactTurnRotationCap
		c.caps = &Capabilities{Items: map[CapabilityItem]Capability{ItemCompaction: {Grade: GradeUnsupported}}}
	})
	const followUp = "parent recovery while compaction is unavailable"
	if _, err := r.Send(c.record().ReplyID, followUp); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "follow-up delivered on the current session", func() (bool, string) {
		sends, _ := b.latest().sent()
		return countContaining(sends, followUp) == 1, fmt.Sprintf("sends=%q", sends)
	})
	// The delivered turn runs (canKick needs !turn), so no later kick can
	// re-queue or resend it: the state read below is final for this batch.
	c.doT(t, func(failf func(string, ...any)) {
		starts, _, _ := b.snapshot()
		sends, _ := b.latest().sent()
		if len(starts) != 1 || countContaining(sends, followUp) != 1 {
			failf("starts=%d sends=%q", len(starts), sends)
		}
		if !c.turn || len(c.rec.Queued) != 0 || c.compactPending != nil || c.compactPreTurnStaged {
			failf("turn=%v queued=%d pending=%v staged=%v", c.turn, len(c.rec.Queued), c.compactPending != nil, c.compactPreTurnStaged)
		}
		if c.compactTurnRotations != 0 {
			failf("genuine input did not restart the rotation budget: %d", c.compactTurnRotations)
		}
	})
}

// A turn started only by a daemon system notice is not genuine external
// input: it keeps the hard-cap latches (so the notice cannot reopen
// automatic compaction on its own) while, as every ordinary turn does,
// starting a new rotation budget.
func TestNoticeOnlyTurnKeepsHardCapLatches(t *testing.T) {
	r, b, c := idleRotationWorker(t)
	c.do(func() {
		latchAboveHard(c)
		c.compactTurnRotations = compactTurnRotationCap - 1
	})
	const notice = "Capability grant g1 applied (system notice)"
	if _, err := r.Deliver(c.record().ReplyID, Delivery{Text: notice, SystemNotice: true}); err != nil {
		t.Fatal(err)
	}
	wstestutil.Wait(t, "notice delivered on the current session", func() (bool, string) {
		sends, _ := b.latest().sent()
		return countContaining(sends, notice) == 1, fmt.Sprintf("sends=%q", sends)
	})
	// The delivered turn runs (canKick needs !turn), so the state read below
	// is final for this batch.
	c.doT(t, func(failf func(string, ...any)) {
		if starts, _, _ := b.snapshot(); len(starts) != 1 {
			failf("notice-only input rotated the session: starts=%d", len(starts))
		}
		if !c.turn {
			failf("notice turn not running")
		}
		if !c.compactHardHandled || !c.compactHardIssued || !c.compactHardSteered {
			failf("notice-only turn cleared latches: handled=%v issued=%v steered=%v", c.compactHardHandled, c.compactHardIssued, c.compactHardSteered)
		}
		if c.compactTurnRotations != 0 {
			failf("ordinary notice turn kept the rotation budget: %d", c.compactTurnRotations)
		}
	})
}

func TestSteeredGenuineExcludesNotices(t *testing.T) {
	t.Parallel()
	rec := func(e wsinbox.Entry) wsinbox.Record { return wsinbox.Record{Name: "x.json", Entry: e} }
	notices := []wsinbox.Record{
		rec(wsinbox.Entry{Parts: []string{"grant"}, SystemNotice: true}),
		rec(wsinbox.Entry{Parts: []string{"exec done"}, EventID: wsinbox.ExecEventPrefix + "job-1"}),
		rec(wsinbox.Entry{Parts: []string{"scheduled"}, Cron: &wsinbox.Cron{ID: "c1"}}),
	}
	if steeredGenuine(notices) {
		t.Fatal("notices alone counted as genuine steer")
	}
	if !steeredGenuine(append(notices, rec(wsinbox.Entry{Parts: []string{"parent text"}}))) {
		t.Fatal("parent text was not genuine")
	}
}

// A genuine mid-turn steer restarts the hard-cap budget unless a daemon
// hard-cap interrupt is in flight, which keeps its continuation intent.
func TestGenuineSteerKeepsInFlightHardInterrupt(t *testing.T) {
	_, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	c.doT(t, func(failf func(string, ...any)) {
		latchAboveHard(c)
		c.compactTurnRotations = compactTurnRotationCap
		c.compactHardInterrupt = true
		c.noteGenuineSteer()
		if !c.compactHardInterrupt || !c.compactHardHandled || c.compactTurnRotations != compactTurnRotationCap {
			failf("steer cleared an in-flight hard interrupt: interrupt=%v handled=%v rotations=%d", c.compactHardInterrupt, c.compactHardHandled, c.compactTurnRotations)
		}
		c.compactHardInterrupt = false
		c.compactFloorCheck = compactionFloorAwaitUsage
		c.noteGenuineSteer()
		if c.compactHardHandled || c.compactHardIssued || c.compactHardSteered || c.compactTurnRotations != 0 {
			failf("genuine steer kept latches: handled=%v issued=%v steered=%v rotations=%d", c.compactHardHandled, c.compactHardIssued, c.compactHardSteered, c.compactTurnRotations)
		}
		if c.compactFloorCheck != compactionFloorAwaitUsage {
			failf("genuine steer cleared the floor check: %d", c.compactFloorCheck)
		}
	})
}

// freshAboveHard marks a new above-hard usage sample without routing it
// through handle, so no idle kick consumes the staged request.
func freshAboveHard(c *conv) {
	c.compactHard = wsconfig.Threshold{Tokens: 200_000}
	c.compactTokens, c.compactWindow, c.compactUsageFresh = 300_000, 320_000, true
}

// restages reports whether the next turn boundary stages a hard compaction,
// leaving no request behind.
func restages(c *conv) bool {
	freshAboveHard(c)
	c.stageHardCompaction(false, false)
	staged := c.compactPending != nil
	c.compactPending = nil
	c.compactHardIssued = false
	return staged
}

func TestHardCapLatchClearedOnFailureAndCancel(t *testing.T) {
	t.Run("compact_failed", func(t *testing.T) {
		_, _, c := idleRotationWorker(t)
		c.doT(t, func(failf func(string, ...any)) {
			c.compacting, c.compactHardIssued = true, true
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed})
			if c.compactHardIssued || !c.compactFailHold {
				failf("CompactFailed: issued=%v failHold=%v, want false/true", c.compactHardIssued, c.compactFailHold)
			}
			if restages(c) {
				failf("restaged before a turn boundary after CompactFailed")
			}
			c.observeCompaction(wslive.Event{Kind: wslive.KindTurnStart})
			if c.compactFailHold {
				failf("TurnStart did not clear compactFailHold")
			}
			if !restages(c) {
				failf("next boundary did not restage after CompactFailed")
			}
		})
	})

	t.Run("compact_start_clears_hold", func(t *testing.T) {
		_, _, c := idleRotationWorker(t)
		c.doT(t, func(failf func(string, ...any)) {
			c.compactFailHold = true
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			if c.compactFailHold {
				failf("CompactStart did not clear compactFailHold")
			}
			c.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
		})
	})

	t.Run("pooled_abort", func(t *testing.T) {
		_, _, c := idleRotationWorker(t)
		c.doT(t, func(failf func(string, ...any)) {
			for _, compacting := range []bool{false, true} {
				c.compactFailHold = false
				c.compacting, c.compactCommand, c.compactHardIssued = compacting, true, true
				c.failEarlyCompactStart("compaction summary aborted")
				if c.compactHardIssued || !c.compactFailHold || c.compacting || c.compactCommand {
					failf("failEarlyCompactStart(compacting=%v) left issued=%v failHold=%v compacting=%v command=%v", compacting, c.compactHardIssued, c.compactFailHold, c.compacting, c.compactCommand)
				}
			}
			for _, compacting := range []bool{false, true} {
				c.compactFailHold = false
				p := &pendingRotation{done: make(chan struct{}), cancel: func(error) {}}
				c.compacting, c.compactCommand, c.compactHardIssued = compacting, true, true
				if !c.deferCompactRotation(&compactRequest{rotate: true, auto: true}, p) {
					failf("rotation was not deferred")
					return
				}
				p.finish(errors.New("summary failed"), true)
				if c.compactHardIssued || !c.compactFailHold || c.compacting || c.compactCommand {
					failf("deferred rotation failure (compacting=%v) left issued=%v failHold=%v compacting=%v command=%v", compacting, c.compactHardIssued, c.compactFailHold, c.compacting, c.compactCommand)
				}
			}
			if restages(c) {
				failf("restaged before a turn boundary after a pooled abort")
			}
			c.observeCompaction(wslive.Event{Kind: wslive.KindTurnStart})
			if c.compactFailHold {
				failf("TurnStart did not clear compactFailHold")
			}
			if !restages(c) {
				failf("next boundary did not restage after a pooled abort")
			}
		})
	})

	t.Run("before_start_compact_idle_no_loop", func(t *testing.T) {
		_, _, c := idleRotationWorker(t)
		c.doT(t, func(failf func(string, ...any)) {
			proc := c.proc
			c.proc = nil
			defer func() { c.proc = proc }()

			freshAboveHard(c)
			c.setStatus(func() { c.lastErr = "" })
			c.compactIdle()
			if c.lastErr != "compaction requires a running harness" {
				failf("first compactIdle lastErr = %q, want running harness error", c.lastErr)
			}
			if c.compactHardIssued || !c.compactFailHold || c.compactPending != nil || !c.compactUsageFresh {
				failf("after before-start exit: issued=%v failHold=%v pending=%v fresh=%v",
					c.compactHardIssued, c.compactFailHold, c.compactPending != nil, c.compactUsageFresh)
			}

			c.setStatus(func() { c.lastErr = "" })
			for i := 0; i < 3; i++ {
				freshAboveHard(c)
				c.compactIdle()
			}
			if c.lastErr != "" || c.compactPending != nil || c.compactHardIssued || !c.compactFailHold {
				failf("before-start exit retried before TurnStart: lastErr=%q pending=%v issued=%v failHold=%v",
					c.lastErr, c.compactPending != nil, c.compactHardIssued, c.compactFailHold)
			}

			c.observeCompaction(wslive.Event{Kind: wslive.KindTurnStart})
			if c.compactFailHold {
				failf("TurnStart did not clear compactFailHold")
			}
			freshAboveHard(c)
			c.compactIdle()
			if c.lastErr != "compaction requires a running harness" || !c.compactFailHold {
				failf("next TurnStart did not restage once: lastErr=%q failHold=%v", c.lastErr, c.compactFailHold)
			}
		})
	})

	t.Run("cancel_turn", func(t *testing.T) {
		_, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
		c.doT(t, func(failf func(string, ...any)) {
			c.compactHardForce = true
			c.compactHardIssued, c.compactHardSteered, c.compactHardSteerID = true, true, "steer-1"
			c.compactZeroToolSteers, c.compactZeroToolStepPending = 1, true
			if _, err := c.cancelTurn(); err != nil {
				failf("cancelTurn: %v", err)
				return
			}
			if c.compactHardIssued || c.compactHardSteered || c.compactHardSteerID != "" || c.compactZeroToolSteers != 0 || c.compactZeroToolStepPending {
				failf("cancelTurn left issued=%v steered=%v id=%q zeroTool=%d/%v",
					c.compactHardIssued, c.compactHardSteered, c.compactHardSteerID, c.compactZeroToolSteers, c.compactZeroToolStepPending)
			}
			if !c.compactHardHandled {
				failf("cancelTurn must keep compactHardHandled until genuine input")
			}
			c.noteGenuineExternalInput()
			if !restages(c) {
				failf("genuine input after cancelTurn did not restage")
			}
		})
	})

	t.Run("native_command_error", func(t *testing.T) {
		_, b, c := idleRotationWorker(t)
		c.doT(t, func(failf func(string, ...any)) {
			freshAboveHard(c)
			c.compactCommand, c.compacting, c.compactHardIssued = true, true, true
			c.handle(Event{CommandError: "compact failed"})
			if !c.compactFailHold || c.compactHardIssued || c.compactCommand || c.compacting {
				failf("CommandError: failHold=%v issued=%v command=%v compacting=%v", c.compactFailHold, c.compactHardIssued, c.compactCommand, c.compacting)
			}
			// A fresh above-hard sample before the next turn start does not
			// reissue the failed compaction, here or through an idle kick.
			freshAboveHard(c)
			c.kick()
			c.stageHardCompaction(false, false)
			if c.compactPending != nil || c.compacting || c.compactCommand {
				failf("compaction reissued before the next turn start: pending=%v compacting=%v command=%v", c.compactPending != nil, c.compacting, c.compactCommand)
			}
			if starts, _, _ := b.snapshot(); len(starts) != 1 {
				failf("rotation reissued: starts=%d", len(starts))
			}
			c.apply(wslive.Event{Kind: wslive.KindTurnStart})
			if c.compactFailHold {
				failf("TurnStart did not clear compactFailHold")
			}
			if !restages(c) {
				failf("fresh above-hard sample on the next turn did not restage")
			}
			c.compactFailHold = true
			c.noteGenuineExternalInput()
			if c.compactFailHold {
				failf("genuine input did not clear compactFailHold")
			}
		})
	})

	t.Run("escalate_while_handled", func(t *testing.T) {
		_, _, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
		c.doT(t, func(failf func(string, ...any)) {
			freshAboveHard(c)
			c.compactTokens = 310_000 // above the 120% ceiling
			c.compactHardSteered, c.compactHardBoundaries, c.compactHardHandled = true, 3, true
			c.escalateHardOverflow()
			if c.compactHardInterrupt || c.compactHardAbort {
				failf("escalated while compactHardHandled: interrupt=%v abort=%v", c.compactHardInterrupt, c.compactHardAbort)
			}
			c.compactPending = &compactRequest{rotate: true, forceRotate: true, auto: true, triggerPath: "native_fallback"}
			c.escalateHardOverflow()
			if !c.compactHardInterrupt {
				failf("a pending fallback rotation did not escalate while handled")
			}
			c.compactPending, c.compactHardInterrupt = nil, false
		})
	})
}
