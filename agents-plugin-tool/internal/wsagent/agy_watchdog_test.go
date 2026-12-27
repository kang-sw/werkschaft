package wsagent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestAgyActivityCallbackOnSettledHostedChildTurn(t *testing.T) {
	previous := suiteBackend
	suiteBackend = BackendAgy
	t.Cleanup(func() { suiteBackend = previous })

	var calls atomic.Int64
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	h.config.AgyActivity = func() { calls.Add(1) }
	h.start()
	id := h.spawn("work", leadParent).ID
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	eventually(t, "agy activity callback", func() bool { return calls.Load() == 1 })

	c := h.runner.conv(id)
	c.do(func() {
		c.handle(Event{TurnStart: true, Replay: true})
		c.handle(Event{TurnEnd: true, Replay: true})
	})
	if got := calls.Load(); got != 1 {
		t.Fatalf("replayed turn end raised %d activity callbacks, want 1 total", got)
	}
}

func TestAgyActivityCallbackSkipsWatchdogContinuedTurnEnd(t *testing.T) {
	var calls atomic.Int64
	h, timers, _ := agyWatchdogHarnessWithRetries(t, "45", "1")
	h.runner.Close()
	h.config.AgyActivity = func() { calls.Add(1) }
	h.start()
	_, p := startAgyWatchdogTurn(t, h, false)

	fireWatchdog(t, timers, 0)
	eventually(t, "retry interrupt", func() bool { return procInterrupts(p) == 1 })
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("retry prompt = %q, want continue", sent)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("watchdog-continued turn end raised %d activity callbacks", got)
	}
	p.reply("done")
	eventually(t, "settled agy activity callback", func() bool { return calls.Load() == 1 })
}

func TestAgyActivityCallbackSkipsCompactCommandTurn(t *testing.T) {
	var calls atomic.Int64
	h, _, _ := agyWatchdogHarness(t, "45")
	h.runner.Close()
	h.config.AgyActivity = func() { calls.Add(1) }
	h.start()
	id, p := startAgyWatchdogTurn(t, h, false)
	p.reply("done")
	eventually(t, "ordinary agy activity callback", func() bool { return calls.Load() == 1 })
	c := h.runner.conv(id)
	c.do(func() {})
	calls.Store(0)

	key := h.record(id).WSKey
	resume := false
	if result := h.runner.Compact(key, "", &resume); result.Status != "queued" {
		t.Fatalf("compact result = %+v", result)
	}
	if sent := p.nextSent(t); sent != "/compact" {
		t.Fatalf("compact command = %q, want /compact", sent)
	}
	p.reply("compacted")
	c.do(func() {})
	if got := calls.Load(); got != 0 {
		t.Fatalf("compact command turn raised %d activity callbacks", got)
	}
}

func TestAgyActivityCallbackSkipsNonAgyTurn(t *testing.T) {
	t.Parallel()
	var calls atomic.Int64
	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	h.config.AgyActivity = func() { calls.Add(1) }
	h.start()
	id := h.create("chat").ID
	if _, err := h.runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	p.reply("done")
	eventually(t, "non-agy idle", func() bool { return h.state(id).Status == StatusIdle })
	c := h.runner.conv(id)
	c.do(func() {})
	if got := calls.Load(); got != 0 {
		t.Fatalf("non-agy turn raised %d activity callbacks", got)
	}
}

func agyWatchdogHarness(t *testing.T, timeoutSeconds string) (*harness, *leverTimers, *reports) {
	return agyWatchdogHarnessWithRetries(t, timeoutSeconds, "1")
}

func agyWatchdogHarnessWithRetries(t *testing.T, timeoutSeconds, retries string) (*harness, *leverTimers, *reports) {
	return agyWatchdogHarnessWithSilence(t, timeoutSeconds, retries, true)
}

func agyWatchdogHarnessWithSilence(t *testing.T, timeoutSeconds, retries string, silence bool) (*harness, *leverTimers, *reports) {
	t.Helper()
	previousSilence := agySilenceWatchdogEnabled
	agySilenceWatchdogEnabled = silence
	t.Cleanup(func() { agySilenceWatchdogEnabled = previousSilence })
	previous := suiteBackend
	suiteBackend = BackendAgy
	t.Cleanup(func() { suiteBackend = previous })

	h := newHarness(t, map[string]string{"chat": chatProfile})
	h.runner.Close()
	reg := h.config.Backends[BackendAgy]
	reg.Catalog = AgyCatalog()
	h.config.Backends[BackendAgy] = reg
	writeStructured(t, filepath.Join(h.root, ".ws-workflow", "config.json"), map[string]string{
		ProfilePrefix + "chat": strings.Replace(chatProfile, `"backend":"claude"`, `"backend":"agy"`, 1),
	})
	resolver := wsconfig.NewResolver(h.config.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyModelWaitTimeoutSeconds, timeoutSeconds, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	if retries != "" {
		if err := resolver.Set(wsconfig.ItemAgyModelWaitRetries, retries, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	timers := &leverTimers{}
	got := &reports{h: h}
	h.config.Timer = timers.start
	h.config.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
	h.config.ChildMail = got.add
	h.start()
	return h, timers, got
}

func waitAgyWatchdogChildMail(t *testing.T, h *harness, got *reports, id string) (capturedChildMail, TurnResult) {
	t.Helper()
	wstestutil.Wait(t, "agy child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	m := got.lead()[0]
	if m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id {
		t.Fatalf("agy child mail envelope = %+v", m)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	res, err := h.runner.Wait(ctx, id, time.Until(wstestutil.WaitDeadline(t)))
	if err != nil {
		t.Fatalf("Wait(%s): %v", id, err)
	}
	rec := h.record(id)
	st := h.state(id)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != res.Status || st.Holding {
		t.Fatalf("settled watchdog state mismatch: rec=%+v st=%+v res=%+v", rec, st, res)
	}
	return m, res
}

func startAgyWatchdogTurn(t *testing.T, h *harness, withParent bool) (string, *fakeProc) {
	t.Helper()
	id := h.create("chat").ID
	if withParent {
		c := h.runner.conv(id)
		c.do(func() {
			parent := leadParent
			c.update(func(rec *Record) { rec.Parent = &parent })
		})
	}
	if _, err := h.runner.Send(id, "work"); err != nil {
		t.Fatal(err)
	}
	p := h.backend.waitProc(t, 0)
	p.nextSent(t)
	return id, p
}

func procInterrupts(p *fakeProc) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.interrupts
}

func fireWatchdog(t *testing.T, timers *leverTimers, index int) {
	t.Helper()
	eventually(t, "watchdog timer", func() bool {
		started, _ := timers.counts()
		return started > index
	})
	timers.fire(t, index)
}

const agyIdleTimeoutChunk = `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n⚠ API error (attempt 1): stream idle timeout\n"}}}}`

func feedAgyWatchdogLines(m *agyMapper, p *fakeProc, lines ...string) {
	for _, line := range lines {
		for _, ev := range m.mapLine([]byte(line), nopReplies{}) {
			p.events <- ev
		}
	}
}

func TestAgyTerminalFailureSettlesWithoutContinue(t *testing.T) {
	setLookPath(t, func(file string) (string, error) { return file, nil })
	for _, tc := range []struct {
		name, timeout, response, wantError string
		replay                             bool
	}{
		{"unarmed", "0", `"result":{"stopReason":"end_turn"}`, "⚠ API error (attempt 1): stream idle timeout", false},
		{"replayed", "0", `"result":{"stopReason":"end_turn"}`, "⚠ API error (attempt 1): stream idle timeout", true},
		{"cancelled", "45", `"result":{"stopReason":"cancelled"}`, "⚠ API error (attempt 1): stream idle timeout", false},
		{"stopped", "45", `"result":{"stopReason":"refusal"}`, "agy stopped the turn: refusal", false},
		{"rpc-error", "45", `"error":{"code":-32603,"message":"provider disconnected"}`, "agy: provider disconnected", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, _, got := agyWatchdogHarnessWithSilence(t, tc.timeout, "3", false)
			id, p := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "work", Tier: "agy.small", Authority: "read-only"})
			m := newAgyMapper("s")
			response := `{"jsonrpc":"2.0","id":"ws-p-watchdog-1",` + tc.response + `}`
			if tc.replay {
				c := h.runner.conv(id)
				c.do(func() {
					c.replaying = true
					for _, line := range []string{agyIdleTimeoutChunk, response} {
						for _, ev := range m.mapLine([]byte(line), silentReplies{}) {
							ev.Replay, ev.Seq = true, c.rec.TurnStartSeq+1
							c.handle(ev)
						}
					}
					c.replayDone(false)
				})
			} else {
				m.promptSent("ws-p-watchdog-1")
				feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk, response)
			}
			mail, res := waitAgyWatchdogChildMail(t, h, got, id)
			wantError := "[stream idle timeout] " + tc.wantError
			wantMessage := "\n⚠ API error (attempt 1): stream idle timeout\n"
			wantMail := "turn " + TurnFailed + ": " + wantError + "\n\n" + wantMessage
			if mail.env.Content != wantMail || res.Status != TurnFailed || res.Error != wantError || res.Message != wantMessage {
				t.Fatalf("terminal failure mail=%+v wait=%+v", mail, res)
			}
			dir := wsdashboard.SessionDir(h.dir, id)
			rec := h.record(id)
			if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
				t.Fatalf("failed turn was not stored: %+v", rec)
			}
			if len(p.sent) != 0 || procInterrupts(p) != 0 {
				t.Fatal("terminal failure triggered an interrupt or continue")
			}
			if !tc.replay {
				rows, err := wslive.ReadRing(wslive.RingDir(dir))
				if err != nil {
					t.Fatal(err)
				}
				if !slices.ContainsFunc(rows, func(row wslive.RingRecord) bool { return row.Kind == wslive.RingTurn && row.Reason == "error" }) {
					t.Fatalf("turn ring has no failed turn: %+v", rows)
				}
			}
		})
	}
}

