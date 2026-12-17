package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPiRPCDegenerationL1CompletionEvidence(t *testing.T) {
	for _, blocked := range []bool{true, false} {
		t.Run(fmt.Sprintf("blocked_write_%v", blocked), func(t *testing.T) {
			pending := errors.New("session cleanup pending")
			f := newPiDegenerationFixture(t, piDegenerationOptions{blockAbort: blocked, stopError: pending})
			f.trip("thinking_delta")
			c := f.runner.conv(f.id)
			if !blocked {
				wstestutil.Wait(t, "abort ack without terminal", func() (bool, string) {
					ack := false
					c.do(func() { ack = c.degeneration != nil && c.degeneration.abortAck })
					return ack, "waiting for ack"
				})
			}
			c.doT(t, func(failf func(string, ...any)) {
				if d := c.degeneration; d == nil || d.phase != degenerationPhaseL1 || d.settled {
					failf("ack/write incorrectly completed L1: %+v", d)
				}
			})
			if f.restores.Load() != 0 || f.prompts.Load() != 1 || f.stops.Load() != 0 {
				t.Fatal("retry or teardown before fake deadline")
			}
			// The independent 3s deadline covers both the blocked write and the
			// missing agent_settled even after a successful abort response.
			f.timer <- time.Time{}
			wstestutil.WaitSignal(t, "L2 reached despite absent settlement", f.stopEntered)
			f.releaseAbort()
			f.failed()
			if f.prompts.Load() != 1 || len(f.pi.drainCalls()) != 0 || !inventoryHasHolder(f.pi.List(), f.holderID) {
				t.Fatal("pending cleanup retried, drained, or released capacity")
			}
		})
	}
}

func TestPiRPCDegenerationL1RetryAndNextLogicalTurn(t *testing.T) {
	f := newPiDegenerationFixture(t, piDegenerationOptions{})
	original := f.record(f.id)
	for turn := 0; turn < 2; turn++ {
		if turn > 0 {
			f.send(f.id, "follow-on task")
			f.waitPrompts(3)
			waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
		}
		f.trip("text_delta")
		f.settleAbort()
		want := int32(2 + turn*2)
		f.waitPrompts(want)
		waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
		if f.holder(f.id) != original.HolderID || f.record(f.id).TurnMark == 0 || len(f.mail.list()) != turn {
			t.Fatal("L1 retry changed process or prematurely settled logical task")
		}
		f.complete(f.holderID, fmt.Sprintf("success-%d", turn))
		wstestutil.Wait(t, "one report per logical turn", func() (bool, string) { return len(f.mail.list()) == turn+1, fmt.Sprintf("mail=%d", len(f.mail.list())) })
		f.quiesce(f.id)
		r := f.record(f.id)
		if r.LastTurn == nil || r.LastTurn.Result.Status != TurnDone || f.state(f.id).Error != "" || strings.Contains(f.mail.list()[turn].env.Content, "degeneration") {
			t.Fatalf("retry diagnostic leaked into success: %+v", r.LastTurn)
		}
		assertPiDegenerationOutput(t, f.leadHarness, f.id, turn+1)
	}
	if f.restores.Load() != 2 || f.stops.Load() != 0 || f.prompts.Load() != 4 {
		t.Fatal("retry budget did not reset at logical boundary")
	}
}

func TestPiRPCDegenerationRapidRetryBeforePromptResponse(t *testing.T) {
	f := newPiDegenerationFixture(t, piDegenerationOptions{fastRetry: true})
	f.trip("text_delta")
	f.settleAbort()
	wstestutil.WaitSignal(t, "retry completed while response withheld", f.fastEmitted)
	wstestutil.Wait(t, "actor settled before prompt response", func() (bool, string) {
		r := f.record(f.id)
		return r.LastTurn != nil && !r.TurnOpen, fmt.Sprintf("last=%+v", r.LastTurn)
	})
	c := f.runner.conv(f.id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.degeneration != nil || c.modelWaitC != nil {
			failf("completed retry retained recovery/watchdog")
		}
	})
	f.releaseFast()
	f.quiesce(f.id)
	f.send(f.id, "follow-on task")
	f.waitPrompts(3)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
	f.trip("thinking_delta")
	f.settleAbort()
	f.waitPrompts(4)
	f.complete(f.holderID, "next success")
	wstestutil.Wait(t, "second successful parent report", func() (bool, string) { return len(f.mail.list()) == 2, fmt.Sprintf("mail=%d", len(f.mail.list())) })
	for _, m := range f.mail.list() {
		if strings.Contains(m.env.Content, "sample=") || strings.Contains(m.env.Content, "degeneration_aborted") {
			t.Fatal("diagnostic leaked into next settlement")
		}
	}
	assertPiDegenerationOutput(t, f.leadHarness, f.id, 2)
}

