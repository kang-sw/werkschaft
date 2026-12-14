package wsagent

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestACPDeadSessionRPC(t *testing.T) {
	for _, tt := range []struct {
		code int
		text string
		want bool
	}{
		{-32603, "The Antigravity process serving this session exited unexpectedly", true},
		{-32603, "THE PROCESS SERVING THIS SESSION EXITED UNEXPECTEDLY", true},
		{-32602, "Session not found: dead-id", true},
		{-32602, "SESSION NOT FOUND: dead-id", true},
		{-32002, "Session not found: dead-id", true},
		{-32002, "SESSION NOT FOUND: dead-id", true},
		{-32002, "Invalid params: missing prompt", false},
		{-32602, "Invalid params: missing prompt", false},
		{-32603, "Internal error", false},
		{429, "quota exceeded", false},
		{-32603, "429 rate limit: quota exhausted", false},
		{401, "Unauthorized", false},
		{-32603, "Authentication required", false},
		{-32603, "cancelled by user", false},
		{-32603, "Session not found", true},
		{-32004, "Session not found: 7c0cf95b-1234-4567-89ab-0123456789ab", true},
		{-32603, "Failed to read session dead-id; retry, or load it with session/load", true},
		{-32002, "model/list upstream error", false},
		{429, "Session not found", false},
		{-32602, "process serving this session exited unexpectedly", true},
		{0, "Session not found: dead-id", false},
	} {
		t.Run(fmt.Sprintf("%d/%s", tt.code, tt.text), func(t *testing.T) {
			if got := acpDeadSessionRPC(tt.code, tt.text); got != tt.want {
				t.Fatalf("acpDeadSessionRPC(%d, %q) = %v", tt.code, tt.text, got)
			}
		})
	}
}

func acpFailureLine(id string, code int, message string) string {
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": code, "message": message}})
	return string(raw)
}

// Each fake wrapper answers initialize/session/new normally, stays alive on
// prompt failure, and offers a distinct sid per holder. Only the implementation
// can terminate it; there is no fixture exit after a session dies.
func deadACPFixture(t *testing.T) (*leadHarness, *agyFake) {
	t.Helper()
	if testing.Short() {
		t.Skip("starts and waits for ACP holder recovery")
	}

	h, f := newAgyLeadHarness(t)
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		body, err, ok := f.answer(holder, method, params)
		if method == "session/new" {
			body = strings.ReplaceAll(body, "agy-s1", "sid-"+holder)
		}
		return body, err, ok
	}
	h.opts.RestoreBundle = func(_, _, key string, cause RestoreCause, _ []AgentChild) (string, error) {
		return fmt.Sprintf("<ws-restore cause=%q>key=%s agenda=todos-and-mailbox-preserved</ws-restore>", cause, key), nil
	}
	return h, f
}

func startDeadACPLead(t *testing.T, h *leadHarness, f *agyFake) (string, string) {
	t.Helper()
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "finish the original user task")
	holder := h.holder(id)
	eventually(t, "initial prompt and native binding", func() bool {
		return len(agyPromptIDs(h, holder)) == 1 && h.record(id).SessionID == "sid-"+holder
	})
	return id, holder
}

