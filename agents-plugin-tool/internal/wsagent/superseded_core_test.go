package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// supersededFakeHolders is the fake holder host with the Hub's optional
// HolderSuperseded and HolderCoreState: the test marks which holders sit on
// a superseded Core (ids, or every known one with all) and which are known
// entries of a current Core generation (known; a superseded id is known).
type supersededFakeHolders struct {
	*fakeHolders
	mu    sync.Mutex
	all   bool
	ids   map[string]bool
	known map[string]bool
	calls atomic.Int64
}

func (s *supersededFakeHolders) HolderCoreState(id string) (known, superseded bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ids[id] {
		return true, true
	}
	if s.known[id] {
		return true, s.all
	}
	return false, false
}

// know marks id a known holder of a current, expected-hash Core.
func (s *supersededFakeHolders) know(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.known[id] = true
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

// supersededRowJobs is fakeExecJobs with execjob.Hosted's optional
// RunningRows: rows and the RunningOwners counts are set independently, so
// a count above the rows models a job that ended but awaits its notice
// admission (decision 9210).
type supersededRowJobs struct {
	*fakeExecJobs
	rowsMu sync.Mutex
	rows   []execjob.HostedJobRow
}

func newSupersededRowJobs() *supersededRowJobs {
	return &supersededRowJobs{fakeExecJobs: newFakeExecJobs()}
}

func (f *supersededRowJobs) RunningRows() []execjob.HostedJobRow {
	f.rowsMu.Lock()
	defer f.rowsMu.Unlock()
	return slices.Clone(f.rows)
}

// setRows replaces every row and sets owner's raw running count.
func (f *supersededRowJobs) setRows(owner string, count int, rows ...execjob.HostedJobRow) {
	f.rowsMu.Lock()
	f.rows = slices.Clone(rows)
	f.rowsMu.Unlock()
	f.set(owner, count)
}

// settleSpawnSignal waits for the loop to take a queued spawn signal (an
// ExecJobsChanged reconsider) and finish its handler: the request after
// it is the barrier, as in fireSuperseded.
func settleSpawnSignal(t *testing.T, c *conv) {
	t.Helper()
	wstestutil.Wait(t, "spawn signal taken", func() (bool, string) {
		return len(c.spawnC) == 0, "spawn signal still queued"
	})
	c.do(func() {})
}

// newSupersededHarness is the held-worker lead harness over a host that
// reports superseded holders, with every Options.Timer a fake the test
// fires. leadIdleZero sets hosted.lead_idle_timeout_seconds to 0.
func newSupersededHarness(t *testing.T, leadIdleZero bool) (*leadHarness, *supersededFakeHolders, *leverTimers) {
	t.Helper()
	return newSupersededHarnessAt(t, leadIdleZero, nil)
}

// newSupersededHarnessAt is newSupersededHarness whose Options.Now reads
// clock, so a residency ages only as the test advances it; nil keeps the
// wall clock.
func newSupersededHarnessAt(t *testing.T, leadIdleZero bool, clock *testClock) (*leadHarness, *supersededFakeHolders, *leverTimers) {
	t.Helper()
	h, _ := configureHeldWorkerHarness(t)
	host := &supersededFakeHolders{fakeHolders: h.holders, ids: map[string]bool{}, known: map[string]bool{}}
	h.opts.Holders = host
	timers := &leverTimers{}
	h.opts.Timer = timers.start
	if clock != nil {
		h.opts.Now = clock.Now
	}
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
		{"compacting", "compacting", func() { c.compacting = true }, func() { c.compacting = false }},
		{"compact command", "compact_command", func() { c.compactCommand = true }, func() { c.compactCommand = false }},
		{"pending steer", "pending_steer",
			func() { c.mu.Lock(); c.steered = []steeredReport{{Text: "steer"}}; c.mu.Unlock() },
			func() { c.mu.Lock(); c.steered = nil; c.mu.Unlock() }},
		{"pending report", "queued_input",
			func() { c.mu.Lock(); c.rec.Reports = []string{"report"}; c.mu.Unlock() },
			func() { c.mu.Lock(); c.rec.Reports = nil; c.mu.Unlock() }},
		// Only a lead's scheduled quota continuation parks reports
		// (reportsParked), and that continuation is the guard.
		{"parked report", "quota_continuation",
			func() {
				c.mu.Lock()
				c.rec.Reports, c.parkedReports = []string{"report"}, 1
				c.rec.QuotaContinuation = &QuotaContinuation{Status: QuotaContinuationScheduled, ResumeAt: c.r.opts.Now().Add(time.Hour).UnixMilli()}
				c.mu.Unlock()
				if !c.reportsParked() {
					t.Error("parked report: reportsParked = false")
				}
			},
			func() {
				c.mu.Lock()
				c.rec.Reports, c.parkedReports, c.rec.QuotaContinuation = nil, 0, nil
				c.mu.Unlock()
			}},
		{"settlement awaiting exec", "pending_settlement",
			func() { c.pendingSettlement = &settlementRetry{awaitExec: true} },
			func() { c.pendingSettlement = nil }},
		{"held exec notice", "queued_input",
			func() { c.mu.Lock(); c.held, c.heldExec = 1, 1; c.mu.Unlock() },
			func() { c.mu.Lock(); c.held, c.heldExec = 0, 0; c.mu.Unlock() }},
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

// TestSupersededCoreExecPinScopedToSupersededHolders: on a superseded
// holder, live_exec blocks the stop only for this conversation's exec on a
// superseded, unknown or not yet recorded holder, or a job that ended but
// awaits notice admission ((7420)=a, decisions 9200/9208/9210); exec on a
// current-hash Core and in-daemon web research do not. A fired evaluation
// the old-Core job blocks backs off and keeps the process; once the job
// ends, its change signal re-arms the grace, the next evaluation stops,
// and a later wake starts fresh on a holder that is not superseded.
func TestSupersededCoreExecPinScopedToSupersededHolders(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, leadHolder := h.settledLead()
	jobs := newSupersededRowJobs()
	h.runner.BindExecJobs(jobs)
	const oldCore, newCore = "core-old-holder", "core-new-holder"
	host.supersede(oldCore)
	host.know(newCore)
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	settleSpawnSignal(t, c)
	blocker := func() (got string, jobIDs []string) {
		c.do(func() {
			got = c.supersededStopBlocker()
			_, _, jobIDs = c.supersededExecPin()
		})
		return got, jobIDs
	}
	if got, _ := blocker(); got != "" {
		t.Fatalf("idle lead with no exec blocked by %q", got)
	}
	row := func(id, holder string) execjob.HostedJobRow {
		return execjob.HostedJobRow{ID: id, Owner: lead, HolderID: holder}
	}
	for _, tc := range []struct {
		name  string
		count int
		rows  []execjob.HostedJobRow
		want  string
		jobs  []string
	}{
		{"old-Core exec", 1, []execjob.HostedJobRow{row("exec_old", oldCore)}, "live_exec", []string{"exec_old"}},
		{"holder not yet recorded", 1, []execjob.HostedJobRow{row("exec_starting", "")}, "live_exec", []string{"exec_starting"}},
		{"holder unknown to the host", 1, []execjob.HostedJobRow{row("exec_uncensused", "core-uncensused")}, "live_exec", []string{"exec_uncensused"}},
		{"ended job awaiting notice admission", 2, []execjob.HostedJobRow{row("exec_new", newCore)}, "live_exec", nil},
		{"new-Core exec", 1, []execjob.HostedJobRow{row("exec_new", newCore)}, "", nil},
		{"another owner's old-Core exec", 0, []execjob.HostedJobRow{{ID: "exec_other", Owner: "someone-else", HolderID: oldCore}}, "", nil},
	} {
		jobs.setRows(lead, tc.count, tc.rows...)
		got, ids := blocker()
		if got != tc.want || !slices.Equal(ids, tc.jobs) {
			t.Errorf("%s: blocker = %q jobs=%v, want %q jobs=%v", tc.name, got, ids, tc.want, tc.jobs)
		}
	}
	jobs.setRows(lead, 0)

	// In-daemon web research counts in execLive (ownsLiveExec, which the
	// ordinary idle policy keeps), but has no Core holder and no row.
	h.runner.webResearch.mu.Lock()
	if h.runner.webResearch.jobs == nil {
		h.runner.webResearch.jobs = map[string]*webResearchJob{}
	}
	h.runner.webResearch.jobs["research-1"] = &webResearchJob{id: "research-1", owner: lead}
	h.runner.webResearch.mu.Unlock()
	h.runner.ExecJobsChanged()
	settleSpawnSignal(t, c)
	var owns bool
	var got string
	c.do(func() { owns, got = c.ownsLiveExec(), c.supersededStopBlocker() })
	if !owns || got != "" {
		t.Fatalf("web research only: ownsLiveExec=%v blocker=%q, want true and \"\"", owns, got)
	}
	h.runner.webResearch.mu.Lock()
	delete(h.runner.webResearch.jobs, "research-1")
	h.runner.webResearch.mu.Unlock()
	h.runner.ExecJobsChanged()
	settleSpawnSignal(t, c)

	// The old-Core job pins the fired evaluations, which back off.
	jobs.setRows(lead, 1, row("exec_old", oldCore))
	h.runner.ExecJobsChanged()
	settleSpawnSignal(t, c)
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("exec-change recycle delay = %v, want %v", d, supersededTurnGrace)
	}
	if d := fireSuperseded(t, c, timers); d != supersededBackoffMin {
		t.Fatalf("first backoff = %v, want %v", d, supersededBackoffMin)
	}
	if _, d, ok := armedSuperseded(c, timers); !ok || d != 2*supersededBackoffMin {
		t.Fatalf("second backoff = %v armed=%v, want %v", d, ok, 2*supersededBackoffMin)
	}
	if !h.state(lead).Process {
		t.Fatal("an old-Core exec job's evaluation stopped the process")
	}
	if !strings.Contains(h.log.String(), "stop deferred by live_exec") {
		t.Fatalf("no live_exec blocking line in log: %s", h.log.String())
	}

	// The job ends: its change signal re-arms the grace sooner than the
	// backoff, and that evaluation stops.
	jobs.setRows(lead, 0)
	h.runner.ExecJobsChanged()
	settleSpawnSignal(t, c)
	if _, d, ok := armedSuperseded(c, timers); !ok || d != supersededTurnGrace {
		t.Fatalf("re-armed after the job ended = %v armed=%v, want %v", d, ok, supersededTurnGrace)
	}
	fireSuperseded(t, c, timers)
	waitProcessStopped(t, h, lead)
	assertIdleTimeoutReason(t, h, lead)

	// A later wake starts fresh, resuming the session, on a holder that is
	// not superseded.
	h.send(lead, "next")
	var fresh string
	wstestutil.Wait(t, "lead woken on a fresh holder", func() (bool, string) {
		rec := h.record(lead)
		fresh = rec.HolderID
		return fresh != "" && fresh != leadHolder && rec.HostPID != 0, fmt.Sprintf("holder=%q pid=%d", rec.HolderID, rec.HostPID)
	})
	if host.HolderSuperseded(fresh) {
		t.Fatalf("fresh holder %s is superseded", fresh)
	}
	if got, ok := flagValue(h.holders.spawned(fresh).Argv, "--resume"); !ok || got != "sess-1" {
		t.Fatalf("fresh start does not resume the session: %v", h.holders.spawned(fresh).Argv)
	}
}

// supersededOnlyHolders is a holder host that reports superseded holders but
// has no HolderCoreState.
type supersededOnlyHolders struct {
	*fakeHolders
	host *supersededFakeHolders
}

func (s *supersededOnlyHolders) HolderSuperseded(id string) bool {
	return s.host.HolderSuperseded(id)
}

// TestSupersededCoreExecPinFailsClosed: when the exec source lists no rows or
// the holder host cannot tell a current Core, any live exec job of the
// conversation blocks as live_exec, even one that runs on a current Core.
func TestSupersededCoreExecPinFailsClosed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name                string
		rows, holderCoreAPI bool
	}{
		{"source without RunningRows", false, true},
		{"host without HolderCoreState", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			const newCore = "core-new-holder"
			h, _ := configureHeldWorkerHarness(t)
			host := &supersededFakeHolders{fakeHolders: h.holders, ids: map[string]bool{}, known: map[string]bool{newCore: true}}
			h.opts.Holders = host
			if !tc.holderCoreAPI {
				h.opts.Holders = &supersededOnlyHolders{fakeHolders: h.holders, host: host}
			}
			h.opts.Timer = (&leverTimers{}).start
			h.start()
			lead, leadHolder := h.settledLead()
			host.supersede(leadHolder)
			c := h.runner.conv(lead)
			rowJobs := newSupersededRowJobs()
			if tc.rows {
				h.runner.BindExecJobs(rowJobs)
			} else {
				h.runner.BindExecJobs(rowJobs.fakeExecJobs)
			}
			check := func(count int, want string) {
				t.Helper()
				rowJobs.setRows(lead, count, slices.Repeat([]execjob.HostedJobRow{{ID: "exec_new", Owner: lead, HolderID: newCore}}, count)...)
				h.runner.ExecJobsChanged()
				settleSpawnSignal(t, c)
				var got string
				var n int
				var ids []string
				c.do(func() {
					got = c.supersededStopBlocker()
					_, n, ids = c.supersededExecPin()
				})
				if got != want || n != count || len(ids) != 0 {
					t.Fatalf("%d jobs: blocker = %q n=%d ids=%v, want %q n=%d and no ids", count, got, n, ids, want, count)
				}
			}
			check(0, "")
			check(1, "live_exec")
			check(0, "")
		})
	}
}