func TestPiRPCDegenerationUnsafeRetrySuppressed(t *testing.T) {
	for _, path := range []string{"post tool", "late tool", "second trip", "missing checkpoint", "failed restore", "missing restore", "invalidated prompt", "cancel restore", "compaction cut", "missing stopper"} {
		t.Run(path, func(t *testing.T) {
			f := newPiDegenerationFixture(t, piDegenerationOptions{missingCheckpoint: path == "missing checkpoint", failRestore: path == "failed restore", blockRestore: path == "cancel restore" || path == "invalidated prompt", missingRestore: path == "missing restore", missingStopper: path == "missing stopper"})
			tool := func() {
				f.holders.out(f.holderID, `{"type":"tool_execution_start","toolCallId":"write","toolName":"write"}`, `{"type":"tool_execution_end","toolCallId":"write","toolName":"write"}`, `{"type":"turn_end"}`)
			}
			if path == "post tool" {
				tool()
				waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
			}
			if path == "compaction cut" {
				c := f.runner.conv(f.id)
				// Use the real compact tool cut path; degeneration must not turn its
				// aborted settlement into a compaction continuation.
				f.holders.out(f.holderID, `{"type":"tool_execution_start","toolCallId":"compact","toolName":"mcp__ws__compact"}`)
				waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
				if res := f.runner.Compact(f.record(f.id).WSKey, "", nil); res.Status != "queued" {
					t.Fatal(res)
				}
				c.doT(t, func(failf func(string, ...any)) {
					if c.compactPending == nil {
						failf("no pending compaction owner")
					}
				})
			}
			f.trip("thinking_delta")
			if path == "late tool" {
				tool()
			}
			if path == "missing stopper" {
				f.timer <- time.Time{}
			} else {
				f.settleAbort()
			}
			if path == "invalidated prompt" {
				wstestutil.WaitSignal(t, "restore pending before input invalidation", f.restoreEntered)
				capture := f.proc.promptSnapshot()
				f.proc.invalidatePrompt()
				f.proc.capturePromptResponse(capture.revision, capture.text, []byte(`{"disposition":"started","wsCheckpoint":{"sessionId":"fixture-sdk","leafId":"earlier-history"}}`))
				if f.proc.promptSnapshot().valid {
					t.Fatal("late receipt resurrected invalidated prompt")
				}
				f.releaseRestore()
			}
			if path == "cancel restore" {
				wstestutil.WaitSignal(t, "restore pending before user cancellation", f.restoreEntered)
				if _, _, err := f.runner.Interrupt(f.id); err != nil {
					t.Fatal(err)
				}
				f.releaseRestore()
			}
			if path == "second trip" {
				f.waitPrompts(2)
				waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
				f.trip("text_delta")
				f.settleAbort()
			}
			markers := 1
			if path == "second trip" {
				markers = 2
			}
			f.failed(markers)
			maxPrompts := int32(1)
			if path == "second trip" {
				maxPrompts = 2
			}
			if f.prompts.Load() != maxPrompts || len(f.pi.drainCalls()) != 0 {
				t.Fatalf("unsafe retry: prompts=%d", f.prompts.Load())
			}
			c := f.runner.conv(f.id)
			c.doT(t, func(failf func(string, ...any)) {
				if c.compactCut.issued != nil || c.compactCut.recovered != nil || c.compactCutResume {
					failf("degeneration left a resumable compaction cut")
				}
			})
		})
	}
}

