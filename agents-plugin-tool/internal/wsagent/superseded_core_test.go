package wsagent

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// supersededFakeHolders is the fake holder host with the Hub's optional
// HolderSuperseded: the test marks which holders sit on a superseded Core.
type supersededFakeHolders struct {
	*fakeHolders
	mu    sync.Mutex
	all   bool
	ids   map[string]bool
	calls atomic.Int64
}

func (s *supersededFakeHolders) HolderSuperseded(id string) bool {
	s.calls.Add(1)
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.all || s.ids[id]
}

func (s *supersededFakeHolders) supersede(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ids[id] = true
}

func (s *supersededFakeHolders) supersedeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.all = true
}

// newSupersededHarness is the held-worker lead harness over a host that
// reports superseded holders, with every Options.Timer a fake the test
// fires. leadIdleZero sets hosted.lead_idle_timeout_seconds to 0.
func newSupersededHarness(t *testing.T, leadIdleZero bool) (*leadHarness, *supersededFakeHolders, *leverTimers) {
	t.Helper()
	h, _ := configureHeldWorkerHarness(t)
	host := &supersededFakeHolders{fakeHolders: h.holders, ids: map[string]bool{}}
	h.opts.Holders = host
	timers := &leverTimers{}
	h.opts.Timer = timers.start
	if leadIdleZero {
		resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemHostedLeadIdleTimeoutSeconds, "0", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
	}
	h.start()
	return h, host, timers
}

// armedSuperseded reads the conversation's armed recycle timer (a loop
// barrier) and the fake channel and duration Options.Timer made for it.
func armedSuperseded(c *conv, timers *leverTimers) (chan time.Time, time.Duration, bool) {
	var armed <-chan time.Time
	c.do(func() { armed = c.superseded.timerC })
	if armed == nil {
		return nil, 0, false
	}
	timers.mu.Lock()
	defer timers.mu.Unlock()
	for i, ch := range timers.chans {
		if (<-chan time.Time)(ch) == armed {
			return ch, timers.durs[i], true
		}
	}
	return nil, 0, false
}

// fireSuperseded waits for the recycle timer to be armed, fires it, and
// returns the delay it was armed with.
func fireSuperseded(t *testing.T, c *conv, timers *leverTimers) time.Duration {
	t.Helper()
	var ch chan time.Time
	var d time.Duration
	wstestutil.Wait(t, "superseded recycle armed", func() (bool, string) {
		var ok bool
		ch, d, ok = armedSuperseded(c, timers)
		return ok, "no armed recycle timer"
	})
	ch <- time.Now()
	// The loop takes the fire as it enters that select case; the request
	// after it is a barrier for the handler's end.
	wstestutil.Wait(t, "superseded recycle fire taken", func() (bool, string) {
		return len(ch) == 0, "fire still queued"
	})
	c.do(func() {})
	return d
}

func spawnRunningChild(t *testing.T, h *leadHarness, lead string) (string, string) {
	t.Helper()
	child, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: h.root, Prompt: "work", Tier: "small",
		Parent: &ParentRef{Kind: ParentLead, ReplyID: lead},
	})
	if err != nil {
		t.Fatal(err)
	}
	holder := h.holder(child.ID)
	h.holders.out(holder, stateLine(HarnessRunning), initLine("child-s1", "dontAsk"))
	wstestutil.Wait(t, "child running", func() (bool, string) {
		st := h.state(child.ID)
		return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
	})
	return child.ID, holder
}

func waitProcessStopped(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	wstestutil.Wait(t, "process stopped", func() (bool, string) {
		st := h.state(id)
		return !st.Process, fmt.Sprintf("process=%v status=%s log=%s", st.Process, st.Status, h.log.String())
	})
}

