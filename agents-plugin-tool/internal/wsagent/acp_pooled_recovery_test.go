package wsagent

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Start with wiring installed before record loading, as the daemon does. This
// matters on reopen: the loader stages NativeDiscardedAt before actor startup.
func startPooledRecoveryRunner(t *testing.T, h *leadHarness, pool *controlledSummaryPool) {
	t.Helper()
	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	installPooledSummary(t, h.runner, pool)
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	t.Cleanup(h.runner.Close)
}

func pooledRecoveryWorker(t *testing.T, pool *controlledSummaryPool) (*leadHarness, *reports, string, string) {
	t.Helper()
	h, got := newWorkerRecoveryHarness(t, BackendAgy)
	startPooledRecoveryRunner(t, h, pool)
	id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	return h, got, id, old
}

func failPooledRecoveryACP(t *testing.T, h *leadHarness, id, holder string, pool *controlledSummaryPool) *pendingRotation {
	t.Helper()
	prompts := agyPromptIDs(h, holder)
	if len(prompts) == 0 {
		t.Fatal("no accepted ACP prompt to fail")
	}
	h.holders.out(holder, acpFailureLine(prompts[len(prompts)-1], -32602, "Session not found: "+holder))
	awaitSummaryRequest(t, pool)
	return pooledRecoveryPending(t, h.runner.conv(id))
}