func TestPiRPCDegenerationL3RequiresExpiredEvidence(t *testing.T) {
	for _, err := range []error{errors.New("session cleanup pending"), wsholder.ErrShardCloseExpired, errors.New("holder detached")} {
		t.Run(err.Error(), func(t *testing.T) {
			f := newPiDegenerationFixture(t, piDegenerationOptions{stopError: err})
			f.trip("text_delta")
			f.timer <- time.Time{}
			f.failed()
			calls := f.pi.drainCalls()
			want := 0
			if errors.Is(err, wsholder.ErrShardCloseExpired) {
				want = 1
			}
			if len(calls) != want {
				t.Fatalf("drains=%+v want=%d", calls, want)
			}
			if want == 1 {
				key, _ := f.pi.shardKeyFor(f.holderID)
				if calls[0].harness != BackendPiRPC || calls[0].slot != key.Slot || calls[0].credGen != 0 {
					t.Fatalf("incorrect scoped force drain: %+v", calls)
				}
			}
			if f.stops.Load() != 1 || f.prompts.Load() != 1 || !inventoryHasHolder(f.pi.List(), f.holderID) {
				t.Fatal("unconfirmed disposal released or retried child")
			}
		})
	}
}

func TestPiRPCDegenerationLateToolThroughL2Teardown(t *testing.T) {
	f := newPiDegenerationFixture(t, piDegenerationOptions{blockStop: true})
	f.trip("thinking_delta")
	c := f.runner.conv(f.id)
	var staleGen uint64
	c.do(func() { staleGen = c.degeneration.gen })
	f.timer <- time.Time{}
	wstestutil.WaitSignal(t, "scoped disposal entered", f.stopEntered)
	// Both the tool start and intermediate boundaries arrive after L2 began.
	// The mapper latch survives these boundaries until transport retirement.
	f.holders.out(f.holderID, `{"type":"tool_execution_start","toolCallId":"late","toolName":"write"}`, `{"type":"tool_execution_end","toolCallId":"late","toolName":"write"}`, `{"type":"turn_end"}`, `{"type":"agent_end","messages":[]}`, `{"type":"agent_settled","aborted":true}`)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
	c.doT(t, func(failf func(string, ...any)) {
		// Late L1/restore/send callbacks belong to the old generation and must
		// neither authorize replay nor change the live L2 owner.
		for _, kind := range []uint8{degenerationResultL1, degenerationResultRestore, degenerationResultSend} {
			c.degenerationResult(degenerationResult{gen: staleGen, kind: kind})
		}
		if c.degeneration.phase != degenerationPhaseL2 || !c.degeneration.toolLatched {
			failf("late event lost teardown ownership/tool latch")
		}
	})
	f.releaseStop()
	f.failed()
	if f.prompts.Load() != 1 || f.restores.Load() != 0 || f.stops.Load() != 1 {
		t.Fatal("late tool side effect replayed after confirmed disposal")
	}
}

func TestPiRPCDegenerationFailedDiagnosticDoesNotLeakToNextSettlement(t *testing.T) {
	f := newPiDegenerationFixture(t, piDegenerationOptions{missingCheckpoint: true})
	f.trip("text_delta")
	f.settleAbort()
	f.failed()
	f.send(f.id, "new independent task")
	f.waitPrompts(2)
	waitHolderSeqApplied(t, f.leadHarness, f.id, f.holderID)
	f.complete(f.holderID, "ordinary success")
	wstestutil.Wait(t, "success after failed logical turn", func() (bool, string) { return len(f.mail.list()) == 2, fmt.Sprintf("mail=%d", len(f.mail.list())) })
	f.quiesce(f.id)
	if r := f.record(f.id); r.LastTurn.Result.Status != TurnDone || f.state(f.id).Error != "" || strings.Contains(f.mail.list()[1].env.Content, "degeneration") {
		t.Fatalf("previous failure contaminated next settlement: %+v", r.LastTurn)
	}
	if f.holder(f.id) != f.holderID {
		t.Fatal("next settlement did not use same process")
	}
	assertPiDegenerationOutput(t, f.leadHarness, f.id, 1)
}
