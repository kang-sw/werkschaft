package wsagent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/acpshard"
	"github.com/kang-sw/devenv/internal/wsholdergo"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The ACP host signals the physical process again when its waiter exits.
type unansweredACPServer struct {
	*steerPipeServer
	stopOnce sync.Once
}

func (s *unansweredACPServer) SignalTree(string) error {
	s.stopOnce.Do(func() { close(s.exit) })
	return nil
}

// Exercise both directions of the real shard's request-ID translation.
// Only the physical provider is a pipe. No launcher or config is involved.
func unansweredShard(t *testing.T) (toHost, toChild func([]byte) []byte) {
	t.Helper()
	input, stdin := io.Pipe()
	stdout, output := io.Pipe()
	server := &unansweredACPServer{steerPipeServer: &steerPipeServer{in: stdin, out: stdout, exit: make(chan struct{})}}
	host := acpshard.New(wsholdergo.StartFunc(func(context.Context, wsholdergo.SpawnSpec) (wsholdergo.Process, error) {
		return server, nil
	}), t.TempDir(), io.Discard)
	var pending sync.WaitGroup
	t.Cleanup(func() {
		input.Close()
		output.Close()
		if err := host.CloseHost(); err != nil {
			t.Error(err)
		}
		pending.Wait()
	})
	child, err := host.Start(context.Background(), wsholdergo.SpawnSpec{
		ChildID: "lead", Env: []string{}, Argv: []string{"agy", "acp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	exchange := func(w io.Writer, r *bufio.Reader) func([]byte) []byte {
		return func(line []byte) []byte {
			t.Helper()
			var frame []byte
			var err error
			done := make(chan struct{})
			pending.Add(1)
			go func() {
				defer pending.Done()
				defer close(done)
				if _, err = w.Write(append(bytes.TrimSpace(line), '\n')); err == nil {
					frame, err = r.ReadBytes('\n')
				}
			}()
			wstestutil.WaitSignal(t, "ACP shard frame", done)
			if err != nil {
				t.Fatal(err)
			}
			return frame
		}
	}
	toHost = exchange(child.Stdin(), bufio.NewReader(input))
	toChild = exchange(output, bufio.NewReader(child.Stdout()))
	for _, request := range []struct{ method, result string }{
		{"initialize", `{"protocolVersion":1}`},
		{"session/new", `{"sessionId":"sid-1"}`},
	} {
		wire := toHost([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":"open","method":%q,"params":{}}`, request.method)))
		id := unansweredFrameID(t, wire)
		if id == "open" {
			t.Fatalf("untranslated %s request", request.method)
		}
		reply := toChild([]byte(fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"result":%s}`, id, request.result)))
		if unansweredFrameID(t, reply) != "open" {
			t.Fatalf("%s reply: %s", request.method, reply)
		}
	}
	return toHost, toChild
}

func unansweredFrameID(t *testing.T, line []byte) string {
	t.Helper()
	var frame struct{ ID string }
	if json.Unmarshal(line, &frame) != nil || frame.ID == "" {
		t.Fatalf("missing RPC ID in %s", line)
	}
	return frame.ID
}

// Drive the adapters synchronously. RPC responses go through the actual
// stream waiter. ACP takeover is deliberately delayed until all writes land.
type unansweredWire struct {
	t               *testing.T
	stream          *streamProcess
	toHost, toChild func([]byte) []byte
	prompts         []acpPromptRecord
	controls        []string
}

func (w *unansweredWire) name() string         { return "test provider" }
func (w *unansweredWire) kill()                {}
func (w *unansweredWire) stop(<-chan struct{}) { w.stream.finish(nil) }

func (w *unansweredWire) write(line []byte) error {
	if w.toHost != nil {
		line = w.toHost(line)
	}
	var msg struct {
		ID, Method, Type string
		RequestID        string `json:"request_id"`
		Request          struct{ Subtype string }
		Message          json.RawMessage
		Params           struct {
			Input, Prompt  []struct{ Text string }
			ExpectedTurnID string
		}
	}
	if err := json.Unmarshal(line, &msg); err != nil {
		return err
	}
	var text, reply string
	switch {
	case msg.Method == "session/prompt":
		if len(msg.Params.Prompt) != 1 {
			return fmt.Errorf("invalid ACP prompt: %s", line)
		}
		text = msg.Params.Prompt[0].Text
	case msg.Method == "session/cancel":
		w.controls = append(w.controls, msg.Method)
	case msg.Method != "":
		switch msg.Method {
		case "turn/steer", "turn/start":
			if msg.Method == "turn/steer" && msg.Params.ExpectedTurnID != "turn" {
				return fmt.Errorf("wrong steer turn in %s", line)
			}
			if len(msg.Params.Input) != 1 {
				return fmt.Errorf("invalid Codex input: %s", line)
			}
			text = msg.Params.Input[0].Text
		default:
			w.controls = append(w.controls, msg.Method)
		}
		reply = fmt.Sprintf(`{"id":%q,"result":{}}`, msg.ID)
	case msg.Type == "user":
		var user struct{ Content string }
		if err := json.Unmarshal(msg.Message, &user); err != nil {
			return err
		}
		text = user.Content
	case msg.Type == "control_request":
		w.controls = append(w.controls, msg.Request.Subtype)
		reply = fmt.Sprintf(`{"type":"control_response","response":{"subtype":"success","request_id":%q}}`, msg.RequestID)
	default:
		if msg.Type == "steer" || msg.Type == "prompt" || msg.Type == "follow_up" {
			if err := json.Unmarshal(msg.Message, &text); err != nil {
				return err
			}
		} else {
			w.controls = append(w.controls, msg.Type)
		}
		reply = fmt.Sprintf(`{"type":"response","id":%q,"command":%q,"success":true}`, msg.ID, msg.Type)
	}
	if text != "" {
		w.prompts = append(w.prompts, acpPromptRecord{ID: msg.ID, Text: text})
	}
	if reply != "" {
		w.stream.feed([]byte(reply), 0, false)
	}
	return nil
}

func unansweredAdapter(t *testing.T, c *conv, mux bool) *unansweredWire {
	t.Helper()
	w := &unansweredWire{t: t}
	switch c.rec.Backend {
	case BackendAgy:
		m := newAgyMapper("sid-1")
		t.Cleanup(m.stopWakeTimer)
		w.stream = newStreamProcess(m, agyProtocol{})
		c.proc = &acpProcess{streamProcess: w.stream, m: m, epoch: "test"}
		if mux {
			w.toHost, w.toChild = unansweredShard(t)
		}
	case BackendCodex:
		m := newCodexMapper("s")
		startCodexSteerIdentityTurn(t, m, "s", "turn")
		w.stream = newStreamProcess(m, codexProtocol{})
		c.proc = &codexProcess{streamProcess: w.stream, m: m, epoch: "test"}
	case BackendClaude:
		w.stream = newStreamProcess(newClaudeMapper(leadSpec()), claudeProtocol{})
		c.proc = claudeProcess{streamProcess: w.stream, lead: true}
	case BackendPiRPC:
		m := newPiRPCMapper("s", "", false)
		m.mapLine([]byte(`{"type":"agent_start"}`), nopReplies{})
		w.stream = newStreamProcess(m, pirpcProtocol{})
		proc := &pirpcProcess{streamProcess: w.stream, m: m, epoch: "test"}
		// Model a fresh launch whose host acknowledged the default ws-owned
		// compaction policy open validation; an unacknowledged process holds
		// input until the policy is verified.
		proc.policy.managed.Store(true)
		proc.policy.target, proc.policy.checked, proc.policy.gen = true, true, compactionConfigGen.Load()
		c.proc = proc
	}
	w.stream.child = w
	if c.rec.Backend == BackendAgy {
		if err := c.proc.Send("original"); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *unansweredWire) receive(c *conv, line []byte) []Event {
	if w.toChild != nil {
		line = w.toChild(line)
	}
	// Ignore incidental telemetry requests (Pi session stats).
	events := w.stream.mapper.mapLine(line, nopReplies{})
	unansweredHandle(c, events)
	return events
}

func (w *unansweredWire) receipts(c *conv) {
	t := w.t
	t.Helper()
	if c.rec.Backend == BackendAgy {
		unansweredEntries(t, queuedMailSnapshot(t, c), 0, len(w.prompts)-1)
		for i, p := range w.prompts[:len(w.prompts)-1] {
			evs := w.receive(c, acpPromptEnd(p.ID))
			if !slices.ContainsFunc(evs, func(e Event) bool { return e.UserTaken == w.prompts[i+1].Text }) || !c.turn {
				t.Fatalf("missing takeover %d: %+v", i, evs)
			}
			unansweredEntries(t, queuedMailSnapshot(t, c), i+1, len(w.prompts)-2-i)
		}
	}
	if len(w.stream.events) != 0 {
		t.Fatalf("unexpected event on synchronous receipt: %+v", <-w.stream.events)
	}
}

func (w *unansweredWire) ambiguous(c *conv, echo string) {
	switch c.rec.Backend {
	case BackendAgy:
		w.receive(c, agyThoughtLine("thinking"))
		w.receive(c, agyChunkLine("uncorrelated"))
		w.receive(c, agyToolCallLine("read", "in_progress"))
	case BackendClaude:
		w.receive(c, []byte(jsonLine(claudeProtocol{}.userLine(echo))))
		w.receive(c, []byte(replyLine("m", "uncorrelated")))
	case BackendCodex:
		w.receive(c, []byte(codexSteerIdentityItemLine("s", "turn", "u", echo, nil)))
		w.receive(c, []byte(`{"method":"item/completed","params":{"threadId":"s","turnId":"turn","item":{"type":"agentMessage","id":"a","text":"uncorrelated"}}}`))
	case BackendPiRPC:
		w.receive(c, []byte(fmt.Sprintf(`{"type":"message_start","message":{"role":"user","content":[{"type":"text","text":%q}]}}`, echo)))
		w.receive(c, []byte(`{"type":"message_end","message":{"role":"assistant","content":[{"type":"text","text":"uncorrelated"}]}}`))
	}
	if c.reply != "uncorrelated" {
		w.t.Fatalf("missing mapped reply: %q", c.reply)
	}
}

func (w *unansweredWire) settle(c *conv, cut bool) {
	t := w.t
	t.Helper()
	var line []byte
	switch c.rec.Backend {
	case BackendAgy:
		line = acpPromptEnd(w.prompts[len(w.prompts)-1].ID)
		if cut {
			line = bytes.Replace(line, []byte("end_turn"), []byte("cancelled"), 1)
		}
	case BackendClaude:
		line = []byte(`{"type":"result","subtype":"success"}`)
		if cut {
			line = []byte(`{"type":"result","subtype":"error_during_execution","is_error":true,"terminal_reason":"aborted_tools"}`)
		}
	case BackendCodex:
		status := "completed"
		if cut {
			status = "interrupted"
		}
		line = []byte(fmt.Sprintf(`{"method":"turn/completed","params":{"threadId":"s","turn":{"id":"turn","status":%q}}}`, status))
	case BackendPiRPC:
		if cut {
			w.receive(c, []byte(`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"Request aborted"}}`))
		}
		line = []byte(`{"type":"agent_settled"}`)
	}
	evs := w.receive(c, line)
	if c.turn || !slices.ContainsFunc(evs, func(e Event) bool {
		return e.TurnEnd && e.TurnError == "" && (e.TurnReason == wslive.TurnAborted) == cut
	}) {
		t.Fatalf("wrong mapped settlement for cut=%v: %+v", cut, evs)
	}
}