// TestSupersededCoreStopsNonLeadWithRunningChildAndWakesFresh: a non-lead
// worker on a superseded holder whose only activity is a running daemon
// child keeps ordinary holding (its ancestors still see the subtree
// active), but that child does not pin the superseded stop (decision
// 9200): it stops after the grace like a lead. A pending settlement still
// blocks, the worktree.release occupancy is the same before and after the
// stop, and the child's report wakes the worker fresh on a holder that is
// not superseded (decision 9212).
func TestSupersededCoreStopsNonLeadWithRunningChildAndWakesFresh(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, _ := h.settledLead()
	worker, workerHolder := spawnRunningChild(t, h, lead)
	grand, err := h.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: h.root, Prompt: "subtask", Tier: "small",
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: worker},
	})
	if err != nil {
		t.Fatal(err)
	}
	grandHolder := h.holder(grand.ID)
	h.holders.out(grandHolder, stateLine(HarnessRunning), initLine("grand-s1", "dontAsk"))
	wstestutil.Wait(t, "grandchild running", func() (bool, string) {
		st := h.state(grand.ID)
		return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
	})

	// The worker's turn ends on a superseded holder while its child runs.
	host.supersede(workerHolder)
	h.holders.out(workerHolder, recoveryWorkerReply("delegated")...)
	h.idle(worker)
	c := h.runner.conv(worker)
	var holding, lead0 bool
	c.do(func() {
		c.mu.Lock()
		holding, lead0 = c.holding, c.rec.Lead
		c.mu.Unlock()
	})
	if lead0 || !holding {
		t.Fatalf("worker lead=%v holding=%v, want a non-lead whose running child keeps ordinary holding", lead0, holding)
	}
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
		t.Fatalf("idle non-lead with a running daemon child blocked by %q", got)
	}
	if got := blocker(func() { c.pendingSettlement = &settlementRetry{} }, func() { c.pendingSettlement = nil }); got != "pending_settlement" {
		t.Fatalf("pending settlement: blocker = %q, want pending_settlement", got)
	}
	// These sources have no guard of their own: only the holder-scoped
	// holding view keeps the worker that still has them.
	for _, tc := range []struct {
		name         string
		set, restore func()
	}{
		{"durable steer",
			func() {
				c.mu.Lock()
				c.rec.DurableSteers = []durableSteer{{ID: "steer-1", Text: "steer"}}
				c.mu.Unlock()
			},
			func() { c.mu.Lock(); c.rec.DurableSteers = nil; c.mu.Unlock() }},
		{"cutover nudge", func() { c.cutoverNudge = "nudge" }, func() { c.cutoverNudge = "" }},
		{"cutover instruction", func() { c.cutoverInstructing = true }, func() { c.cutoverInstructing = false }},
		{"compaction cut to resume", func() { c.compactCutResume = true }, func() { c.compactCutResume = false }},
	} {
		if got := blocker(tc.set, tc.restore); got != "holding" {
			t.Errorf("%s: blocker = %q, want holding", tc.name, got)
		}
	}
	// A non-lead never parks reports (reportsParked), so its report blocks
	// before the holding view.
	if got := blocker(
		func() { c.mu.Lock(); c.rec.Reports, c.parkedReports = []string{"report"}, 1; c.mu.Unlock() },
		func() { c.mu.Lock(); c.rec.Reports, c.parkedReports = nil, 0; c.mu.Unlock() },
	); got != "queued_input" {
		t.Errorf("worker report: blocker = %q, want queued_input", got)
	}
	if got := blocker(func() {}, func() {}); got != "" {
		t.Fatalf("restored worker blocked by %q", got)
	}

	occupancy := func() []string {
		var out []string
		for _, child := range h.runner.ActiveChildrenInWorktree(h.root) {
			if !child.BoundBeforeRelease && child.State != AgentClosed {
				out = append(out, child.Address)
			}
		}
		slices.Sort(out)
		return out
	}
	before := occupancy()
	if !slices.Contains(before, AgentAddress(worker)) || !slices.Contains(before, AgentAddress(grand.ID)) {
		t.Fatalf("occupancy before the stop = %v, want the worker and its child", before)
	}
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("turn-end recycle delay = %v, want %v", d, supersededTurnGrace)
	}
	waitProcessStopped(t, h, worker)
	// Only a lead's row records host_exit_reason; a worker's labelled stop
	// shows in the daemon log.
	if line := "agent " + worker + ": process stopped: idle_timeout (" + supersededStopLabel + ")"; !strings.Contains(h.log.String(), line) {
		t.Fatalf("no worker superseded_core stop line in log: %s", h.log.String())
	}
	if !h.runner.IsConversationOpen(worker) {
		t.Fatal("superseded stop closed the worker conversation")
	}
	if st := h.state(grand.ID); !st.Process || st.Status != StatusRunning {
		t.Fatalf("grandchild after the worker stop = %+v, want its process running", st)
	}
	if after := occupancy(); !slices.Equal(after, before) {
		t.Fatalf("occupancy after the stop = %v, want %v", after, before)
	}

	// The child's report wakes the worker fresh, resuming its session.
	h.holders.out(grandHolder, recoveryWorkerReply("subtask done")...)
	h.idle(grand.ID)
	var fresh string
	wstestutil.Wait(t, "worker woken on a fresh holder", func() (bool, string) {
		rec := h.record(worker)
		fresh = rec.HolderID
		return fresh != "" && fresh != workerHolder && rec.HostPID != 0, fmt.Sprintf("holder=%q pid=%d", rec.HolderID, rec.HostPID)
	})
	if host.HolderSuperseded(fresh) {
		t.Fatalf("fresh holder %s is superseded", fresh)
	}
	if got, ok := flagValue(h.holders.spawned(fresh).Argv, "--resume"); !ok || got != "child-s1" {
		t.Fatalf("fresh start does not resume the worker session: %v", h.holders.spawned(fresh).Argv)
	}
	wstestutil.Wait(t, "child report reaches the fresh holder", func() (bool, string) {
		inputs := h.userInputs(fresh)
		return len(inputs) > 0, fmt.Sprintf("inputs=%d", len(inputs))
	})
}

// maxAgeAlerts returns id's max_age_alert lines, each from its holder= on.
func maxAgeAlerts(h *leadHarness, id string) []string {
	prefix := "agent " + id + ": " + supersededStopLabel + ": max_age_alert "
	var out []string
	for _, line := range strings.Split(h.log.String(), "\n") {
		if rest, ok := strings.CutPrefix(line, prefix); ok {
			out = append(out, rest)
		}
	}
	return out
}

func assertMaxAgeAlerts(t *testing.T, h *leadHarness, id, when string, want ...string) {
	t.Helper()
	if got := maxAgeAlerts(h, id); !slices.Equal(got, want) {
		t.Fatalf("%s: max_age_alert lines = %q, want %q", when, got, want)
	}
}

