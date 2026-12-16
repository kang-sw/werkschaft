package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAbortedChildTurn(t *testing.T) {
	for _, tc := range []struct{ name, path, reply, turnErr, status, diagnostic string }{
		{"live", "live", "partial", "", TurnInterrupted, "turn aborted"},
		{"empty", "live", "", "", TurnInterrupted, "turn aborted"},
		{"provider error", "live", "partial", "model error", TurnFailed, "model error"},
		{"rejoin", "replay", "partial", "", TurnInterrupted, "turn aborted"},
		{"replayed provider error", "replay", "partial", "model error", TurnFailed, "model error"},
		{"provider error before queued compaction", "queued", "partial", "model error", TurnFailed, "model error"},
		{"exited holder", "exit", "partial", "", TurnInterrupted, "turn aborted"},
		{"dead ACP", "acp", "partial", "", TurnInterrupted, "turn aborted"},
		{"daemon exit without boundary", "daemon", "partial", "", TurnInterrupted, "the dashboard daemon exited while the turn ran"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeNative)
			c.doT(t, func(failf func(string, ...any)) {
				if tc.path == "queued" {
					pc := &PendingCompaction{Stage: compactStageQueued, Resume: true}
					c.update(func(rec *Record) { rec.PendingCompaction = pc })
					c.restorePendingCompaction(pc)
				}
				replay := tc.path != "live"
				c.replaying = replay
				seq := c.rec.TurnStartSeq + 1
				c.handle(Event{Replay: replay, Seq: seq, Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: tc.reply}})
				if tc.path != "daemon" {
					c.handle(Event{Replay: replay, Seq: seq + 1, TurnEnd: true, TurnReason: wslive.TurnAborted, TurnError: tc.turnErr})
				}
				switch tc.path {
				case "replay", "queued":
					c.replayDone(false)
					if c.compactPending != nil || c.compactCommand || c.compactResume || c.turn {
						failf("terminal result left a continuation")
					}
				case "exit", "daemon":
					c.processExitedWithoutRecovery()
				case "acp":
					if !c.handleACPDeadSession(&acpDeadSessionError{message: "session not found", replayed: true}) {
						failf("dead session was not handled")
					}
				}
				if c.replayTurnReason != "" || c.replayTurnError != "" || c.replayAbort != nil || c.replaying {
					failf("stale replay outcome after %s", tc.path)
				}
			})
			nativeAutoChildMail(t, r, c, got, tc.reply, tc.diagnostic, tc.status)
			if errText := c.lastError(); errText != tc.diagnostic {
				t.Fatalf("state error = %q, want %q", errText, tc.diagnostic)
			}
			if tc.reply == "" && got.list()[0].env.Content != "turn interrupted: turn aborted" {
				t.Fatalf("empty abort mail = %q", got.list()[0].env.Content)
			}
		})
	}
}

func TestReplayedAbortSupersededByNextTask(t *testing.T) {
	r, _, c, got := nativeAutoWorker(t, BackendCodex, wsconfig.CompactionModeNative)
	c.doT(t, func(failf func(string, ...any)) {
		c.replaying = true
		seq := c.rec.TurnStartSeq + 1
		c.handle(Event{Replay: true, Seq: seq, TurnEnd: true, TurnReason: wslive.TurnAborted})
		c.handle(Event{Replay: true, Seq: seq + 1, TurnStart: true})
		if c.replayTurnReason != "" || c.replayTurnError != "" {
			failf("new turn inherited the aborted turn end")
		}
		c.handle(Event{Replay: true, Seq: seq + 2, Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "later reply"}})
		c.handle(Event{Replay: true, Seq: seq + 3, TurnEnd: true})
		c.replayDone(false)
	})
	nativeAutoChildMail(t, r, c, got, "later reply", "", TurnDone)
}

// The holder can report the interrupted tool turn after the daemon exits,
// before any daemon has dispatched the queued /compact.
func TestQueuedCutAcrossHolderRestart(t *testing.T) {
	for _, path := range []string{"during replay", "after replay", "earlier failure", "second restart", "interrupt", "interrupt command turn", "stop", "cancel before ack", "provider error"} {
		t.Run(path, func(t *testing.T) {
			testQueuedCutRestart(t, path)
		})
	}
}