func waitDeadACPReplacement(t *testing.T, h *leadHarness, id, old string) string {
	t.Helper()
	var holder string
	stage, settled := "holder replacement", false
	defer func() {
		if settled {
			return
		}
		rec, err := h.readRecord(id)
		t.Logf("ACP recovery stage=%s id=%s old=%s replacement=%s persisted HolderID=%q record=%+v readErr=%v", stage, id, old, holder, rec.HolderID, rec, err)
		t.Logf("holder operations: %v", h.holders.opList())
		h.holders.mu.Lock()
		holders := append([]string(nil), h.holders.order...)
		h.holders.mu.Unlock()
		for _, hid := range holders {
			t.Logf("holder %s prompt count=%d prompt IDs=%v", hid, len(h.holders.acpInputs(hid, "session/prompt")), agyPromptIDs(h, hid))
		}
		t.Logf("runner log:\n%s", h.log.String())
		if c := h.runner.conv(id); c != nil {
			// A stuck loop must not prevent the other timeout evidence from
			// reaching CI. Copy loop-owned fields only through its request queue.
			state := make(chan string, 1)
			go func() {
				if !c.do(func() {
					state <- fmt.Sprintf("record=%+v replaying=%v turn=%v compactResume=%v compacting=%v compactCommand=%v", c.record(), c.replaying, c.turn, c.compactResume, c.compacting, c.compactCommand)
				}) {
					state <- "conversation loop ended"
				}
			}()
			budget := time.Until(wstestutil.Deadline(t, time.Second))
			timer := time.NewTimer(budget)
			defer timer.Stop()
			select {
			case snapshot := <-state:
				t.Logf("loop state: %s", snapshot)
			case <-timer.C:
				t.Logf("loop state unavailable: conversation request did not finish within %s", budget)
			}
		} else {
			t.Log("loop state unavailable: conversation missing")
		}
	}()
	eventually(t, "fresh holder and restored prompt", func() bool {
		rec, err := h.readRecord(id)
		holder = rec.HolderID
		stage = "holder replacement"
		if err != nil || holder == "" || holder == old {
			return false
		}
		prompts := h.holders.acpInputs(holder, "session/prompt")
		if len(prompts) != 1 {
			return false
		}
		var params struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(prompts[0], &params) != nil || params.SessionID == "" || rec.SessionID != params.SessionID {
			return false
		}
		stage = "restored prompt acceptance"
		return true
	})
	stage = "replacement turn settlement"
	h.quiesce(id)
	if h.holders.opCount("stop "+old) == 0 {
		t.Fatal("surviving wrapper was not stopped")
	}
	settled = true
	return holder
}

func finishDeadACPTurn(t *testing.T, h *leadHarness, id, holder string, index int) {
	t.Helper()
	prompts := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","id":"`+prompts[index]+`","result":{"stopReason":"end_turn"}}`)
	h.idle(id)
}

func TestACPDeadSessionRecoversTurn(t *testing.T) {
	for _, rpc := range []struct {
		code    int
		message string
	}{
		{-32603, "The Antigravity process serving this session exited unexpectedly"},
		{-32602, "Session not found: dead-sid"},
	} {
		for _, partial := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d/partial=%v", rpc.code, partial), func(t *testing.T) {
				h, f := deadACPFixture(t)
				id, old := startDeadACPLead(t, h, f)
				before := h.record(id)
				promptID := agyPromptIDs(h, old)[0]
				if partial {
					h.holders.out(old,
						`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"thinking"}}}}`,
						`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial answer"}}}}`,
						`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"done","name":"read_file","status":"completed"}}}`,
						`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"unfinished","name":"read_file","status":"in_progress"}}}`)
				}
				h.holders.out(old, acpFailureLine(promptID, rpc.code, rpc.message))
				fresh := waitDeadACPReplacement(t, h, id, old)
				params := h.holders.acpInputs(fresh, "session/prompt")
				var p struct {
					SessionID string `json:"sessionId"`
					Prompt    []struct {
						Text string `json:"text"`
					} `json:"prompt"`
				}
				if err := json.Unmarshal(params[0], &p); err != nil {
					t.Fatal(err)
				}
				if len(p.Prompt) != 1 {
					t.Fatalf("restored prompt = %s", params[0])
				}
				text := p.Prompt[0].Text
				if partial && (!strings.Contains(text, "partial answer") || !strings.Contains(text, "read_file")) {
					t.Fatalf("lost partial reply/tool execution evidence: %s", text)
				}
				for _, want := range []string{"<ws-restore", before.WSKey, "finish the original user task", "do not repeat completed actions"} {
					if !strings.Contains(text, want) {
						t.Errorf("restore missing %q: %s", want, text)
					}
				}
				if p.SessionID != "sid-"+fresh || len(h.holders.acpInputs(fresh, "session/resume")) != 0 {
					t.Fatalf("replacement used old session: %s", params[0])
				}
				after := h.record(id)
				if after.WSKey != before.WSKey || after.ReplyID != before.ReplyID || after.Sends != before.Sends || h.state(id).Status != StatusRunning {
					t.Fatalf("logical turn/hosted identity changed: before=%+v after=%+v state=%+v", before, after, h.state(id))
				}
				finishDeadACPTurn(t, h, id, fresh, 0)
				h.send(id, "subsequent user prompt")
				eventually(t, "subsequent prompt on healthy sid", func() bool { return len(agyPromptIDs(h, fresh)) == 2 })
				for _, raw := range h.holders.acpInputs(fresh, "session/prompt") {
					if jsonAt(raw, "sessionId") != "sid-"+fresh {
						t.Fatalf("prompt reused dead sid: %s", raw)
					}
				}
				finishDeadACPTurn(t, h, id, fresh, 1)
				if h.holders.opCount("launch") != 2 || h.state(id).Error != "" {
					t.Fatalf("recovery loop or error: %+v", h.state(id))
				}
			})
		}
	}
}