// supersededTurn runs one turn on holder from its send to its settled end.
func supersededTurn(t *testing.T, h *leadHarness, id, holder, uuid string) {
	t.Helper()
	h.send(id, "next")
	wstestutil.Wait(t, "turn running", func() (bool, string) {
		st := h.state(id)
		return st.Status == StatusRunning, fmt.Sprintf("status=%s", st.Status)
	})
	h.holders.out(holder, replyLine(uuid, "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
}

// TestSupersededCoreMaxAgeAlertLiveExec: a conversation an old-Core exec job
// pins past 30m logs one max_age_alert naming live_exec and the job, repeats
// it only after 10m or when the pin changes, and is otherwise untouched: the
// process keeps running, the guard holds, and the backoff goes on.
func TestSupersededCoreMaxAgeAlertLiveExec(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	h, host, timers := newSupersededHarnessAt(t, false, clock)
	lead, leadHolder := h.settledLead()
	jobs := newSupersededRowJobs()
	h.runner.BindExecJobs(jobs)
	const oldCore = "core-old-holder"
	host.supersede(oldCore)
	c := h.runner.conv(lead)
	settleSpawnSignal(t, c)
	jobs.setRows(lead, 1, execjob.HostedJobRow{ID: "exec_old", Owner: lead, HolderID: oldCore})
	host.supersede(leadHolder)
	h.runner.ExecJobsChanged()
	settleSpawnSignal(t, c)

	fire := func(want, wantNext time.Duration) {
		t.Helper()
		if d := fireSuperseded(t, c, timers); d != want {
			t.Fatalf("fired delay = %v, want %v", d, want)
		}
		if _, d, ok := armedSuperseded(c, timers); !ok || d != wantNext {
			t.Fatalf("next delay = %v armed=%v, want %v", d, ok, wantNext)
		}
	}
	line := func(age, pin string) string {
		jobs := "0 []"
		if pin == "live_exec" {
			jobs = "1 [exec_old]"
		}
		return "holder=" + leadHolder + " age=" + age + " pin=" + pin + " exec_jobs=" + jobs
	}

	clock.advance(supersededMaxAgeAlert - time.Second)
	fire(supersededTurnGrace, supersededBackoffMin)
	assertMaxAgeAlerts(t, h, lead, "before 30m")
	clock.advance(time.Second)
	fire(supersededBackoffMin, 2*supersededBackoffMin)
	want := []string{line("30m0s", "live_exec")}
	assertMaxAgeAlerts(t, h, lead, "at 30m", want...)
	clock.advance(supersededMaxAgeAlertEvery - time.Second)
	fire(2*supersededBackoffMin, 4*supersededBackoffMin)
	assertMaxAgeAlerts(t, h, lead, "same pin within 10m", want...)
	clock.advance(time.Second)
	fire(4*supersededBackoffMin, 8*supersededBackoffMin)
	want = append(want, line("40m0s", "live_exec"))
	assertMaxAgeAlerts(t, h, lead, "after 10m", want...)

	// The pin changes within 10m of the last line.
	clock.advance(time.Minute)
	jobs.setRows(lead, 0)
	c.do(func() { c.workerRetiring = true })
	fire(8*supersededBackoffMin, supersededBackoffMax)
	want = append(want, line("41m0s", "retiring_holder"))
	assertMaxAgeAlerts(t, h, lead, "pin change within 10m", want...)

	jobs.setRows(lead, 1, execjob.HostedJobRow{ID: "exec_old", Owner: lead, HolderID: oldCore})
	var guard string
	c.do(func() { c.workerRetiring = false; guard = c.supersededStopBlocker() })
	if guard != "live_exec" {
		t.Fatalf("blocker past the max age = %q, want live_exec", guard)
	}
	if !h.state(lead).Process || strings.Contains(h.log.String(), "process stopped") {
		t.Fatalf("the max-age alert stopped the process: %s", h.log.String())
	}
}

// TestSupersededCoreMaxAgeAlertTurnCadence: turns that keep starting before
// the grace fires never let an evaluation run, yet the residency ages across
// them and the arm path logs one turn_cadence line past 30m, again only
// after 10m. The grace itself does not change, and still stops the process.
func TestSupersededCoreMaxAgeAlertTurnCadence(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	h, host, timers := newSupersededHarnessAt(t, false, clock)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	line := func(age string) string {
		return "holder=" + leadHolder + " age=" + age + " pin=turn_cadence exec_jobs=0 []"
	}
	var want []string
	for i, step := range []struct {
		advance time.Duration
		alert   string
	}{
		{0, ""}, // the first turn end starts the age
		{15 * time.Minute, ""},
		{15*time.Minute - time.Second, ""},
		{time.Second, "30m0s"},
		{20 * time.Second, ""},
		{supersededMaxAgeAlertEvery - 21*time.Second, ""},
		{time.Second, "40m0s"},
	} {
		clock.advance(step.advance)
		supersededTurn(t, h, lead, leadHolder, fmt.Sprintf("cadence-%d", i))
		if step.alert != "" {
			want = append(want, line(step.alert))
		}
		assertMaxAgeAlerts(t, h, lead, fmt.Sprintf("turn %d", i), want...)
		if _, d, ok := armedSuperseded(c, timers); !ok || d != supersededTurnGrace {
			t.Fatalf("turn %d: next delay = %v armed=%v, want %v", i, d, ok, supersededTurnGrace)
		}
	}
	if !h.state(lead).Process {
		t.Fatal("the max-age alert stopped the process")
	}
	fireSuperseded(t, c, timers)
	waitProcessStopped(t, h, lead)
	assertMaxAgeAlerts(t, h, lead, "after the stop", want...)
	var cleared bool
	c.do(func() {
		s := &c.superseded
		cleared = s.stoppedFrom == leadHolder && s.firstSupersededAt.IsZero() && s.residentOn == "" && s.alertedAt.IsZero() && s.alertedPin == ""
	})
	if !cleared {
		t.Fatal("the stop kept the superseded residency")
	}
}

// TestSupersededCoreMaxAgeAlertLoopGuard: a conversation the loop guard
// leaves on a second superseded holder has no recycle timer, and still logs
// one loop_guard line once resident there past 30m, counted from that
// holder.
func TestSupersededCoreMaxAgeAlertLoopGuard(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	h, host, timers := newSupersededHarnessAt(t, false, clock)
	lead, leadHolder := h.settledLead()
	host.supersedeAll()
	c := h.runner.conv(lead)
	supersededTurn(t, h, lead, leadHolder, "u2")
	clock.advance(supersededMaxAgeAlert - time.Minute)
	fireSuperseded(t, c, timers)
	waitProcessStopped(t, h, lead)

	h.send(lead, "wake")
	var second string
	wstestutil.Wait(t, "lead woken on a second holder", func() (bool, string) {
		rec := h.record(lead)
		second = rec.HolderID
		return second != "" && second != leadHolder && rec.HostPID != 0, fmt.Sprintf("holder=%q pid=%d", rec.HolderID, rec.HostPID)
	})
	h.holders.out(second, stateLine(HarnessRunning), initLine("sess-1", "auto"), replyLine("u3", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	clock.advance(supersededMaxAgeAlert - time.Second)
	supersededTurn(t, h, lead, second, "u4")
	assertMaxAgeAlerts(t, h, lead, "before 30m on the second holder")
	clock.advance(time.Second)
	supersededTurn(t, h, lead, second, "u5")
	want := "holder=" + second + " age=30m0s pin=loop_guard exec_jobs=0 []"
	assertMaxAgeAlerts(t, h, lead, "at 30m on the second holder", want)
	supersededTurn(t, h, lead, second, "u6")
	assertMaxAgeAlerts(t, h, lead, "within 10m", want)
	if _, _, armed := armedSuperseded(c, timers); armed {
		t.Fatal("the alert armed a loop-guarded recycle")
	}
	if !h.state(lead).Process {
		t.Fatal("the alert stopped a loop-guarded lead")
	}
}

// TestSupersededCoreTurnResetsDeferredLogSuppression: the 5m suppression of
// the blocked-evaluation line does not carry over a turn: the first blocked
// evaluation after it logs again.
func TestSupersededCoreTurnResetsDeferredLogSuppression(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	h, host, timers := newSupersededHarnessAt(t, false, clock)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	deferred := func(when string, want int) {
		t.Helper()
		if n := strings.Count(h.log.String(), "stop deferred by retiring_holder"); n != want {
			t.Fatalf("%s: deferred lines = %d, want %d: %s", when, n, want, h.log.String())
		}
	}
	blockedFire := func() {
		t.Helper()
		c.do(func() { c.workerRetiring = true })
		fireSuperseded(t, c, timers)
		c.do(func() { c.workerRetiring = false })
	}
	supersededTurn(t, h, lead, leadHolder, "u2")
	blockedFire()
	deferred("first block", 1)
	clock.advance(time.Minute)
	blockedFire()
	deferred("same guard within 5m", 1)
	clock.advance(time.Minute)
	supersededTurn(t, h, lead, leadHolder, "u3")
	blockedFire()
	deferred("first block after a turn within 5m", 2)
}

// TestSupersededCoreRecycleEndLogsOnce: a fired evaluation that finds the
// same holder no longer superseded, or the process gone, ends the recycle
// with one line instead of silently.
func TestSupersededCoreRecycleEndLogsOnce(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, want string
		gone       bool
	}{
		{"holder no longer superseded", " no longer superseded; recycle ends", false},
		{"process gone", ": process gone; recycle ends", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, host, timers := newSupersededHarness(t, false)
			lead, leadHolder := h.settledLead()
			host.supersede(leadHolder)
			c := h.runner.conv(lead)
			supersededTurn(t, h, lead, leadHolder, "u2")
			if tc.gone {
				// Only the process is taken away: a real exit disarms first
				// (processEnded), so this state is the fail-safe branch.
				c.do(func() {
					proc := c.proc
					c.proc = nil
					c.stopSupersededTimer()
					c.supersededRecycleFired()
					c.proc = proc
				})
			} else {
				host.mu.Lock()
				delete(host.ids, leadHolder)
				host.mu.Unlock()
				fireSuperseded(t, c, timers)
			}
			if n := strings.Count(h.log.String(), tc.want); n != 1 {
				t.Fatalf("%q logged %d times, want 1: %s", tc.want, n, h.log.String())
			}
			if _, _, armed := armedSuperseded(c, timers); armed {
				t.Fatal("the ended recycle re-armed")
			}
			if !h.state(lead).Process {
				t.Fatal("the ended recycle stopped the process")
			}
		})
	}
}

// TestSupersededCoreCompactionEndRearms: a turn that ends while a compaction
// summary is pending arms no recycle; the compaction's end, by a native
// compaction that supersedes the summary, an interrupt or a refused compact
// command, arms the grace, and that evaluation stops the process. The lead compacts natively: a
// ws-managed lead's compaction end rotates onto a new holder, which leaves
// the superseded Core by itself.
func TestSupersededCoreCompactionEndRearms(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		end  func(h *leadHarness, c *conv, id string)
	}{
		{"native compaction end", func(_ *leadHarness, c *conv, _ string) {
			// Claude's compacting line opens a turn of its own, whose end
			// arms anyway; these are the events of a backend that
			// compacts outside any turn.
			c.do(func() {
				for _, phase := range []string{wslive.CompactStart, wslive.CompactEnd} {
					c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: phase, Trigger: wslive.TriggerAuto}})
				}
			})
		}},
		{"interrupted summary", func(h *leadHarness, _ *conv, id string) {
			if _, _, err := h.runner.Interrupt(id); err != nil {
				h.t.Fatal(err)
			}
			h.quiesce(id)
		}},
		{"refused compact command", func(_ *leadHarness, c *conv, _ string) {
			c.do(func() {
				c.summaryPending = nil // a native /compact has no pooled summary
				c.handle(Event{CommandError: "compact failed"})
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, host, timers := newSupersededHarness(t, false)
			resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
			if err := resolver.Set(wsconfig.ItemCompactionLeadMode, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			lead, leadHolder := h.settledLead()
			host.supersede(leadHolder)
			c := h.runner.conv(lead)
			h.send(lead, "next")
			c.do(func() {
				c.summaryPending = &pendingRotation{done: make(chan struct{}), cancel: func(error) {}}
				c.compactCommand = true
			})
			h.holders.out(leadHolder, replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
			// Not h.sync: its background-task drain is an arm of its own.
			var turn, compacting bool
			wstestutil.Wait(t, "turn ended", func() (bool, string) {
				c.do(func() { turn, compacting = c.turn, c.compactCommand })
				return !turn, fmt.Sprintf("turn=%v compactCommand=%v", turn, compacting)
			})
			if turn || !compacting {
				t.Fatalf("turn=%v compactCommand=%v, want the turn ended inside the compaction", turn, compacting)
			}
			if _, _, armed := armedSuperseded(c, timers); armed {
				t.Fatal("a turn end inside a compaction armed the recycle")
			}
			tc.end(h, c, lead)
			if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
				t.Fatalf("post-compaction recycle delay = %v, want %v", d, supersededTurnGrace)
			}
			waitProcessStopped(t, h, lead)
			assertIdleTimeoutReason(t, h, lead)
		})
	}
}

// TestSupersededCorePooledRotationFailureRearms: a pooled rotation that kept
// its holder while the summary ran and then fails is a compaction end too: it
// arms the grace, and that evaluation stops the process.
func TestSupersededCorePooledRotationFailureRearms(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	var startErr error
	c.do(func() {
		// An account-slot trigger keeps the holder until the rotation
		// (retiresFirst).
		startErr = c.startPooledRotation(&compactRequest{rotate: true, triggerPath: "account_slot"}, wslive.TriggerManual, externalRotationInput{
			rec: c.record(), hasDelta: true, summary: emptyWorkerSummary(),
			span: wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
				{ID: "a", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindAssistantText, Out: "work"},
			}}),
		})
	})
	rotation := rotationPending(startErr)
	if rotation == nil {
		t.Fatalf("no pooled rotation started: %v", startErr)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case <-pool.called:
	case <-ctx.Done():
		t.Fatal("summary pool not called")
	}
	if _, _, armed := armedSuperseded(c, timers); armed {
		t.Fatal("a running rotation armed the recycle")
	}
	// The lead's harness goes off while the summary runs: the rotation is
	// refused before it retires the holder.
	if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, BackendClaude, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	close(pool.release)
	wstestutil.WaitSignal(t, "rotation settled", rotation.done)
	c.do(func() {}) // the settling step's end
	if rotation.err == nil || !h.state(lead).Process || h.record(lead).HolderID != leadHolder {
		t.Fatalf("rotation err=%v holder=%q, want a failure that keeps %q running", rotation.err, h.record(lead).HolderID, leadHolder)
	}
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("post-rotation recycle delay = %v, want %v", d, supersededTurnGrace)
	}
	waitProcessStopped(t, h, lead)
}

