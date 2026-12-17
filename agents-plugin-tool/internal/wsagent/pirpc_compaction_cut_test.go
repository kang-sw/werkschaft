package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type piCompactCut struct {
	*leadHarness
	pi              *piFixtureHolders
	mail            *reports
	pool            *controlledSummaryPool
	release         func()
	id, old         string
	task            Record
	prompts, aborts atomic.Int32
}

func newPiCompactCut(t *testing.T, path string) *piCompactCut {
	t.Helper()
	h, pi := newPiRPCFixture(t, nil)
	f := &piCompactCut{leadHarness: h, pi: pi, mail: &reports{}, pool: newControlledSummaryPool()}
	h.opts.ChildMail = h.recordChildMail(f.mail)
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", BackendPiRPC, "low"); err != nil {
		t.Fatal(err)
	}
	cfg := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	settleFirst := path == "settle first"
	f.pool.unsupported = path == "synchronous"
	if settleFirst {
		// Exceed one fold window so the next pass must read the first checkpoint.
		h.opts.AuditWindow = &evidenceWindowFixture{window: foldAuditFixture(220)}
		for i := 1; i <= summaryFoldMaxPasses; i++ {
			f.pool.results = append(f.pool.results, summaryPoolResult{raw: fmt.Sprintf(`{"current_work":"Pi checkpoint %d","next_step":"continue"}`, i)})
		}
	}
	// Stop removes the holder and its input history. Count across generations.
	h.holders.onInput = func(holder string, data []byte, eof bool) {
		var req pirpcEnvelope
		if json.Unmarshal(data, &req) != nil {
			return
		}
		body := "{}"
		switch req.Type {
		case "get_state":
			body = fmt.Sprintf(`{"sessionId":%q,"wsManagedCompaction":true,"autoCompactionEnabled":false}`, "pi-"+holder)
		case "get_session_stats":
			return // Asynchronous telemetry may race holder retirement.
		case "prompt", "follow_up":
			f.prompts.Add(1)
		case "abort":
			f.aborts.Add(1)
			if settleFirst {
				f.settle(holder, "Request aborted")
			}
		}
		h.holders.out(holder, fmt.Sprintf(`{"id":%q,"type":"response","success":true,"command":%q,"data":%s}`, req.ID, req.Type, body))
		if req.Type == "prompt" || req.Type == "follow_up" {
			h.holders.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
		}
	}
	h.start()
	installPooledSummary(t, h.runner, f.pool)
	f.release = releaseSummaryOnce(f.pool)
	t.Cleanup(f.release)
	caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
	worker, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "worker task", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
	if err != nil {
		t.Fatal(err)
	}
	f.id = agentID(worker.Address)
	f.old = h.holder(f.id)
	h.quiesce(f.id)
	h.holders.out(f.old, `{"type":"tool_execution_start","toolCallId":"cut","toolName":"mcp__ws__compact"}`)
	waitHolderSeqApplied(t, h, f.id, f.old)
	f.task = h.record(f.id)
	if res := h.runner.Compact(f.task.WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	if pc := h.record(f.id).PendingCompaction; pc == nil || pc.Stage != compactStageQueued || !pc.Resume || f.aborts.Load() != 0 {
		t.Fatalf("before tool completion: pending=%+v", pc)
	}
	h.holders.out(f.old, `{"type":"tool_execution_end","toolCallId":"cut","toolName":"mcp__ws__compact","result":{"content":[{"type":"text","text":"queued"}]}}`)
	if !settleFirst {
		waitHolderSeqApplied(t, h, f.id, f.old)
		if n := f.aborts.Load(); n != 1 {
			t.Fatalf("tool boundary issued %d aborts", n)
		}
	}
	return f
}

func (f *piCompactCut) settle(holder, diagnostic string) {
	f.holders.out(holder, `{"type":"turn_end"}`, `{"type":"turn_start"}`,
		fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":%q}}`, diagnostic),
		`{"type":"turn_end"}`, `{"type":"agent_end","messages":[]}`, `{"type":"agent_settled"}`)
}

