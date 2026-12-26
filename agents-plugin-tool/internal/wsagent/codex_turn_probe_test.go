package wsagent

import (
	"encoding/json"
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type codexProbeChild struct {
	onWrite func([]byte)
}

func (c *codexProbeChild) name() string { return "codex-probe-stub" }
func (c *codexProbeChild) write(line []byte) error {
	if c.onWrite != nil {
		c.onWrite(line)
	}
	return nil
}
func (c *codexProbeChild) kill()                {}
func (c *codexProbeChild) stop(<-chan struct{}) {}

func newCodexProbeProcess(t *testing.T, response func(codexWire) (string, string)) *codexProcess {
	t.Helper()
	m := newCodexMapper("session")
	p := &codexProcess{streamProcess: newStreamProcess(m, codexProtocol{}), m: m, epoch: "probe"}
	p.child = &codexProbeChild{onWrite: func(line []byte) {
		var req codexWire
		if err := json.Unmarshal(line, &req); err != nil {
			t.Errorf("probe request: %v", err)
			return
		}
		body, rpcErr := response(req)
		if rpcErr == "" && !json.Valid([]byte(body)) {
			p.answer(rawString(req.ID), controlAnswer{ok: true, body: []byte(body)})
			return
		}
		var raw string
		if rpcErr != "" {
			raw = fmt.Sprintf(`{"id":%s,"error":{"message":%q}}`, req.ID, rpcErr)
		} else {
			raw = fmt.Sprintf(`{"id":%s,"result":%s}`, req.ID, body)
		}
		p.feed([]byte(raw), 0, false)
	}}
	t.Cleanup(func() { p.finish(nil) })
	return p
}

func codexThreadRead(threadID, status string, turns ...map[string]any) string {
	thread := map[string]any{"id": threadID, "status": map[string]any{"type": status}}
	if turns != nil {
		thread["turns"] = turns
	}
	return jsonLine(map[string]any{"thread": thread})
}

func TestCodexTurnRunningProbeMatrix(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name       string
		body       string
		rpcErr     string
		wantActive bool
		wantErr    bool
	}{
		{name: "idle empty", body: codexThreadRead("session", "idle"), wantActive: false},
		{name: "idle completed", body: codexThreadRead("session", "idle", map[string]any{"id": "t", "status": "completed"}), wantActive: false},
		{name: "idle interrupted", body: codexThreadRead("session", "idle", map[string]any{"id": "t", "status": "interrupted"}), wantActive: false},
		{name: "idle failed", body: codexThreadRead("session", "idle", map[string]any{"id": "t", "status": "failed"}), wantActive: false},
		{name: "active in progress", body: codexThreadRead("session", "active", map[string]any{"id": "t", "status": "inProgress"}), wantActive: true},
		{name: "active waiting approval", body: codexThreadRead("session", "active", map[string]any{"id": "t", "status": "waitingOnApproval"}), wantActive: true},
		{name: "omitted thread id", body: `{"thread":{"status":{"type":"idle"},"turns":[]}}`, wantActive: false},
		{name: "mismatched thread id", body: codexThreadRead("other", "idle"), wantActive: true, wantErr: true},
		{name: "rpc error", rpcErr: "thread unavailable", wantActive: true, wantErr: true},
		{name: "malformed json", body: `{"thread":`, wantActive: true, wantErr: true},
		{name: "unknown status", body: codexThreadRead("session", "paused"), wantActive: true, wantErr: true},
		{name: "contradictory idle", body: codexThreadRead("session", "idle", map[string]any{"id": "t", "status": "inProgress"}), wantActive: true, wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newCodexProbeProcess(t, func(req codexWire) (string, string) {
				if req.Method != "thread/read" || jsonAt(req.Params, "threadId") != "session" || jsonAt(req.Params, "includeTurns") != true {
					t.Errorf("thread/read request = %s", req.Params)
				}
				return tc.body, tc.rpcErr
			})
			active, err := p.TurnRunning()
			if active != tc.wantActive || (err != nil) != tc.wantErr {
				t.Fatalf("TurnRunning() = (%v, %v), want (%v, error=%v)", active, err, tc.wantActive, tc.wantErr)
			}
		})
	}
}

type codexProbeReadGate struct {
	started     chan struct{}
	releaseC    chan struct{}
	startOnce   sync.Once
	releaseOnce sync.Once
}

func newCodexProbeReadGate(t *testing.T) *codexProbeReadGate {
	t.Helper()
	g := &codexProbeReadGate{started: make(chan struct{}), releaseC: make(chan struct{})}
	t.Cleanup(g.release)
	return g
}

func (g *codexProbeReadGate) wait() {
	g.startOnce.Do(func() { close(g.started) })
	<-g.releaseC
}