// TestSupersededCoreMaxAgeAlertCompactionEnd: an alert due in the step that
// settles a compaction names the pending grace, not the compaction the
// loopBusy mirror still shows.
func TestSupersededCoreMaxAgeAlertCompactionEnd(t *testing.T) {
	t.Parallel()
	clock := newTestClock()
	h, host, _ := newSupersededHarnessAt(t, false, clock)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	supersededTurn(t, h, lead, leadHolder, "u2")
	clock.advance(supersededMaxAgeAlert)
	c.do(func() { c.compactCommand = true })
	var busy bool
	c.do(func() {
		busy = c.loopBusy.Load()
		c.handle(Event{CommandError: "compact failed"})
	})
	if !busy {
		t.Fatal("the mirror does not show the compact command")
	}
	assertMaxAgeAlerts(t, h, lead, "compaction end past 30m",
		"holder="+leadHolder+" age=30m0s pin=turn_cadence exec_jobs=0 []")
}

// TestSupersededCoreBackgroundDrainRearms: an evaluation background tasks
// block backs off; the last task's end arms the grace again instead of
// leaving the stop to that backoff.
func TestSupersededCoreBackgroundDrainRearms(t *testing.T) {
	t.Parallel()
	h, host, timers := newSupersededHarness(t, false)
	lead, leadHolder := h.settledLead()
	host.supersede(leadHolder)
	c := h.runner.conv(lead)
	h.send(lead, "next")
	h.holders.out(leadHolder, stateLine(HarnessRunning), tasksLine(1), replyLine("u2", "started"), resultLine(), stateLine(HarnessIdle))
	h.idle(lead)
	fireSuperseded(t, c, timers)
	fireSuperseded(t, c, timers)
	if _, d, ok := armedSuperseded(c, timers); !ok || d != 2*supersededBackoffMin {
		t.Fatalf("backoff = %v armed=%v, want %v", d, ok, 2*supersededBackoffMin)
	}
	if !strings.Contains(h.log.String(), "stop deferred by background_tasks") {
		t.Fatalf("no background_tasks blocking line in log: %s", h.log.String())
	}
	h.holders.out(leadHolder, tasksLine(0))
	wstestutil.Wait(t, "background tasks drained", func() (bool, string) {
		n := h.state(lead).BackgroundTasks
		return n == 0, fmt.Sprintf("background tasks=%d", n)
	})
	h.quiesce(lead)
	if d := fireSuperseded(t, c, timers); d != supersededTurnGrace {
		t.Fatalf("post-drain recycle delay = %v, want %v", d, supersededTurnGrace)
	}
	waitProcessStopped(t, h, lead)
	assertIdleTimeoutReason(t, h, lead)
}

// TestSupersededCoreStopBlockerModeSkipsOnlyWaitingInput: in the pre-dispatch
// mode each waiting-input source alone lets the stop through, and none of
// them hides a real blocker that holds beside it.
func TestSupersededCoreStopBlockerModeSkipsOnlyWaitingInput(t *testing.T) {
	t.Parallel()
	h, host, _ := newSupersededHarness(t, false)
	lead, _ := h.settledLead()
	worker, workerHolder := spawnRunningChild(t, h, lead)
	host.supersede(workerHolder)
	h.holders.out(workerHolder, recoveryWorkerReply("done")...)
	h.idle(worker)
	c := h.runner.conv(worker)

	type source struct {
		name         string
		set, restore func()
	}
	locked := func(fn func()) func() {
		return func() { c.mu.Lock(); defer c.mu.Unlock(); fn() }
	}
	waiting := []source{
		{"queued_input",
			locked(func() { c.rec.Queued = []QueuedInput{{Text: "next"}} }),
			locked(func() { c.rec.Queued = nil })},
		{"queued_signal",
			func() {
				select {
				case c.inboxC <- struct{}{}:
				default:
				}
			},
			func() {
				select {
				case <-c.inboxC:
				default:
				}
			}},
		{"mail_debounce",
			func() { c.mailDebounce.timerC = make(chan time.Time) },
			func() { c.mailDebounce.timerC = nil }},
		{"held_input", locked(func() { c.held = 1 }), locked(func() { c.held = 0 })},
		{"holding by held exec notice",
			locked(func() { c.held, c.heldExec = 1, 1 }),
			locked(func() { c.held, c.heldExec = 0, 0 })},
		{"holding by mail",
			locked(func() { c.rec.Mail = []string{"mail"} }),
			locked(func() { c.rec.Mail = nil })},
		{"holding by child report",
			locked(func() { c.rec.Reports = []string{"report"} }),
			locked(func() { c.rec.Reports = nil })},
	}
	var execLive *map[string]int
	var session string
	blockers := []source{
		{"native_subagent",
			func() { c.live.runningNativeAgents.Store(1) },
			func() { c.live.runningNativeAgents.Store(0) }},
		{"pending_approval",
			locked(func() { c.approvals = append(c.approvals, ApprovalRequest{}) }),
			locked(func() { c.approvals = nil })},
		{"live_exec",
			func() { execLive = c.r.exec.live.Load(); m := map[string]int{c.id: 1}; c.r.exec.live.Store(&m) },
			func() { c.r.exec.live.Store(execLive) }},
		{"no_session_id",
			locked(func() { session, c.rec.SessionID = c.rec.SessionID, "" }),
			locked(func() { c.rec.SessionID = session })},
		{"loop_busy", func() { c.loopBusy.Store(true) }, func() { c.loopBusy.Store(false) }},
		{"compaction_active", locked(func() { c.cmpActive = true }), locked(func() { c.cmpActive = false })},
		{"background_grace",
			func() { c.bgGraceTimer = &time.Timer{} },
			func() { c.bgGraceTimer = nil }},
		{"pending_steer",
			locked(func() { c.steered = []steeredReport{{Text: "steer"}} }),
			locked(func() { c.steered = nil })},
		{"pending_settlement",
			func() { c.pendingSettlement = &settlementRetry{} },
			func() { c.pendingSettlement = nil }},
		{"retiring_holder",
			func() { c.workerRetiring = true },
			func() { c.workerRetiring = false }},
		{"wrap_hold",
			func() { c.wrapHold = true },
			func() { c.wrapHold = false }},
		{"turn_open",
			locked(func() { c.rec.TurnOpen = true }),
			locked(func() { c.rec.TurnOpen = false })},
	}
	eval := func(sources ...source) (dispatch, stop string) {
		c.do(func() {
			for _, s := range sources {
				s.set()
			}
			dispatch, stop = c.supersededStopBlockerMode(true), c.supersededStopBlocker()
			for _, s := range slices.Backward(sources) {
				s.restore()
			}
		})
		return dispatch, stop
	}
	if dispatch, stop := eval(); dispatch != "" || stop != "" {
		t.Fatalf("idle worker blocked: dispatch=%q stop=%q", dispatch, stop)
	}
	if dispatch, stop := eval(waiting...); dispatch != "" || stop == "" {
		t.Fatalf("all waiting input: dispatch=%q stop=%q, want only the stop blocked", dispatch, stop)
	}
	for _, w := range waiting {
		if dispatch, stop := eval(w); dispatch != "" || stop == "" {
			t.Errorf("%s: dispatch=%q stop=%q, want only the stop blocked", w.name, dispatch, stop)
		}
		for _, b := range blockers {
			if dispatch, _ := eval(w, b); dispatch != b.name {
				t.Errorf("%s beside %s: dispatch blocker = %q", w.name, b.name, dispatch)
			}
		}
	}
}