func (f *piCompactCut) restartCut(t *testing.T, duringReplay bool, diagnostic string) {
	t.Helper()
	if duringReplay {
		f.runner.Close()
		f.holders.restart()
		f.settle(f.old, diagnostic)
	}
	restartLeadWithPool(t, f.leadHarness, f.pool)
	wstestutil.WaitSignal(t, "Pi worker rejoined", f.runner.rejoined)
	waitRejoinedReplayFinished(t, f.leadHarness, f.id, "Pi cut replay")
}

func (f *piCompactCut) checkOpen(t *testing.T) Record {
	t.Helper()
	f.quiesce(f.id)
	rec := f.record(f.id)
	if !rec.TurnOpen || rec.TurnMark != f.task.TurnMark || rec.TurnStartedAt != f.task.TurnStartedAt || rec.LastTurn != nil || len(f.mail.list()) != 0 {
		t.Fatalf("cut changed task: open=%v mark=%d last=%+v mail=%v", rec.TurnOpen, rec.TurnMark, rec.LastTurn, f.mail.list())
	}
	assertCutWaitRunning(t, f.runner, f.id)
	return rec
}

func (f *piCompactCut) retired(t *testing.T) *pendingRotation {
	t.Helper()
	awaitSummaryRequest(t, f.pool)
	rec := f.checkOpen(t)
	if pc := rec.PendingCompaction; rec.HolderID != "" || pc == nil || pc.Stage != compactStageRetired || !pc.Resume {
		t.Fatalf("retired holder=%q pending=%+v", rec.HolderID, pc)
	}
	var p *pendingRotation
	c := f.runner.conv(f.id)
	c.do(func() { p = c.summaryPending })
	if p == nil || !p.retired {
		t.Fatal("missing retired rotation")
	}
	return p
}

func (f *piCompactCut) finish(t *testing.T, status, message, diagnostic string) {
	t.Helper()
	c := f.runner.conv(f.id)
	nativeAutoChildMail(t, f.runner, c, f.mail, message, diagnostic, status)
	c.doT(t, func(failf func(string, ...any)) {
		if c.settled.n != 1 || c.compactPending != nil || c.compactResume || c.compactCutResume || c.compactCut.issued != nil || c.compactCut.recovered != nil {
			failf("unexpected settlement or remaining cut: %+v", c.settled)
		}
	})
	if pc := f.record(f.id).PendingCompaction; pc != nil && pc.Resume {
		t.Fatalf("still resumable: %+v", pc)
	}
}

