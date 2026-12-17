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
	const (
		abort    = "Request aborted"
		quota    = "quota exceeded"
		provider = `{"role":"assistant","timestamp":1300,"stopReason":"error","errorMessage":"quota exceeded"}`
		retried  = `{"role":"assistant","timestamp":1400,"stopReason":"toolUse"}`
	)
	for _, tc := range []struct {
		name, diagnostic, earlier string
		beforeReplay              func(*conv)
		liveEnd, overlapping      bool
		change                    func(*conv)
		want, wantErr             string
	}{
		{name: "matching request", diagnostic: " Request ABORTED ", want: "cut"},
		{name: "matching operation", diagnostic: "This operation was aborted", want: "cut"},
		{name: "near miss", diagnostic: "Request aborted by server", want: TurnFailed},
		{name: "generic cancellation", diagnostic: "context canceled", want: TurnFailed},
		{name: "unrelated provider", diagnostic: "provider disconnected", want: TurnFailed},
		{name: "saved provider before abort", earlier: provider, diagnostic: abort, want: TurnFailed, wantErr: quota},
		{name: "saved provider before native abort", earlier: provider, want: TurnFailed, wantErr: quota},
		{name: "saved provider after abort", earlier: strings.Replace(provider, quota, abort, 1), diagnostic: quota, want: TurnFailed},
		{name: "earlier task", earlier: strings.Replace(provider, "1300", "999", 1), diagnostic: abort, want: "cut"},
		{name: "later user turn", earlier: provider + `,{"role":"user","timestamp":1400}`, diagnostic: abort, want: "cut"},
		{name: "successful retry", earlier: provider + "," + retried, diagnostic: abort, want: "cut"},
		{name: "replayed terminal failure", beforeReplay: func(c *conv) {
			c.handle(Event{Seq: 12, Replay: true, TurnEnd: true, TurnError: quota})
		}, diagnostic: abort, want: TurnFailed, wantErr: quota},
		{name: "pre-task terminal failure", beforeReplay: func(c *conv) {
			c.handle(Event{Seq: 10, Replay: true, TurnEnd: true, TurnError: quota})
		}, diagnostic: abort, want: "cut"},
		{name: "terminal failure before gap", beforeReplay: func(c *conv) {
			c.handle(Event{Seq: 12, Replay: true, TurnEnd: true, TurnError: quota})
			c.handle(Event{ReplayGap: true})
		}, diagnostic: abort, want: "cut"},
		{name: "live terminal failure", liveEnd: true, diagnostic: abort, want: TurnFailed, wantErr: quota},
		{name: "live failure before native abort", liveEnd: true, want: TurnFailed, wantErr: quota},
		{name: "original probe returns after live failure", overlapping: true, diagnostic: abort, want: TurnFailed, wantErr: quota},
		{name: "unsettled mapper failure", beforeReplay: func(c *conv) {
			c.proc.(*pirpcProcess).feed([]byte(`{"type":"message_end","message":`+provider+`}`), 12, true)
		}, diagnostic: abort, want: TurnFailed, wantErr: quota},
		{name: "pre-cut mapper failure", beforeReplay: func(c *conv) {
			c.proc.(*pirpcProcess).feed([]byte(`{"type":"message_end","message":`+provider+`}`), 10, true)
		}, diagnostic: abort, want: "cut"},
		{name: "saved retry supersedes mapper failure", earlier: retried, beforeReplay: func(c *conv) {
			c.proc.(*pirpcProcess).feed([]byte(`{"type":"message_end","message":`+provider+`}`), 12, true)
		}, diagnostic: abort, want: "cut"},
		{name: "retried mapper failure", beforeReplay: func(c *conv) {
			p := c.proc.(*pirpcProcess)
			p.feed([]byte(`{"type":"message_end","message":`+provider+`}`), 12, true)
			p.feed([]byte(`{"type":"auto_retry_end","success":true}`), 13, true)
		}, diagnostic: abort, want: "cut"},
		{name: "cancel while probing", diagnostic: abort, change: func(c *conv) {
			_, _ = c.cancelTurn()
		}, want: TurnInterrupted, wantErr: "turn aborted"},
		{name: "stale probe", diagnostic: abort, change: func(c *conv) { c.rec.TurnStartSeq++ }, want: "ignored"},
		{name: "replacement request", diagnostic: abort, change: func(c *conv) { c.restorePendingCompaction(c.rec.PendingCompaction) }, want: TurnFailed},
		{name: "new agent turn", diagnostic: abort, change: func(c *conv) { c.proc.(*pirpcProcess).feed([]byte(`{"type":"agent_start"}`), 12, true) }, want: TurnFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pc := &PendingCompaction{Stage: compactStageQueued, Resume: true, AfterSeq: 11}
			c, _ := restoreQueuedMailWorker(t, ProcessExternal, Record{
				ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: BackendPiRPC,
				Parent: &leadParent, TurnOpen: true, TurnStartedAt: 1000, TurnStartSeq: 10, PendingCompaction: pc,
			})
			c.r.opts.Backends[BackendPiRPC] = builtinRegistration(BackendPiRPC)
			c.restorePendingCompaction(pc)
			earlier, stop := tc.earlier, "error"
			if earlier != "" {
				earlier += ","
			}
			if tc.diagnostic == "" {
				stop = "aborted"
			}
			streaming := tc.liveEnd
			p := newPiAbortStub(func(p *pirpcProcess, req pirpcEnvelope) {
				data := fmt.Sprintf(`{"isStreaming":%t}`, streaming)
				if req.Type == "get_messages" {
					data = fmt.Sprintf(`{"messages":[%s{"role":"assistant","timestamp":1500,"stopReason":%q,"errorMessage":%q}]}`, earlier, stop, tc.diagnostic)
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
			if tc.beforeReplay != nil {
				tc.beforeReplay(c)
			}
			c.replayDone(true)
			if tc.liveEnd {
				running, _ := wstestutil.WaitSignalOr(t, "streaming Pi recovery probe", nil, c.reqs)
				running()
				streaming = false
				c.handle(Event{Seq: 12, TurnEnd: true, TurnError: quota})
			}
			apply, _ := wstestutil.WaitSignalOr(t, "idle Pi recovery probe", nil, c.reqs)
			if tc.change != nil {
				tc.change(c)
			}
			if tc.overlapping {
				c.handle(Event{Seq: 12, TurnEnd: true, TurnError: quota})
			}
			apply()
			if tc.overlapping {
				second, _ := wstestutil.WaitSignalOr(t, "second Pi recovery probe", nil, c.reqs)
				second()
			}
			switch tc.want {
			case "ignored":
				if !c.wrapHold || !c.turn || c.settled.n != 0 || c.compactCutResume {
					t.Fatalf("stale probe changed the new turn: hold=%v turn=%v settlement=%+v resume=%v", c.wrapHold, c.turn, c.settled, c.compactCutResume)
				}
			case "cut":
				if !c.compactCutResume || !c.rec.TurnOpen || c.settled.n != 0 || c.compactPending == nil || c.compactPending.selfQueued {
					t.Fatalf("recovered cut resume=%v open=%v last=%+v pending=%+v", c.compactCutResume, c.rec.TurnOpen, c.settled, c.compactPending)
				}
			case TurnInterrupted, TurnFailed:
				wantErr := tc.wantErr
				if wantErr == "" {
					wantErr = tc.diagnostic
				}
				if last := c.settled; last.n != 1 || last.Status != tc.want || last.Error != wantErr || c.rec.TurnOpen {
					t.Fatalf("recovered result = %+v, want %s %q, open=%v", last, tc.want, wantErr, c.rec.TurnOpen)
				}
				if pc := queuedMailSnapshot(t, c).PendingCompaction; c.compactPending != nil || c.compactCutResume || c.compactResume || pc != nil && pc.Resume {
					t.Fatalf("terminal result kept a continuation: pending=%+v saved=%+v", c.compactPending, pc)
				}
			}
		})
	}
}
