package wsagent

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func newPiAbortStub(handle func(*pirpcProcess, pirpcEnvelope)) *pirpcProcess {
	m := newPiRPCMapper("abort-test", "", true)
	p := &pirpcProcess{streamProcess: newStreamProcess(m, pirpcProtocol{}), m: m, epoch: "test", worker: true}
	p.child = &pirpcStubChild{onWrite: func(line []byte) {
		var req pirpcEnvelope
		if json.Unmarshal(line, &req) == nil && req.Type != "get_session_stats" {
			handle(p, req)
		}
	}}
	return p
}

func TestPiRPCAbortLive(t *testing.T) {
	raw, err := os.ReadFile("testdata/pi-abort-resume.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) < 19 || !strings.Contains(lines[15], `"command":"abort"`) {
		t.Fatal("expected fixture abort response at line 16")
	}
	const operation = "This operation was aborted"
	const request = "Request aborted"
	for _, tc := range []struct {
		name, message, agentEnd string
		flag, responseFirst     bool
		wantErr                 string
	}{
		{"fixture", operation, "", false, false, ""},
		{"operation flagged", operation, "", true, true, ""},
		{"request", request, "", false, true, ""},
		{"request flagged", request, "", true, false, ""},
		{"agent_end alone", "", request, false, false, ""},
		{"near miss", "Request aborted by proxy", "", true, true, "Request aborted by proxy"},
		{"provider before abort", "quota exceeded", operation, true, false, "quota exceeded"},
		{"provider after abort", request, "authentication failed", true, true, "authentication failed"},
		{"provider alone", "provider disconnected", "", false, false, "provider disconnected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Lines 9–15 finish the batch and settle, line 16 answers abort.
			settle := func(p *pirpcProcess) {
				for _, line := range lines[8:15] {
					switch {
					case strings.Contains(line, operation):
						if tc.message == "" {
							continue
						}
						line = strings.Replace(line, operation, tc.message, 1)
					case tc.agentEnd != "" && strings.Contains(line, `"type":"agent_end"`):
						line = fmt.Sprintf(`{"type":"agent_end","messages":[{"role":"assistant","errorMessage":%q}]}`, tc.agentEnd)
					case tc.flag && line == `{"type":"agent_settled"}`:
						line = `{"type":"agent_settled","aborted":true}`
					}
					p.feed([]byte(line), 0, false)
				}
			}
			p := newPiAbortStub(func(p *pirpcProcess, req pirpcEnvelope) {
				if req.Type != "abort" {
					t.Fatalf("unexpected RPC %q", req.Type)
				}
				if !tc.responseFirst {
					settle(p)
				}
				p.feed([]byte(strings.Replace(lines[15], `"ab"`, fmt.Sprintf("%q", req.ID), 1)), 0, false)
			})
			c := &conv{
				proc: p, turn: true, rec: Record{Backend: BackendPiRPC},
				r:              &Runner{opts: Options{Log: io.Discard, Backends: BuiltinBackendRegistrations()}},
				compactPending: &compactRequest{selfQueued: true, resume: true},
				caps:           &Capabilities{Items: map[CapabilityItem]Capability{ItemInterrupt: {Grade: GradeNative}}},
			}
			for _, line := range lines[:8] {
				p.feed([]byte(line), 0, false)
			}
			for len(p.events) > 0 {
				if ev := <-p.events; ev.ToolBoundary {
					c.cutAtToolBoundary(ev)
					break
				}
			}
			if c.compactCut.issued == nil {
				t.Fatal("fixture did not dispatch abort at the tool boundary")
			}
			if tc.responseFirst {
				settle(p)
			}

			// A second agent turn has no dispatch, even when Pi flags an abort.
			next, settled := operation, lines[14]
			if tc.flag {
				next, settled = request, `{"type":"agent_settled","aborted":true}`
			}
			for _, line := range []string{lines[17], lines[18], strings.Replace(lines[11], operation, next, 1), settled} {
				p.feed([]byte(line), 0, false)
			}
			p.finish(nil)
			var ends []Event
			for ev := range p.Events() {
				if ev.TurnEnd {
					ends = append(ends, ev)
				}
			}
			if len(ends) != 2 {
				t.Fatalf("got %d settlements, want 2", len(ends))
			}
			end := ends[0]
			wantCut := tc.wantErr == ""
			status, _ := classifyTurnEnd(end.TurnError, end.TurnReason)
			wantStatus, wantReason := TurnFailed, ""
			if wantCut {
				wantStatus, wantReason = TurnInterrupted, wslive.TurnAborted
			}
			if status != wantStatus || end.TurnReason != wantReason || end.TurnError != tc.wantErr {
				t.Fatalf("settlement = %s reason=%q error=%q, want %s %q %q", status, end.TurnReason, end.TurnError, wantStatus, wantReason, tc.wantErr)
			}
			c.summaryReason = end.TurnReason
			if cut := c.consumeCompactCut(end.TurnError, false); cut != wantCut || c.compactCutResume != wantCut {
				t.Fatalf("cut=%v resume=%v, want both %v", cut, c.compactCutResume, wantCut)
			}
			if status, text := classifyTurnEnd(ends[1].TurnError, ends[1].TurnReason); status != TurnFailed || text != next {
				t.Fatalf("unowned next turn = %s %q", status, text)
			}
		})
	}
}