func TestAgyTerminalFailureSurvivesCancelledRetryBackoff(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	h.runner.Close()
	h.config.AgyModelWaitBackoff = func(int) time.Duration { return time.Second }
	h.start()
	id, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"ws-p-watchdog-1"}`)
	wstestutil.Wait(t, "retry backoff timer", func() (bool, string) {
		started, _ := timers.counts()
		return started == 4, fmt.Sprintf("started=%d", started)
	})
	c := h.runner.conv(id)
	c.do(func() {
		// The timer may be selected before the loop handles the newer input.
		c.cancelModelWaitBackoffForInput()
		c.modelWaitBackoffTimedOut()
	})
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": [stream idle timeout] ") || res.Status != TurnFailed || !strings.HasPrefix(res.Error, "[stream idle timeout] ") || len(p.sent) != 0 {
		t.Fatalf("failure with cancelled backoff mail=%+v wait=%+v", mail, res)
	}
}

// TestAgyContinueCrossingAReleaseIsNoAttempt: an agy turn's model stream
// stalled and its automatic continue waits out its backoff when a release
// notice ends the conversation's binding. The continue's last check, which
// shares the notice's fence (admitInput), refuses it: nothing is sent, the
// attempt is not counted, the turn does not fail and the process keeps
// running.
func TestAgyContinueCrossingAReleaseIsNoAttempt(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	h.runner.Close()
	h.config.AgyModelWaitBackoff = func(int) time.Duration { return time.Second }
	h.start()
	id, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"ws-p-watchdog-1"}`)
	eventually(t, "retry backoff timer", func() bool {
		started, _ := timers.counts()
		return started == 4
	})
	c := h.runner.conv(id)
	c.noteReleased(h.root)
	var retries int
	var failErr string
	c.do(func() {
		c.modelWaitBackoffTimedOut()
		retries, failErr = c.modelWaitRetries, c.modelWaitFailErr
	})
	noTurnSent(t, p, "an automatic continue crossing a release")
	if retries != 0 || failErr != "" {
		t.Fatalf("a refused continue counted as an attempt: retries=%d failure=%q", retries, failErr)
	}
	if reports := got.lead(); len(reports) != 0 {
		t.Fatalf("a refused continue failed the turn: %+v", reports)
	}
	if p.isClosed() {
		t.Fatal("a release never stops a process")
	}
}

func TestAgyTerminalFailureSurvivesInterruptTimeout(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	id, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk)
	fireWatchdog(t, timers, 2)
	fireWatchdog(t, timers, 3)
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": [stream idle timeout] ") || res.Status != TurnFailed || !strings.HasPrefix(res.Error, "[stream idle timeout] ") || !p.isClosed() {
		t.Fatalf("failure after interrupt timeout mail=%+v wait=%+v", mail, res)
	}
}

func exhaustSingleAgyWatchdogRetry(t *testing.T, timers *leverTimers, p *fakeProc) {
	t.Helper()
	fireWatchdog(t, timers, 0)
	eventually(t, "retry interrupt", func() bool { return procInterrupts(p) == 1 })
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("retry prompt = %q, want continue", sent)
	}
	fireWatchdog(t, timers, 2)
	eventually(t, "exhaustion interrupt", func() bool { return procInterrupts(p) == 2 })
}

func agyWatchdogDiagnosticCount(t *testing.T, h *harness, id, diagnostic string) int {
	t.Helper()
	c := h.runner.conv(id)
	c.do(func() {})
	records := readEventually(t, "watchdog diagnostic in the ring", func() ([]wslive.RingRecord, error) {
		return wslive.ReadRing(wslive.RingDir(wsdashboard.SessionDir(h.dir, id)))
	})
	count := 0
	for _, record := range records {
		if record.Kind == wslive.RingReply && record.Text == diagnostic {
			count++
		}
	}
	return count
}