// supersededShardHolders is the shard-capable fake host that also reports
// superseded holders.
type supersededShardHolders struct {
	*shardFakeHolders
	marks *supersededFakeHolders
}

func (s *supersededShardHolders) HolderSuperseded(id string) bool {
	return s.marks.HolderSuperseded(id)
}

// retire puts holder id on a superseded Core: it is marked, and the next
// launch of its shard key opens a new shard.
func (s *supersededShardHolders) retire(id string) {
	s.marks.supersede(id)
	s.shardMu.Lock()
	defer s.shardMu.Unlock()
	delete(s.shardBuckets, s.holderShardKey[id])
}

// sharedWorkerUpgrade is a shared-host Codex worker over a host that reports
// superseded holders, with every Options.Timer a fake and every turn/start
// recorded per holder, since a stopped fake holder forgets its inputs.
type sharedWorkerUpgrade struct {
	*codexShardHarness
	host   *supersededShardHolders
	timers *leverTimers
	mu     sync.Mutex
	turns  map[string][]string
}

func newSharedWorkerUpgrade(t *testing.T) *sharedWorkerUpgrade {
	t.Helper()
	f := newCodexShardHarness(t)
	f.runner.Close()
	u := &sharedWorkerUpgrade{
		codexShardHarness: f, timers: &leverTimers{}, turns: map[string][]string{},
		host: &supersededShardHolders{shardFakeHolders: f.host, marks: &supersededFakeHolders{ids: map[string]bool{}, known: map[string]bool{}}},
	}
	answer := f.host.acp
	f.host.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
		if method == "turn/start" {
			u.mu.Lock()
			u.turns[holder] = append(u.turns[holder], string(params))
			u.mu.Unlock()
		}
		return answer(holder, method, params)
	}
	f.opts.Holders, f.opts.Timer = u.host, u.timers.start
	// The Codex harness only records child mail; a parent conversation needs it
	// delivered.
	f.opts.ChildMail = f.recordChildMail(f.mailLog)
	f.startRunner()
	return u
}

func (u *sharedWorkerUpgrade) turnsOn(holder string) []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return slices.Clone(u.turns[holder])
}

// turnsWith counts the turns, on any holder, whose input holds text.
func (u *sharedWorkerUpgrade) turnsWith(text string) int {
	u.mu.Lock()
	defer u.mu.Unlock()
	n := 0
	for _, turns := range u.turns {
		for _, turn := range turns {
			n += strings.Count(turn, text)
		}
	}
	return n
}

// finishTurn ends rec's turn and waits for the loop to settle it.
func (u *sharedWorkerUpgrade) finishTurn(rec Record) {
	u.t.Helper()
	u.endTurn(rec, "")
	codexApplied(u.t, u.leadHarness, rec.ReplyID, rec.HolderID)
	u.idle(rec.ReplyID)
	u.quiesce(rec.ReplyID)
}

// waitingOnGrace checks that the turn end left the worker on its holder with
// the grace armed and not yet fired.
func (u *sharedWorkerUpgrade) waitingOnGrace(rec Record) {
	u.t.Helper()
	_, d, armed := armedSuperseded(u.runner.conv(rec.ReplyID), u.timers)
	if !armed || d != supersededTurnGrace {
		u.t.Fatalf("turn end: recycle armed=%v delay=%v, want %v", armed, d, supersededTurnGrace)
	}
	if got := u.record(rec.ReplyID).HolderID; got != rec.HolderID || u.holders.opCount("stop "+rec.HolderID) != 0 {
		u.t.Fatalf("turn end restarted the idle worker: holder %q, was %q", got, rec.HolderID)
	}
}

func (u *sharedWorkerUpgrade) restarts() int {
	return strings.Count(u.log.String(), "restarting shared worker before dispatch")
}

// movedOnce checks that the worker left old for a marked shard of its own
// (replacement checks the marker), that old closed without another turn, and
// that input ran once, on the new shard.
func (u *sharedWorkerUpgrade) movedOnce(old Record, input string) Record {
	u.t.Helper()
	fresh := u.replacement(old, "thread/resume")
	eventually(u.t, "the input's turn on the new shard", func() bool { return len(u.turnsOn(fresh.HolderID)) == 1 })
	if fresh.HostPID == old.HostPID || u.host.spawned(fresh.HolderID).Env[wsharnessenv.WorkerMarker] != "1" {
		u.t.Fatalf("replacement %s is not a marked worker shard of its own", fresh.HolderID)
	}
	if u.holders.opCount("stop "+old.HolderID) == 0 {
		u.t.Fatalf("old shard holder did not close: %v", u.holders.opList())
	}
	if n := len(u.turnsOn(old.HolderID)); n != 1 {
		u.t.Fatalf("old shard took %d turns, want only the first", n)
	}
	if u.turnsWith(input) != 1 || !strings.Contains(u.turnsOn(fresh.HolderID)[0], input) {
		u.t.Fatalf("input %q ran %d times, want once on the new shard", input, u.turnsWith(input))
	}
	if u.restarts() != 1 {
		u.t.Fatalf("restarts = %d, want 1: %s", u.restarts(), u.log.String())
	}
	return fresh
}

// TestSupersededCoreSharedWorkerNextInputMovesShard: a turn open on an old
// shard finishes there, and the input sent inside the grace runs once on a
// marked shard while the old one closes.
func TestSupersededCoreSharedWorkerNextInputMovesShard(t *testing.T) {
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	u.host.retire(old.HolderID)
	u.finishTurn(old)
	u.waitingOnGrace(old)
	if u.restarts() != 0 {
		t.Fatalf("idle turn end restarted the worker: %s", u.log.String())
	}
	u.send(old.ReplyID, "upgrade-next-input")
	fresh := u.movedOnce(old, "upgrade-next-input")
	u.finishTurn(fresh)
	if u.turnsWith("upgrade-next-input") != 1 || len(u.turnsOn(fresh.HolderID)) != 1 {
		t.Fatal("the input ran again after its turn")
	}
}

// TestSupersededCoreSharedWorkerChildReportMovesShard: the same when the
// input inside the grace is a child's report.
func TestSupersededCoreSharedWorkerChildReportMovesShard(t *testing.T) {
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	spawned, err := u.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendCodex), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: u.root, Prompt: "subtask", Tier: "small",
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: old.ReplyID},
	})
	if err != nil {
		t.Fatal(err)
	}
	child := u.openTurn(spawned.ID)
	u.host.retire(old.HolderID)
	u.finishTurn(old)
	u.waitingOnGrace(old)
	report := "done " + child.HolderID
	u.endTurn(child, "")
	// The child's own turn input never holds its reply, so the only turn that
	// does is the parent's.
	fresh := u.movedOnce(old, report)
	u.finishTurn(fresh)
	if u.turnsWith(report) != 1 {
		t.Fatalf("the report ran %d times", u.turnsWith(report))
	}
}

// TestSupersededCoreSharedWorkerLoopGuard: a replacement that lands on a
// superseded Core too is not restarted again.
func TestSupersededCoreSharedWorkerLoopGuard(t *testing.T) {
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	u.host.marks.supersedeAll()
	u.host.retire(old.HolderID)
	u.finishTurn(old)
	u.waitingOnGrace(old)
	u.send(old.ReplyID, "first-input")
	fresh := u.movedOnce(old, "first-input")
	u.finishTurn(fresh)
	u.send(fresh.ReplyID, "second-input")
	eventually(t, "the second input's turn", func() bool { return len(u.turnsOn(fresh.HolderID)) == 2 })
	u.quiesce(fresh.ReplyID)
	if got := u.record(fresh.ReplyID).HolderID; got != fresh.HolderID || u.holders.opCount("stop "+fresh.HolderID) != 0 {
		t.Fatalf("loop guard: holder %q, was %q", got, fresh.HolderID)
	}
	if u.restarts() != 1 || u.turnsWith("second-input") != 1 {
		t.Fatalf("restarts = %d, second input ran %d times", u.restarts(), u.turnsWith("second-input"))
	}
	if n := strings.Count(u.log.String(), "not stopping again"); n != 1 {
		t.Fatalf("loop-guard line logged %d times, want 1: %s", n, u.log.String())
	}
}

// TestSupersededCoreSharedWorkerNativeSubagentStays: input that arrives while
// a native subagent runs on the old shard runs there; neither the worker nor
// the subagent is stopped.
func TestSupersededCoreSharedWorkerNativeSubagentStays(t *testing.T) {
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	u.host.out(old.HolderID, codexSyntheticNotification("item/started", map[string]any{
		"threadId": old.SessionID, "turnId": "turn-" + old.HolderID,
		"item": map[string]any{"type": "subAgentActivity", "id": "sub-1", "kind": "started", "agentThreadId": "child-thread", "agentPath": "/root/probe"},
	}))
	u.host.retire(old.HolderID)
	u.finishTurn(old)
	c := u.runner.conv(old.ReplyID)
	var guard string
	c.do(func() { guard = c.supersededStopBlockerMode(true) })
	if guard != "native_subagent" {
		t.Fatalf("dispatch blocker = %q, want native_subagent", guard)
	}
	u.waitingOnGrace(old)
	u.send(old.ReplyID, "subagent-input")
	eventually(t, "the input's turn on the old shard", func() bool { return len(u.turnsOn(old.HolderID)) == 2 })
	u.quiesce(old.ReplyID)
	if got := u.record(old.ReplyID).HolderID; got != old.HolderID || u.holders.opCount("stop "+old.HolderID) != 0 || u.restarts() != 0 {
		t.Fatalf("worker restarted under a native subagent: holder %q restarts=%d", got, u.restarts())
	}
	if !c.live.hasRunningNativeAgents() {
		t.Fatal("the native subagent was stopped")
	}
}