func (g *codexProbeReadGate) release() {
	g.releaseOnce.Do(func() { close(g.releaseC) })
}

func exerciseCodexCausalRecovery(t *testing.T, h *leadHarness, id, holder, initial string, started <-chan struct{}, release func(), finish func()) {
	t.Helper()
	defer release()
	c := h.runner.conv(id)
	wstestutil.WaitSignal(t, "Codex thread/read request", started)
	h.send(id, "two")
	if got := codexUserInputs(h, holder); !slices.Equal(got, h.envelopes(initial)) || h.state(id).Held != 1 {
		t.Fatalf("uncertain recovery must hold follow-up: %q %+v", got, h.state(id))
	}
	// Hold the loop inside this request until it runs the RPC callback.
	// The reader may buffer events but none can be consumed before fn.
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	observedHold := false
	if !c.do(func() {
		release()
		select {
		case fn := <-c.reqs:
			fn()
			observedHold = c.wrapHold && c.turn
		case <-ctx.Done():
		}
	}) || !observedHold {
		t.Fatal("probe callback did not preserve the hold before mapped recovery")
	}
	eventually(t, "recovered turn followed by held input", func() bool {
		return slices.Equal(codexUserInputs(h, holder), []string{h.envelope(initial), withRejoinPosture(h.envelope("two"))})
	})
	codexApplied(t, h, id, holder)
	var order []string
	for _, entry := range h.ring(id) {
		if entry.Kind == wslive.RingTurn {
			order = append(order, entry.Kind)
		} else if entry.Kind == wslive.RingUser || entry.Kind == wslive.RingReply {
			order = append(order, entry.Kind+":"+entry.Text)
		}
	}
	want := []string{wslive.RingUser + ":" + h.envelope(initial), wslive.RingReply + ":recovered first", wslive.RingTurn, wslive.RingUser + ":" + h.envelope("two")}
	if !slices.Equal(order, want) {
		t.Fatalf("recovery final before next user: %q want %q", order, want)
	}
	active := false
	if !c.do(func() { active = c.turn && !c.wrapHold }) || !active {
		t.Fatal("genuine queued follow-up did not remain active until its own end")
	}
	finish()
}

func TestCodexProbeWrapHoldCausalRecoveryDedicatedAndMultiplexed(t *testing.T) {
	t.Run("dedicated", func(t *testing.T) {
		h, f := newCodexLeadHarness(t)
		h.startAt(codexSyntheticEndpoint)
		id := h.lead(BackendCodex, LeadOptions{}).ID
		f.replyID = id
		h.send(id, "one")
		holder := h.holder(id)
		codexApplied(t, h, id, holder)
		h.runner.Close()
		h.holders.restart()
		h.holders.out(holder, `{"method":"synthetic/keepalive","params":{"threadId":"codex-s1"}}`)
		n := h.holders.records(holder)
		h.holders.gapOnReplay(holder, 1, uint64(n))
		f.recovery = jsonLine(map[string]any{"thread": map[string]any{"id": "codex-s1", "status": map[string]any{"type": "idle"}, "turns": []any{map[string]any{"id": "t1", "status": "completed", "items": []any{map[string]any{"id": "reply-t1", "type": "agentMessage", "text": "recovered first"}}}}}})
		gate := newCodexProbeReadGate(t)
		f.readGate, f.readStarted = gate.releaseC, gate.started
		h.startAt(codexSyntheticEndpoint)
		exerciseCodexCausalRecovery(t, h, id, holder, "one", gate.started, gate.release, func() {
			h.holders.out(holder, codexSyntheticEnd("t2", "second", "completed"))
			h.idle(id)
		})
	})

	t.Run("multiplexed", func(t *testing.T) {
		f := newCodexShardHarness(t)
		lead := f.startLead("slot-a")
		f.checkThread(lead, "thread/start")
		if key, ok := f.host.shardKeyFor(lead.HolderID); !ok || key.Slot != "slot-a" {
			t.Fatalf("lead did not use the multiplexed shard transport: %+v %v", key, ok)
		}
		f.runner.Close()
		f.host.restart()
		holder, id := lead.HolderID, lead.ReplyID
		f.host.out(holder, codexSyntheticNotification("synthetic/keepalive", map[string]any{"threadId": lead.SessionID}))
		n := f.host.records(holder)
		f.host.gapOnReplay(holder, 1, uint64(n))
		gate := newCodexProbeReadGate(t)
		base := f.host.acp
		f.host.acp = func(holderID, method string, params json.RawMessage) (string, string, bool) {
			// The shard fixture normally reuses a holder-derived turn id.
			// Use a fresh identity for the real follow-up after recovery.
			if method == "turn/start" {
				turn := map[string]any{"id": "turn-2-" + holder, "status": "inProgress"}
				f.host.out(holderID, codexSyntheticNotification("turn/started", map[string]any{"threadId": lead.SessionID, "turn": turn}))
				return jsonLine(map[string]any{"turn": turn}), "", true
			}
			if method == "thread/read" {
				gate.wait()
				return jsonLine(map[string]any{"thread": map[string]any{
					"id": jsonAt(params, "threadId"), "status": map[string]any{"type": "idle"},
					"turns": []any{map[string]any{"id": "turn-" + holder, "status": "completed", "items": []any{map[string]any{"id": "reply-recovered", "type": "agentMessage", "text": "recovered first"}}}},
				}}), "", true
			}
			return base(holderID, method, params)
		}
		f.startRunner()
		exerciseCodexCausalRecovery(t, f.leadHarness, id, holder, "lead work", gate.started, gate.release, func() {
			turnID := "turn-2-" + holder
			f.host.out(holder, codexSyntheticNotification("turn/completed", map[string]any{"threadId": lead.SessionID, "turn": map[string]any{"id": turnID, "status": "completed", "items": []any{map[string]any{"id": "reply-" + turnID, "type": "agentMessage", "text": "second"}}}}))
			f.idle(id)
		})
	})
}