// The built-in retry budget is spent inside one logical turn. Each silent
// interval is cancelled before continue is sent, and the turn fails visibly
// after exactly the configured number of attempts.
func TestAgyModelWaitWatchdogRetriesConfiguredBudgetAndReportsExhaustion(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithRetries(t, "45", "")
	id, p := startAgyWatchdogTurn(t, h, true)

	for attempt := 1; attempt <= DefaultAgyModelWaitRetries; attempt++ {
		fireWatchdog(t, timers, (attempt-1)*2)
		wstestutil.Wait(t, "retry interrupt", func() (bool, string) {
			n := procInterrupts(p)
			return n == attempt, fmt.Sprintf("interrupts=%d", n)
		})
		if st := h.state(id); st.Status != StatusRunning {
			t.Fatalf("attempt %d closed the logical turn while cancellation landed: %+v", attempt, st)
		}
		p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
		if sent := p.nextSent(t); sent != "continue" {
			t.Fatalf("attempt %d prompt = %q, want continue", attempt, sent)
		}
		if st := h.state(id); st.Status != StatusRunning || len(got.lead()) != 0 {
			t.Fatalf("attempt %d left the logical turn: state=%+v mails=%+v", attempt, st, got.lead())
		}
	}

	fireWatchdog(t, timers, DefaultAgyModelWaitRetries*2)
	wstestutil.Wait(t, "exhaustion interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == DefaultAgyModelWaitRetries+1, fmt.Sprintf("interrupts=%d", n)
	})
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	wantErr := "agy model stream stalled for 45s after 3 automatic continue attempts"
	wantDiag := "ws: agy stalled; sent 3 automatic continue attempts, all failed. Failure classes: no-event silence."
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": "+wantErr) || !strings.Contains(mail.env.Content, wantDiag) {
		t.Fatalf("exhausted child mail = %+v", mail)
	}
	if res.Status != TurnFailed || res.Error != wantErr || !strings.Contains(res.Message, wantDiag) {
		t.Fatalf("exhausted Wait = %+v", res)
	}
}

func TestAgyModelWaitWatchdogZeroRetriesDisablesAutomaticContinue(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithRetries(t, "45", "0")
	id, p := startAgyWatchdogTurn(t, h, true)

	fireWatchdog(t, timers, 0)
	wstestutil.Wait(t, "zero-budget interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	wantErr := "agy model stream stalled for 45s after 0 automatic continue attempts"
	wantMsg := "automatic continue retries are disabled (0 attempts configured)"
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": "+wantErr) || !strings.Contains(mail.env.Content, wantMsg) {
		t.Fatalf("zero-budget child mail = %+v", mail)
	}
	if res.Status != TurnFailed || res.Error != wantErr || !strings.Contains(res.Message, wantMsg) {
		t.Fatalf("zero-budget Wait = %+v", res)
	}
	if queued := len(p.sent); queued != 0 {
		t.Fatalf("zero retry budget sent %d continue prompts", queued)
	}
}

func TestAgyModelWaitWatchdogPublishesExhaustionToHostedLeadConversation(t *testing.T) {
	previousSilence := agySilenceWatchdogEnabled
	agySilenceWatchdogEnabled = true
	t.Cleanup(func() { agySilenceWatchdogEnabled = previousSilence })
	h, f := newAgyLeadHarness(t)
	timers := &leverTimers{}
	timeout, retries := 45, 1
	h.opts.Timer = timers.start
	h.opts.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
	h.opts.AgyModelWaitTimeoutSeconds = &timeout
	h.opts.AgyModelWaitRetries = &retries
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "work")
	holder := h.holder(id)
	eventually(t, "hosted lead first prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })

	// The fired tick reaches the loop asynchronously; answer cancelled only
	// once the watchdog's session/cancel shows it took the tick, or the
	// answer lands as a plain aborted turn with no retry to make.
	fireWatchdog(t, timers, 0)
	eventually(t, "hosted lead first cancel", func() bool { return agyCancels(h, holder) == 1 })
	ids := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[0]+`"}`)
	eventually(t, "hosted lead continue prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	fireWatchdog(t, timers, 2)
	eventually(t, "hosted lead second cancel", func() bool { return agyCancels(h, holder) == 2 })
	ids = agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[1]+`"}`)
	h.idle(id)

	const diagnostic = "ws: agy stalled; sent 1 automatic continue attempts, all failed. Failure classes: no-event silence."
	if replies := ringTexts(h.ring(id), wslive.RingReply); !slices.Contains(replies, diagnostic) {
		t.Fatalf("hosted lead replies = %q, want visible diagnostic %q", replies, diagnostic)
	}
	if st := h.state(id); !strings.Contains(st.Error, "after 1 automatic continue attempts") {
		t.Fatalf("hosted lead state = %+v", st)
	}
}

// A hosted agy lead with the short cutoff disabled takes an in-band failure to the
// automatic continue: the drain cancels the prompt, and the cancelled
// prompt's answer sends continue on the same session.
func TestAgyModelWaitInBandFailureContinuesHostedLeadTurn(t *testing.T) {
	t.Parallel()
	if agySilenceWatchdogEnabled {
		t.Fatal("silence watchdog must be off by default")
	}
	h, f := newAgyLeadHarness(t)
	if reg := h.opts.Backends[BackendAgy]; reg.crossHarnessRefusal != "" {
		t.Fatalf("fixture is not the shipped cross-harness posture: %+v", reg)
	}
	timers := &leverTimers{}
	h.opts.Timer = timers.start
	h.opts.AgyModelWaitBackoff = func(int) time.Duration { return 0 }
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "work")
	holder := h.holder(id)
	eventually(t, "hosted lead first prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })
	h.holders.out(holder, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n⚠ API error (attempt 1): stream idle timeout\n"}}}}`)
	fireWatchdog(t, timers, 2) // the in-band failure drain
	eventually(t, "hosted lead cancel", func() bool { return len(h.holders.acpInputs(holder, "session/cancel")) == 1 })
	ids := agyPromptIDs(h, holder)
	h.holders.out(holder, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"`+ids[0]+`"}`)
	eventually(t, "hosted lead continue prompt", func() bool { return len(agyPromptIDs(h, holder)) == 2 })
	prompts := h.holders.acpInputs(holder, "session/prompt")
	if retry := prompts[1]; acpField(t, retry, "sessionId") != "agy-s1" || !strings.Contains(string(retry), `"continue"`) {
		t.Fatalf("continue prompt = %s", retry)
	}
	if st := h.state(id); st.Status != StatusRunning {
		t.Fatalf("the logical turn ended at the retry: %+v", st)
	}
}

func TestAgyQuotaFailureSettlesWithoutPromptResponse(t *testing.T) {
	t.Parallel()
	h, f := newAgyLeadHarness(t)
	timers := &leverTimers{}
	h.opts.Timer = timers.start
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemAgyStallLogCheck, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	h.startAt("http://127.0.0.1:1")
	id := h.lead(BackendAgy, LeadOptions{}).ID
	f.replyID = id
	h.send(id, "work")
	holder := h.holder(id)
	eventually(t, "hosted lead first prompt", func() bool { return len(agyPromptIDs(h, holder)) == 1 })

	const failure = "⚠ API error (attempt 1): HTTP 429 RESOURCE_EXHAUSTED: model quota exceeded"
	h.holders.out(holder, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n`+failure+`\n"}}}}`)
	eventually(t, "anchored quota failure arms a drain", func() bool {
		started, _ := timers.counts()
		return started == 3
	})
	timers.mu.Lock()
	delay := timers.durs[2]
	timers.mu.Unlock()
	if delay != modelFailureDrain {
		t.Fatalf("quota failure drain = %v, want %v", delay, modelFailureDrain)
	}
	timers.fire(t, 2)

	eventually(t, "quota failure settles without a prompt response", func() bool {
		st := h.state(id)
		return !st.Process && st.Status != StatusRunning && st.Failure != nil && st.Failure.Kind == wslive.NoticeUsageLimit
	})
	if got := h.state(id).Failure.Text; got != failure {
		t.Fatalf("usage-limit notice = %q, want %q", got, failure)
	}

}