func assertPooledRecoveryWorkerResult(t *testing.T, h *leadHarness, got *reports, id string, before Record, status string) {
	t.Helper()
	wstestutil.Wait(t, "one eventual terminal report to the parent", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	h.quiesce(id)
	rec := h.record(id)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != status || rec.LastTurn.Mark != before.TurnMark || rec.LastTurnStartedAt != before.LastTurnStartedAt {
		t.Errorf("terminal worker boundary: before=%+v after=%+v", before, rec)
	}
	if m := got.lead()[0]; m.recipient != leadParent.ReplyID || m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || m.hold != nil {
		t.Errorf("terminal worker provenance: %+v", m)
	}
	if mails := got.list(); len(mails) != 1 {
		t.Errorf("duplicate/intermediate worker reports: %+v", mails)
	}
}

func TestPooledRecoveryACPFatalHoldsInputAndRetryLatch(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, got := newWorkerRecoveryHarness(t, BackendAgy)
	sink := &memSink{}
	h.opts.AuditSink = sink
	startPooledRecoveryRunner(t, h, pool)
	id, old := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	c := h.runner.conv(id)
	before := h.record(id)
	// Partial execution is real mapped ACP output and must reach the summary
	// window before the fatal event, not be reconstructed by the test.
	h.holders.out(old,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"partial work completed"}}}}`,
		`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"done","name":"read_file","status":"completed"}}}`)
	pending := failPooledRecoveryACP(t, h, id, old, pool)
	if _, err := h.runner.Send(id, "other queued worker input"); err != nil {
		t.Fatal(err)
	}
	c.do(func() {
		c.kick()
		rec := c.record()
		recovery := sessionRecoveryOf(rec)
		if recovery == nil || !recovery.ACPRetried || !recovery.TurnOpen || recovery.TurnMark != before.TurnMark || recovery.DaemonInternal || !c.acpRecoveryRetried || c.proc != nil || !c.turn {
			t.Errorf("ACP summary ownership: recovery=%+v record=%+v", recovery, rec)
		}
	})
	if h.holders.opCount("launch") != 1 || len(got.list()) != 0 {
		t.Fatal("held summary launched or reported before completion")
	}
	close(pool.release)
	finishPooledRecovery(t, c, pending)
	fresh := h.holder(id)
	wstestutil.Wait(t, "restored ACP input accepted", func() (bool, string) {
		prompts := h.holders.acpInputs(fresh, "session/prompt")
		return len(prompts) == 1, fmt.Sprintf("prompts=%d", len(prompts))
	})
	h.quiesce(id)
	wire := string(h.holders.acpInputs(fresh, "session/prompt")[0])
	if !strings.Contains(wire, "pooled unique checkpoint") || !strings.Contains(wire, "work") || strings.Contains(wire, "other queued worker input") || len(h.holders.acpInputs(fresh, "session/resume")) != 0 {
		t.Fatalf("ACP restored input=%s", wire)
	}
	c.do(func() {
		rec := c.record()
		if !rec.TurnOpen || rec.TurnStartedAt != before.TurnStartedAt || rec.LastTurnStartedAt != before.LastTurnStartedAt || rec.ActivityStartedAt != before.ActivityStartedAt || c.turnMark != before.TurnMark || c.turnDaemonInternal || !c.acpRecoveryRetried || sessionRecoveryOf(rec) != nil {
			t.Errorf("ACP restored boundary/latch: before=%+v after=%+v", before, rec)
		}
	})
	var cuts []wsaudit.Envelope
	wstestutil.Wait(t, "ACP recovery cut reaches audit sink", func() (bool, string) {
		cuts = nil
		for _, ev := range sink.events() {
			if ev.Kind == wsaudit.KindCompaction {
				cuts = append(cuts, ev)
			}
		}
		return len(cuts) == 1, fmt.Sprintf("cuts=%d", len(cuts))
	})
	cut := cuts[0]
	if cut.Session != id || cut.Subkind != wslive.TriggerManual || cut.Meta["mode"] != wsconfig.CompactionModeWS || cut.Meta["trigger_path"] != acpRecoveryTriggerPath || !strings.Contains(cut.Out, "pooled unique checkpoint") {
		t.Errorf("ACP recovery audit=%+v", cut)
	}
	t.Logf("committed ACP cut: kind=%s mode=%v trigger_path=%v", cut.Kind, cut.Meta["mode"], cut.Meta["trigger_path"])
	assertSummaryLog(t, h.log, id, "pass1", "succeeded")
	assertSummaryLog(t, h.log, id, "outcome", "pooled")
	t.Log(h.log.String())
	// The second missing session is terminal for this task; it cannot enter
	// an automatic recovery loop, and its queued successor remains separate.
	h.holders.out(fresh, acpFailureLine(agyPromptIDs(h, fresh)[0], -32602, "Session not found: "+fresh))
	wstestutil.Wait(t, "ACP retry exhaustion", func() (bool, string) {
		st := h.state(id)
		return strings.Contains(st.Error, "automatic ACP session recovery exhausted"), fmt.Sprint(st)
	})
	if h.holders.opCount("launch") != 2 {
		t.Fatal("retry latch admitted another recovery")
	}
}

func TestPooledRecoveryACPReplayOrdersEvidenceBeforeSummary(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, _, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	prompt := agyPromptIDs(h, old)[0]
	c.do(func() {
		c.replaying = true
		p := c.proc.(*acpProcess)
		p.deliver(Event{ReplayDone: true})
		p.feed([]byte(`{"method":"session/update","params":{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"buffered reply survived"}}}}`), 0, false)
		p.feed([]byte(`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"done","name":"write_file","status":"completed","args":{"path":"buffered-completion.txt"}}}}`), 0, false)
		p.feed([]byte(acpFailureLine(prompt, -32602, "Session not found: "+old)), 0, false)
	})
	req := awaitSummaryRequest(t, pool)
	for _, want := range []string{"buffered reply survived", "write_file", "buffered-completion.txt"} {
		if !strings.Contains(req.Prompt, want) {
			t.Errorf("summary missed replay-ordered evidence %q: %s", want, req.Prompt)
		}
	}
	pending := pooledRecoveryPending(t, c)
	close(pool.release)
	finishPooledRecovery(t, c, pending)
	fresh := h.holder(id)
	finishDeadACPTurn(t, h, id, fresh, 0)
}

func TestPooledRecoveryRememberDeadACPDoesNotEnterEvidenceOrSummary(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, _, id, _ := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	c.do(func() {
		p := c.proc.(*acpProcess)
		p.m.mu.Lock()
		p.m.deadSession = &acpDeadSessionError{message: "dead during control teardown", mapper: p.m, recovered: []string{"accepted teardown input"}}
		p.m.mu.Unlock()
		// A callback that fails if teardown enters capture or routing proves
		// non-blocking staging without relying on elapsed scheduler time.
		h.holders.mu.Lock()
		before := h.holders.captureCalls
		h.holders.captureHook = func() { t.Error("rememberDeadACP entered evidence capture") }
		h.holders.mu.Unlock()
		c.rememberDeadACP(p)
		h.holders.mu.Lock()
		after := h.holders.captureCalls
		h.holders.captureHook = nil
		h.holders.mu.Unlock()
		if before != after || c.summaryPending != nil || sessionRecoveryOf(c.record()) == nil || c.record().SessionID != "" {
			t.Errorf("teardown performed work or lost invalidation: before=%d after=%d rec=%+v", before, after, c.record())
		}
		pool.mu.Lock()
		calls := len(pool.requests)
		pool.mu.Unlock()
		if calls != 0 {
			t.Errorf("teardown invoked summary %d times", calls)
		}
	})
}

func TestPooledRecoveryRetirementFailureStartsNothing(t *testing.T) {
	pool := newHandoffSummaryPool()
	h, _, id, old := pooledRecoveryWorker(t, pool)
	c := h.runner.conv(id)
	h.holders.mu.Lock()
	h.holders.stopErr = errors.New("fixture holder retirement denied")
	h.holders.wedged = map[string]error{old: errors.New("fixture holder retirement denied")}
	h.holders.mu.Unlock()
	t.Cleanup(func() {
		h.holders.mu.Lock()
		h.holders.stopErr, h.holders.wedged = nil, nil
		h.holders.mu.Unlock()
	})
	// A mapped fatal normally kills the wrapper first. Hold this live process
	// deliberately to test the separate retireHolder failure contract.
	c.do(func() { c.handle(Event{Fatal: &acpDeadSessionError{message: "lost ACP binding"}}) })
	wstestutil.Wait(t, "holder retirement refusal", func() (bool, string) {
		st := h.state(id)
		return strings.Contains(st.Error, "fixture holder retirement denied"), fmt.Sprint(st)
	})
	c.do(func() {
		c.kick()
		if c.summaryPending != nil || !c.sessionRecoveryFailed {
			t.Errorf("retirement error retried: pending=%v failed=%v", c.summaryPending, c.sessionRecoveryFailed)
		}
	})
	if h.holders.opCount("launch") != 1 {
		t.Fatal("replacement launched after unconfirmed holder retirement")
	}
	pool.mu.Lock()
	defer pool.mu.Unlock()
	if len(pool.requests) != 0 {
		t.Fatal("retirement failure entered inference")
	}
}
