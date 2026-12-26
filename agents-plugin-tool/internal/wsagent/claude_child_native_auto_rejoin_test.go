package wsagent

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// nativeAutoRejoinWorker runs a held Claude worker over the fake holder whose
// cold parent lead grants native auto. Its first launch is Manual (the
// parent is not yet its parent); a stale-MCP relaunch at the idle boundary
// then launches it under native auto. It returns the harness, the worker and
// its native-auto holder, which has written no output yet.
func nativeAutoRejoinWorker(t *testing.T) (*leadHarness, string, string) {
	t.Helper()
	h := heldClaudeWorkerHarness(t, true)
	id, first := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	if rec := h.record(id); rec.HolderID != first || rec.HolderNativeAutoID != "" {
		t.Fatalf("manual launch bound native auto: holder=%q native=%q", rec.HolderID, rec.HolderNativeAutoID)
	}
	parent := Record{ReplyID: "coldlead", WSKey: "test-key", Root: h.root, Backend: BackendClaude, Lead: true, PermissionMode: "auto"}
	dir := wsdashboard.SessionDir(h.dir, parent.ReplyID)
	if err := writeRecord(dir, parent); err != nil {
		t.Fatal(err)
	}
	if err := h.runner.writePermissionSelection(parent.ReplyID, dir, PermissionWorkdirWrite); err != nil {
		t.Fatal(err)
	}
	h.runner.loadClosed(parent)
	completeRecoveryWorker(t, h, BackendClaude, first)
	h.idle(id)
	holder := relaunchForStaleMCP(t, h, id, &ParentRef{ReplyID: parent.ReplyID}, "auto")
	if rec := h.record(id); rec.HolderNativeAutoID != holder || !rec.heldNativeAuto() {
		t.Fatalf("native-auto launch binding: holder=%q native=%q", rec.HolderID, rec.HolderNativeAutoID)
	}
	return h, id, holder
}

// heldClaudeWorkerHarness is a started harness whose Claude workers run
// under the fake holder with an HTTP worker MCP. workerAutoApprove false
// keeps the builtin Claude registration's (claude.go) worker approval policy.
func heldClaudeWorkerHarness(t *testing.T, workerAutoApprove bool) *leadHarness {
	t.Helper()
	h := nativeAutoLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	reg := h.opts.Backends[BackendClaude]
	reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, workerAutoApprove
	reg.WorkerProfile = AgentWorkerProfile(BackendClaude)
	h.opts.Backends[BackendClaude] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "claude-small", BackendClaude, "high"); err != nil {
		t.Fatal(err)
	}
	// Every daemon of the test serves the worker MCP at the same URL, so a
	// rejoin keeps the worker's ws-mcp route instead of relaunching it.
	h.endpoint = "http://127.0.0.1:1"
	h.start()
	return h
}

// relaunchForStaleMCP relaunches the idle worker under parent (a fresh,
// non-attach launch) and returns its new holder, checking the launch mode.
func relaunchForStaleMCP(t *testing.T, h *leadHarness, id string, parent *ParentRef, mode string) string {
	t.Helper()
	old := h.record(id).HolderID
	c := h.runner.conv(id)
	c.do(func() {
		c.update(func(rec *Record) { rec.Parent = parent })
		c.mcpStale = true
		if !c.restartIfDue() {
			t.Error("stale MCP relaunch failed")
		}
	})
	holder := h.holder(id)
	if holder == old {
		t.Fatal("holder was not replaced")
	}
	h.holders.mu.Lock()
	args := slices.Clone(h.holders.holders[holder].spec.Argv)
	h.holders.mu.Unlock()
	if got, _ := flagValue(args, "--permission-mode"); got != mode {
		t.Fatalf("relaunch args: %v, want --permission-mode %s", args, mode)
	}
	return holder
}

