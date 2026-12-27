package wsagent

import (
	"fmt"
	"strings"
	"testing"
)

// These answers cannot prove either a complete reply or absence of a steer.
func TestCodexWorkerRecoveryHistoryGuards(t *testing.T) {
	with := func(key string, value any) map[string]any {
		turn := savedTurn("t1", "completed", savedPrompt, savedFirst)
		turn[key] = value
		return turn
	}
	cases := []struct {
		name           string
		turns          []map[string]any
		status, reason string
	}{
		{"items omitted", []map[string]any{{"id": "t1", "status": "completed"}}, "idle", codexReadIncomplete},
		{"items null", []map[string]any{with("items", nil)}, "idle", codexReadIncomplete},
		{"items empty", []map[string]any{with("items", []any{})}, "idle", codexReadIncomplete},
		{"no final", []map[string]any{savedTurn("t1", "completed", savedPrompt)}, "idle", codexReadIncomplete},
		{"no prompt", []map[string]any{savedTurn("t1", "completed", savedFirst)}, "idle", codexReadIncomplete},
		{"empty final", []map[string]any{savedTurn("t1", "completed", savedPrompt, turnItem("r", "agentMessage", ""))}, "idle", codexReadIncomplete},
		{"duplicate final id", []map[string]any{savedTurn("t1", "completed", savedPrompt, savedFirst, savedFirst)}, "idle", codexReadContradictory},
		{"empty final id", []map[string]any{savedTurn("t1", "completed", savedPrompt, turnItem("", "agentMessage", "answer"))}, "idle", codexReadMalformed},
		{"empty user id", []map[string]any{savedTurn("t1", "completed", turnItem("", "userMessage", "prompt"), savedFirst)}, "idle", codexReadMalformed},
		{"repeated user id", []map[string]any{savedTurn("t1", "completed", savedPrompt, savedPrompt, savedFirst)}, "idle", codexReadContradictory},
		{"cross kind id", []map[string]any{savedTurn("t1", "completed", savedPrompt, turnItem("p", "agentMessage", "answer"))}, "idle", codexReadContradictory},
		{"missing content", []map[string]any{savedTurn("t1", "completed", savedPrompt, map[string]any{"id": "s", "type": "userMessage"}, savedFirst)}, "idle", codexReadMalformed},
		{"empty content", []map[string]any{savedTurn("t1", "completed", savedPrompt, turnItem("s", "userMessage", ""), savedFirst)}, "idle", codexReadMalformed},
		{"unknown content", []map[string]any{savedTurn("t1", "completed", savedPrompt, map[string]any{"id": "s", "type": "userMessage", "content": []any{map[string]any{"type": "unknown", "text": codexRecoverySecret}}}, savedFirst)}, "idle", codexReadMalformed},
		{"unknown later status", []map[string]any{savedT1, savedTurn("t2", "unknown")}, "active", codexReadContradictory},
		{"missing later status", []map[string]any{savedT1, {"id": "t2"}}, "active", codexReadContradictory},
		{"two open turns", []map[string]any{savedTurn("t0", "inProgress"), savedTurn("t1", "inProgress")}, "active", codexReadContradictory},
		{"missing active id", []map[string]any{savedT1, savedTurn("", "inProgress")}, "active", codexReadMalformed},
		{"duplicate other id", []map[string]any{savedT1, savedTurn("t2", "completed"), savedTurn("t2", "inProgress")}, "active", codexReadContradictory},
		{"other completed with error", []map[string]any{savedT1, {"id": "t2", "status": "completed", "error": map[string]any{"message": codexRecoverySecret}}}, "active", codexReadContradictory},
		{"completed with error", []map[string]any{with("error", map[string]any{"message": codexRecoverySecret})}, "idle", codexReadContradictory},
	}
	for _, tc := range cases {
		for _, pending := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/pending=%v", tc.name, pending), func(t *testing.T) {
				var steers []steeredReport
				var seqs []string
				if pending {
					steers, seqs = pendingSteers(codexRecoverySecret), []string{"1"}
				}
				h := newCodexRecovery(t, steers...).lose()
				h.c.reply = codexRecoverySecret
				h.answer(codexThreadRead("session", tc.status, tc.turns...))
				h.failed(tc.reason, seqs...)
				if h.p.prompt != "" || len(h.p.attempts) != 0 || countReplies(h.run.events) != 0 {
					t.Fatalf("unusable history emitted output or resent input: prompt=%q attempts=%d replies=%d", h.p.prompt, len(h.p.attempts), countReplies(h.run.events))
				}
				h.answer(codexThreadRead("session", "idle", savedT1))
				h.failed(tc.reason, seqs...)
			})
		}
	}
}