// newSharedRejoin drives sharedWorkerUpgrade's worker through the #589 rejoin
// steps: every turn has its own id, the test answers each thread/read, and
// every turn/start is still recorded per holder.
func newSharedRejoin(t *testing.T) (*sharedWorkerUpgrade, *codexRejoin) {
	t.Helper()
	u := newSharedWorkerUpgrade(t)
	w := &codexRejoin{leadHarness: u.leadHarness, got: u.mailLog, next: u.startRunner}
	w.script()
	u.holders.set(func() {
		base := u.holders.acp
		u.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "turn/start" {
				u.mu.Lock()
				u.turns[holder] = append(u.turns[holder], string(params))
				u.mu.Unlock()
			}
			return base(holder, method, params)
		}
	})
	rec := u.startWorker()
	w.id, w.holder = rec.ReplyID, rec.HolderID
	w.waitPrompts(1)
	w.thread = w.record(w.id).SessionID
	w.holders.out(w.holder, w.turnEnd("turn-1", "full", turnItem("r0", "agentMessage", "first result")))
	w.waitResults("first result")
	waitHolderSeqApplied(t, w.leadHarness, w.id, w.holder)
	w.send(w.id, "second task")
	w.waitPrompts(2)
	assertStoredCodexTurn(t, w.leadHarness, w.id, w.holder, "turn-2")
	return u, w
}

// heldWithoutRecycle: the open turn is being recovered on its superseded
// shard with input waiting, and nothing restarts or writes to it.
func (u *sharedWorkerUpgrade) heldWithoutRecycle(w *codexRejoin) {
	u.t.Helper()
	w.held()
	c := u.runner.conv(w.id)
	var superseded bool
	var guard string
	c.doT(u.t, func(func(string, ...any)) {
		_, superseded = c.supersededHolder()
		guard = c.supersededStopBlockerMode(true)
	})
	if !superseded || guard == "" {
		u.t.Fatalf("open turn: superseded=%v dispatch blocker=%q", superseded, guard)
	}
	if u.restarts() != 0 || u.holders.opCount("stop "+w.holder) != 0 || u.record(w.id).HolderID != w.holder || len(u.turnsOn(w.holder)) != 2 {
		u.t.Fatalf("open turn was recycled or written to: restarts=%d turns=%d ops=%v", u.restarts(), len(u.turnsOn(w.holder)), u.holders.opList())
	}
}

// recycledAfterRecovery checks the single move off old onto a fresh marked
// shard and returns its record and the one prompt it got.
func (u *sharedWorkerUpgrade) recycledAfterRecovery(old Record) (Record, string) {
	u.t.Helper()
	fresh := u.replacement(old, "thread/resume")
	eventually(u.t, "the waiting input's turn on the new shard", func() bool { return len(u.turnsOn(fresh.HolderID)) == 1 })
	if fresh.HostPID == old.HostPID || u.host.spawned(fresh.HolderID).Env[wsharnessenv.WorkerMarker] != "1" {
		u.t.Fatalf("replacement %s is not a marked worker shard of its own", fresh.HolderID)
	}
	if u.holders.opCount("stop "+old.HolderID) == 0 || len(u.turnsOn(old.HolderID)) != 2 || u.restarts() != 1 {
		u.t.Fatalf("recycle: restarts=%d old turns=%d ops=%v", u.restarts(), len(u.turnsOn(old.HolderID)), u.holders.opList())
	}
	return fresh, u.turnsOn(fresh.HolderID)[0]
}

// TestSupersededCoreSharedWorkerRejoin589RecoveryAndRequeue: a superseded
// shared worker whose open turn is recovered after a reload is not recycled
// until that recovery settles, and the recycle neither drops nor repeats the
// input the recovery requeues or the input that waited for it.
func TestSupersededCoreSharedWorkerRejoin589RecoveryAndRequeue(t *testing.T) {
	prompt := turnItem("p", "userMessage", "second task")

	t.Run("mixed_steers_and_waiting_input", func(t *testing.T) {
		u, w := newSharedRejoin(t)
		w.holders.out(w.holder, w.line("item/started", "turn-2", prompt))
		// Neither body is a substring of the other.
		taken := w.steer(rejoinSteer{body: "consumed-steer"})
		w.steer(rejoinSteer{body: "untaken-steer", notice: true, answer: "refused"})
		old := w.record(w.id)
		w.stop()
		ids := codexCallIDs(w.leadHarness, w.holder, "turn/steer")
		w.holders.out(w.holder, jsonLine(map[string]any{"id": ids[1], "error": map[string]any{"message": "no active turn"}}))
		w.lose("trim")
		u.host.retire(old.HolderID)
		w.next()

		read := w.waitRead()
		// Mail, so it waits behind the requeued steer: a queued send would
		// go ahead of every report.
		w.mail.deliverFrom(w.record(w.id).WSKey, leadParent.ReplyID, "after-reload")
		u.heldWithoutRecycle(w)
		w.answer(read, w.saved("active", savedTurn("turn-2", "inProgress", prompt)))
		u.heldWithoutRecycle(w)
		reply := turnItem("r", "agentMessage", "turn-2 reply")
		w.holders.out(w.holder, w.line("item/started", "turn-2", steerItem(1, taken)),
			w.line("item/completed", "turn-2", reply), w.turnEnd("turn-2", "summary", reply))
		read = w.waitRead()
		// The turn ended, but its history has not arrived yet.
		u.heldWithoutRecycle(w)
		w.answer(read, w.saved("idle", savedTurn("turn-2", "completed", prompt, steerItem(1, taken), reply)))

		fresh, sent := u.recycledAfterRecovery(old)
		if strings.Count(sent, "untaken-steer") != 1 || strings.Count(sent, "after-reload") != 1 ||
			strings.Index(sent, "untaken-steer") > strings.Index(sent, "after-reload") || strings.Contains(sent, "consumed-steer") {
			t.Fatalf("prompt on the new shard = %q", sent)
		}
		if u.turnsWith("untaken-steer") != 1 || u.turnsWith("after-reload") != 1 {
			t.Fatalf("requeued input ran %d times, waiting input %d times", u.turnsWith("untaken-steer"), u.turnsWith("after-reload"))
		}
		// The turn that did not take the steer is not the task's end.
		w.holder = fresh.HolderID
		w.checkResults("first result")
		w.holders.out(w.holder, w.turnEnd("turn-3", "full", turnItem("r3", "agentMessage", "final after requeue")))
		w.waitResults("first result", "final after requeue")
		w.settledInput()
		if u.restarts() != 1 || len(u.turnsOn(fresh.HolderID)) != 1 {
			t.Fatalf("after the final turn: restarts=%d turns=%d", u.restarts(), len(u.turnsOn(fresh.HolderID)))
		}
	})

	t.Run("taken_only_with_waiting_input", func(t *testing.T) {
		u, w := newSharedRejoin(t)
		w.holders.out(w.holder, w.line("item/started", "turn-2", prompt))
		taken := w.steer(rejoinSteer{body: "taken-only"})
		old := w.record(w.id)
		w.stop()
		reply := turnItem("r", "agentMessage", "recovered reply")
		w.holders.out(w.holder, w.line("item/started", "turn-2", steerItem(1, taken)),
			w.line("item/completed", "turn-2", reply), w.turnEnd("turn-2", "summary", reply))
		w.lose("trim")
		u.host.retire(old.HolderID)
		w.next()

		read := w.waitRead()
		u.send(w.id, "after-taken")
		u.heldWithoutRecycle(w)
		w.answer(read, w.saved("idle", savedTurn("turn-2", "completed", prompt, steerItem(1, taken), reply)))

		fresh, sent := u.recycledAfterRecovery(old)
		if strings.Count(sent, "after-taken") != 1 || strings.Contains(sent, "taken-only") || strings.Contains(sent, "second task") {
			t.Fatalf("prompt on the new shard = %q", sent)
		}
		if u.turnsWith("after-taken") != 1 || u.turnsWith("second task") != 1 || u.turnsWith("taken-only") != 0 {
			t.Fatalf("inputs ran again: %v", u.turns)
		}
		w.holder = fresh.HolderID
		w.waitResults("first result", "recovered reply")
		w.holders.out(w.holder, w.turnEnd("turn-3", "full", turnItem("r3", "agentMessage", "after result")))
		w.waitResults("first result", "recovered reply", "after result")
		w.settledInput()
		if u.restarts() != 1 || len(u.turnsOn(fresh.HolderID)) != 1 {
			t.Fatalf("after the last turn: restarts=%d turns=%d", u.restarts(), len(u.turnsOn(fresh.HolderID)))
		}
	})
}

// retiredFinishedWorker is a shared worker idle on a superseded shard with
// the grace armed.
func retiredFinishedWorker(t *testing.T) (*sharedWorkerUpgrade, Record) {
	t.Helper()
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	u.host.retire(old.HolderID)
	u.finishTurn(old)
	u.waitingOnGrace(old)
	return u, old
}