func TestAgyModelWaitWatchdogForceStopsWhenInterruptIsIgnored(t *testing.T) {
	// Exercise the shipped default-three budget: a cancellation that never
	// lands must still fail on its own grace timer before any retry can start.
	h, timers, got := agyWatchdogHarnessWithRetries(t, "45", "")
	id, p := startAgyWatchdogTurn(t, h, true)

	fireWatchdog(t, timers, 0)
	wstestutil.Wait(t, "first interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	wstestutil.Wait(t, "cancel grace timer", func() (bool, string) {
		started, _ := timers.counts()
		return started == 2, fmt.Sprintf("started=%d", started)
	})
	timers.mu.Lock()
	grace := timers.durs[1]
	timers.mu.Unlock()
	if grace != modelWaitCancelGrace {
		t.Fatalf("cancel grace = %v, want %v", grace, modelWaitCancelGrace)
	}

	// The fake deliberately ignores Interrupt and never emits TurnEnd.
	timers.fire(t, 1)
	wstestutil.Wait(t, "force-stopped process", func() (bool, string) {
		closed := p.isClosed()
		return closed, fmt.Sprintf("closed=%v", closed)
	})
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	const wantErr = "agy model stream did not stop within 5s after interrupt"
	if mail.env.Content != "turn "+TurnFailed+": "+wantErr || res.Status != TurnFailed || res.Error != wantErr {
		t.Fatalf("cancel-grace mail=%+v wait=%+v", mail, res)
	}
	mark := h.record(id).LastTurn.Mark

	// A holder may still deliver its EOF and an already-buffered cancelled
	// TurnEnd after stopProcess settled the child. Run those exact handlers in
	// order and prove the turn fence makes both stale events idempotent.
	c := h.runner.conv(id)
	c.do(func() {
		c.processExited()
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	})
	if mails := got.lead(); len(mails) != 1 {
		t.Fatalf("late EOF/TurnEnd produced %d parent mails: %+v", len(mails), mails)
	}
	if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || rec.LastTurn.Mark != mark {
		t.Fatalf("late EOF/TurnEnd unsettled or duplicated the child settlement: %+v", rec)
	}
}

func TestAgyModelWaitWatchdogExhaustionPublishesDiagnosticOnEOF(t *testing.T) {
	h, timers, got := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, true)
	exhaustSingleAgyWatchdogRetry(t, timers, p)

	// The exhausted prompt exits without TurnEnd after accepting the interrupt.
	p.exit()
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)

	const diagnostic = "ws: agy stalled; sent 1 automatic continue attempts, all failed. Failure classes: no-event silence."
	const wantErr = "agy model stream stalled for 45s after 1 automatic continue attempts"
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": "+wantErr) || strings.Count(mail.env.Content, diagnostic) != 1 {
		t.Fatalf("EOF exhaustion mail = %+v", mail)
	}
	if res.Status != TurnFailed || res.Error != wantErr || strings.Count(res.Message, diagnostic) != 1 {
		t.Fatalf("EOF exhaustion Wait = %+v", res)
	}

	// A buffered TurnEnd after EOF must not publish or mail the turn again.
	c := h.runner.conv(id)
	c.do(func() { c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted}) })
	if mails := got.lead(); len(mails) != 1 {
		t.Fatalf("EOF plus late TurnEnd produced %d parent mails: %+v", len(mails), mails)
	}
	if count := agyWatchdogDiagnosticCount(t, h, id, diagnostic); count != 1 {
		t.Fatalf("EOF plus late TurnEnd published %d exhaustion diagnostics", count)
	}
}

func TestAgyModelWaitWatchdogExhaustionPublishesDiagnosticOnGraceForceStop(t *testing.T) {
	h, timers, got := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, true)
	exhaustSingleAgyWatchdogRetry(t, timers, p)

	// The exhausted prompt ignores the interrupt, so the bounded grace force-
	// stops it without a TurnEnd from the backend.
	fireWatchdog(t, timers, 3)
	wstestutil.Wait(t, "force-stopped exhausted process", func() (bool, string) {
		closed := p.isClosed()
		return closed, fmt.Sprintf("closed=%v", closed)
	})
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)

	const diagnostic = "ws: agy stalled; sent 1 automatic continue attempts, all failed. Failure classes: no-event silence."
	const wantErr = "agy model stream stalled for 45s after 1 automatic continue attempts and did not stop within 5s after interrupt"
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": "+wantErr) || strings.Count(mail.env.Content, diagnostic) != 1 {
		t.Fatalf("grace exhaustion mail = %+v", mail)
	}
	if res.Status != TurnFailed || res.Error != wantErr || strings.Count(res.Message, diagnostic) != 1 {
		t.Fatalf("grace exhaustion Wait = %+v", res)
	}

	// EOF and a buffered TurnEnd may still arrive after stopProcess settled the
	// turn; both must remain idempotent.
	c := h.runner.conv(id)
	c.do(func() {
		c.processExited()
		c.handle(Event{TurnEnd: true, TurnReason: wslive.TurnAborted})
	})
	if mails := got.lead(); len(mails) != 1 {
		t.Fatalf("grace force-stop plus late events produced %d parent mails: %+v", len(mails), mails)
	}
	if count := agyWatchdogDiagnosticCount(t, h, id, diagnostic); count != 1 {
		t.Fatalf("grace force-stop plus late events published %d exhaustion diagnostics", count)
	}
}