func testQueuedCutRestart(t *testing.T, path string) {
	t.Helper()
	h, got := configureHeldWorkerHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	reg.NativeCompaction = fixtureCompaction()
	h.opts.Backends[BackendClaude] = reg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	if path == "earlier failure" {
		h.holders.out(holder, `{"type":"system","compact_result":"failed","compact_error":"older command"}`)
		h.sync(id, holder)
	}
	h.holders.out(holder, replyLine("u1", "partial"), cutToolStart)
	h.sync(id, holder)
	if res := h.runner.Compact(h.record(id).WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	h.holders.out(holder, cutToolResult("a"), cutToolResult("b"))
	h.sync(id, holder)
	if cutInterrupts(h, holder) != 1 {
		t.Fatal("worker did not issue the self-cut")
	}
	h.runner.Close()
	h.holders.restart()
	late := path == "after replay" || path == "cancel before ack" || path == "provider error"
	if !late {
		h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
	}
	h.start()
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, id, "queued compaction replay")
	c := h.runner.conv(id)
	if late {
		if path == "cancel before ack" {
			if _, _, err := h.runner.Interrupt(id); err != nil {
				t.Fatal(err)
			}
		}
		if path == "provider error" {
			c.do(func() {
				c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted, TurnError: "provider disconnected"})
			})
		} else {
			h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
			waitHolderSeqApplied(t, h, id, holder)
		}
		if path != "after replay" {
			status, diagnostic := TurnInterrupted, "turn aborted"
			if path == "provider error" {
				status, diagnostic = TurnFailed, "provider disconnected"
			}
			h.quiesce(id)
			if in := h.userInputs(holder); len(in) != 1 || h.record(id).PendingCompaction != nil || len(got.list()) != 1 {
				t.Fatalf("terminal abort still resumed or lost its result: inputs=%q mail=%v", in, got.list())
			}
			nativeAutoChildMail(t, h.runner, c, got, "partial", diagnostic, status)
			return
		}
	}
	if in := h.userInputs(holder); len(in) != 2 || in[1] != "/compact" || !h.record(id).TurnOpen || len(got.list()) != 0 {
		t.Fatalf("expected a single compaction before restore: inputs=%q open=%v mail=%v", in, h.record(id).TurnOpen, got.list())
	}
	if path == "interrupt" || path == "interrupt command turn" || path == "stop" {
		if path == "interrupt command turn" {
			c.do(func() {
				c.handle(Event{TurnStart: true})
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "command response"}})
			})
		}
		status, diagnostic := TurnInterrupted, "turn aborted"
		if path == "stop" {
			if _, err := h.runner.Stop(id); err != nil {
				t.Fatal(err)
			}
			status, diagnostic = TurnFailed, "agent process stopped during compaction"
		} else if _, _, err := h.runner.Interrupt(id); err != nil {
			t.Fatal(err)
		}
		h.quiesce(id)
		rec := h.record(id)
		if rec.TurnOpen || rec.PendingCompaction != nil || !h.runner.recordParkable(rec) || len(got.list()) != 1 || len(h.userInputs(holder)) > 2 {
			t.Fatalf("cancelled task: open=%v pending=%+v last=%+v sends=%d holder=%q mail=%v", rec.TurnOpen, rec.PendingCompaction, rec.LastTurn, rec.Sends, rec.HolderID, got.list())
		}
		waitParkEligible(t, c)
		c.doT(t, func(failf func(string, ...any)) {
			c.mu.Lock()
			defer c.mu.Unlock()
			if c.keepsAwakeLocked() || c.compactPending != nil ||
				c.compactCutResume || c.compactResume || c.settled.n != 1 {
				failf("cancelled worker still active or settled incorrectly: %+v", c.settled)
			}
		})
		nativeAutoChildMail(t, h.runner, c, got, "partial", diagnostic, status)
		return
	}
	before := h.record(id)
	// compactBoundary emits start, end and result before the idle status.
	resultSeq := uint64(h.holders.records(holder)) + 3
	compactBoundary(h, id, holder)
	if path == "second restart" {
		rec := h.record(id)
		if rec.PendingCompaction != nil || !rec.TurnOpen || rec.TurnStartSeq < resultSeq ||
			rec.TurnStartedAt != before.TurnStartedAt || rec.TurnMark != before.TurnMark || rec.Sends != before.Sends {
			t.Fatalf("handoff: seq=%d->%d mark=%d->%d open=%v pending=%+v", before.TurnStartSeq, rec.TurnStartSeq, before.TurnMark, rec.TurnMark, rec.TurnOpen, rec.PendingCompaction)
		}
		h.restart()
		wstestutil.WaitSignal(t, "second holder scan", h.runner.rejoined)
		waitRejoinedReplayFinished(t, h, id, "accepted continuation replay")
		if !h.record(id).TurnOpen {
			t.Fatal("replayed the consumed cut over its accepted continuation")
		}
	}
	if in := h.userInputs(holder); len(in) != 3 || !strings.Contains(in[2], "Continue the work that was pending.") || len(got.list()) != 0 {
		t.Fatalf("expected one continuation: inputs=%q mail=%v", in, got.list())
	}
	h.holders.out(holder, recoveryWorkerReply("finished")...)
	wstestutil.Wait(t, "resumed task settles", func() (bool, string) {
		rec := h.record(id)
		return !rec.TurnOpen && rec.LastTurn != nil, fmt.Sprintf("open=%v last=%v", rec.TurnOpen, rec.LastTurn)
	})
	h.quiesce(id)
	assertSettledOpenTurnChild(t, h, got, id, TurnDone, "finished", "")
}

