package wsagent

import (
	"errors"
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

// The cutover survives successive swaps: each rejoin restores it from the
// record, including after a restart that ran in the first swap's start window.
func TestCutoverSurvivesTwoSwapsWithARestartBetween(t *testing.T) {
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
	c.do(func() { c.mcpStale = true; c.restartIfDue() })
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