func TestCodexWorkerRecoveryHistoryGuardValidOutcomes(t *testing.T) {
	t.Run("older full view", func(t *testing.T) {
		turn := savedTurn("t1", "completed", savedPrompt, savedFirst, savedSecond)
		delete(turn, "itemsView")
		h := newCodexRecovery(t).lose()
		h.answer(codexThreadRead("session", "idle", turn))
		h.settled(savedReply)
	})
	t.Run("open without items", func(t *testing.T) {
		h := newCodexRecovery(t).lose()
		h.answer(codexThreadRead("session", "active", savedTurn("t1", "inProgress")))
		h.held(1)
		h.out(turnLine("turn/completed", "t1", "completed"))
		h.held(2)
		h.answer(codexThreadRead("session", "idle", savedT1))
		h.settled(savedReply)
	})
	for _, status := range []string{"failed", "interrupted"} {
		t.Run(status+" without final", func(t *testing.T) {
			h := newCodexRecovery(t).lose()
			h.answer(codexThreadRead("session", "idle", savedTurn("t1", status)))
			mails := h.mail.list()
			want := TurnFailed
			if status == "interrupted" {
				want = TurnInterrupted
			}
			if len(mails) != 1 || !strings.HasPrefix(mails[0].env.Content, "turn "+want) || h.c.rec.TurnOpen || strings.Contains(h.log.String(), replayRecoveryLogPrefix) {
				t.Fatalf("outcome discarded: mail=%+v open=%v log=%s", mails, h.c.rec.TurnOpen, h.log)
			}
		})
	}
}

// No real child is created: the test counts holder operations and the end
// cleanup's grant revocation, which must each happen only once.
type codexRecoveryHolder struct {
	*codexReadProc
	closes, detaches int
}

func (p *codexRecoveryHolder) Close() error                    { p.closes++; return p.codexReadProc.Close() }
func (p *codexRecoveryHolder) HolderInfo() (string, int, bool) { return "holder", 1, true }
func (*codexRecoveryHolder) HolderKilled() bool                { return false }
func (*codexRecoveryHolder) ReplayUntil(uint64, uint64)        {}
func (*codexRecoveryHolder) StopError() error                  { return nil }
func (p *codexRecoveryHolder) Detach() bool                    { p.detaches++; return true }
func (*codexRecoveryHolder) replayFirst() uint64               { return 8 }

func TestCodexWorkerRecoveryExitCleanup(t *testing.T) {
	for _, path := range []string{"exit held", "exit replay", "stop held", "stop replay", "gone"} {
		t.Run(path, func(t *testing.T) {
			h := newCodexRecovery(t, pendingSteers(codexRecoverySecret)...)
			p := &codexRecoveryHolder{codexReadProc: h.p}
			h.c.proc = p
			if strings.HasSuffix(path, "held") {
				h.lose()
			}
			ends := 0
			h.c.r.opts.OnRevokeDaemonGrants = func(string) { ends++ }
			h.c.reply = codexRecoverySecret
			switch {
			case strings.HasPrefix(path, "exit"):
				h.c.processExited()
			case strings.HasPrefix(path, "stop"):
				if err := h.c.stopProcessEvidence(""); err != nil {
					t.Fatal(err)
				}
			default:
				h.c.processGone()
			}
			h.failed(codexReadExited, "1")
			wantClose, wantDetach := 1, 0
			if path == "gone" {
				wantClose, wantDetach = 0, 1
			}
			if ends != 1 || p.closes != wantClose || p.detaches != wantDetach {
				t.Errorf("cleanup=%d closes=%d detaches=%d, want 1/%d/%d", ends, p.closes, p.detaches, wantClose, wantDetach)
			}
			for _, field := range []string{`holder="holder"`, "first_seq=8", "turn_start_seq=5", "applied_seq=10"} {
				if !strings.Contains(h.log.String(), field) {
					t.Errorf("missing %s: %s", field, h.log)
				}
			}
			if h.c.proc != nil || h.c.rec.HolderID != "" || h.c.replaying || h.p.prompt != "" || len(h.p.attempts) != 0 {
				t.Errorf("stale process or resend: proc=%T holder=%q replay=%v prompt=%q", h.c.proc, h.c.rec.HolderID, h.c.replaying, h.p.prompt)
			}
			if len(h.p.asked) > 0 {
				h.answer(codexThreadRead("session", "idle", savedT1))
				h.failed(codexReadExited, "1")
				if ends != 1 {
					t.Errorf("late answer repeated cleanup: %d", ends)
				}
			}
		})
	}
}
