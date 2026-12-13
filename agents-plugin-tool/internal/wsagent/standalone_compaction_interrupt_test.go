package wsagent

import (
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"testing"
)

func TestStandaloneCompactionCancellation(t *testing.T) {
	for _, control := range []string{"interrupt", "cancelTurn"} {
		for _, phase := range []string{"command", "running"} {
			t.Run(control+"/"+phase, func(t *testing.T) {
				h := newHarness(t, map[string]string{"chat": chatProfile})
				id := h.create("chat").ID
				if _, err := h.runner.Send(id, "one"); err != nil {
					t.Fatal(err)
				}
				p := h.backend.waitProc(t, 0)
				p.nextSent(t)
				p.reply("done")
				eventually(t, "idle before standalone compaction", func() bool { return h.state(id).Status == StatusIdle })
				c := h.runner.conv(id)
				c.do(func() {
					c.compactCommand = phase == "command"
					c.compacting = phase == "running"
					c.compactResume = true
					c.compactResumeInternal = true
					c.compactTurnRotations = 2
					c.compactUsageFresh = true
					c.compactTokens = 1e9
					c.publishCompaction(false)
				})
				if st := h.state(id); !st.Compacting || AgentStatus(st) != AgentRunning {
					t.Fatalf("standalone compaction must project running: %+v", st)
				}
				if meta, ok := h.runner.SessionMeta(id); !ok || !meta.Active {
					t.Fatalf("standalone compaction must project active: %+v, %v", meta, ok)
				}
				if control == "interrupt" {
					if _, _, err := h.runner.Interrupt(id); err != nil {
						t.Fatal(err)
					}
				} else {
					c.do(func() {
						cancelled, err := c.cancelTurn()
						if !cancelled || err != nil {
							t.Errorf("cancelTurn = %v, %v", cancelled, err)
						}
					})
				}
				c.do(func() {
					if c.proc != nil || c.turn || c.compacting || c.compactCommand || c.compactResume || c.compactResumeInternal || c.compactPending != nil || c.cmpActive {
						t.Errorf("standalone compaction or continuation survived cancellation")
					}
					if c.compactUsageFresh || c.aboveCompactHard() || c.compactIdle() {
						t.Error("cancelled compaction can restage at idle")
					}
					if c.compactTurnRotations != 2 {
						t.Errorf("cancellation reset rotation budget: %d", c.compactTurnRotations)
					}
				})
				p.mu.Lock()
				closed := p.closed
				p.mu.Unlock()
				if !closed {
					t.Fatal("standalone compaction process survived cancellation")
				}
				if st := h.state(id); st.Compacting || AgentStatus(st) == AgentRunning {
					t.Fatalf("cancelled compaction remains active: %+v", st)
				}
			})
		}
	}
}

func TestAgentStatusCompactionProjection(t *testing.T) {
	for _, status := range []string{StatusIdle, StatusRunning, ""} {
		if got := AgentStatus(State{Status: status, Compacting: true}); got != AgentRunning {
			t.Errorf("status %s with compaction = %s", status, got)
		}
	}
	for _, status := range []string{StatusClosed, StatusHandedOff} {
		if got := AgentStatus(State{Status: status, Compacting: true}); got != AgentClosed {
			t.Errorf("ended status %s with compaction = %s", status, got)
		}
	}
}

func TestInterruptClearsQueuedCompactionIntent(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "idle", true: "running"}[running], func(t *testing.T) {
			h := newHarness(t, map[string]string{"chat": chatProfile})
			id := h.create("chat").ID
			if _, err := h.runner.Send(id, "one"); err != nil {
				t.Fatal(err)
			}
			p := h.backend.waitProc(t, 0)
			p.nextSent(t)
			if !running {
				p.reply("done")
				eventually(t, "idle before queue", func() bool { return h.state(id).Status == StatusIdle })
			}
			c := h.runner.conv(id)
			c.do(func() {
				c.compactPending = &compactRequest{selfQueued: true, resume: true}
				c.compactResume, c.compactResumeInternal, c.compactCutResume = true, true, true
				c.compactStage1Active, c.compactStage1Resume = true, true
				c.compactUsageFresh, c.compactContinueAtIdle = true, true
				c.compactTokens = 1e9
				c.publishCompaction(false)
			})
			if _, _, err := h.runner.Interrupt(id); err != nil {
				t.Fatal(err)
			}
			c.do(func() {
				if c.compactPending != nil || c.compactResume || c.compactResumeInternal || c.compactCutResume || c.compactStage1Active || c.compactStage1Resume || c.compactUsageFresh || c.compactContinueAtIdle || c.cmpActive {
					t.Error("interrupt retained queued compaction intent")
				}
			})
			if running {
				p.events <- Event{TurnEnd: true}
				eventually(t, "interrupted turn ends without compaction", func() bool { st := h.state(id); return st.Status == StatusIdle && !st.Compacting })
			}
			c.do(func() {
				if c.compactIdle() {
					t.Error("cancelled queued compaction restaged")
				}
			})
		})
	}
}

func TestExternalInterruptCancelsStage2BeforeTurnEnd(t *testing.T) {
	r, b, c := rotationWorker(t, BackendCodex, wsconfig.CompactionModeWS)
	old := b.latest()
	c.doT(t, func(failf func(string, ...any)) {
		c.compactUsageFresh, c.compactTokens = true, 300_000
		c.executeHardOverflowEscalation(false)
		if !c.compactHardInterrupt || c.interruptAsked || c.compactPending != nil || c.compactStage1Active || c.compactCommand {
			failf("internal Stage 2 did not retain its own interrupt intent")
		}
	})
	// The fixture Interrupt does not emit TurnEnd: deliver the external control
	// while the Stage 2 cancellation is still waiting for that backend boundary.
	if _, _, err := r.Interrupt(c.record().ReplyID); err != nil {
		t.Fatal(err)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.interruptAsked || c.compactHardInterrupt || c.compactHardAbort || c.compactHardForce || c.compactUsageFresh {
			failf("external cancellation retained hard-overflow escalation intent")
		}
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
		c.kick()
		if c.turn || c.compacting || c.compactCommand || c.compactPending != nil || c.compactResume || c.compactResumeInternal || c.compactContinueAtIdle || c.compactTurnRotations != 0 || c.rec.PendingCompaction != nil || c.compactIdle() {
			failf("external cancellation rotated or continued after Stage 2 TurnEnd")
		}
	})
	starts, _, _ := b.snapshot()
	sends, commands := old.sent()
	if len(starts) != 1 || len(sends) != 1 || len(commands) != 0 {
		t.Fatalf("cancelled Stage 2 launched work: starts=%d sends=%d commands=%d", len(starts), len(sends), len(commands))
	}
}