// (c): every open tool call pauses the timer, including an IsDaemon
// run_command that the older background-command set deliberately omits.
func TestAgyModelWaitWatchdogPausesForPendingDaemonTool(t *testing.T) {
	m := newAgyMapper("s")
	rr := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.promptSent("ws-p-watchdog")
	started := m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call","toolCallId":"daemon1","name":"run_command","status":"in_progress","args":{"CommandLine":"npm run dev","IsDaemon":true}}}}`), rr)
	if !slices.ContainsFunc(started, func(ev Event) bool { return ev.ModelActivity != nil && *ev.ModelActivity == 1 }) {
		t.Fatalf("daemon tool start must count as pending model activity: %+v", started)
	}
	completed := m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"tool_call_update","toolCallId":"daemon1","name":"run_command","status":"completed"}}}`), rr)
	if !slices.ContainsFunc(completed, func(ev Event) bool { return ev.ModelActivity != nil && *ev.ModelActivity == 0 }) {
		t.Fatalf("daemon tool completion must resume model waiting: %+v", completed)
	}

	h, timers, _ := agyWatchdogHarness(t, "45")
	_, p := startAgyWatchdogTurn(t, h, false)
	one := 1
	p.events <- Event{ModelActivity: &one}
	eventually(t, "paused watchdog", func() bool {
		_, stopped := timers.counts()
		return stopped > 0
	})
	timers.fire(t, 0) // a cancelled fake timer may still deliver; it is no longer selected
	time.Sleep(60 * time.Millisecond)
	if got := procInterrupts(p); got != 0 {
		t.Fatalf("pending daemon tool triggered %d interrupts", got)
	}
	zero := 0
	p.events <- Event{ModelActivity: &zero}
	fireWatchdog(t, timers, 1)
	eventually(t, "interrupt after daemon completion", func() bool { return procInterrupts(p) == 1 })
}

func TestAgyModelWaitWatchdogFailureDoesNotRetryPendingToolOrApproval(t *testing.T) {
	for _, wait := range []string{"tool", "approval"} {
		t.Run(wait, func(t *testing.T) {
			h, timers, got := agyWatchdogHarness(t, "45")
			id, p := startAgyWatchdogTurn(t, h, true)
			if wait == "tool" {
				one := 1
				p.events <- Event{ModelActivity: &one}
			} else {
				p.events <- Event{Approval: &ApprovalRequest{ID: "approval-1", Tool: "run_command"}}
			}
			failure := "⚠ API error (attempt 1): while waiting"
			p.events <- Event{ModelFailureUpdate: &failure}
			c := h.runner.conv(id)
			wstestutil.Wait(t, "model failure excluded while pending", func() (bool, string) {
				var excluded bool
				c.do(func() { excluded = c.modelWaitFailureExcluded })
				return excluded, fmt.Sprintf("excluded=%v", excluded)
			})
			if started, _ := timers.counts(); started != 1 {
				t.Fatalf("failure while %s waiting started %d timers", wait, started)
			}
			p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: failure, Final: true}}
			if wait == "approval" {
				p.events <- Event{ApprovalDone: "approval-1"}
			}
			p.events <- Event{TurnEnd: true, ModelFailure: failure}
			mail, res := waitAgyWatchdogChildMail(t, h, got, id)
			if queued := len(p.sent); queued != 0 {
				t.Fatalf("failure while %s waiting sent continue", wait)
			}
			if mail.env.Content != "turn "+TurnFailed+": [API error] "+failure+"\n\n"+failure || res.Status != TurnFailed || res.Error != "[API error] "+failure || res.Message != failure {
				t.Fatalf("excluded %s failure mail=%+v wait=%+v", wait, mail, res)
			}
		})
	}
}

// (d): raw activity buys a fresh full interval; an event from the stopped
// timer is ignored and only the replacement timer can interrupt.
func TestAgyModelWaitWatchdogActivityResetsTimer(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "45")
	_, p := startAgyWatchdogTurn(t, h, false)
	zero := 0
	p.events <- Event{ModelActivity: &zero}
	eventually(t, "replacement watchdog", func() bool {
		started, _ := timers.counts()
		return started == 2
	})
	timers.fire(t, 0)
	time.Sleep(60 * time.Millisecond)
	if got := procInterrupts(p); got != 0 {
		t.Fatalf("the replaced interval triggered %d interrupts", got)
	}
	timers.fire(t, 1)
	eventually(t, "replacement interval interrupt", func() bool { return procInterrupts(p) == 1 })
}

func TestAgyModelWaitWatchdogDelaysAutomaticContinue(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "45")
	h.runner.opts.AgyModelWaitBackoff = func(attempt int) time.Duration {
		if attempt != 1 {
			t.Fatalf("backoff attempt = %d, want 1", attempt)
		}
		return 7 * time.Second
	}
	_, p := startAgyWatchdogTurn(t, h, false)

	fireWatchdog(t, timers, 0)
	eventually(t, "retry interrupt", func() bool { return procInterrupts(p) == 1 })
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	eventually(t, "backoff timer", func() bool {
		started, _ := timers.counts()
		return started == 3
	})
	if queued := len(p.sent); queued != 0 {
		t.Fatalf("continue sent before backoff: %d queued", queued)
	}
	timers.mu.Lock()
	delay := timers.durs[2]
	timers.mu.Unlock()
	if delay != 7*time.Second {
		t.Fatalf("backoff delay = %v, want 7s", delay)
	}
	timers.fire(t, 2)
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("post-backoff prompt = %q", sent)
	}
}

func TestAgyModelWaitWatchdogUserActionCancelsBackoff(t *testing.T) {
	for _, tc := range []struct {
		action     string
		wantStatus string
		wantBody   string
	}{
		{"send", TurnInterrupted, "turn interrupted: turn aborted"},
		{"interrupt", TurnInterrupted, "turn interrupted: turn aborted"},
		{"stop", TurnFailed, "turn " + TurnFailed},
		{"process exit", TurnFailed, "turn " + TurnFailed + ": the backend process exited"},
	} {
		t.Run(tc.action, func(t *testing.T) {
			h, timers, got := agyWatchdogHarness(t, "45")
			h.runner.opts.AgyModelWaitBackoff = func(int) time.Duration { return 7 * time.Second }
			id, p := startAgyWatchdogTurn(t, h, true)
			fireWatchdog(t, timers, 0)
			wstestutil.Wait(t, "retry interrupt", func() (bool, string) {
				n := procInterrupts(p)
				return n == 1, fmt.Sprintf("interrupts=%d", n)
			})
			p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
			wstestutil.Wait(t, "backoff timer", func() (bool, string) {
				started, _ := timers.counts()
				return started == 3, fmt.Sprintf("started=%d", started)
			})

			if tc.action == "send" {
				if _, err := h.runner.Send(id, "new direction"); err != nil {
					t.Fatal(err)
				}
				if sent := p.nextSent(t); !strings.Contains(sent, "new direction") || strings.Contains(sent, "continue") {
					t.Fatalf("replacement prompt = %q", sent)
				}
			} else if tc.action == "interrupt" {
				if _, _, err := h.runner.Interrupt(id); err != nil {
					t.Fatal(err)
				}
			} else if tc.action == "stop" {
				if _, err := h.runner.Stop(id); err != nil {
					t.Fatal(err)
				}
			} else {
				p.exit()
			}
			wstestutil.Wait(t, "single settlement child mail", func() (bool, string) {
				mails := got.lead()
				return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
			})
			timers.fire(t, 2) // a stopped fake timer may still deliver
			if c := h.runner.conv(id); c != nil {
				var backoffActive bool
				c.do(func() { backoffActive = c.modelWaitBackoffC != nil })
				if backoffActive {
					t.Fatalf("%s left backoff timer active", tc.action)
				}
			}
			if queued := len(p.sent); queued != 0 {
				t.Fatalf("%s allowed a delayed continue: %d queued", tc.action, queued)
			}
			mails := got.lead()
			if len(mails) != 1 || mails[0].recipient != leadParent.ReplyID || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+id || mails[0].env.Content != tc.wantBody || mails[0].hold != nil {
				t.Fatalf("%s produced unexpected settlement mail: %+v", tc.action, mails)
			}
			if rec := h.record(id); rec.LastTurn == nil || rec.LastTurn.Result.Status != tc.wantStatus {
				t.Fatalf("%s left unexpected LastTurn: %+v", tc.action, rec.LastTurn)
			}
		})
	}
}

func TestAgyModelWaitWatchdogSendWinsReadyBackoffRace(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "45")
	h.runner.opts.AgyModelWaitBackoff = func(int) time.Duration { return 7 * time.Second }
	id, p := startAgyWatchdogTurn(t, h, false)
	fireWatchdog(t, timers, 0)
	eventually(t, "retry interrupt", func() bool { return procInterrupts(p) == 1 })
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	eventually(t, "backoff timer", func() bool {
		started, _ := timers.counts()
		return started == 3
	})

	gate := newGate(t, func() {})
	go h.runner.conv(id).do(gate.wait)
	gate.awaitEntered(t)
	timers.fire(t, 2) // ready while the conversation loop is held
	if _, err := h.runner.Send(id, "new direction"); err != nil {
		t.Fatal(err)
	}
	gate.release()
	if sent := p.nextSent(t); !strings.Contains(sent, "new direction") || strings.Contains(sent, "continue") {
		t.Fatalf("race winner prompt = %q", sent)
	}
	time.Sleep(40 * time.Millisecond)
	if queued := len(p.sent); queued != 0 {
		t.Fatalf("ready backoff sent %d late prompts", queued)
	}
}

// A hosted holder replaces private thought lines with the content-free pulse.
// Repeated pulses can span longer than the timeout without cancelling, while
// neither the pulse nor the private thought text becomes visible reply data.
func TestAgyHostedThoughtPulseKeepsModelWaitAlive(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "45")
	_, p := startAgyWatchdogTurn(t, h, false)
	m := newAgyMapper("s")
	rr := &agyRun{m: m, answers: map[string]controlAnswer{}}

	for interval := 0; interval < 3; interval++ {
		evs := m.mapLine([]byte(agyRingPulse), rr)
		activity := slices.DeleteFunc(evs, func(ev Event) bool { return ev.ModelActivity == nil })
		if len(activity) != 1 || *activity[0].ModelActivity != 0 {
			t.Fatalf("pulse %d activity = %+v", interval, evs)
		}
		p.events <- activity[0]
		eventually(t, "replacement watchdog", func() bool {
			started, _ := timers.counts()
			return started == interval+2
		})
		timers.fire(t, interval)
		time.Sleep(20 * time.Millisecond)
		if got := procInterrupts(p); got != 0 {
			t.Fatalf("pulse %d allowed %d watchdog interrupts", interval, got)
		}
	}
	if reply := m.reply.String(); reply != "" || strings.Contains(reply, "thought") {
		t.Fatalf("content-free pulse became visible reply %q", reply)
	}
}

// (e): the reply-tail matcher joins split chunks, requires an anchored attempt
// line, and clears a candidate when later model output proves recovery.
func TestAgyModelWaitWatchdogMatchesAnchoredReplyTailAcrossChunks(t *testing.T) {
	t.Parallel()
	m := newAgyMapper("s")
	rr := &agyRun{m: m, answers: map[string]controlAnswer{}}
	m.promptSent("ws-p-api-1")
	first := m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n⚠ API er"}}}}`), rr)
	if slices.ContainsFunc(first, func(ev Event) bool { return ev.ModelFailureUpdate != nil }) {
		t.Fatalf("partial marker triggered a failure: %+v", first)
	}
	second := m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ror (attempt 1): No capacity"}}}}`), rr)
	if !slices.ContainsFunc(second, func(ev Event) bool {
		return ev.ModelFailureUpdate != nil && strings.HasPrefix(*ev.ModelFailureUpdate, agyAPIErrorPrefix)
	}) {
		t.Fatalf("split API marker did not trigger from the accumulated tail: %+v", second)
	}
	ended := m.mapLine([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"ws-p-api-1"}`), rr)
	if !slices.ContainsFunc(ended, func(ev Event) bool { return ev.TurnEnd && strings.HasPrefix(ev.ModelFailure, agyAPIErrorPrefix) }) {
		t.Fatalf("turn end must carry the visible API error: %+v", ended)
	}

	m.promptSent("ws-p-api-2")
	m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\n⚠ API error (attempt 2): timeout"}}}}`), rr)
	recovered := m.mapLine([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"\nOK."}}}}`), rr)
	if !slices.ContainsFunc(recovered, func(ev Event) bool { return ev.ModelFailureUpdate != nil && *ev.ModelFailureUpdate == "" }) {
		t.Fatalf("later reply text did not clear the terminal candidate: %+v", recovered)
	}
	if !slices.ContainsFunc(recovered, func(ev Event) bool { return strings.Contains(ev.Notice, "API error (attempt 2)") }) {
		t.Fatalf("recovered API failure was not retained as a diagnostic: %+v", recovered)
	}
	ended = m.mapLine([]byte(`{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"ws-p-api-2"}`), rr)
	if slices.ContainsFunc(ended, func(ev Event) bool { return ev.TurnEnd && ev.ModelFailure != "" }) {
		t.Fatalf("a recovered turn retained the old API failure: %+v", ended)
	}
	if !slices.ContainsFunc(ended, func(ev Event) bool {
		return ev.Live != nil && ev.Live.Final && strings.TrimSpace(ev.Live.Text) == "OK." && !strings.Contains(ev.Live.Text, agyAPIErrorPrefix)
	}) {
		t.Fatalf("recovered final reply retained the failed attempt: %+v", ended)
	}

	if got := agyReplyTailFailure("prefix\n" + agyStreamInterrupted); got != agyStreamInterrupted {
		t.Fatalf("stream interruption tail = %q", got)
	}
	if got := agyReplyTailFailure("prefix\n" + agyStreamInterrupted + "\ncontinued"); got != "" {
		t.Fatalf("non-terminal stream interruption matched as %q", got)
	}
}

// The runner lets the failed prompt drain before cancelling it. A natural end
// during that window is retried without cancellation, and a successful retry
// replaces (rather than concatenates) the failed attempt's visible diagnostic.
func TestAgyModelWaitWatchdogDrainsAndStripsSuccessfulAPIErrorRetry(t *testing.T) {
	h, timers, got := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, true)
	failure := "⚠ API error (attempt 1): No capacity"
	p.events <- Event{ModelFailureUpdate: &failure}
	wstestutil.Wait(t, "API failure drain timer", func() (bool, string) {
		started, _ := timers.counts()
		return started == 2, fmt.Sprintf("started=%d", started)
	})
	timers.mu.Lock()
	drainDuration := timers.durs[1]
	timers.mu.Unlock()
	if drainDuration != 15*time.Second {
		t.Fatalf("failure drain = %v, want 15s", drainDuration)
	}
	if interrupts := procInterrupts(p); interrupts != 0 {
		t.Fatalf("failure was interrupted before its drain: %d", interrupts)
	}
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: failure, Final: true}}
	p.events <- Event{TurnEnd: true, ModelFailure: failure}
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("API-error retry prompt = %q", sent)
	}
	if interrupts := procInterrupts(p); interrupts != 0 {
		t.Fatalf("naturally ended failure was interrupted %d times", interrupts)
	}
	p.reply("retry complete")
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if mail.env.Content != "retry complete" || res.Status != TurnDone || res.Message != "retry complete" || strings.Contains(res.Message, failure) {
		t.Fatalf("successful retry leaked failed-attempt text: mail=%+v wait=%+v", mail, res)
	}
}

func TestAgyModelWaitWatchdogCancelsOnceAfterNativeRetrySilence(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	id, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk)
	wstestutil.Wait(t, "failure drain timer", func() (bool, string) {
		started, _ := timers.counts()
		return started == 3, fmt.Sprintf("started=%d", started)
	})
	timers.mu.Lock()
	drainDuration := timers.durs[2]
	timers.mu.Unlock()
	if drainDuration != 11*time.Minute {
		t.Fatalf("native retry fallback = %v, want 11m", drainDuration)
	}
	if interrupts := procInterrupts(p); interrupts != 0 {
		t.Fatalf("failure was interrupted before its drain: %d", interrupts)
	}
	timers.fire(t, 2)
	wstestutil.Wait(t, "failure drain interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	if queued := len(p.sent); queued != 0 {
		t.Fatalf("continue steered the still-running failed prompt: %d queued sends", queued)
	}
	feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"ws-p-watchdog-1"}`)
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("post-cancel retry prompt = %q", sent)
	}
	timers.fire(t, 2) // a late delivery from the expired timer
	p.reply("retry complete")
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if mail.env.Content != "retry complete" || res.Status != TurnDone || res.Message != "retry complete" {
		t.Fatalf("retried turn mail=%+v wait=%+v", mail, res)
	}
	if interrupts := procInterrupts(p); interrupts != 1 || len(p.sent) != 0 {
		t.Fatalf("native retry fallback caused %d interrupts and %d extra prompts", interrupts, len(p.sent))
	}
}