// openNativeAutoTurn gives the worker a turn its daemon reload interrupts:
// a finished worker would sleep at rejoin instead of keeping its holder.
// With init the holder reports its auto init in that turn before the reload.
func openNativeAutoTurn(t *testing.T, h *leadHarness, id, holder string, init bool) {
	t.Helper()
	h.send(id, "work after the reload")
	wstestutil.Wait(t, "the worker's turn on its native-auto holder", func() (bool, string) {
		rec, n := h.record(id), len(h.userInputs(holder))
		return rec.TurnOpen && n == 1, fmt.Sprintf("turn=%v inputs=%d", rec.TurnOpen, n)
	})
	if init {
		h.holders.out(holder, stateLine(HarnessRunning), initLine("claude-s1", "auto"))
		h.sync(id, holder)
	}
}

// rejoinNativeAutoWorker applies edit to the worker's record, ends the
// daemon with the holder running on, and returns the next daemon's
// conversation once it rejoined the holder and finished its replay.
func rejoinNativeAutoWorker(t *testing.T, h *leadHarness, id string, edit func(*Record)) *conv {
	t.Helper()
	if edit != nil {
		c := h.runner.conv(id)
		c.do(func() { c.update(edit) })
	}
	holder := h.record(id).HolderID
	h.restart()
	wait(t, "holder scan after restart", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, id, "the rejoined worker's replay")
	if rec := h.record(id); rec.HolderID != holder || !rec.TurnOpen {
		t.Fatalf("rejoin lost holder %q: record holder %q turn %v ops %v log:\n%s", holder, rec.HolderID, rec.TurnOpen, h.holders.opList(), h.log.String())
	}
	return h.runner.conv(id)
}

type nativeAutoFlags struct{ process, launched, reattached bool }

func heldNativeAutoFlags(c *conv) nativeAutoFlags {
	var f nativeAutoFlags
	c.do(func() {
		c.mu.Lock()
		f = nativeAutoFlags{c.proc != nil, c.launchedNativeAuto, c.reattachedNativeAuto}
		c.mu.Unlock()
	})
	return f
}

// liveAutoTurn is the reloaded worker's first live output: Claude re-emits
// its auto init, then ends the turn.
func liveAutoTurn(t *testing.T, h *leadHarness, c *conv, id, holder string) {
	t.Helper()
	h.holders.out(holder, initLine("claude-s1", "auto"))
	h.sync(id, holder)
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, true, true}) {
		t.Fatalf("live auto init refused: %+v lastError=%q", f, c.lastError())
	}
	h.holders.out(holder, recoveryWorkerReply("held native-auto result")...)
	eventually(t, "the reloaded turn settled", func() bool { return !h.record(id).TurnOpen })
	if n := h.holders.opCount("stop " + holder); n != 0 {
		t.Fatalf("held native-auto worker stopped: %v", h.holders.opList())
	}
	if rec := h.record(id); rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("reloaded turn result: %+v", rec.LastTurn)
	}
}

// A fresh launch binds native auto to exactly the holder it starts: a
// Manual launch leaves the binding empty, a native-auto launch writes its
// new holder (both asserted inside nativeAutoRejoinWorker), and a later
// Manual relaunch clears it again.
func TestClaudeChildNativeAutoLaunchBindsHolder(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, true)
	h.holders.out(holder, recoveryWorkerReply("native-auto result")...)
	h.idle(id)
	// The parent no longer grants native auto: the next launch is Manual.
	next := relaunchForStaleMCP(t, h, id, &ParentRef{Kind: ParentLead, ReplyID: leadParent.ReplyID}, "dontAsk")
	if rec := h.record(id); rec.HolderID != next || rec.HolderNativeAutoID != "" || rec.heldNativeAuto() {
		t.Fatalf("manual relaunch kept the binding: holder=%q native=%q", rec.HolderID, rec.HolderNativeAutoID)
	}
	// The relaunched Manual holder has no binding: its dontAsk init passes
	// and the conversation stays Manual.
	h.holders.out(next, initLine("claude-s1", "dontAsk"))
	h.sync(id, next)
	if n := h.holders.opCount("stop " + next); n != 0 {
		t.Fatalf("manual holder stopped on its own init: %v", h.holders.opList())
	}
	if f := heldNativeAutoFlags(h.runner.conv(id)); f.launched || f.reattached {
		t.Fatalf("manual relaunch became native auto: %+v", f)
	}
}