func TestCodexReplayLiveBoundariesAndProcLessWrapHold(t *testing.T) {
	t.Parallel()
	t.Run("pre-gap terminal identity settles once", func(t *testing.T) {
		r := newCodexRun("session")
		r.feed(`{"method":"turn/started","params":{"threadId":"session","turn":{"id":"turn-1"}}}`)
		first := r.feed(`{"method":"turn/completed","params":{"threadId":"session","turn":{"id":"turn-1","status":"completed","items":[{"id":"reply-1","type":"agentMessage","text":"same answer"}]}}}`)
		r.m.replayState(Event{ReplayGap: true})
		r.m.replayState(Event{ReplayDone: true})
		recovery := r.feed(`{"id":"wsc/recover/test/1","result":{"thread":{"id":"session","status":{"type":"idle"},"turns":[{"id":"turn-1","status":"completed","items":[{"id":"reply-1","type":"agentMessage","text":"same answer"}]}]}}}`)
		if countTurnEnds(first) != 1 || countReplies(first) != 1 || countTurnEnds(recovery) != 1 || countReplies(recovery) != 0 {
			t.Fatalf("terminal replay duplicated output: first=%+v recovery=%+v", first, recovery)
		}
	})

	t.Run("live new turn wins over delayed recovery", func(t *testing.T) {
		r := newCodexRun("session")
		r.m.replayState(Event{ReplayGap: true})
		r.m.replayState(Event{ReplayDone: true})
		r.feed(`{"method":"turn/started","params":{"threadId":"session","turn":{"id":"turn-2"}}}`)
		live := r.feed(`{"method":"turn/completed","params":{"threadId":"session","turn":{"id":"turn-2","status":"completed","items":[{"id":"reply-2","type":"agentMessage","text":"live answer"}]}}}`)
		delayed := r.feed(`{"id":"wsc/recover/test/2","result":{"thread":{"id":"session","status":{"type":"idle"},"turns":[]}}}`)
		if countTurnEnds(live) != 1 || countReplies(live) != 1 || len(delayed) != 0 {
			t.Fatalf("delayed empty recovery displaced live turn: live=%+v delayed=%+v", live, delayed)
		}
	})

	t.Run("idle empty history settles once", func(t *testing.T) {
		r := newCodexRun("session")
		events := r.feed(`{"id":"wsc/recover/test/3","result":{"thread":{"id":"session","status":{"type":"idle"},"turns":[]}}}`)
		if countTurnEnds(events) != 1 || countReplies(events) != 0 {
			t.Fatalf("idle empty recovery = %+v, want one settlement", events)
		}
	})

	t.Run("worker without persisted turn releases proc-less hold", func(t *testing.T) {
		c, _ := restoreQueuedMailWorker(t, ProcessExternal, Record{
			ReplyID: "worker", WSKey: "worker-key", Root: t.TempDir(), Backend: "worker",
			Parent: &leadParent, TurnOpen: false,
		})
		c.proc, c.turn, c.wrapHold = nil, true, true
		c.probeWrapHold()
		if c.wrapHold || c.turn {
			t.Fatalf("proc-less worker hold remained: wrapHold=%v turn=%v", c.wrapHold, c.turn)
		}
	})
}

func countTurnEnds(events []Event) int {
	count := 0
	for _, ev := range events {
		if ev.TurnEnd {
			count++
		}
	}
	return count
}

func countReplies(events []Event) int {
	count := 0
	for _, ev := range events {
		if ev.Live != nil && ev.Live.Kind == wslive.KindReply {
			count++
		}
	}
	return count
}