func agyFailureChunk(text string) string {
	return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":` + strconv.Quote("\n"+text+"\n") + `}}}}`
}

// EOF and stream-interrupted failures are followed by agy's native retry, so
// the 15s drain must not cancel it; the long drain still interrupts and
// continues when no ACP activity arrives.
func TestAgyModelWaitWatchdogGivesNativeRetryClassesLongDrain(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		{"unexpected EOF", "⚠ API error (attempt 1): unexpected EOF"},
		{"stream interrupted", agyStreamInterrupted},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
			id, p := startAgyWatchdogTurn(t, h, true)
			m := newAgyMapper("s")
			m.promptSent("ws-p-watchdog-1")
			feedAgyWatchdogLines(m, p, agyFailureChunk(tc.text))
			wstestutil.Wait(t, "failure drain timer", func() (bool, string) {
				started, _ := timers.counts()
				return started == 3, fmt.Sprintf("started=%d", started)
			})
			timers.mu.Lock()
			drainDuration := timers.durs[2]
			timers.mu.Unlock()
			if drainDuration != 11*time.Minute {
				t.Fatalf("%s drain = %v, want 11m", tc.name, drainDuration)
			}
			if interrupts := procInterrupts(p); interrupts != 0 {
				t.Fatalf("native retry interrupted before the long drain: %d", interrupts)
			}
			timers.fire(t, 2)
			wstestutil.Wait(t, "long drain interrupt", func() (bool, string) {
				n := procInterrupts(p)
				return n == 1, fmt.Sprintf("interrupts=%d", n)
			})
			feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","result":{"stopReason":"cancelled"},"id":"ws-p-watchdog-1"}`)
			if sent := p.nextSent(t); sent != "continue" {
				t.Fatalf("post-drain retry prompt = %q", sent)
			}
			p.reply("retry complete")
			mail, res := waitAgyWatchdogChildMail(t, h, got, id)
			if mail.env.Content != "retry complete" || res.Status != TurnDone || res.Message != "retry complete" {
				t.Fatalf("retried turn mail=%+v wait=%+v", mail, res)
			}
		})
	}
}