// A worker launched under native auto before this fix carries no binding.
// Its replayed auto init still proves the held classifier, and its first
// live auto init after the reload is admitted.
func TestClaudeChildNativeAutoRejoinReplayedAutoAdmitsLiveInit(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, true)
	c := rejoinNativeAutoWorker(t, h, id, func(rec *Record) { rec.HolderNativeAutoID = "" })
	if rec := h.record(id); rec.HolderNativeAutoID != "" {
		t.Fatalf("pre-fix record kept a binding: %q", rec.HolderNativeAutoID)
	}
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, true, true}) {
		t.Fatalf("after replayed auto init: %+v", f)
	}
	liveAutoTurn(t, h, c, id, holder)
}

// A binding equal to the rejoined holder makes the worker native auto at the
// ownership match, before any line: a ring holding no init (evicted, or a
// turn whose init had not arrived yet) still admits the first live auto init.
func TestClaudeChildNativeAutoRejoinHeldBindingWithoutReplayedInit(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, false)
	c := rejoinNativeAutoWorker(t, h, id, nil)
	if rec := h.record(id); !rec.heldNativeAuto() {
		t.Fatalf("rejoined record: holder=%q native=%q", rec.HolderID, rec.HolderNativeAutoID)
	}
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, true, true}) {
		t.Fatalf("ownership match without replayed init: %+v", f)
	}
	var gen uint64
	c.do(func() { gen = c.procGen })
	b := h.runner.escalations
	b.mu.Lock()
	got, ok := b.latestGen[id]
	b.mu.Unlock()
	if !ok || got != gen {
		t.Fatalf("escalation child generation = %d (%v), want %d", got, ok, gen)
	}
	if got := c.effectiveApprovalStrategy(); got != ApprovalStrategyNativeAuto {
		t.Fatalf("held native-auto protection = %s", got)
	}
	liveAutoTurn(t, h, c, id, holder)
}

// A binding to another holder (an older daemon relaunched the worker and
// kept the member as unknown) authorizes nothing: the rejoin logs it, and
// the live auto init is refused and stops the holder.
func TestClaudeChildNativeAutoRejoinStaleBindingRefusesLiveInit(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, false)
	c := rejoinNativeAutoWorker(t, h, id, func(rec *Record) { rec.HolderNativeAutoID = "stale-holder" })
	if rec := h.record(id); rec.HolderNativeAutoID != "stale-holder" || rec.heldNativeAuto() {
		t.Fatalf("stale record: holder=%q native=%q", rec.HolderID, rec.HolderNativeAutoID)
	}
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, false, false}) {
		t.Fatalf("stale binding trusted: %+v", f)
	}
	if want := "held native-auto binding stale-holder does not match holder " + holder + "; binding ignored"; !strings.Contains(h.log.String(), want) {
		t.Fatalf("missing stale-binding diagnostic %q in log:\n%s", want, h.log.String())
	}
	h.holders.out(holder, initLine("claude-s1", "auto"))
	eventually(t, "the refused holder stopped", func() bool { return h.holders.opCount("stop "+holder) == 1 })
	eventually(t, "the refusal recorded", func() bool { return strings.Contains(c.lastError(), "permission mode") })
	if f := heldNativeAutoFlags(c); f.launched || f.reattached {
		t.Fatalf("refused worker became native auto: %+v", f)
	}
}

// A matching binding protects the held process but grants no eligibility:
// once the current selection no longer derives native auto, a new approval
// is denied and the worker is marked for relaunch.
func TestApprovalStrategyHeldBindingIneligibleDeniesApprovals(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, false)
	c := rejoinNativeAutoWorker(t, h, id, nil)
	h.holders.out(holder, initLine("claude-s1", "auto"))
	h.sync(id, holder)
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, true, true}) {
		t.Fatalf("held binding: %+v", f)
	}
	var eligible bool
	c.do(func() { eligible = !c.heldNativeAutoNeedsRelaunch() })
	if !eligible {
		t.Fatal("fixture: held native-auto worker not eligible before the selection change")
	}
	childStrategySelection(h.runner, c, PermissionReadOnly)
	c.do(func() {
		if !c.heldNativeAutoNeedsRelaunch() {
			t.Error("read-only selection kept native-auto eligibility")
		}
	})
	// The worker's own claudeProcess writes the deny on its holder input.
	h.holders.out(holder, childAutoControlFixture)
	answers := waitClaudeWireAnswers(t, h, holder, 1)
	if a := answers[0]; a.id != "classifier-1" || a.behavior != "deny" || !strings.Contains(a.message, "requires a permission relaunch") {
		t.Fatalf("ineligible held process answer: %+v", a)
	}
	if n := h.holders.opCount("stop " + holder); n != 0 || len(h.state(id).Approvals) != 0 {
		t.Fatalf("ineligible held process escalated or stopped: ops=%v approvals=%+v", h.holders.opList(), h.state(id).Approvals)
	}
	c.do(func() {
		if !c.dirtyPermission {
			t.Error("ineligible held process not marked for relaunch")
		}
	})
	if got := c.effectiveApprovalStrategy(); got != ApprovalStrategyNativeAuto {
		t.Fatalf("held process lost native-auto protection: %s", got)
	}
}