func (f *piCompactCut) checkContinuation(t *testing.T, marker string) {
	t.Helper()
	rec := f.checkOpen(t)
	fresh := rec.HolderID
	if fresh == "" || fresh == f.old || rec.PendingCompaction != nil || rec.TurnStartSeq != 0 || slices.Contains(f.pi.sessionFlags(t, fresh, rec), "--session") {
		t.Fatalf("fresh holder=%q startSeq=%d pending=%+v", fresh, rec.TurnStartSeq, rec.PendingCompaction)
	}
	waitHolderSeqApplied(t, f.leadHarness, f.id, fresh)
	if sid := f.record(f.id).SessionID; sid != "pi-"+fresh || sid == f.task.SessionID {
		t.Fatalf("successor session=%q original=%q", sid, f.task.SessionID)
	}
	prompts := f.holders.inputs(fresh, "prompt")
	if f.prompts.Load() != 2 || len(prompts) != 1 || !strings.Contains(prompts[0], marker) || !strings.Contains(prompts[0], "Continue the work that was pending.") {
		t.Fatalf("expected one continuation with %q, got %d prompts", marker, len(prompts))
	}
	f.holders.out(fresh, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"finished"}]}}`, `{"type":"agent_settled"}`)
	f.finish(t, TurnDone, "finished", "")
	if n := f.aborts.Load(); n != 1 {
		t.Fatalf("expected a single abort across holders, got %d", n)
	}
}

func TestPiRPCCompactCutHandoff(t *testing.T) {
	for _, path := range []string{"settle first", "synchronous", "during replay", "after replay", "retired restart", "retired interrupt"} {
		t.Run(path, func(t *testing.T) {
			f := newPiCompactCut(t, path)
			const diagnostic = "This operation was aborted"
			if path == "during replay" || path == "after replay" {
				f.restartCut(t, path == "during replay", diagnostic)
			}
			if path != "settle first" && path != "during replay" {
				f.settle(f.old, diagnostic)
			}
			if path == "synchronous" {
				// The old TurnEnd is still on the stack when the replacement accepts its prompt.
				wstestutil.Wait(t, "synchronous continuation", func() (bool, string) {
					n := f.prompts.Load()
					return n >= 2, fmt.Sprintf("prompts=%d", n)
				})
				f.checkContinuation(t, "worker task")
				return
			}
			p := f.retired(t)
			if path == "retired restart" {
				f.pool = newRestartSummaryPool()
				f.release = releaseSummaryOnce(f.pool)
				t.Cleanup(f.release)
				restartLeadWithPool(t, f.leadHarness, f.pool)
				openAndKickRetiredRestart(t, f.leadHarness, f.id)
				p = f.retired(t)
			}
			if path == "retired interrupt" {
				if _, _, err := f.runner.Interrupt(f.id); err != nil {
					t.Fatal(err)
				}
				wstestutil.WaitSignal(t, "retired pool canceled", f.pool.canceled)
			} else {
				f.release()
			}
			wstestutil.WaitSignal(t, "fresh Pi session", p.done)
			if err := awaitRotation(p); err != nil {
				t.Fatal(err)
			}
			if path == "retired interrupt" {
				f.finish(t, TurnInterrupted, "", "turn aborted")
				if n := f.prompts.Load(); n != 1 {
					t.Fatalf("interrupted task resumed: %d prompts", n)
				}
				return
			}
			if path != "settle first" {
				f.checkContinuation(t, "pooled unique checkpoint")
				return
			}
			requests := f.pool.requests
			if len(requests) < 2 || !strings.Contains(requests[1].Prompt, "Pi checkpoint 1") {
				t.Fatalf("missing pass 1 to pass 2 handoff in %d requests", len(requests))
			}
			f.checkContinuation(t, fmt.Sprintf("Pi checkpoint %d", len(requests)))

			// A new task crosses another tool boundary without inheriting the cut.
			f.send(f.id, "next task")
			wake := f.holder(f.id)
			f.holders.out(wake, `{"type":"tool_execution_start","toolCallId":"next","toolName":"read"}`, `{"type":"tool_execution_end","toolCallId":"next","toolName":"read"}`)
			waitHolderSeqApplied(t, f.leadHarness, f.id, wake)
			f.holders.out(wake, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"awake"}]}}`, `{"type":"agent_settled"}`)
			wstestutil.Wait(t, "next task report", func() (bool, string) {
				n := len(f.mail.list())
				return n >= 2, fmt.Sprintf("mail=%d", n)
			})
			f.quiesce(f.id)
			if mails := f.mail.list(); len(mails) != 2 || mails[1].env.Content != "awake" || f.aborts.Load() != 1 || f.prompts.Load() != 3 {
				t.Fatalf("unexpected next wake: mail=%v prompts=%d aborts=%d", mails, f.prompts.Load(), f.aborts.Load())
			}
		})
	}
}

func TestPiRPCCompactCutTerminal(t *testing.T) {
	for _, path := range []string{"cancel", "cancel after replay", "provider failure", "provider during replay", "provider after replay"} {
		t.Run(path, func(t *testing.T) {
			f := newPiCompactCut(t, path)
			status, diagnostic, raw := TurnFailed, "provider disconnected", "provider disconnected"
			if strings.HasSuffix(path, "replay") {
				f.restartCut(t, path == "provider during replay", raw)
			}
			if strings.HasPrefix(path, "cancel") {
				if _, _, err := f.runner.Interrupt(f.id); err != nil {
					t.Fatal(err)
				}
				c := f.runner.conv(f.id)
				c.doT(t, func(failf func(string, ...any)) {
					if c.compactPending != nil || c.compactCut.issued != nil || c.compactCut.recovered != nil || c.rec.PendingCompaction != nil {
						failf("explicit cancellation retained handoff before acknowledgement")
					}
				})
				status, diagnostic, raw = TurnInterrupted, "turn aborted", "Request aborted"
			}
			if path != "provider during replay" {
				f.settle(f.old, raw)
			}
			f.finish(t, status, "", diagnostic)
			if rec := f.record(f.id); rec.PendingCompaction != nil || len(f.pool.called) != 0 || f.prompts.Load() != 1 {
				t.Fatalf("terminal cut kept a continuation: %+v", rec.PendingCompaction)
			}
		})
	}
}