func TestPiRPCAbortWrappedRecovery(t *testing.T) {
	for _, tc := range []struct {
		name, diagnostic string
		change           func(*conv)
		want             string
	}{
		{"matching request", " Request ABORTED ", nil, "cut"},
		{"matching operation", "This operation was aborted", nil, "cut"},
		{"near miss", "Request aborted by server", nil, TurnFailed},
		{"generic cancellation", "context canceled", nil, TurnFailed},
		{"unrelated provider", "provider disconnected", nil, TurnFailed},
		{"stale probe", "Request aborted", func(c *conv) { c.rec.TurnStartSeq++ }, "ignored"},
		{"replacement request", "Request aborted", func(c *conv) { c.restorePendingCompaction(c.rec.PendingCompaction) }, TurnFailed},
		{"new agent turn", "Request aborted", func(c *conv) { c.proc.(*pirpcProcess).feed([]byte(`{"type":"agent_start"}`), 12, true) }, TurnFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pc := &PendingCompaction{Stage: compactStageQueued, Resume: true, AfterSeq: 11}
			c, _ := restoreQueuedMailWorker(t, ProcessExternal, Record{
				ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: BackendPiRPC,
				Parent: &leadParent, TurnOpen: true, TurnStartedAt: 1000, TurnStartSeq: 10, PendingCompaction: pc,
			})
			c.r.opts.Backends[BackendPiRPC] = builtinRegistration(BackendPiRPC)
			c.restorePendingCompaction(pc)
			p := newPiAbortStub(func(p *pirpcProcess, req pirpcEnvelope) {
				data := `{"isStreaming":false}`
				if req.Type == "get_messages" {
					data = fmt.Sprintf(`{"messages":[{"role":"assistant","timestamp":1500,"stopReason":"error","errorMessage":%q}]}`, tc.diagnostic)
				}
				p.feed([]byte(fmt.Sprintf(`{"type":"response","id":%q,"command":%q,"success":true,"data":%s}`, req.ID, req.Type, data)), 0, false)
			})
			if _, _, _, err := p.recoveryReply(1600); err == nil {
				t.Fatal("accepted a saved diagnostic older than the outstanding turn")
			}
			p.m.reattachedCut = c.queuedPiCut()
			c.proc, c.replaying = p, true
			c.reqs, c.done = make(chan func()), make(chan struct{})
			defer close(c.done)
			c.migrationHold.Store(true) // Stop at settlement, before kick starts rotation.
			c.replayDone(true)
			apply, _ := wstestutil.WaitSignalOr(t, "idle Pi recovery probe", nil, c.reqs)
			if tc.change != nil {
				tc.change(c)
			}
			apply()
			switch tc.want {
			case "ignored":
				if !c.wrapHold || !c.turn || c.settled.n != 0 || c.compactCutResume {
					t.Fatalf("stale probe changed the new turn: hold=%v turn=%v settlement=%+v resume=%v", c.wrapHold, c.turn, c.settled, c.compactCutResume)
				}
			case "cut":
				if !c.compactCutResume || !c.rec.TurnOpen || c.settled.n != 0 || c.compactPending == nil || c.compactPending.selfQueued {
					t.Fatalf("recovered cut resume=%v open=%v last=%+v pending=%+v", c.compactCutResume, c.rec.TurnOpen, c.settled, c.compactPending)
				}
			case TurnFailed:
				if last := c.settled; last.n != 1 || last.Status != TurnFailed || last.Error != tc.diagnostic || c.compactCutResume {
					t.Fatalf("recovered failure = %+v, resume=%v", last, c.compactCutResume)
				}
			}
		})
	}
}