func TestACPDeadSessionRetryCap(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	h.holders.out(old, acpFailureLine(agyPromptIDs(h, old)[0], -32603, "process serving this session exited unexpectedly"))
	fresh := waitDeadACPReplacement(t, h, id, old)
	h.holders.out(fresh, acpFailureLine(agyPromptIDs(h, fresh)[0], -32602, "Session not found: "+fresh))
	eventually(t, "retry exhausted with no live process or native sid", func() bool {
		return !h.state(id).Process && h.state(id).Status == StatusIdle && h.record(id).SessionID == ""
	})
	h.quiesce(id)
	if !strings.Contains(h.state(id).Error, "automatic ACP session recovery exhausted") || h.holders.opCount("launch") != 2 || h.holders.opCount("stop "+fresh) == 0 {
		t.Fatalf("bad retry cap: state=%+v ops=%v", h.state(id), h.holders.opList())
	}
	// A new logical turn has a fresh budget and cannot resume either dead sid.
	h.send(id, "new task after terminal failure")
	third := waitDeadACPReplacement(t, h, id, fresh)
	h.holders.out(third, acpFailureLine(agyPromptIDs(h, third)[0], -32602, "Session not found: "+third))
	fourth := waitDeadACPReplacement(t, h, id, third)
	finishDeadACPTurn(t, h, id, fourth, 0)
}

