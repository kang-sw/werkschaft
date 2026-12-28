package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// piRPCApprovalInputs are the message texts the daemon wrote to a held Pi RPC
// process, by any command that carries one.
func piRPCApprovalInputs(t *testing.T, h *leadHarness, holder string) []string {
	t.Helper()
	var texts []string
	for _, kind := range []string{"prompt", "steer", "follow_up"} {
		for _, line := range h.holders.inputs(holder, kind) {
			var req struct{ Message string }
			if err := json.Unmarshal([]byte(line), &req); err != nil {
				t.Fatal(err)
			}
			texts = append(texts, req.Message)
		}
	}
	return texts
}

// A held Pi RPC worker that ended its turn on a pending approval is told the
// outcome on its own input stream, its process lives on, and the decision
// covers at most one request.
func TestRequestApprovalPiRPCReachesHeldWorker(t *testing.T) {
	t.Parallel()
	for _, state := range []string{"approved", "denied", "expired"} {
		t.Run(state, func(t *testing.T) {
			t.Parallel()
			clock, timers := newTestClock(), &curlTestTimers{}
			h, pi := newPiRPCFixture(t, nil)
			h.opts.Now, h.opts.Timer = clock.Now, timers.start
			h.opts.ChildMail = h.recordChildMail(&reports{})
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "openai/gpt-5", BackendPiRPC, "low"); err != nil {
				t.Fatal(err)
			}
			h.holders.onInput = func(holder string, raw []byte, eof bool) {
				var req struct{ ID, Type string }
				if eof || json.Unmarshal(raw, &req) != nil || req.Type == "get_session_stats" {
					return
				}
				data := map[string]any{}
				switch req.Type {
				case "get_state":
					managed := pi.managedCompaction(holder)
					data = map[string]any{"sessionId": "fixture-sdk", "sessionFile": filepath.Join(h.dir, "fixture-session.jsonl"), "wsManagedCompaction": managed, "autoCompactionEnabled": !managed}
				case "prompt":
					data["disposition"] = "started"
					data["wsCheckpoint"] = map[string]any{"sessionId": "fixture-sdk", "leafId": "earlier-history"}
				}
				pi.out(holder, jsonLine(map[string]any{"id": req.ID, "type": "response", "success": true, "command": req.Type, "data": data}))
				if req.Type == "prompt" {
					pi.out(holder, `{"type":"agent_start"}`, `{"type":"turn_start"}`)
				}
			}
			h.start()

			caller := LeadCaller(leadParent.ReplyID, h.root, BackendClaude, h.opts.Config)
			res, err := h.runner.AgentSpawn(caller, AgentSpawnRequest{Prompt: "work", Tier: BackendPiRPC + ".small", Authority: "workdir-write"})
			if err != nil {
				t.Fatal(err)
			}
			worker := agentID(res.Address)
			holder := h.holder(worker)
			waitHolderSeqApplied(t, h, worker, holder)
			if argv := pi.spawned(holder).Argv; !slices.Contains(argv, shardRoleWorker) {
				t.Fatalf("the process is not a Pi RPC worker: %q", argv)
			}

			ask := approvalTestAsk(curlSlotTestID(1), "d")
			id := pendingApproval(t, h.runner, worker, h.record(worker).OpenGen, ask)
			pi.out(holder, `{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"held result"}]}}`, `{"type":"agent_settled"}`)
			wstestutil.Wait(t, "turn ended on hold", func() (bool, string) {
				rec, st := h.record(worker), h.state(worker)
				return !rec.TurnOpen && st.Status == StatusIdle && st.Holding, fmt.Sprintf("open=%v st=%+v", rec.TurnOpen, st)
			})
			before := len(piRPCApprovalInputs(t, h, holder))

			if state == "expired" {
				clock.advance(approvalOwnerWait)
				timers.fire(t, approvalOwnerWait)
			} else if err := h.runner.DecideOwnerApproval(id, state == "approved"); err != nil {
				t.Fatal(err)
			}
			var text string
			wstestutil.Wait(t, "the notice on the process's input", func() (bool, string) {
				n, texts := 0, piRPCApprovalInputs(t, h, holder)
				for _, in := range texts {
					if strings.Contains(in, id) {
						text = in
						n++
					}
				}
				return n == 1, fmt.Sprintf("%d of %d inputs, log=%s", n, len(texts), h.log.String())
			})
			if n, ok := approvalNoticeOf(text); !ok || n.ID != id || n.State != state {
				t.Fatalf("notice = %q", text)
			}
			if n := len(piRPCApprovalInputs(t, h, holder)); n != before+1 {
				t.Fatalf("inputs grew from %d to %d", before, n)
			}
			requireHeldAlive(t, h, worker, holder)
			if err := h.runner.DecideOwnerApproval(id, true); err == nil {
				t.Fatal("a settled request took a second decision")
			}

			// The notice opened the worker's next turn, which reissues the request.
			wstestutil.Wait(t, "the notice's turn", func() (bool, string) {
				rec := h.record(worker)
				return rec.TurnOpen, fmt.Sprintf("open=%v", rec.TurnOpen)
			})
			gen := h.record(worker).OpenGen
			if state == "approved" {
				awaitApprovalUsable(t, h.runner, id)
				got, err := askApproval(h.runner, worker, gen, ask)
				if err != nil || got.PendingID != "" || got.Granted == nil || got.Release == nil || !got.Granted(ask.Facts.SlotID) {
					t.Fatalf("reissue = %+v, %v, want a grant", got, err)
				}
				got.Release()
			}
			if next := pendingApproval(t, h.runner, worker, gen, ask); next == id {
				t.Fatalf("request %s was reopened", id)
			}
		})
	}
}
