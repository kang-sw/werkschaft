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
	h := nativeAutoLeadHarness(t)
	h.opts.WSMCP = func(string) (MCPCommand, error) { return MCPCommand{Command: "/unused/ws-mcp"}, nil }
	reg := h.opts.Backends[BackendClaude]
	reg.WorkerCapable, reg.WorkerHTTPMCP, reg.WorkerAutoApprove = true, true, true
	reg.WorkerProfile = AgentWorkerProfile(BackendClaude)
	h.opts.Backends[BackendClaude] = reg
	if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.opts.Config, "small", "", "claude-small", BackendClaude, "high"); err != nil {
		t.Fatal(err)
	}
	// Every daemon of the test serves the worker MCP at the same URL, so a
	// rejoin keeps the worker's ws-mcp route instead of relaunching it.
	h.endpoint = "http://127.0.0.1:1"
	h.start()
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
	// The worker's claudeProcess exposes no approval answerer (its process
	// controls are lead-only); capture the answer as the attach recovery
	// test does.
	var proc *rootFoldProc
	c.do(func() {
		proc = &rootFoldProc{Process: c.proc}
		c.setStatus(func() { c.proc = proc })
	})
	h.holders.out(holder, childAutoControlFixture)
	wstestutil.Wait(t, "the approval denied for relaunch", func() (bool, string) {
		answers := proc.snapshot()
		for _, a := range answers {
			if a.request.ID == "classifier-1" && !a.allow && strings.Contains(string(a.wire), "requires a permission relaunch") {
				return true, ""
			}
		}
		return false, fmt.Sprintf("answers %+v ops %v lastError %q", answers, h.holders.opList(), c.lastError())
	})
	if n := len(proc.snapshot()); n != 1 || len(h.state(id).Approvals) != 0 {
		t.Fatalf("ineligible held process escalated: answers=%d approvals=%+v", n, h.state(id).Approvals)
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