// A real held native-auto worker whose root is gone denies a live prompt on
// its own input and keeps running. After a reload the replayed prompt is
// parked and denied again on that input at the replay's end
// (denyReattachedApprovals), and the rejoined worker still finishes its turn.
func TestClaudeChildNativeAutoRealWorkerDeniesOnItsInput(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, true)
	h.holders.out(holder, childAutoControlFixture)
	answers := waitClaudeWireAnswers(t, h, holder, 1)
	if a := answers[0]; a.id != "classifier-1" || a.behavior != "deny" || a.message != "The root session is unavailable." {
		t.Fatalf("live answer: %+v", a)
	}
	h.sync(id, holder)
	if n := h.holders.opCount("stop " + holder); n != 0 || len(h.state(id).Approvals) != 0 {
		t.Fatalf("live deny stopped or published: ops=%v approvals=%+v lastError=%q", h.holders.opList(), h.state(id).Approvals, h.runner.conv(id).lastError())
	}
	c := rejoinNativeAutoWorker(t, h, id, nil)
	answers = waitClaudeWireAnswers(t, h, holder, 2)
	if a := answers[1]; a.id != "classifier-1" || a.behavior != "deny" || a.message != "Approval denied automatically after daemon restart." {
		t.Fatalf("reattached answer: %+v", a)
	}
	if f := heldNativeAutoFlags(c); f != (nativeAutoFlags{true, true, true}) {
		t.Fatalf("after reattached deny: %+v lastError=%q", f, c.lastError())
	}
	liveAutoTurn(t, h, c, id, holder)
}

// A failed deny write on a real worker fails closed: the worker stops
// rather than leaving its harness waiting on an answer nobody can write.
func TestClaudeChildNativeAutoRealWorkerDenyWriteFailureStops(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, true)
	h.holders.failInputs("control_response", 1)
	h.holders.out(holder, childAutoControlFixture)
	c := h.runner.conv(id)
	wstestutil.Wait(t, "the worker stopped on its failed deny", func() (bool, string) {
		return h.holders.opCount("stop "+holder) == 1 && strings.Contains(c.lastError(), "broken pipe"),
			fmt.Sprintf("ops %v lastError %q", h.holders.opList(), c.lastError())
	})
}