func TestACPDeadSessionCarriesSteersOnce(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	h.send(id, "urgent steered follow-up")
	h.steerHeld(id)
	h.runner.InboxChanged(id)
	eventually(t, "steer accepted by old session", func() bool { return len(agyPromptIDs(h, old)) == 2 })
	h.holders.out(old, acpFailureLine(agyPromptIDs(h, old)[0], -32603, "process serving this session exited unexpectedly"))
	fresh := waitDeadACPReplacement(t, h, id, old)
	if prompt := string(h.holders.acpInputs(fresh, "session/prompt")[0]); !strings.Contains(prompt, "urgent steered follow-up") {
		t.Fatalf("lost accepted steer: %s", prompt)
	}
	c := h.runner.conv(id)
	var pending int
	c.do(func() { pending = len(c.steered) })
	if pending != 0 {
		t.Fatal("recovered steer still awaits old prompt acknowledgement")
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
	if len(agyPromptIDs(h, fresh)) != 1 || len(h.record(id).Reports) != 0 {
		t.Fatal("accepted steer requeued as a second turn")
	}
}

func TestACPDeadSessionCarriesDrainedMail(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	c := h.runner.conv(id)
	accepted := false
	c.do(func() {
		accepted = c.steerMail(ClaimedMail{Text: "drained mailbox text", Sender: "worker-1"})
	})
	if !accepted {
		t.Fatal("mailbox steer was not accepted for write")
	}
	eventually(t, "mailbox steer accepted by old session", func() bool {
		return len(agyPromptIDs(h, old)) == 2
	})
	h.quiesce(id)

	deadID := h.record(id).SessionID
	promptID := agyPromptIDs(h, old)[0]
	h.holders.out(old, acpFailureLine(promptID, -32002, "Session not found: "+deadID))
	fresh := waitDeadACPReplacement(t, h, id, old)
	rec := h.record(id)
	if rec.SessionID == "" || rec.SessionID == deadID || rec.SessionID != "sid-"+fresh {
		t.Fatalf("dead SessionID was not replaced with a fresh binding: dead=%q fresh=%q record=%+v", deadID, fresh, rec)
	}
	prompt := string(h.holders.acpInputs(fresh, "session/prompt")[0])
	if !strings.Contains(prompt, "drained mailbox text") {
		t.Fatalf("accepted mailbox input was not replayed: %s", prompt)
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadControlInvalidatesEvenWhenCallerStopsFirst(t *testing.T) {
	h, f := deadACPFixture(t)
	var mu sync.Mutex
	fail := false
	base := h.holders.acp
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		mu.Lock()
		reject := fail && method == "session/set_mode"
		mu.Unlock()
		if reject {
			// The fake control hook hardcodes -32603. Write a precise -32602
			// response to this control's recorded id and keep the wrapper alive.
			lines := h.holders.inputs(holder, "")
			var req struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(lines[len(lines)-1]), &req)
			h.holders.out(holder, acpFailureLine(req.ID, -32602, "Session not found: "+holder))
			return "", "", false
		}
		return base(holder, method, params)
	}
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	mu.Lock()
	fail = true
	mu.Unlock()
	c := h.runner.conv(id)
	var controlErr error
	if !c.do(func() {
		controlErr = controlsFor(c.proc).setPermissionMode("plan")
		// Mirror applySettings: this drains Fatal before the loop handles it.
		c.stopProcess("")
	}) {
		t.Fatal("conversation loop stopped")
	}
	if controlErr == nil {
		t.Fatal("dead session control succeeded")
	}
	if rec := h.record(id); rec.SessionID != "" || rec.HolderID != "" || h.state(id).Process {
		t.Fatalf("zombie binding: %+v", rec)
	}
	mu.Lock()
	fail = false
	mu.Unlock()
	h.send(id, "work after dead control")
	fresh := waitDeadACPReplacement(t, h, id, old)
	if len(h.holders.acpInputs(fresh, "session/resume")) != 0 {
		t.Fatal("resumed dead control binding")
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadMapperSettlesBatchesWithoutTurnEnd(t *testing.T) {
	m := newAgyMapper("dead")
	m.promptSentText("ws-p-e-1", "original")
	replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.mapLine([]byte(`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"tool","name":"read_file","status":"in_progress"}}}`), replies)
	events := m.mapLine([]byte(acpFailureLine("ws-p-e-1", -32602, "Session not found: dead")), replies)
	fatal, batch := false, false
	for _, ev := range events {
		if ev.TurnEnd {
			t.Fatal("failed attempt committed a logical turn end")
		}
		fatal = fatal || ev.Fatal != nil
		batch = batch || ev.Live != nil && ev.Live.Kind == wslive.KindAgent && len(ev.Live.Batches) > 0
	}
	if !fatal || !batch || m.session() != "" {
		t.Fatalf("dead binding/batch not retired: %+v", events)
	}
}

type acpReaderDuringWrite struct {
	*acpRecordingChild
	m *acpMapper
}

func (c acpReaderDuringWrite) write(line []byte) error {
	// A real holder's reader must map output before delivering Input's
	// acknowledgement. Prove it can enter the mapper while write is pending.
	if !c.m.mu.TryLock() {
		return errors.New("holder reader blocked by prompt writer")
	}
	c.m.mu.Unlock()
	return c.acpRecordingChild.write(line)
}

func TestACPPromptWriteAllowsReaderProgress(t *testing.T) {
	m := newAgyMapper("healthy")
	sp := newStreamProcess(m, acpProtocol{})
	sp.child = acpReaderDuringWrite{acpRecordingChild: &acpRecordingChild{}, m: m}
	p := &acpProcess{streamProcess: sp, m: m, epoch: "test"}
	if err := p.Send("user input"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.steerCompaction("compact guidance"); err != nil {
		t.Fatal(err)
	}
}

func TestACPDeadRecoveryExcludesDroppedPrompts(t *testing.T) {
	m := newAgyMapper("dead")
	m.promptSentText("ws-p-e-1", "original")
	m.promptSentText("ws-p-e-2", "failed write requeued elsewhere")
	replies := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.mapLine([]byte(acpFailureLine("ws-p-e-1", -32602, "Session not found: dead")), replies)
	// The write can report failure after its response was mapped, before the
	// loop handles Fatal. The lazy recovery view must see that removal too.
	m.promptDropped("ws-p-e-2")
	if got := strings.Join(m.deadSession.acceptedInput(), "\n"); got != "original" {
		t.Fatalf("requeued input duplicated: %q", got)
	}
}

func TestACPDeadPersistedResumeStartsFreshOnce(t *testing.T) {
	h, f := deadACPFixture(t)
	base := h.holders.acp
	h.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		if method == "session/resume" {
			lines := h.holders.inputs(holder, "")
			var req struct {
				ID string `json:"id"`
			}
			_ = json.Unmarshal([]byte(lines[len(lines)-1]), &req)
			h.holders.out(holder, acpFailureLine(req.ID, -32602, "Session not found: persisted-dead-id"))
			return "", "", false
		}
		return base(holder, method, params)
	}
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	c := h.runner.conv(id)
	c.do(func() { c.stopProcess("") })
	h.send(id, "new work after dead persisted binding")
	fresh := waitDeadACPReplacement(t, h, id, old)
	if h.holders.opCount("launch") != 3 || len(h.holders.acpInputs(fresh, "session/resume")) != 0 {
		t.Fatalf("resume not bounded/fresh: %v", h.holders.opList())
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadWorkerRecoveryPublishesOnceAcrossDaemonRestart(t *testing.T) {
	h, got := workerRecoveryHarness(t, BackendAgy)
	id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	before := h.record(id)
	h.holders.out(old, acpFailureLine(agyPromptIDs(h, old)[0], -32603, "process serving this session exited unexpectedly"))
	fresh := waitDeadACPReplacement(t, h, id, old)
	if len(got.list()) != 0 {
		t.Fatal("recovery published an intermediate failure")
	}
	boundary := h.record(id)
	if !boundary.TurnOpen || boundary.TurnStartedAt != before.TurnStartedAt || boundary.WSKey != before.WSKey {
		t.Fatalf("worker logical boundary lost: before=%+v after=%+v", before, boundary)
	}
	prompt := agyPromptIDs(h, fresh)[0]
	h.runner.Close()
	h.holders.restart()
	h.startAt("http://127.0.0.1:1")
	wstestutil.Wait(t, "recovered worker rejoined", func() (bool, string) {
		c := h.runner.conv(id)
		ready := false
		if c != nil {
			c.do(func() { ready = !c.replaying && c.turn })
		}
		return ready, fmt.Sprintf("conv=%v ready=%v", c != nil, ready)
	})
	h.holders.out(fresh,
		`{"method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"recovered worker result"}}}}`,
		`{"jsonrpc":"2.0","id":"`+prompt+`","result":{"stopReason":"end_turn"}}`)
	wstestutil.Wait(t, "one terminal worker child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	if mails := got.list(); len(mails) != 1 {
		t.Fatalf("unexpected child mails = %+v", mails)
	}
	if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.env.Content != "recovered worker result" || m.hold != nil {
		t.Fatalf("worker completion mail = %+v", m)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "recovered worker result" {
		t.Fatalf("worker completion Wait = %+v, err=%v", res, err)
	}
	if rec, st := h.record(id), h.state(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
		t.Fatalf("worker completion state: rec=%+v st=%+v", rec, st)
	}
	if len(agyPromptIDs(h, fresh)) != 1 || h.holders.opCount("launch") != 2 {
		t.Fatal("rejoin duplicated the accepted continuation")
	}
}

func TestACPDeadSessionRejoinKillBeforeCensusRecoversAcceptedInput(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	h.send(id, "second accepted task with no model output yet")
	eventually(t, "second prompt accepted", func() bool { return len(agyPromptIDs(h, old)) == 2 })
	prompt := agyPromptIDs(h, old)[1]
	h.runner.Close()
	h.holders.restart()
	h.holders.out(old, acpFailureLine(prompt, -32602, "Session not found: "+old))
	var once sync.Once
	var fired atomic.Bool
	t.Cleanup(func() {
		t.Logf("checkReattach List hook fired=%v holder stops=%d", fired.Load(), h.holders.opCount("stop"))
		if !fired.Load() {
			t.Fatal("checkReattach never reached the forced census ordering")
		}
	})
	h.holders.mu.Lock()
	// Stop removes the old holder from the fake's map. Retain it to check
	// that recovery never writes another prompt to the committed session.
	oldHolder := h.holders.holders[old]
	oldHolder.holdFrom = uint64(len(oldHolder.ring))
	h.holders.scanHook = func() {
		h.holders.mu.Lock()
		h.holders.listHook = func() {
			var pcs [32]uintptr
			frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs[:])])
			for {
				frame, more := frames.Next()
				if strings.HasSuffix(frame.Function, ".(*conv).checkReattach") {
					// Reproduce holdersScanned -> c.do -> checkReattach: hold
					// the loop in its census while the live Fatal kills h1.
					once.Do(func() {
						fired.Store(true)
						h.holders.releaseHeld(old)
						wstestutil.Wait(t, "rejoined holder kill before census", func() (bool, string) {
							stops := h.holders.opCount("stop")
							return stops >= 1, fmt.Sprintf("holder stops=%d", stops)
						})
					})
					return
				}
				if !more {
					return
				}
			}
		}
		h.holders.mu.Unlock()
	}
	h.holders.mu.Unlock()
	h.startAt("http://127.0.0.1:1")
	fresh := waitDeadACPReplacement(t, h, id, old)
	prompts := h.holders.acpInputs(fresh, "session/prompt")
	if len(prompts) != 1 {
		t.Fatalf("fresh holder prompts=%d, want exactly 1", len(prompts))
	}
	if wire := string(prompts[0]); !strings.Contains(wire, "second accepted task with no model output yet") {
		t.Fatalf("reattached prompt lost accepted input: %s", wire)
	}
	h.holders.mu.Lock()
	oldInputs := append([]string(nil), oldHolder.inputs...)
	h.holders.mu.Unlock()
	oldPrompts := 0
	for _, line := range oldInputs {
		if jsonAt(json.RawMessage(line), "method") == "session/prompt" {
			oldPrompts++
		}
	}
	if oldPrompts != 2 {
		t.Fatalf("old holder prompts=%d, want exactly 2", oldPrompts)
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadSessionWhileDaemonAbsentRecoversAcceptedInput(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	h.send(id, "second accepted task with no model output yet")
	eventually(t, "second prompt accepted", func() bool { return len(agyPromptIDs(h, old)) == 2 })
	prompt := agyPromptIDs(h, old)[1]
	h.runner.Close()
	h.holders.restart()
	// No model content was emitted, and no daemon consumed the failure yet.
	h.holders.out(old, acpFailureLine(prompt, -32602, "Session not found: "+old))
	h.startAt("http://127.0.0.1:1")
	fresh := waitDeadACPReplacement(t, h, id, old)
	if wire := string(h.holders.acpInputs(fresh, "session/prompt")[0]); !strings.Contains(wire, "second accepted task with no model output yet") {
		t.Fatalf("reattached prompt lost accepted input: %s", wire)
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

// TestACPDeadSessionCloseDuringAcceptedPromptWrite forces the daemon-absent
// test's first window: Close begins while the loop is still inside the
// accepted prompt's holder write, so the rest of that send step (the record
// and the transcript ring) runs against a closing runner. The prompt the
// holder took must still reach the fresh session after the restart.
func TestACPDeadSessionCloseDuringAcceptedPromptWrite(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.holders.mu.Lock()
	h.holders.onInput = func(holder string, data []byte, _ bool) {
		if holder == old && strings.Contains(string(data), `"session/prompt"`) {
			once.Do(func() { close(entered); <-release })
		}
	}
	h.holders.mu.Unlock()
	// Not h.send: its quiesce would wait on the loop this test holds.
	if _, err := h.runner.Send(id, "second accepted task with no model output yet"); err != nil {
		t.Fatalf("Send: %v", err)
	}
	wait(t, "the loop to write the accepted prompt", entered)
	closed := make(chan struct{})
	go func() {
		h.runner.Close()
		close(closed)
	}()
	wstestutil.WaitFor(t, 0, "Close to begin", func() (bool, string) {
		h.runner.mu.Lock()
		defer h.runner.mu.Unlock()
		return h.runner.closing, "the runner is not closing yet"
	})
	close(release)
	wait(t, "Close to return", closed)
	h.holders.mu.Lock()
	h.holders.onInput = nil
	h.holders.mu.Unlock()
	prompts := agyPromptIDs(h, old)
	if len(prompts) != 2 {
		t.Fatalf("prompts before the restart = %v, want the finished and the accepted one", prompts)
	}
	// Close returned: the accepted input's ring entry is already on disk,
	// not left to a later flush.
	durable := false
	for _, record := range readConvRing(t, h.dir, id) {
		if record.Kind == wslive.RingUser && strings.Contains(record.Text, "second accepted task with no model output yet") {
			durable = true
		}
	}
	if !durable {
		t.Fatal("Close returned before the accepted input's ring entry was written")
	}
	h.holders.restart()
	h.holders.out(old, acpFailureLine(prompts[1], -32602, "Session not found: "+old))
	h.startAt("http://127.0.0.1:1")
	fresh := waitDeadACPReplacement(t, h, id, old)
	if wire := string(h.holders.acpInputs(fresh, "session/prompt")[0]); !strings.Contains(wire, "second accepted task with no model output yet") {
		t.Fatalf("reattached prompt lost the input accepted while Close began: %s", wire)
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadRPCReplayReconstructsCommittedEnd(t *testing.T) {
	m := newAgyMapper("dead")
	m.promptSentText("ws-p-e-1", "already settled by an older daemon")
	events := m.mapLine([]byte(acpFailureLine("ws-p-e-1", -32602, "Session not found: dead")), silentReplies{})
	ended := false
	for _, ev := range events {
		if ev.Fatal != nil {
			t.Fatal("committed failure replay would retry the old logical turn")
		}
		ended = ended || ev.TurnEnd
	}
	if !ended || m.session() != "" || m.deadSession == nil {
		t.Fatal("replay lost committed end or invalid binding")
	}
}

func TestACPDeadCommittedReplayDrainsQueuedReport(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	finishDeadACPTurn(t, h, id, old, 0)
	c := h.runner.conv(id)
	c.do(func() {
		// Reconstruct the pre-fix daemon's committed failure plus a still-live
		// wrapper, with a report that arrived during rejoin. No work is open.
		p := c.proc.(*acpProcess)
		p.m.mu.Lock()
		p.m.sessionID = ""
		p.m.deadSession = &acpDeadSessionError{message: "legacy committed dead session", replayed: true}
		p.m.mu.Unlock()
		c.replaying = true
		c.update(func(rec *Record) { rec.Reports = []string{"report queued during rejoin"} })
		c.replayDone(false)
	})
	fresh := waitDeadACPReplacement(t, h, id, old)
	if prompt := string(h.holders.acpInputs(fresh, "session/prompt")[0]); !strings.Contains(prompt, "report queued during rejoin") || !strings.Contains(prompt, "ws-restore") {
		t.Fatalf("replay stranded queued report/restore: %s", prompt)
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
	if h.state(id).Error != "" {
		t.Fatalf("resurfaced committed failure: %s", h.state(id).Error)
	}
}

func TestACPDeadLiveFailureAfterReplayKeepsBufferedEvidence(t *testing.T) {
	h, f := deadACPFixture(t)
	id, old := startDeadACPLead(t, h, f)
	prompt := agyPromptIDs(h, old)[0]
	c := h.runner.conv(id)
	c.do(func() {
		// Hold runner consumption while the holder reader maps the entire tail.
		// At ReplayDone, deadSession is already visible, but its live Fatal is
		// ordered after the reply and completed tool in this buffered channel.
		c.replaying = true
		p := c.proc.(*acpProcess)
		p.deliver(Event{ReplayDone: true})
		p.feed([]byte(`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"buffered reply survived"}}}}`), 0, false)
		p.feed([]byte(`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"buffered-done","name":"write_file","status":"completed","args":{"path":"buffered-completion.txt"}}}}`), 0, false)
		p.feed([]byte(acpFailureLine(prompt, -32602, "Session not found: "+old)), 0, false)
	})
	fresh := waitDeadACPReplacement(t, h, id, old)
	wire := string(h.holders.acpInputs(fresh, "session/prompt")[0])
	for _, want := range []string{"buffered reply survived", "write_file", "buffered-completion.txt"} {
		if !strings.Contains(wire, want) {
			t.Errorf("post-ReplayDone evidence %q discarded before recovery: %s", want, wire)
		}
	}
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestACPDeadWorkerAfterNativeCompactionKeepsTask(t *testing.T) {
	for _, rejoin := range []bool{false, true} {
		t.Run(fmt.Sprintf("rejoin=%v", rejoin), func(t *testing.T) {
			h, got := workerRecoveryHarness(t, BackendAgy)
			id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
			c := h.runner.conv(id)
			const initial = "Implement the original worker assignment and verify the result."
			const latest = "Preserve the existing public interface."
			const evidence = "checkpoint before native compaction: completed the schema audit"
			c.do(func() {
				c.update(func(rec *Record) {
					rec.InitialPrompt, rec.LatestInstruction = initial, latest
				})
				c.apply(wslive.Event{Kind: wslive.KindReply, Text: evidence, Final: true})
				c.compactResume = true
				// Native lifecycle success writes RingCompact and queues a restore;
				// the original prompt's end dispatches the ordinary continuation.
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}})
				c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}})
			})
			h.holders.out(old, `{"jsonrpc":"2.0","id":"`+agyPromptIDs(h, old)[0]+`","result":{"stopReason":"end_turn"}}`)
			wstestutil.Wait(t, "continuation after native compaction", func() (bool, string) {
				n := len(agyPromptIDs(h, old))
				return n == 2, fmt.Sprintf("prompts=%d", n)
			})
			h.quiesce(id)
			continuation := string(h.holders.acpInputs(old, "session/prompt")[1])
			if !strings.Contains(continuation, "Continue the work that was pending.") || strings.Contains(continuation, initial) {
				t.Fatalf("fixture must resume without repeating the original assignment: %s", continuation)
			}
			prompt := agyPromptIDs(h, old)[1]
			if rejoin {
				h.runner.Close()
				h.holders.restart()
				h.startAt("http://127.0.0.1:1")
				wstestutil.Wait(t, "native continuation rejoined", func() (bool, string) {
					ready := false
					c := h.runner.conv(id)
					if c != nil {
						c.do(func() { ready = !c.replaying && c.turn })
					}
					return ready, fmt.Sprintf("conv=%v ready=%v", c != nil, ready)
				})
			}
			h.holders.out(old, acpFailureLine(prompt, -32602, "Session not found: "+old))
			fresh := waitDeadACPReplacement(t, h, id, old)
			var restored struct {
				Prompt []struct{ Text string } `json:"prompt"`
			}
			if err := json.Unmarshal(h.holders.acpInputs(fresh, "session/prompt")[0], &restored); err != nil {
				t.Fatal(err)
			}
			if len(restored.Prompt) != 1 {
				t.Fatalf("restored prompt = %+v", restored)
			}
			wire := restored.Prompt[0].Text
			for _, want := range []string{"<ws-restore", "<compaction-checkpoint", initial, latest, evidence} {
				if !strings.Contains(wire, want) {
					t.Errorf("native compaction recovery lost %q: %s", want, wire)
				}
			}
			if len(got.list()) != 0 {
				t.Fatal("native continuation recovery published an intermediate report")
			}
			finishDeadACPTurn(t, h, id, fresh, 0)
			wstestutil.Wait(t, "one completed worker child mail", func() (bool, string) {
				mails := got.lead()
				return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
			})
			if mails := got.list(); len(mails) != 1 {
				t.Fatalf("unexpected child mails = %+v", mails)
			}
			if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.env.Content != "(no final message)" || m.hold != nil {
				t.Fatalf("worker child mail = %+v", m)
			}
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			if res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone {
				t.Fatalf("worker Wait = %+v, err=%v", res, err)
			}
			if rec, st := h.record(id), h.state(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
				t.Fatalf("worker state: rec=%+v st=%+v", rec, st)
			}
		})
	}
}
