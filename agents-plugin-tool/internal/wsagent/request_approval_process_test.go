package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// approvalHeldInputs are the texts the daemon wrote to a held process, in the
// protocol of its backend. Nothing between the runner and that stream is
// replaced, so a notice a real process could not take shows here.
func approvalHeldInputs(t *testing.T, h *leadHarness, backend, holder string) []string {
	t.Helper()
	switch backend {
	case BackendCodex:
		return codexUserInputs(h, holder)
	case BackendAgy:
		var texts []string
		for _, raw := range h.holders.acpInputs(holder, "session/prompt") {
			var params struct {
				Prompt []struct{ Text string } `json:"prompt"`
			}
			if err := json.Unmarshal(raw, &params); err != nil {
				t.Fatal(err)
			}
			var text strings.Builder
			for _, part := range params.Prompt {
				text.WriteString(part.Text)
			}
			texts = append(texts, text.String())
		}
		return texts
	}
	return h.userInputs(holder)
}

// awaitHeldInput waits until exactly one input to the process contains want.
func awaitHeldInput(t *testing.T, h *leadHarness, backend, holder, want string) string {
	t.Helper()
	var found string
	wstestutil.Wait(t, fmt.Sprintf("%q on the process's input", want), func() (bool, string) {
		n, texts := 0, approvalHeldInputs(t, h, backend, holder)
		for _, text := range texts {
			if strings.Contains(text, want) {
				found = text
				n++
			}
		}
		return n == 1, fmt.Sprintf("%d of %d inputs, log=%s", n, len(texts), h.log.String())
	})
	return found
}

func requireHeldAlive(t *testing.T, h *leadHarness, id, holder string) {
	t.Helper()
	if n := h.holders.opCount("stop " + holder); n != 0 {
		t.Fatalf("the process of %s was stopped %d times: %s", id, n, h.log.String())
	}
	if rec := h.record(id); rec.HolderID != holder {
		t.Fatalf("%s moved from %s to %s", id, holder, rec.HolderID)
	}
}

// A held worker of each harness that ended its turn on a pending approval is
// told the outcome on its own input stream, and its process lives on.
func TestRequestApprovalReachesHeldWorkers(t *testing.T) {
	t.Parallel()
	for _, backend := range []string{BackendClaude, BackendCodex, BackendAgy} {
		for _, state := range []string{"approved", "denied", "expired"} {
			t.Run(backend+" "+state, func(t *testing.T) {
				clock, timers := newTestClock(), &curlTestTimers{}
				h, _ := newWorkerRecoveryHarness(t, backend)
				h.opts.Now, h.opts.Timer = clock.Now, timers.start
				h.startAt("http://127.0.0.1:1")
				worker, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
				id := pendingApproval(t, h.runner, worker, h.record(worker).OpenGen, approvalTestAsk(curlSlotTestID(1), "d"))
				completeRecoveryWorker(t, h, backend, holder)
				wstestutil.Wait(t, "turn ended on hold", func() (bool, string) {
					rec, st := h.record(worker), h.state(worker)
					return !rec.TurnOpen && st.Status == StatusIdle && st.Holding, fmt.Sprintf("open=%v st=%+v", rec.TurnOpen, st)
				})
				before := len(approvalHeldInputs(t, h, backend, holder))
				if state == "expired" {
					clock.advance(approvalOwnerWait)
					timers.fire(t, approvalOwnerWait)
				} else if err := h.runner.DecideOwnerApproval(id, state == "approved"); err != nil {
					t.Fatal(err)
				}
				text := awaitHeldInput(t, h, backend, holder, id)
				if n, ok := approvalNoticeOf(text); !ok || n.ID != id || n.State != state {
					t.Fatalf("notice = %q", text)
				}
				if n := len(approvalHeldInputs(t, h, backend, holder)); n != before+1 {
					t.Fatalf("inputs grew from %d to %d", before, n)
				}
				requireHeldAlive(t, h, worker, holder)
			})
		}
	}
}

// The whole way over two real Claude processes: the idle lead is woken with
// the request, and its answer reaches the child that is still in its turn.
func TestRequestApprovalBetweenHeldClaudeSessions(t *testing.T) {
	t.Parallel()
	for _, approve := range []bool{true, false} {
		t.Run(fmt.Sprintf("approve=%v", approve), func(t *testing.T) {
			f := newCurlApprovalTree(t)
			id := f.pending("digest-a")
			prompt := awaitHeldInput(t, f.leadHarness, BackendClaude, f.leadHolder, id)
			for _, want := range []string{"[ws approval request " + id + "]", AgentAddress(f.child), f.slot, "digest-a"} {
				if !strings.Contains(prompt, want) {
					t.Fatalf("the prompt lacks %q: %q", want, prompt)
				}
			}
			if err := f.runner.DecideAncestorApproval(f.lead, f.leadGen, id, approve); err != nil {
				t.Fatal(err)
			}
			want := "denied"
			if approve {
				want = "approved"
			}
			text := awaitHeldInput(t, f.leadHarness, BackendClaude, f.workHold, id)
			if n, ok := approvalNoticeOf(text); !ok || n.ID != id || n.State != want {
				t.Fatalf("notice = %q", text)
			}
			requireHeldAlive(t, f.leadHarness, f.child, f.workHold)
			requireHeldAlive(t, f.leadHarness, f.lead, f.leadHolder)
			// The request never became a permission prompt of either harness.
			for _, holder := range []string{f.leadHolder, f.workHold} {
				if n := len(f.holders.inputs(holder, "control_response")); n != 0 {
					t.Fatalf("%d control responses", n)
				}
			}
		})
	}
}