// A class with no native-retry evidence keeps the short drain, so a terminal
// failure is not left hanging for the native-retry window.
func TestAgyModelWaitWatchdogTerminalClassKeepsShortDrain(t *testing.T) {
	h, timers, _ := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	_, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyFailureChunk("⚠ API error (attempt 3): 503 UNAVAILABLE: No capacity"))
	eventually(t, "failure drain timer", func() bool {
		started, _ := timers.counts()
		return started == 3
	})
	timers.mu.Lock()
	drainDuration := timers.durs[2]
	timers.mu.Unlock()
	if drainDuration != 15*time.Second {
		t.Fatalf("terminal-class drain = %v, want 15s", drainDuration)
	}
	timers.fire(t, 2)
	eventually(t, "short drain interrupt", func() bool { return procInterrupts(p) == 1 })
}

func TestAgyModelWaitWatchdogLetsNativeRetryRecoverWithACPOutput(t *testing.T) {
	h, timers, got := agyWatchdogHarnessWithSilence(t, "45", "3", false)
	id, p := startAgyWatchdogTurn(t, h, true)
	m := newAgyMapper("s")
	m.promptSent("ws-p-watchdog-1")
	feedAgyWatchdogLines(m, p, agyIdleTimeoutChunk)
	wstestutil.Wait(t, "failure drain timer", func() (bool, string) {
		started, _ := timers.counts()
		return started == 3, fmt.Sprintf("started=%d", started)
	})
	feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"usage_update","used":100,"size":1000}}}`)
	wstestutil.Wait(t, "raw ACP activity renewed the fallback", func() (bool, string) {
		started, stopped := timers.counts()
		return started == 4 && stopped == 3, fmt.Sprintf("started=%d stopped=%d", started, stopped)
	})
	timers.mu.Lock()
	duration := timers.durs[3]
	timers.mu.Unlock()
	if duration != 11*time.Minute {
		t.Fatalf("renewed native retry fallback = %v, want 11m", duration)
	}
	timers.fire(t, 2)
	feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"s","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"OK."}}}}`)
	wstestutil.Wait(t, "recovery stopped the failure drain", func() (bool, string) {
		started, stopped := timers.counts()
		return started == 6 && stopped == 5, fmt.Sprintf("started=%d stopped=%d", started, stopped)
	})
	timers.fire(t, 3) // a stopped drain may still deliver; it is no longer selected
	feedAgyWatchdogLines(m, p, `{"jsonrpc":"2.0","result":{"stopReason":"end_turn"},"id":"ws-p-watchdog-1"}`)
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if mail.env.Content != "OK." || res.Status != TurnDone || res.Message != "OK." {
		t.Fatalf("recovered turn mail=%+v wait=%+v", mail, res)
	}
	if interrupts := procInterrupts(p); interrupts != 0 || len(p.sent) != 0 {
		t.Fatalf("recovered native retry caused %d interrupts and %d extra prompts", interrupts, len(p.sent))
	}
}

// An API failure and silence spend one shared retry budget: after the API
// retry, a silent interval fails instead of sending another continue.
func TestAgyModelWaitWatchdogAPIErrorUsesSharedRetry(t *testing.T) {

	h, timers, got := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, true)
	failure := "⚠ API error (attempt 1): No capacity"
	p.events <- Event{ModelFailureUpdate: &failure}
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: failure, Final: true}}
	p.events <- Event{TurnEnd: true, ModelFailure: failure}
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("API-error retry prompt = %q", sent)
	}
	fireWatchdog(t, timers, 2)
	wstestutil.Wait(t, "post-API-error interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	const wantErr = "agy model stream stalled for 45s after 1 automatic continue attempts"
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": "+wantErr) || !strings.Contains(mail.env.Content, failure) || !strings.Contains(mail.env.Content, "Failure classes: no capacity, no-event silence") {
		t.Fatalf("shared retry child mail = %+v", mail)
	}
	if res.Status != TurnFailed || res.Error != wantErr || !strings.Contains(res.Message, failure) || !strings.Contains(res.Message, "Failure classes: no capacity, no-event silence") {
		t.Fatalf("shared retry Wait = %+v", res)
	}
}

