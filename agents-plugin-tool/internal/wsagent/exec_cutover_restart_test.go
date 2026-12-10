package wsagent

import (
	"errors"
	"strings"
	"testing"
)

// swapDaemon replaces the daemon the way a swap does: the old runner closes,
// the holders survive, and a new runner rejoins them. With bind false it
// stands in the start window before BindExecJobs (a runner that expects hosted
// exec jobs, none bound yet).
func swapDaemon(h *leadHarness, bind bool) {
	h.runner.Close()
	h.holders.restart()
	h.runner = NewRunner(h.opts)
	h.runner.SetEndpoint("http://127.0.0.1:1")
	h.runner.ExpectExecJobs()
	h.runner.Start(func(string, string) { h.notes.Add(1) })
	h.t.Cleanup(h.runner.Close)
	if bind {
		h.runner.BindExecJobs(h.execJobs)
	}
}

// startedCutoverLead is an idle claude lead started under the cutover.
func startedCutoverLead(t *testing.T) (*leadHarness, string, string) {
	t.Helper()
	h := cutoverHarness(t)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	_, rec := leadLaunch(t, h, st.ID)
	if rec.ExecCutoverHolder == "" || rec.ExecCutoverHolder != rec.HolderID {
		t.Fatalf("the lead did not start under the cutover: %+v", rec)
	}
	h.holders.out(rec.HolderID, stateLine(HarnessRunning), replyLine("u1", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(st.ID)
	return h, st.ID, rec.HolderID
}

// A rejoined process that asks for a restart before the daemon bound its
// hosted exec jobs keeps its process and its recorded cutover (the restart
// would have decided "no cutover" and recorded it, which every later rejoin
// restores). The restart runs once BindExecJobs reconsiders it, under the
// cutover.
func TestRestartBeforeBindExecJobsIsDeferredWithTheCutoverIntact(t *testing.T) {
	t.Parallel()
	h, id, holder := startedCutoverLead(t)
	swapDaemon(h, false)
	h.quiesce(id)
	c := h.runner.conv(id)
	var restarted bool
	var restartErr, startErr error
	c.do(func() {
		c.mcpStale = true
		c.compactPending, c.compactResume = nil, false
		// restartIfDue is already held by idleNow here (every conversation
		// counts a live exec job until the bind); restartProcess (the Restart
		// API) and a fresh start (a rejoined session whose process is gone)
		// are the paths that reach the decision, and refuse.
		restarted = c.restartIfDue()
		restartErr = c.restartProcess()
		startErr = c.startProcess()
	})
	if restarted || !errors.Is(restartErr, errExecNotBound) || !errors.Is(startErr, errExecNotBound) {
		t.Fatalf("restart before bind: restartIfDue=%v, restartProcess=%v, startProcess=%v", restarted, restartErr, startErr)
	}
	var stale bool
	c.do(func() { stale = c.mcpStale })
	if !stale {
		t.Fatal("the deferred restart dropped its stale-route request")
	}
	if h.holders.opCount("stop "+holder) != 0 || h.record(id).ExecCutoverHolder != holder {
		t.Fatalf("the deferred restart touched the process or its cutover: stops=%d, record=%+v", h.holders.opCount("stop "+holder), h.record(id))
	}
	if on, why := c.execCutoverFor(c.record(), Profile{}, execCutoverInputs{binding: true, binary: harnessBinaryOf(h.opts.Backends[BackendClaude])}); on || why != "the daemon's hosted exec jobs are not bound yet" {
		t.Fatalf("unbound reason = %q (on=%v)", why, on)
	}

	h.runner.BindExecJobs(h.execJobs)
	eventually(t, "the deferred restart after the bind", func() bool {
		return h.holders.opCount("stop "+holder) == 1 && h.holder(id) != holder
	})
	h.quiesce(id)
	now := h.record(id)
	if now.ExecCutoverHolder == "" || now.ExecCutoverHolder != now.HolderID {
		t.Fatalf("the retried restart lost the cutover: %+v", now)
	}
	var cut bool
	c.do(func() { cut = c.execCutover })
	if !cut {
		t.Fatal("the retried restart is not under the cutover")
	}
	if hello, _, ok := h.runner.ResolveMCPToken(now.MCPToken); !ok || hello.ExecCutover != BackendClaude {
		t.Fatalf("restarted token hello = %+v %v", hello, ok)
	}
}

// sleptCutoverLead is a cutover lead with no process (asleep) when the next
// daemon starts: its record keeps the cutover, and nothing runs for it.
func sleptCutoverLead(t *testing.T) (*leadHarness, string, string) {
	h, id, holder := startedCutoverLead(t)
	if slept, _ := h.runner.SleepIdle([]string{id}); len(slept) != 1 {
		t.Fatalf("the lead did not sleep: %v", slept)
	}
	swapDaemon(h, false)
	// The first holder scan's kick runs on the loop; input sent meanwhile
	// would race it, which says nothing about the bind.
	eventually(t, "the holder scan", h.runner.scanDone)
	h.quiesce(id)
	return h, id, holder
}

// Input a processless cutover session holds before BindExecJobs neither kicks
// (its start is refused as not bound) nor fails the turn: it stays held, and
// the turn runs under the cutover once the jobs bind.
func TestHeldInputOfProcesslessCutoverSessionWaitsForBindExecJobs(t *testing.T) {
	t.Parallel()
	h, id, old := sleptCutoverLead(t)
	c := h.runner.conv(id)
	h.send(id, "after the swap")
	var lastErr string
	var held bool
	c.do(func() {
		lastErr, held = c.lastErr, c.proc == nil && c.hasPendingKick()
		c.kick() // the kick after serving
		c.kickInput()
	})
	if lastErr != "" || !held {
		t.Fatalf("before the bind: lastErr=%q, held input=%v", lastErr, held)
	}
	c.do(func() { lastErr = c.lastErr })
	if lastErr != "" || h.record(id).HolderID == old {
		// h.record, not h.holder: no process is expected to exist yet.
		t.Fatalf("a kick before the bind failed the turn: lastErr=%q, record=%+v", lastErr, h.record(id))
	}
	if rec := h.record(id); rec.ExecCutoverHolder == "" {
		t.Fatalf("the cutover record was cleared before the bind: %+v", rec)
	}

	h.runner.BindExecJobs(h.execJobs)
	eventually(t, "the held input's turn after the bind", func() bool {
		hid := h.record(id).HolderID
		return hid != "" && hid != old
	})
	h.quiesce(id)
	now := h.record(id)
	if now.ExecCutoverHolder == "" || now.ExecCutoverHolder != now.HolderID {
		t.Fatalf("the started turn lost the cutover: %+v", now)
	}
	if got := h.userInputs(now.HolderID); len(got) == 0 || !strings.Contains(got[len(got)-1], "after the swap") {
		t.Fatalf("the held input was not delivered after the bind: %q", got)
	}
}

// A post-compaction resume of a processless cutover session is held, not
// dropped, while the jobs are unbound, and starts the process once they bind.
func TestCompactionResumeOfProcesslessCutoverSessionWaitsForBindExecJobs(t *testing.T) {
	t.Parallel()
	h, id, old := sleptCutoverLead(t)
	c := h.runner.conv(id)
	var resume bool
	var pending *PendingCompaction
	c.do(func() {
		c.update(func(rec *Record) {
			rec.PendingCompaction = &PendingCompaction{Note: "note", Resume: true, Stage: compactStageCompleted}
		})
		c.compactResume, c.compactNote = true, "note"
		c.compactIdle()
		resume, pending = c.compactResume, c.rec.PendingCompaction
	})
	if !resume || pending == nil || !pending.Resume {
		t.Fatalf("the resume was dropped before the bind: resume=%v pending=%+v", resume, pending)
	}
	if h.record(id).ExecCutoverHolder == "" {
		t.Fatalf("the cutover record was cleared before the bind: %+v", h.record(id))
	}
	h.runner.BindExecJobs(h.execJobs)
	eventually(t, "the resume after the bind", func() bool {
		hid := h.record(id).HolderID
		return hid != "" && hid != old
	})
	h.quiesce(id)
	if now := h.record(id); now.ExecCutoverHolder == "" || now.ExecCutoverHolder != now.HolderID {
		t.Fatalf("the resumed process lost the cutover: %+v", now)
	}
}

// The cutover survives successive swaps: each rejoin restores it from the
// record, including after a restart that ran in the first swap's start window.
func TestCutoverSurvivesTwoSwapsWithARestartBetween(t *testing.T) {
	t.Parallel()
	h, id, holder := startedCutoverLead(t)
	check := func(label string) Record {
		t.Helper()
		rec := h.record(id)
		if rec.ExecCutoverHolder == "" || rec.ExecCutoverHolder != rec.HolderID {
			t.Fatalf("%s: cutover holder %q, holder %q", label, rec.ExecCutoverHolder, rec.HolderID)
		}
		if hello, _, ok := h.runner.ResolveMCPToken(rec.MCPToken); !ok || hello.ExecCutover != BackendClaude {
			t.Fatalf("%s: token hello = %+v %v", label, hello, ok)
		}
		return rec
	}
	swapDaemon(h, false)
	h.quiesce(id)
	c := h.runner.conv(id)
	var refused error
	c.do(func() {
		c.mcpStale = true
		c.restartIfDue()
		// The paths that reach the cutover decision before the bind: the
		// Restart API and a fresh start both refuse, keeping the record.
		refused = errors.Join(c.restartProcess(), c.startProcess())
	})
	if !errors.Is(refused, errExecNotBound) || h.record(id).ExecCutoverHolder != holder {
		t.Fatalf("the start window restart was not refused with the cutover kept: %v, %+v", refused, h.record(id))
	}
	h.runner.BindExecJobs(h.execJobs)
	eventually(t, "the first swap's restart", func() bool { return h.holder(id) != holder })
	h.quiesce(id)
	first := check("after the first swap")

	h.holders.out(first.HolderID, stateLine(HarnessRunning), replyLine("u2", "ok"), resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	swapDaemon(h, true)
	h.quiesce(id)
	if got := h.holder(id); got != first.HolderID {
		t.Fatalf("the second swap restarted the process: %q -> %q", first.HolderID, got)
	}
	check("after the second swap")
}
