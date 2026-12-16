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
	h.holders.out(holder, cutAbort, stateLine(HarnessIdle))
	h.start()
	wstestutil.WaitSignal(t, "holder scan", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, id, "queued compaction replay")
	if in := h.userInputs(holder); len(in) != 2 || in[1] != "/compact" || !h.record(id).TurnOpen || len(got.list()) != 0 {
		t.Fatalf("expected a single compaction before restore: inputs=%q open=%v mail=%v", in, h.record(id).TurnOpen, got.list())
	}
	compactBoundary(h, id, holder)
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
					c.update(func(rec *Record) { rec.PendingCompaction = pc })
					c.restorePendingCompaction(pc)
				}
				c.handle(Event{Replay: true, Seq: seq, Live: &wslive.Event{Kind: wslive.KindReply, Final: true, Text: "cut reply"}})
				c.handle(Event{Replay: true, Seq: seq + 1, TurnEnd: true, TurnReason: wslive.TurnAborted})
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
				if tc.path != "resume" && tc.path != "command" {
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
			if tc.path == "resume" || tc.path == "command" {
				nativeAutoChildMail(t, r, c, got, "finished", "", TurnDone)
			} else {
				nativeAutoChildMail(t, r, c, got, "cut reply", "turn aborted", TurnInterrupted)
			}
		})
	}
}