// TestSupersededCoreSharedWorkerExitAckPending: the pre-dispatch recycle
// never runs on a fenced holder, moves past a pending exit acknowledgement,
// and keeps the fence and the input on any other stop failure.
func TestSupersededCoreSharedWorkerExitAckPending(t *testing.T) {
	t.Run("fenced_exit_ack_pending_skips_recycle", func(t *testing.T) {
		u, old := retiredFinishedWorker(t)
		id := old.ReplyID
		setHolderStopErr(u.holders, wsholder.ErrExitAckPending)
		if err := recycleStopEvidence(t, u.leadHarness, id, "idle_timeout"); err != nil {
			t.Fatalf("stop evidence for an exited child: %v", err)
		}
		if st, rec := u.state(id), u.record(id); st.Process || st.Error != "" || rec.HolderID != old.HolderID {
			t.Fatalf("stopped worker = %+v, record holder %q, want fenced %q", st, rec.HolderID, old.HolderID)
		}
		if u.restarts() != 0 {
			t.Fatalf("recycle ran on a fenced worker: %s", u.log.String())
		}
		c := u.runner.conv(id)
		u.holders.vanish(old.HolderID)
		u.holders.set(func() { u.holders.incomplete = true })
		var err error
		c.doT(t, func(func(string, ...any)) { err = c.retireHolder() })
		if !errors.Is(err, wsholder.ErrUnknownHolderIncomplete) || u.record(id).HolderID != old.HolderID {
			t.Fatalf("partial listing retired the holder: %v", err)
		}
		u.holders.set(func() { u.holders.incomplete = false })

		u.send(id, "after-fenced-exit-ack")
		fresh := u.replacement(old, "thread/resume")
		eventually(t, "the input's turn", func() bool { return len(u.turnsOn(fresh.HolderID)) == 1 })
		if fresh.HostPID == old.HostPID || u.host.spawned(fresh.HolderID).Env[wsharnessenv.WorkerMarker] != "1" {
			t.Fatalf("replacement %s is not a marked worker shard of its own", fresh.HolderID)
		}
		if st := u.state(id); st.Error != "" || u.restarts() != 0 || u.turnsWith("after-fenced-exit-ack") != 1 {
			t.Fatalf("state=%+v restarts=%d input ran %d times", st, u.restarts(), u.turnsWith("after-fenced-exit-ack"))
		}
	})

	t.Run("live_recycle_handles_exit_ack_pending_and_joined_error", func(t *testing.T) {
		t.Run("exit_ack_pending", func(t *testing.T) {
			u, old := retiredFinishedWorker(t)
			setHolderStopErr(u.holders, wsholder.ErrExitAckPending)
			u.send(old.ReplyID, "during-retiring-shard")
			fresh := u.movedOnce(old, "during-retiring-shard")
			if st := u.state(fresh.ReplyID); st.Error != "" {
				t.Fatalf("restarted worker error = %q", st.Error)
			}
		})

		t.Run("joined_error_keeps_fence_and_input", func(t *testing.T) {
			u, old := retiredFinishedWorker(t)
			id := old.ReplyID
			launches := len(u.host.launches())
			setHolderStopErr(u.holders, ackPendingJoined())
			u.send(id, "held-across-joined-err")
			eventually(t, "the refused restart", func() bool { return u.restarts() == 1 && u.state(id).Error != "" })
			u.quiesce(id)
			if rec := u.record(id); rec.HolderID != old.HolderID || len(u.host.launches()) != launches ||
				len(u.turnsOn(old.HolderID)) != 1 || u.turnsWith("held-across-joined-err") != 0 {
				t.Fatalf("joined failure: holder=%q launches=%d ran=%d", rec.HolderID, len(u.host.launches()), u.turnsWith("held-across-joined-err"))
			}
			u.reportedFailedStart(id, "previous process could not be ended")
			if u.turnsWith("held-across-joined-err") != 0 {
				t.Fatalf("held input ran %d times before the retry", u.turnsWith("held-across-joined-err"))
			}
			setHolderStopErr(u.holders, nil)
			u.holders.vanish(old.HolderID)
			u.send(id, "retry-wake")
			u.ranTogetherOnFresh(old, "held-across-joined-err", "retry-wake")
		})
	})
}

// bearerFromEnv lets the shard harness's app-server admit a dedicated
// holder, whose thread bearer travels in its environment rather than in the
// thread's MCP headers.
func (u *sharedWorkerUpgrade) bearerFromEnv() {
	u.holders.set(func() {
		base := u.holders.acp
		u.holders.acp = func(holder, method string, params json.RawMessage) (string, string, bool) {
			if method == "thread/start" && !strings.HasPrefix(holder, "gs-") {
				var req map[string]any
				if err := json.Unmarshal(params, &req); err != nil {
					return "", err.Error(), true
				}
				server, _ := jsonAt(params, "config", "mcp_servers", "ws").(map[string]any)
				env, _ := server["bearer_token_env_var"].(string)
				server["http_headers"] = map[string]any{"Authorization": "Bearer " + u.holders.spawned(holder).Env[env]}
				req["config"] = map[string]any{"mcp_servers": map[string]any{"ws": server}}
				params = json.RawMessage(jsonLine(req))
			}
			return base(holder, method, params)
		}
	})
}

// reportedFailedStart checks that id's failed replacement start reached its
// parent once, after the first turn's result, as a TurnFailed covering every
// send, so nothing waits on an unreported failure.
func (u *sharedWorkerUpgrade) reportedFailedStart(id, cause string) {
	u.t.Helper()
	wstestutil.Wait(u.t, "the failed start's report", func() (bool, string) {
		return len(u.mailLog.list()) >= 2, u.log.String()
	})
	u.quiesce(id)
	mails := u.mailLog.list()
	if len(mails) != 2 || !strings.Contains(mails[1].env.Content, cause) {
		u.t.Fatalf("parent mail = %+v, want the first result and one failure naming %q", mails, cause)
	}
	rec := u.record(id)
	if rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed || rec.LastTurn.Mark != rec.Sends {
		u.t.Fatalf("failed start: turn open=%v sends=%d last turn=%+v", rec.TurnOpen, rec.Sends, rec.LastTurn)
	}
}

// ranTogetherOnFresh checks that one turn on a fresh marked worker shard
// carries both inputs, each once.
func (u *sharedWorkerUpgrade) ranTogetherOnFresh(old Record, held, wake string) {
	u.t.Helper()
	fresh := u.replacement(old, "thread/resume")
	eventually(u.t, "the held input's turn", func() bool { return len(u.turnsOn(fresh.HolderID)) == 1 })
	if fresh.HostPID == old.HostPID || u.host.spawned(fresh.HolderID).Env[wsharnessenv.WorkerMarker] != "1" {
		u.t.Fatalf("replacement %s is not a marked worker shard of its own", fresh.HolderID)
	}
	sent := u.turnsOn(fresh.HolderID)[0]
	for _, input := range []string{held, wake} {
		if u.turnsWith(input) != 1 || !strings.Contains(sent, input) {
			u.t.Fatalf("input %q ran %d times, prompt on the new shard = %q", input, u.turnsWith(input), sent)
		}
	}
}

// TestSupersededCoreSharedWorkerFailedReplacementStartReportsParentAndKeepsInput:
// a replacement that cannot start reports to the parent once and keeps the
// input, which runs with the next send's on a fresh shard.
func TestSupersededCoreSharedWorkerFailedReplacementStartReportsParentAndKeepsInput(t *testing.T) {
	u, old := retiredFinishedWorker(t)
	id := old.ReplyID
	u.holders.set(func() { u.holders.spawnErr = errors.New("spawn refused") })
	u.send(id, "first-after-upgrade")
	u.reportedFailedStart(id, "spawn refused")
	c := u.runner.conv(id)
	var processless bool
	c.doT(t, func(func(string, ...any)) { processless = c.proc == nil })
	if !processless || u.state(id).Error == "" || u.restarts() != 1 {
		t.Fatalf("failed start: processless=%v state=%+v restarts=%d", processless, u.state(id), u.restarts())
	}
	if u.holders.opCount("stop "+old.HolderID) == 0 || len(u.turnsOn(old.HolderID)) != 1 || u.turnsWith("first-after-upgrade") != 0 {
		t.Fatalf("old shard turns=%d input ran %d times ops=%v", len(u.turnsOn(old.HolderID)), u.turnsWith("first-after-upgrade"), u.holders.opList())
	}
	u.holders.set(func() { u.holders.spawnErr = nil })
	u.send(id, "second-wake")
	u.ranTogetherOnFresh(old, "first-after-upgrade", "second-wake")
}

// TestSupersededCoreSharedWorkerRecycleDefersUntilPublication: a rejoined
// worker stopped before the daemon publishes starts its replacement only once
// serving opens. Its child still works, or the rejoin would put the finished
// worker to sleep.
func TestSupersededCoreSharedWorkerRecycleDefersUntilPublication(t *testing.T) {
	u := newSharedWorkerUpgrade(t)
	old := u.startWorker()
	id := old.ReplyID
	spawned, err := u.runner.Spawn(SpawnSpec{
		Profile: AgentWorkerProfile(BackendCodex), PermissionLevel: PermissionWorkdirWrite,
		delegatedAuthority: true, Root: u.root, Prompt: "subtask", Tier: "small",
		Parent: &ParentRef{Kind: ParentConversation, ReplyID: id},
	})
	if err != nil {
		t.Fatal(err)
	}
	u.openTurn(spawned.ID)
	u.finishTurn(old)
	detachFinishedAtShutdown(u.leadHarness)
	u.runner.Close()
	u.holders.restart()
	u.host.retire(old.HolderID)

	r := NewRunner(u.opts)
	u.runner = r
	r.shardVersions.probe = func(context.Context, []string, []string, string) string { return "codex-cli 0.177.1" }
	r.SetEndpoint(codexSyntheticEndpoint)
	serving := make(chan struct{})
	r.StartForPublication(func(string, string) { u.notes.Add(1) }, serving)
	t.Cleanup(r.Close)
	t.Cleanup(u.host.drain)
	c := r.conv(id)
	if c == nil {
		t.Fatal("the worker was not restored")
	}
	wstestutil.Wait(t, "the worker rejoined idle on the old shard", func() (bool, string) {
		var ok bool
		c.do(func() { ok = c.proc != nil && !c.replaying && !c.turn && c.r.scanDone() })
		return ok, u.log.String()
	})
	launches := len(u.host.launches())

	u.send(id, "before-serving")
	var processless, deferred bool
	c.doT(t, func(func(string, ...any)) { processless, deferred = c.proc == nil, c.kickDeferred.Load() })
	if !processless || !deferred || u.restarts() != 1 || u.holders.opCount("stop "+old.HolderID) == 0 {
		t.Fatalf("before serving: processless=%v deferred=%v restarts=%d ops=%v", processless, deferred, u.restarts(), u.holders.opList())
	}
	if got := len(u.host.launches()); got != launches || u.turnsWith("before-serving") != 0 {
		t.Fatalf("before serving: launches %d -> %d, input ran %d times", launches, got, u.turnsWith("before-serving"))
	}

	close(serving)
	fresh := u.movedOnce(old, "before-serving")
	if got := len(u.host.launches()); got != launches+1 || len(u.turnsOn(fresh.HolderID)) != 1 {
		t.Fatalf("after serving: launches %d -> %d", launches, got)
	}
}