func assertIdleTimeoutReason(t *testing.T, h *leadHarness, id string) {
	t.Helper()
	reg, err := wsdashboard.ReadRegistration(h.dir, id)
	if err != nil {
		t.Fatal(err)
	}
	if reg.HostExitReason != "idle_timeout" {
		t.Fatalf("host_exit_reason = %q, want idle_timeout", reg.HostExitReason)
	}
	if !strings.Contains(h.log.String(), "process stopped: idle_timeout ("+supersededStopLabel+")") {
		t.Fatalf("no superseded_core stop line in log: %s", h.log.String())
	}
}

// TestSupersededCoreStopsLeadWithRunningChildAndWakesFresh: a lead on a
// superseded holder coordinating a running daemon child stops at its turn
// boundary after the grace, even with lead idle timeout 0, persisting
// idle_timeout; the child keeps its holder, and its completion mail wakes
// the lead on a fresh holder resuming the same session with a fresh MCP
// bearer. The wake landing on a superseded holder again is not re-stopped.
func TestSupersededCoreStopsLeadWithRunningChildAndWakesFresh(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, true)
	lead, leadHolder := h.settledLead()
	c := h.runner.conv(lead)
	c.do(func() {
		if c.idleAfter != 0 {
			t.Errorf("lead idle timeout = %v, want 0", c.idleAfter)
		}
		if c.superseded.timerC != nil {
			t.Error("recycle armed for a current-hash holder")
		}
	})
	child, childHolder := spawnRunningChild(t, h, lead)
	host.supersede(leadHolder)
	oldRec := h.record(lead)

	// A lead turn ends on the superseded holder while the child runs.
	h.send(lead, "next")
	h.holders.out(leadHolder, replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	c.do(func() {
		if c.idleNow() {
			t.Error("running daemon child no longer keeps the idle timer off")
		}
	})
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("turn-end recycle delay = %v, want %v", d, supersededTurnGrace)
	}
	waitProcessStopped(t, h, lead)
	assertIdleTimeoutReason(t, h, lead)
	if !h.runner.IsConversationOpen(lead) {
		t.Fatal("superseded stop closed the lead conversation")
	}
	if st := h.state(child); !st.Process || st.Status != StatusRunning {
		t.Fatalf("child state after lead stop = %+v, want its process running", st)
	}
	if h.record(lead).SessionID != "sess-1" {
		t.Fatalf("session id after stop = %q", h.record(lead).SessionID)
	}

	// Every holder is superseded now: the wake lands on one again.
	host.supersedeAll()
	h.holders.out(childHolder, recoveryWorkerReply("done")...)
	h.idle(child)
	var fresh string
	wstestutil.Wait(t, "lead woken on a fresh holder", func() (bool, string) {
		rec := h.record(lead)
		fresh = rec.HolderID
		return fresh != "" && fresh != leadHolder && rec.HostPID != 0, fmt.Sprintf("holder=%q pid=%d", rec.HolderID, rec.HostPID)
	})
	spec := h.holders.spawned(fresh)
	if got, ok := flagValue(spec.Argv, "--resume"); !ok || got != "sess-1" {
		t.Fatalf("fresh start does not resume the session: %v", spec.Argv)
	}
	if oldRec.MCPToken != "" {
		wstestutil.Wait(t, "fresh MCP bearer", func() (bool, string) {
			rec := h.record(lead)
			return rec.MCPToken != "" && rec.MCPToken != oldRec.MCPToken, fmt.Sprintf("token changed=%v", rec.MCPToken != oldRec.MCPToken)
		})
		if _, _, ok := h.runner.ResolveMCPToken(oldRec.MCPToken); ok {
			t.Fatal("stale MCP bearer still resolves after the fresh start")
		}
	} else {
		t.Log("fixture lead has no MCP bearer; fresh-bearer check skipped")
	}
	wstestutil.Wait(t, "child mail reaches the fresh holder", func() (bool, string) {
		inputs := h.userInputs(fresh)
		return len(inputs) > 0, fmt.Sprintf("inputs=%d", len(inputs))
	})
	h.holders.out(fresh, stateLine(HarnessRunning), initLine("sess-1", "auto"), replyLine("u3", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	if _, _, armed := armedSuperseded(c, timers); armed {
		t.Fatal("loop guard: recycle re-armed on a second superseded holder")
	}
	if st := h.state(lead); !st.Process {
		t.Fatal("loop guard: woken lead re-stopped")
	}
	if !strings.Contains(h.log.String(), "not stopping again") {
		t.Fatalf("no loop-guard line in log: %s", h.log.String())
	}
}

// TestSupersededCoreReattachedIdleLeadStopsAfterReplay: a lead idle on a
// holder that is superseded across a daemon reload stops right after its
// rejoin's replay settles.
func TestSupersededCoreReattachedIdleLeadStopsAfterReplay(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	h.restart()
	var c *conv
	wstestutil.Wait(t, "lead rejoined and replayed", func() (bool, string) {
		c = h.runner.resident(lead)
		if c == nil {
			return false, "not resident"
		}
		var replaying bool
		var holder string
		c.do(func() { replaying, holder = c.replaying, c.rec.HolderID })
		return !replaying && holder == leadHolder, fmt.Sprintf("replaying=%v holder=%q", replaying, holder)
	})
	if d := fireSuperseded(t, c, timers); d != supersededReplayDelay {
		t.Fatalf("post-replay recycle delay = %v, want %v", d, supersededReplayDelay)
	}
	waitProcessStopped(t, h, lead)
	assertIdleTimeoutReason(t, h, lead)
}

// TestSupersededCoreGuardsBlockStop covers the stop predicate's guards on a
// lead whose holder is superseded and a fired evaluation a guard blocks:
// it re-arms with doubling backoff, and stops once the guard clears.
func TestSupersededCoreGuardsBlockStop(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, leadHolder := h.settledLead()
	spawnRunningChild(t, h, lead)
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	var execLive *map[string]int
	blocker := func(set, restore func()) string {
		var got string
		c.do(func() {
			set()
			got = c.supersededStopBlocker()
			restore()
		})
		return got
	}
	if got := blocker(func() {}, func() {}); got != "" {
		t.Fatalf("idle lead with a running daemon child blocked by %q", got)
	}
	for _, tc := range []struct {
		name, want   string
		set, restore func()
	}{
		{"active turn", "turn", func() { c.turn = true }, func() { c.turn = false }},
		{"pending approval", "pending_approval",
			func() { c.mu.Lock(); c.approvals = append(c.approvals, ApprovalRequest{}); c.mu.Unlock() },
			func() { c.mu.Lock(); c.approvals = nil; c.mu.Unlock() }},
		{"live exec", "live_exec",
			func() { execLive = c.r.exec.live.Load(); m := map[string]int{c.id: 1}; c.r.exec.live.Store(&m) },
			func() { c.r.exec.live.Store(execLive) }},
		{"unbound exec", "live_exec",
			func() { c.r.exec.deferred.Store(true) },
			func() { c.r.exec.deferred.Store(false) }},
		{"native subagent without background tasks", "native_subagent",
			func() { c.bgTasks = 0; c.live.runningNativeAgents.Store(1) },
			func() { c.live.runningNativeAgents.Store(0) }},
		{"retiring holder", "retiring_holder", func() { c.workerRetiring = true }, func() { c.workerRetiring = false }},
		{"empty session id", "no_session_id",
			func() { c.mu.Lock(); c.rec.SessionID = ""; c.mu.Unlock() },
			func() { c.mu.Lock(); c.rec.SessionID = "sess-1"; c.mu.Unlock() }},
		{"session file only stays resumable", "",
			func() { c.mu.Lock(); c.rec.SessionID, c.rec.SessionFile = "", "/sessions/s.jsonl"; c.mu.Unlock() },
			func() { c.mu.Lock(); c.rec.SessionID, c.rec.SessionFile = "sess-1", ""; c.mu.Unlock() }},
		{"native discarded", "native_discarded",
			func() { c.mu.Lock(); c.rec.NativeDiscardedAt = "2026-12-24T00:00:00Z"; c.mu.Unlock() },
			func() { c.mu.Lock(); c.rec.NativeDiscardedAt = ""; c.mu.Unlock() }},
		{"queued mail", "queued_input",
			func() { c.mu.Lock(); c.rec.Mail = []string{"held"}; c.mu.Unlock() },
			func() { c.mu.Lock(); c.rec.Mail = nil; c.mu.Unlock() }},
		{"wrap hold", "wrap_hold", func() { c.wrapHold = true }, func() { c.wrapHold = false }},
	} {
		if got := blocker(tc.set, tc.restore); got != tc.want {
			t.Errorf("%s: blocker = %q, want %q", tc.name, got, tc.want)
		}
	}

	// A fired evaluation a guard blocks backs off and keeps the process.
	c.do(func() {
		c.mu.Lock()
		c.approvals = append(c.approvals, ApprovalRequest{})
		c.mu.Unlock()
		c.armSupersededRecycle(supersededTurnGrace)
	})
	fireSuperseded(t, c, timers)
	_, d, ok := armedSuperseded(c, timers)
	if !ok || d != supersededBackoffMin {
		t.Fatalf("first backoff = %v armed=%v, want %v", d, ok, supersededBackoffMin)
	}
	if d := fireSuperseded(t, c, timers); d != supersededBackoffMin {
		t.Fatalf("fired backoff = %v, want %v", d, supersededBackoffMin)
	}
	if _, d, ok := armedSuperseded(c, timers); !ok || d != 2*supersededBackoffMin {
		t.Fatalf("second backoff = %v armed=%v, want %v", d, ok, 2*supersededBackoffMin)
	}
	if !h.state(lead).Process {
		t.Fatal("a blocked evaluation stopped the process")
	}
	if !strings.Contains(h.log.String(), "stop deferred by pending_approval") {
		t.Fatalf("no blocking-guard line in log: %s", h.log.String())
	}
	c.do(func() {
		c.mu.Lock()
		c.approvals = nil
		c.mu.Unlock()
	})
	fireSuperseded(t, c, timers)
	waitProcessStopped(t, h, lead)
	assertIdleTimeoutReason(t, h, lead)
}

// TestSupersededCoreTurnCancelsRecycle: a new turn cancels the armed grace,
// and its end restarts it.
func TestSupersededCoreTurnCancelsRecycle(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	c.do(func() { c.armSupersededRecycle(supersededTurnGrace) })
	if _, _, ok := armedSuperseded(c, timers); !ok {
		t.Fatal("recycle not armed on a superseded holder")
	}
	h.send(lead, "next")
	wstestutil.Wait(t, "turn running", func() (bool, string) {
		st := h.state(lead)
		return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
	})
	if _, _, ok := armedSuperseded(c, timers); ok {
		t.Fatal("a new turn left the recycle armed")
	}
	h.holders.out(leadHolder, replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("restarted grace = %v, want %v", d, supersededTurnGrace)
	}
	waitProcessStopped(t, h, lead)
}

// TestSupersededCoreInertWithoutHostInterface: a holder host without
// HolderSuperseded never arms the recycle and logs that once.
func TestSupersededCoreInertWithoutHostInterface(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	lead, leadHolder := h.settledLead()
	h.send(lead, "next")
	h.holders.out(leadHolder, replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	c := h.runner.conv(lead)
	c.do(func() {
		if c.superseded.timerC != nil {
			t.Error("recycle armed without HolderSuperseded")
		}
	})
	if n := strings.Count(h.log.String(), supersededStopLabel+" recycle inert"); n != 1 {
		t.Fatalf("inert line logged %d times, want 1: %s", n, h.log.String())
	}
	if !h.state(lead).Process {
		t.Fatal("inert recycle stopped the lead")
	}
}