func TestReplayOwnedCompactionCut(t *testing.T) {
	for _, tc := range []struct {
		name, stage, path string
		compactTurn       bool
	}{
		{"queued", compactStageQueued, "resume", false},
		{"auto without delta", compactStageQueued, "auto", false},
		{"watchdog during command turn", compactStageRunning, "timeout", false},
		{"still running", compactStageRunning, "resume", false},
		{"finished during replay", compactStageRunning, "resume", true},
		{"completed", compactStageCompleted, "resume", true},
		{"command end confirms", compactStageRunning, "command", true},
		{"no persisted intent", "", "settle", true},
		{"exited holder", compactStageRunning, "exit", true},
		{"exit during command", compactStageRunning, "mid-exit", false},
		{"dead ACP", compactStageCompleted, "acp", true},
		{"failed compaction", compactStageRunning, "failed", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			backend := BackendClaude
			if tc.path == "command" {
				backend = BackendAgy
			}
			r, b, c, got := nativeAutoWorker(t, backend, wsconfig.CompactionModeNative)
			p := b.latest()
			c.doT(t, func(failf func(string, ...any)) {
				c.replaying = true
				seq := c.rec.TurnStartSeq + 1
				if tc.stage != "" {
					pc := &PendingCompaction{Stage: tc.stage, Resume: true, RestoreBundle: true, AfterSeq: seq + 1}
					if tc.path == "auto" {
						pc.Origin = wslive.TriggerAuto
						c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
						c.apply(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd})
					}
					c.update(func(rec *Record) { rec.PendingCompaction = pc })
					c.restorePendingCompaction(pc)
				}
				c.handle(Event{Replay: true, Seq: seq, Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "cut reply"}})
				c.handle(Event{Replay: true, Seq: seq + 1, TurnEnd: true, TurnReason: wslive.TurnAborted})
				if tc.path == "auto" {
					if _, prior, delta := c.ringPostCutState(); !prior || delta {
						failf("expected a prior compaction with no dialog delta, prior=%v delta=%v", prior, delta)
						return
					}
				}
				if tc.compactTurn {
					c.handle(Event{Replay: true, Seq: seq + 2, TurnStart: true})
					if tc.path != "command" {
						c.handle(Event{Replay: true, Seq: seq + 3, Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}})
						phase := wslive.CompactEnd
						if tc.path == "failed" {
							phase = wslive.CompactFailed
						}
						c.handle(Event{Replay: true, Seq: seq + 4, Live: &wslive.Event{Kind: wslive.KindCompact, Phase: phase}})
					}
					c.handle(Event{Replay: true, Seq: seq + 5, TurnEnd: true})
				}
				switch tc.path {
				case "timeout":
					c.handle(Event{Replay: true, Seq: seq + 2, TurnStart: true})
					c.replayDone(false)
					if !c.turn || !c.rec.TurnOpen || c.compactC == nil || len(got.list()) != 0 {
						failf("expected an active command with a watchdog and no settlement")
						return
					}
					c.stopCompactWatchdog()
					c.compactTimedOut()
					c.compactTimedOut()
					if c.settled.n != 1 || c.compactCutResume || c.rec.PendingCompaction != nil || len(got.list()) != 1 {
						failf("watchdog settlement = %+v, mail=%v", c.settled, got.list())
					}
				case "mid-exit":
					c.handle(Event{Replay: true, Seq: seq + 2, TurnStart: true})
					c.processExitedWithoutRecovery()
				case "exit":
					c.processExitedWithoutRecovery()
				case "acp":
					if !c.handleACPDeadSession(&acpDeadSessionError{message: "session not found", replayed: true}) {
						failf("dead session was not handled")
					}
				default:
					c.replayDone(false)
				}
				if tc.path != "resume" && tc.path != "command" && tc.path != "auto" {
					return
				}
				if !c.rec.TurnOpen || c.settled.n != 0 || len(got.list()) != 0 {
					failf("cut settled prematurely: open=%v result=%+v mail=%v", c.rec.TurnOpen, c.settled, got.list())
				}
				if !tc.compactTurn {
					sent, commands := p.sent()
					want := 0
					if tc.stage == compactStageQueued {
						want = 1
					}
					if !c.compactCommand || !c.compacting || len(sent) != 1 || len(commands) != want || want == 1 && commands[0].Name != "compact" {
						failf("expected one active compaction: sent=%q commands=%v", sent, commands)
						return
					}
					c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
					c.handle(Event{TurnEnd: true})
				}
				sent, _ := p.sent()
				if !c.turn || !c.rec.TurnOpen || c.rec.PendingCompaction != nil || len(sent) != 2 || !strings.Contains(sent[1], "Continue the work that was pending.") || !strings.Contains(sent[1], "dynamic session recovery") || len(got.list()) != 0 {
					failf("missing single restore continuation: turn=%v open=%v sent=%q mail=%v", c.turn, c.rec.TurnOpen, sent, got.list())
					return
				}
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "finished"}})
				c.handle(Event{TurnEnd: true})
			})
			if tc.path == "timeout" {
				nativeAutoChildMail(t, r, c, got, "cut reply", "compaction timed out", TurnFailed)
			} else if tc.path == "resume" || tc.path == "command" || tc.path == "auto" {
				nativeAutoChildMail(t, r, c, got, "finished", "", TurnDone)
			} else {
				nativeAutoChildMail(t, r, c, got, "cut reply", "turn aborted", TurnInterrupted)
			}
		})
	}
}