// TestSupersededCoreSharedWorkerSkipsDedicatedWorkerAndSharedLead: input sent
// during the grace runs on the existing holder for a shared lead and for a
// worker on a dedicated holder.
func TestSupersededCoreSharedWorkerSkipsDedicatedWorkerAndSharedLead(t *testing.T) {
	for _, tc := range []struct {
		name  string
		shard bool
		start func(*testing.T, *sharedWorkerUpgrade) Record
	}{
		{"shared_lead", true, func(_ *testing.T, u *sharedWorkerUpgrade) Record { return u.startLead("slot-a") }},
		{"dedicated_worker", false, func(t *testing.T, u *sharedWorkerUpgrade) Record {
			u.bearerFromEnv()
			resolver := wsconfig.NewResolver(u.opts.Config, nil, nil, nil)
			if err := resolver.Set(wsconfig.ItemCodexAppServerMultiplexer, "false", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
				t.Fatal(err)
			}
			return u.startWorker()
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			u := newSharedWorkerUpgrade(t)
			old := tc.start(t, u)
			c := u.runner.conv(old.ReplyID)
			var shard bool
			c.doT(t, func(func(string, ...any)) { shard = c.isShardHolder() })
			if shard != tc.shard {
				t.Fatalf("holder %q shard = %v, want %v", old.HolderID, shard, tc.shard)
			}
			u.host.marks.supersede(old.HolderID)
			u.finishTurn(old)
			u.waitingOnGrace(old)
			u.send(old.ReplyID, "grace-input")
			eventually(t, "the input's turn on the existing holder", func() bool { return len(u.turnsOn(old.HolderID)) == 2 })
			u.quiesce(old.ReplyID)
			if got := u.record(old.ReplyID).HolderID; got != old.HolderID || u.holders.opCount("stop "+old.HolderID) != 0 || u.restarts() != 0 || u.turnsWith("grace-input") != 1 {
				t.Fatalf("holder %q, was %q: restarts=%d input ran %d times", got, old.HolderID, u.restarts(), u.turnsWith("grace-input"))
			}
		})
	}
}

// useStoreMail restarts the runner over the production mail store, so child
// results are admitted by key, which marks the turn reported before its
// checkpoint.
func (u *sharedWorkerUpgrade) useStoreMail() *storeMail {
	u.t.Helper()
	u.runner.Close()
	mail := newStoreMail(admissionStore(u.t))
	mail.configure(&u.opts)
	u.startRunner()
	return mail
}

// startExpectingExec restarts the runner as a daemon that has not bound its
// hosted exec jobs yet.
func (u *sharedWorkerUpgrade) startExpectingExec() {
	u.t.Helper()
	u.runner.Close()
	r := NewRunner(u.opts)
	u.runner = r
	r.shardVersions.probe = func(context.Context, []string, []string, string) string { return "codex-cli 0.177.1" }
	r.SetEndpoint(codexSyntheticEndpoint)
	r.ExpectExecJobs()
	r.Start(func(string, string) { u.notes.Add(1) })
	u.t.Cleanup(r.Close)
	u.t.Cleanup(u.host.drain)
	wstestutil.WaitSignal(u.t, "Codex shard runner rejoin", r.rejoined)
}

// waitPendingSettlement waits until id's turn end is held unsettled, and
// checks that both recycle paths are blocked by it.
func (u *sharedWorkerUpgrade) waitPendingSettlement(id string, reported bool) {
	u.t.Helper()
	c := u.runner.conv(id)
	wstestutil.Wait(u.t, "a pending settlement", func() (bool, string) {
		var ok bool
		c.do(func() {
			ok = c.pendingSettlement != nil && c.record().TurnOpen
			c.mu.Lock()
			ok = ok && (!reported || c.reported.key != "")
			c.mu.Unlock()
		})
		return ok, u.log.String()
	})
	var dispatch, stop string
	c.doT(u.t, func(func(string, ...any)) {
		dispatch, stop = c.supersededStopBlockerMode(true), c.supersededStopBlocker()
	})
	if dispatch != "pending_settlement" || stop != "pending_settlement" {
		u.t.Fatalf("blockers: dispatch=%q stop=%q, want pending_settlement", dispatch, stop)
	}
}

// heldByPendingSettlement fires the recycle timer and sends input: neither
// restarts id, and the input stays held.
func (u *sharedWorkerUpgrade) heldByPendingSettlement(old Record, input string) {
	u.t.Helper()
	c := u.runner.conv(old.ReplyID)
	restarts := u.restarts()
	fireSuperseded(u.t, c, u.timers)
	if !strings.Contains(u.log.String(), "stop deferred by pending_settlement") {
		u.t.Fatalf("no deferred-stop line: %s", u.log.String())
	}
	u.send(old.ReplyID, input)
	if u.restarts() != restarts || u.holders.opCount("stop "+old.HolderID) != 0 || u.record(old.ReplyID).HolderID != old.HolderID ||
		len(u.turnsOn(old.HolderID)) != 1 || u.turnsWith(input) != 0 {
		u.t.Fatalf("pending settlement did not hold the worker: restarts=%d ran=%d ops=%v", u.restarts(), u.turnsWith(input), u.holders.opList())
	}
}

// TestSupersededCoreSharedWorkerPendingFinalResultAndChildCheckpointHoldRecycle:
// an unsettled turn end keeps its superseded shared worker until it settles,
// while a parent woken by that child's admitted report moves on its own.
func TestSupersededCoreSharedWorkerPendingFinalResultAndChildCheckpointHoldRecycle(t *testing.T) {
	t.Run("pending_final_result_holds_recycle", func(t *testing.T) {
		u := newSharedWorkerUpgrade(t)
		mail := u.useStoreMail()
		old := u.startWorker()
		u.host.retire(old.HolderID)
		c := u.runner.conv(old.ReplyID)
		allow := rejectChildCheckpoint(c)
		u.endTurn(old, "")
		u.waitPendingSettlement(old.ReplyID, true)
		u.heldByPendingSettlement(old, "after-pending-final")

		allow()
		c.doT(t, func(func(string, ...any)) { c.heartbeat() })
		fresh := u.movedOnce(old, "after-pending-final")
		if got := mail.mailTo(t, leadParent.ReplyID); len(got) != 1 || !strings.Contains(got[0], "done "+old.HolderID) {
			t.Fatalf("lead mail = %q, want the first result once", got)
		}
		if rec := u.record(fresh.ReplyID); rec.LastTurn == nil {
			t.Fatalf("the first turn's checkpoint is missing: %+v", rec)
		}
	})

	t.Run("await_exec_pending_final_result_holds_recycle", func(t *testing.T) {
		u := newSharedWorkerUpgrade(t)
		u.startExpectingExec()
		old := u.startWorker()
		u.host.retire(old.HolderID)
		u.endTurn(old, "")
		u.waitPendingSettlement(old.ReplyID, false)
		c := u.runner.conv(old.ReplyID)
		var await bool
		c.doT(t, func(func(string, ...any)) { await = c.pendingSettlement.awaitExec })
		if !await {
			t.Fatal("the turn end does not wait for the exec binding")
		}
		u.heldByPendingSettlement(old, "after-exec-bind")
		if mails := u.mailLog.list(); len(mails) != 0 {
			t.Fatalf("result published before the binding: %+v", mails)
		}

		u.runner.BindExecJobs(newFakeExecJobs())
		fresh := u.movedOnce(old, "after-exec-bind")
		eventually(t, "the first result", func() bool { return len(u.mailLog.list()) == 1 })
		if got := u.mailLog.list()[0].env.Content; !strings.Contains(got, "done "+old.HolderID) {
			t.Fatalf("lead mail = %q", got)
		}
		if rec := u.record(fresh.ReplyID); rec.LastTurn == nil {
			t.Fatalf("the first turn's checkpoint is missing: %+v", rec)
		}
	})

	t.Run("reported_child_checkpoint_holds_child_recycle_while_parent_finishes", func(t *testing.T) {
		u := newSharedWorkerUpgrade(t)
		mail := u.useStoreMail()
		parent := u.startWorker()
		spawned, err := u.runner.Spawn(SpawnSpec{
			Profile: AgentWorkerProfile(BackendCodex), PermissionLevel: PermissionWorkdirWrite,
			delegatedAuthority: true, Root: u.root, Prompt: "subtask", Tier: "small",
			Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent.ReplyID},
		})
		if err != nil {
			t.Fatal(err)
		}
		child := u.openTurn(spawned.ID)
		u.host.retire(parent.HolderID)
		u.host.retire(child.HolderID)
		u.finishTurn(parent)
		u.waitingOnGrace(parent)

		cc := u.runner.conv(child.ReplyID)
		allow := rejectChildCheckpoint(cc)
		report := "done " + child.HolderID
		u.endTurn(child, "")
		u.waitPendingSettlement(child.ReplyID, true)

		freshParent := u.movedOnce(parent, report)
		if got := mail.mailTo(t, leadParent.ReplyID); len(got) != 0 {
			t.Fatalf("lead mail before the parent's last turn ended: %q", got)
		}
		u.finishTurn(freshParent)
		wstestutil.Wait(t, "the parent's final result", func() (bool, string) {
			got := mail.mailTo(t, leadParent.ReplyID)
			return len(got) == 1, fmt.Sprintf("mail=%q", got)
		})
		if got := mail.mailTo(t, leadParent.ReplyID); !strings.Contains(got[0], "done "+freshParent.HolderID) {
			t.Fatalf("lead mail = %q", got)
		}
		// Sent only now: input the reported turn does not cover makes the child
		// its parent's work again.
		u.waitPendingSettlement(child.ReplyID, true)
		u.heldByPendingSettlement(child, "child-followup")

		allow()
		cc.doT(t, func(func(string, ...any)) { cc.heartbeat() })
		freshChild := u.replacement(child, "thread/resume")
		eventually(t, "the follow-up's turn", func() bool { return len(u.turnsOn(freshChild.HolderID)) == 1 })
		if freshChild.HostPID == child.HostPID || u.host.spawned(freshChild.HolderID).Env[wsharnessenv.WorkerMarker] != "1" {
			t.Fatalf("replacement %s is not a marked worker shard of its own", freshChild.HolderID)
		}
		if u.restarts() != 2 || u.turnsWith("child-followup") != 1 || len(u.turnsOn(child.HolderID)) != 1 ||
			!strings.Contains(u.turnsOn(freshChild.HolderID)[0], "child-followup") {
			t.Fatalf("restarts=%d follow-up ran %d times", u.restarts(), u.turnsWith("child-followup"))
		}
		if got := mail.mailTo(t, leadParent.ReplyID); len(got) != 1 {
			t.Fatalf("lead mail = %q, want one result", got)
		}
	})
}
