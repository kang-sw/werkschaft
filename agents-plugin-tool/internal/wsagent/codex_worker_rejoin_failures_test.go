package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// A history that cannot settle the open turn fails it once, with a reason the
// parent and the log share. The steer waiting for that history is named and
// never sent again, by this daemon or the next.
func TestCodexWorkerRejoinFailures(t *testing.T) {
	const private = "PRIVATE-BODY"
	prompt, partial := turnItem("p", "userMessage", "second task"), turnItem("r1", "agentMessage", private+" partial")
	done := savedTurn("turn-2", "completed", prompt, partial)
	reply := func(result func(w *codexRejoin) string) func(*codexRejoin, string) {
		return func(w *codexRejoin, id string) { w.answer(id, result(w)) }
	}
	for _, tc := range []struct {
		name   string
		reason string
		edit   func(*Record)
		broken bool                       // the request cannot be written
		answer func(*codexRejoin, string) // nil: no request is expected
	}{
		{name: "refused", reason: codexReadUnavailable, answer: func(w *codexRejoin, id string) {
			w.holders.out(w.holder, jsonLine(map[string]any{"id": id, "error": map[string]any{"message": private + " from the server"}}))
		}},
		{name: "not written", reason: codexReadUnavailable, broken: true},
		{name: "malformed", reason: codexReadMalformed, answer: reply(func(*codexRejoin) string { return `{"thread":{"turns":"` + private + `"}}` })},
		{name: "foreign thread", reason: codexReadContradictory, answer: reply(func(*codexRejoin) string { return codexThreadRead("another-thread", "idle", done) })},
		{name: "idle but in progress", reason: codexReadContradictory, answer: reply(func(w *codexRejoin) string {
			return w.saved("idle", savedTurn("turn-2", "inProgress", prompt, partial))
		})},
		{name: "empty", reason: codexReadEmpty, answer: reply(func(w *codexRejoin) string { return codexThreadRead(w.thread, "idle") })},
		{name: "turn missing", reason: codexReadMissing, answer: reply(func(w *codexRejoin) string { return w.saved("idle") })},
		{name: "daemon's own cut", reason: codexReadCut,
			edit: func(rec *Record) {
				rec.PendingCompaction = &PendingCompaction{Stage: compactStageQueued, Resume: true, AfterSeq: rec.HolderSeq}
			},
			answer: reply(func(w *codexRejoin) string {
				return w.saved("idle", savedTurn("turn-2", "interrupted", prompt, partial))
			})},
		{name: "no identity", reason: codexReadUnavailable, edit: func(rec *Record) { rec.CodexWorkerTurn = nil }},
		{name: "identity of an earlier holder", reason: codexReadUnavailable, edit: func(rec *Record) {
			turn := *rec.CodexWorkerTurn
			turn.HolderID = "earlier-holder"
			rec.CodexWorkerTurn = &turn
		}},
		{name: "identity of an earlier turn", reason: codexReadUnavailable, edit: func(rec *Record) {
			// An older writer opens a turn without touching the field.
			turn := *rec.CodexWorkerTurn
			turn.ID, turn.StartSeq = "turn-1", 0
			rec.CodexWorkerTurn = &turn
		}},
	} {
		for _, transport := range codexTransports {
			t.Run(transport+"/"+tc.name, func(t *testing.T) {
				if transport == "dedicated" {
					t.Parallel() // the shard harness sets process environment
				}
				w := newOpenCodexRejoin(t, transport)
				w.steer(rejoinSteer{body: private + " steer", notice: true})
				w.holders.out(w.holder, w.line("item/completed", "turn-2", partial))
				waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
				w.stop()
				if tc.edit != nil {
					rewriteRecord(t, w.leadHarness, w.id, tc.edit)
				}
				turnStart := w.record(w.id).TurnStartSeq
				lost := w.lose("gap")
				if tc.broken {
					w.holders.failInputs("", 1)
				}
				w.next()
				if tc.answer != nil {
					read := w.waitRead()
					w.held()
					tc.answer(w, read)
				}

				check := func(when string) {
					t.Helper()
					assertSecondTurnSettledOnce(t, w.leadHarness, w.got, w.id, TurnFailed, tc.reason)
					line := recoveryFailureLog(t, w.leadHarness)
					if !strings.HasPrefix(line.reason, tc.reason) {
						t.Fatalf("%s: logged reason = %q, want %q", when, line.reason, tc.reason)
					}
					report := w.got.lead()[1].env.Content
					assertUnconfirmedSteer(t, line.reason, w.id, 1)
					assertUnconfirmedSteer(t, report, w.id, 1)
					assertReplayRecoveryFailure(t, w.leadHarness, BackendCodex, w.id, w.holder, "gap", lost, turnStart, line.reason)
					if strings.Contains(report+w.log.String(), private) {
						t.Fatalf("%s: message or RPC text is shown: mail=%q log=%s", when, report, w.log.String())
					}
					rec := w.record(w.id)
					if rec.HolderID != "" || len(rec.Steered)+len(rec.Reports)+len(rec.Mail)+len(rec.Queued) != 0 {
						t.Fatalf("%s: the failed worker still holds work: %+v", when, rec)
					}
					if left, err := wsinbox.ClaimNames(wsinbox.Dir(wsdashboard.SessionDir(w.dir, w.id))); err != nil || len(left) != 0 {
						t.Fatalf("%s: claims = %v, %v", when, left, err)
					}
					if n := w.holders.opCount("spawn "); n != 1 {
						t.Fatalf("%s: a new process was started: %v", when, w.holders.opList())
					}
				}
				check("after the failure")
				w.stop()
				w.next()
				check("after another reload")
			})
		}
	}
}

// Harnesses without a saved history to read still fail a real loss honestly.
// Claude's cases are in TestHeldChildOpenTurnLostReplayAndDeadHolderSettle.
func TestCodexWorkerRejoinAgyLossFails(t *testing.T) {
	t.Parallel()
	for _, mode := range replayLossModes {
		t.Run(mode, func(t *testing.T) {
			h, got := workerRecoveryHarness(t, BackendAgy, true)
			id, holder := settledFirstWorkerTurn(t, h, BackendAgy)
			h.send(id, "second task")
			wstestutil.Wait(t, "the second agy prompt", func() (bool, string) {
				n := len(agyPromptIDs(h, holder))
				return n == 2, fmt.Sprintf("prompts=%d", n)
			})
			h.holders.out(holder, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial"}}}}`)
			waitHolderSeqApplied(t, h, id, holder)
			h.quiesce(id)
			boundary := h.record(id).TurnStartSeq
			next := uint64(h.holders.records(holder)) + 1
			stopReplayDaemon(h)
			h.holders.out(holder, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":" more"}}}}`)
			loseReplayBefore(h, holder, mode, next)
			rejoinReplayDaemon(t, h)
			assertSecondTurnRecoveryFailed(t, h, got, BackendAgy, id, holder, mode, next, boundary)
			if n := h.holders.opCount("spawn "); n != 1 {
				t.Fatalf("the failed turn was started again: %v", h.holders.opList())
			}
		})
	}
}