// A Manual worker exposes the same answerer but launches with dontAsk and
// no stdio prompt tool. Under the builtin registration (no worker
// auto-approval) even a stray can_use_tool line on its output is not mapped
// to a prompt (claudeMapper keeps control requests for leads and native-auto
// workers): nothing is answered on its input, nothing is published, and the
// worker keeps running.
func TestClaudeManualWorkerAnswererStaysUnused(t *testing.T) {
	t.Parallel()
	h := heldClaudeWorkerHarness(t, false)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendClaude, "workdir-write")
	h.holders.mu.Lock()
	args := slices.Clone(h.holders.holders[holder].spec.Argv)
	h.holders.mu.Unlock()
	if got, _ := flagValue(args, "--permission-mode"); got != "dontAsk" || slices.Contains(args, "--permission-prompt-tool") {
		t.Fatalf("manual launch args: %v", args)
	}
	c := h.runner.conv(id)
	c.do(func() {
		if ctl := controlsFor(c.proc); ctl.approval == nil || ctl.mode != nil {
			t.Errorf("manual worker controls: approval=%v mode=%v", ctl.approval != nil, ctl.mode != nil)
		}
	})
	h.holders.out(holder, `{"type":"control_request","request_id":"manual-1","request":{"subtype":"can_use_tool","tool_name":"Bash","tool_use_id":"tool-manual","input":{"command":"echo manual"}}}`, childAutoControlFixture)
	h.sync(id, holder)
	if answers := claudeWireAnswers(h, holder); len(answers) != 0 {
		t.Fatalf("manual worker answered a stray prompt: %+v", answers)
	}
	if st := h.state(id); len(st.Approvals) != 0 {
		t.Fatalf("manual worker published a stray prompt: %+v", st.Approvals)
	}
	completeRecoveryWorker(t, h, BackendClaude, holder)
	h.idle(id)
	if n := h.holders.opCount("stop " + holder); n != 0 {
		t.Fatalf("manual worker stopped: %v lastError %q", h.holders.opList(), c.lastError())
	}
	if answers := claudeWireAnswers(h, holder); len(answers) != 0 {
		t.Fatalf("manual worker answered approvals: %+v", answers)
	}
	if st := h.state(id); len(st.Approvals) != 0 {
		t.Fatalf("manual worker published approvals: %+v", st.Approvals)
	}
}

// A replayed prompt can reach the worker after its replay ended (the holder
// counts a record as seen before feeding it, so ReplayDone may overtake the
// last replayed line). It skipped the live fold, so it is denied on the
// worker's input like a prompt parked during the replay, never published
// for a user answer on the worker.
func TestClaudeChildNativeAutoLateReplayedApprovalDenied(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, false)
	c := rejoinNativeAutoWorker(t, h, id, nil)
	a := ApprovalRequest{ID: "late-replayed", Tool: "Bash", ToolUseID: "tool-late", Input: []byte(`{"command":"echo late"}`), DecisionReasonType: "classifier"}
	c.do(func() {
		if c.replaying {
			t.Error("fixture: replay still running")
		}
		c.handle(Event{Replay: true, Approval: &a})
	})
	answers := waitClaudeWireAnswers(t, h, holder, 1)
	if got := answers[0]; got.id != a.ID || got.behavior != "deny" || got.message != "Approval denied automatically after daemon restart." {
		t.Fatalf("late replayed answer: %+v", got)
	}
	if n := h.holders.opCount("stop " + holder); n != 0 || len(h.state(id).Approvals) != 0 {
		t.Fatalf("late replayed prompt stopped or published: ops=%v approvals=%+v lastError=%q", h.holders.opList(), h.state(id).Approvals, c.lastError())
	}
	liveAutoTurn(t, h, c, id, holder)
}

// A prompt the worker raised while no daemon was attached is still pending
// at the rejoin: it is parked during the replay and denied on the worker's
// own input, and the worker goes on with its turn.
func TestClaudeChildNativeAutoPendingAtReloadDenied(t *testing.T) {
	t.Parallel()
	h, id, holder := nativeAutoRejoinWorker(t)
	openNativeAutoTurn(t, h, id, holder, true)
	h.runner.Close()
	h.holders.restart()
	h.holders.out(holder, childAutoControlFixture)
	h.start()
	wait(t, "holder scan after restart", h.runner.rejoined)
	waitRejoinedReplayFinished(t, h, id, "the rejoined worker's replay")
	c := h.runner.conv(id)
	answers := waitClaudeWireAnswers(t, h, holder, 1)
	// The replay parks the prompt (the restart denial); should ReplayDone
	// overtake its line, the live fold denies it for the cold root instead.
	if a := answers[0]; a.id != "classifier-1" || a.behavior != "deny" ||
		(a.message != "Approval denied automatically after daemon restart." && a.message != "The root session is unavailable.") {
		t.Fatalf("pending-at-reload answer: %+v", a)
	}
	if n := h.holders.opCount("stop " + holder); n != 0 || len(h.state(id).Approvals) != 0 {
		t.Fatalf("pending prompt stopped or published: ops=%v approvals=%+v lastError=%q", h.holders.opList(), h.state(id).Approvals, c.lastError())
	}
	liveAutoTurn(t, h, c, id, holder)
}