func TestAgyModelFailureClassifiesKnownInBandErrors(t *testing.T) {
	t.Parallel()
	for failure, want := range map[string]string{
		"⚠ API error (attempt 1): 503 UNAVAILABLE: No capacity": "no capacity (503/UNAVAILABLE)",
		"⚠ API error (attempt 1): unexpected EOF":               "unexpected EOF",
		"⚠ API error (attempt 1): stream idle timeout":          "stream idle timeout",
		"⚠ API error (attempt 1): TLS handshake timeout":        "TLS handshake timeout",
		"": "no-event silence",
	} {
		if got := agyModelFailureClass(failure); got != want {
			t.Errorf("classify %q = %q, want %q", failure, got, want)
		}
	}
}

// The inverse trigger order spends the same budget: after a silence retry, a
// terminal API failure is drained and failed, never retried a second time.
func TestAgyModelWaitWatchdogSilenceThenAPIErrorDoesNotRetryAgain(t *testing.T) {
	h, timers, got := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, true)
	fireWatchdog(t, timers, 0)
	wstestutil.Wait(t, "silence interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 1, fmt.Sprintf("interrupts=%d", n)
	})
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted}
	if sent := p.nextSent(t); sent != "continue" {
		t.Fatalf("silence retry prompt = %q", sent)
	}
	failure := "⚠ API error (attempt 2): TLS timeout"
	p.events <- Event{ModelFailureUpdate: &failure}
	fireWatchdog(t, timers, 3)
	wstestutil.Wait(t, "second-trigger interrupt", func() (bool, string) {
		n := procInterrupts(p)
		return n == 2, fmt.Sprintf("interrupts=%d", n)
	})
	p.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: failure, Final: true}}
	p.events <- Event{TurnEnd: true, TurnReason: wslive.TurnAborted, ModelFailure: failure}
	mail, res := waitAgyWatchdogChildMail(t, h, got, id)
	if !strings.HasPrefix(mail.env.Content, "turn "+TurnFailed+": ") || !strings.Contains(mail.env.Content, "after 1 automatic continue attempts") || !strings.Contains(mail.env.Content, failure) || !strings.Contains(mail.env.Content, "sent 1 automatic continue attempts") {
		t.Fatalf("second-trigger child mail = %+v", mail)
	}
	if res.Status != TurnFailed || !strings.Contains(res.Error, "after 1 automatic continue attempts") || !strings.Contains(res.Message, failure) || !strings.Contains(res.Message, "sent 1 automatic continue attempts") {
		t.Fatalf("second-trigger Wait = %+v", res)
	}
	if queued := len(p.sent); queued != 0 {
		t.Fatalf("second trigger sent another retry: %d queued sends", queued)
	}
}

// (f): native /compact has its own watchdog and never arms model waiting.
func TestAgyModelWaitWatchdogDoesNotArmForCompact(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "45")
	id, p := startAgyWatchdogTurn(t, h, false)
	p.reply("done")
	eventually(t, "ordinary turn ended", func() bool { return !h.record(id).TurnOpen && h.state(id).Status != StatusRunning })

	key := h.record(id).WSKey
	resume := false
	if result := h.runner.Compact(key, "", &resume); result.Status != "queued" {
		t.Fatalf("compact result = %+v", result)
	}
	if sent := p.nextSent(t); sent != "/compact" {
		t.Fatalf("compact command = %q, want /compact", sent)
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.modelWaitArmed || c.modelWaitC != nil {
			failf("real compact command armed model waiting")
			return
		}
	})
	if started, _ := timers.counts(); started != 2 {
		t.Fatalf("ordinary + compact watchdog timers = %d, want 2", started)
	}
	timers.mu.Lock()
	durations := slices.Clone(timers.durs)
	timers.mu.Unlock()
	if durations[0] != 45*time.Second || durations[1] != compactCommandTimeout {
		t.Fatalf("watchdog durations = %v, want [45s %v]", durations, compactCommandTimeout)
	}
}

// A zero timeout disables the watchdog independently of its retry budget.
func TestAgyModelWaitWatchdogTimeoutZeroDisables(t *testing.T) {
	h, timers, _ := agyWatchdogHarness(t, "0")
	id, _ := startAgyWatchdogTurn(t, h, false)
	if started, _ := timers.counts(); started != 0 {
		t.Fatalf("disabled watchdog started %d timers", started)
	}
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		if c.modelWaitTimeout != 0 || c.modelWaitArmed {
			failf("disabled watchdog state: timeout=%v armed=%v", c.modelWaitTimeout, c.modelWaitArmed)
			return
		}
	})
}

// agyCancels counts the session/cancel notifications sent to holder.
func agyCancels(h *leadHarness, holder string) int {
	n := 0
	for _, line := range h.holders.inputs(holder, "") {
		var d struct {
			Method string `json:"method"`
		}
		if json.Unmarshal([]byte(line), &d) == nil && d.Method == "session/cancel" {
			n++
		}
	}
	return n
}

// A ws MCP call in flight for 170s (under AGY's 180s MCP cap) is not model
// silence: both the short and the fallback trigger stay disarmed until it
// completes.
func TestAgyModelWaitWatchdogSuppresses170sPendingMCPTool(t *testing.T) {
	start := agyUpdateLine(`{"sessionUpdate":"tool_call","toolCallId":"mcp1","name":"ws/exec.run","status":"in_progress","args":{}}`)
	done := agyUpdateLine(`{"sessionUpdate":"tool_call_update","toolCallId":"mcp1","name":"ws/exec.run","status":"completed"}`)
	for _, silence := range []bool{true, false} {
		t.Run(fmt.Sprintf("silence=%v", silence), func(t *testing.T) {
			previous := agySilenceWatchdogEnabled
			agySilenceWatchdogEnabled = silence
			t.Cleanup(func() { agySilenceWatchdogEnabled = previous })
			r := newStallRig(t, 45, 1, map[string]string{wsconfig.ItemAgyStallLogCheck: "false"})
			c := r.conv()

			r.out(start)
			r.until("the MCP call is pending", func(c *conv) bool { return c.modelWaitPending == 1 })
			var short, fallback bool
			c.do(func() { short, fallback = c.modelWaitC != nil, c.modelWaitFallbackC != nil })
			if short || fallback {
				t.Fatalf("pending MCP call left timers armed: short=%v fallback=%v", short, fallback)
			}
			r.advanceSilence(170*time.Second, 0)
			// Past the fallback too, so neither deadline survives the call.
			r.advanceSilence(modelNativeIdleRetryFallback, 0)
			if got := r.cancels(); got != 0 {
				t.Fatalf("pending MCP call was cancelled %d times", got)
			}

			r.out(done)
			r.until("the MCP call completed", func(c *conv) bool { return c.modelWaitPending == 0 })
			c.do(func() { short, fallback = c.modelWaitC != nil, c.modelWaitFallbackC != nil })
			if short != silence || fallback == silence {
				t.Fatalf("after completion: short=%v fallback=%v, silence watchdog=%v", short, fallback, silence)
			}
			if silence {
				r.fireSilence(45 * time.Second)
			} else {
				r.advanceSilence(modelNativeIdleRetryFallback, 1)
			}
			if got := r.cancels(); got != 1 {
				t.Fatalf("resumed watchdog sent %d cancels, want 1", got)
			}
		})
	}
}
