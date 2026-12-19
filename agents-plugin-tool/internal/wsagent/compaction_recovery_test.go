package wsagent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestReplayCompactionOnlyRestoresCrossingFrontier(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{Backends: map[string]BackendRegistration{BackendClaude: {NativeCompaction: fixtureCompaction()}}})
	c := &conv{r: r, dir: t.TempDir(), rec: Record{Backend: BackendClaude, WSKey: "key"}}
	start := wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart}
	end := wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd}
	c.replayCompaction(start)
	c.replayCompaction(end)
	if c.compacting || c.compactNote != "" || c.compactPending != nil {
		t.Fatal("historical compaction left a restore")
	}
	c.replayCompaction(start)
	c.compactEvent(end)
	if c.compacting || c.compactNote != "" || c.compactResume || c.compactPending == nil || !c.compactPending.nativeReconcile || c.compactPending.resume {
		t.Fatalf("crossing restore or inferred continuation: compacting=%v note=%q resume=%v", c.compacting, c.compactNote, c.compactResume)
	}
	old := c.compactPending
	c.compactEvent(end)
	if c.compactPending != old || c.compactNote != "" {
		t.Fatal("duplicate end changed the managed recovery request")
	}
}

func TestClaudeRecoveryUsageRequiresRealTokens(t *testing.T) {
	t.Parallel()
	m := newClaudeMapper(StartSpec{Lead: &LeadSpec{}})
	line := func(body string) []Event {
		var l claudeLine
		if err := json.Unmarshal([]byte(`{"type":"control_response","response":{"subtype":"success","request_id":"ws-recovery-context","response":`+body+`}}`), &l); err != nil {
			t.Fatal(err)
		}
		return m.recoveryContextUsage(l)
	}
	if got := line(`{"rawMaxTokens":100000}`); len(got) != 0 {
		t.Fatalf("missing tokens became fresh usage: %+v", got)
	}
	got := line(`{"rawMaxTokens":100000,"totalTokens":55000}`)
	if len(got) != 1 || got[0].Live == nil || got[0].Live.Context == nil || *got[0].Live.Context.Tokens != 55000 || got[0].Live.Context.Window != 100000 {
		t.Fatalf("query observation = %+v", got)
	}
}

func TestGracefulDrainCompletesDispatchedCompaction(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionLeadMode+"."+BackendClaude, wsconfig.CompactionModeNative, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	probe := &restoreProbe{state: "fresh"}
	h.runner.opts.RestoreBundle = probe.render
	id, holder := h.runLead("one")
	if out := h.runner.Compact(h.record(id).WSKey, "", nil); out.Status != "queued" {
		t.Fatal(out)
	}
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	eventually(t, "compact dispatched", func() bool { return len(h.userInputs(holder)) == 2 })
	done := make(chan struct{})
	go func() { h.runner.Close(); close(done) }()
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`, resultLine(), stateLine(HarnessIdle))
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	inputs := h.userInputs(holder)
	if len(inputs) != 3 || !strings.Contains(inputs[2], "restore[fresh]") || !strings.Contains(inputs[2], "Continue the work") {
		t.Fatalf("shutdown lost restore/continuation: %q", inputs)
	}
}

func TestRejoinCompactionSpanningSwap(t *testing.T) {
	t.Parallel()
	h := nativeCompactionHarness(t)
	probe := &restoreProbe{state: "fresh"}
	h.runner.opts.RestoreBundle = probe.render
	h.opts.RestoreBundle = probe.render
	id, holder := h.runLead("one")
	h.holders.out(holder, `{"type":"system","subtype":"status","status":"compacting"}`)
	eventually(t, "compaction start applied", func() bool {
		var active bool
		h.runner.conv(id).do(func() { active = h.runner.conv(id).compacting })
		return active
	})
	h.restart()
	wait(t, "rejoin", h.runner.rejoined)
	h.holders.out(holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`, resultLine(), stateLine(HarnessIdle))
	h.idle(id)
	h.send(id, "next")
	eventually(t, "restore sent with next input", func() bool {
		inputs := h.userInputs(holder)
		return len(inputs) == 2 && strings.Contains(inputs[1], "restore[fresh]")
	})
	h.holders.out(holder, turnLines("sess-1", "u2", "done")...)
	h.idle(id)
	h.restart()
	wait(t, "second rejoin", h.runner.rejoined)
	h.send(id, "later")
	eventually(t, "later input", func() bool { return len(h.userInputs(holder)) == 3 })
	if strings.Contains(h.userInputs(holder)[2], "cause=compaction") || probe.snapshot()[0].cause != RestoreCompaction {
		t.Fatalf("historic compaction restored again: %q / %+v", h.userInputs(holder), probe.snapshot())
	}
	for _, call := range probe.snapshot()[1:] {
		if call.cause == RestoreCompaction {
			t.Fatalf("historic compaction restored again: %+v", probe.snapshot())
		}
	}
}

func TestRejoinQueriesClaudeUsage(t *testing.T) {
	t.Parallel()
	h := compactionHarness(t)
	h.holders.set(func() {
		h.holders.bodies["get_context_usage"] = `{"totalTokens":72000,"rawMaxTokens":100000}`
	})
	id, holder := h.runLead("one")
	h.holders.out(holder, turnLines("sess-1", "u1", "done")...)
	h.idle(id)
	h.restart()
	wait(t, "rejoin", h.runner.rejoined)
	eventually(t, "recovery query", func() bool {
		for _, line := range h.holders.inputs(holder, "control_request") {
			if strings.Contains(line, claudeRecoveryContextAsk) {
				return true
			}
		}
		return false
	})
	eventually(t, "query usage rejudged", func() bool {
		for _, input := range h.userInputs(holder) {
			if strings.Contains(input, "Context usage is 72000 tokens") {
				return true
			}
		}
		return false
	})
}

func TestWorkerResumeCompactionSurvivesDaemonRestart(t *testing.T) {
	t.Parallel()
	setupWorker := func(t *testing.T, probe *restoreProbe) (*leadHarness, *reports, State, string) {
		t.Helper()
		h, got := configureHeldWorkerHarness(t)
		reg := h.opts.Backends[BackendClaude]
		reg.NativeCompaction = fixtureCompaction()
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = probe.render
		h.start()

		lead := h.lead(BackendClaude, LeadOptions{})
		child, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             "work",
			Parent:             &ParentRef{Kind: ParentLead, ReplyID: lead.ID},
		})
		if err != nil {
			t.Fatal(err)
		}
		holder := h.holder(child.ID)
		h.holders.out(holder, stateLine(HarnessRunning))
		wstestutil.Wait(t, "worker running", func() (bool, string) {
			st := h.state(child.ID)
			return st.Status == StatusRunning, "status=" + st.Status
		})
		return h, got, child, holder
	}
	assertResumedChildMail := func(t *testing.T, h *leadHarness, got *reports, child State, wantContent string) {
		t.Helper()
		wstestutil.Wait(t, "parent receives final child mail", func() (bool, string) {
			mails := got.forRecipient(child.Parent.ReplyID)
			return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
		})
		if mails := got.list(); len(mails) != 1 {
			t.Fatalf("unexpected child mails: %+v", mails)
		}
		if m := got.forRecipient(child.Parent.ReplyID)[0]; m.env.From != "" || m.env.ReplyTo != wsmailbox.ReplyIDPrefix+child.ID || m.env.Content != wantContent || m.hold != nil {
			t.Fatalf("unexpected child mail: %+v", m)
		}
		h.quiesce(child.ID)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		if res, err := h.runner.Wait(ctx, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != wantContent {
			t.Fatalf("resumed Wait = %+v, err=%v", res, err)
		}
		if rec, st := h.record(child.ID), h.state(child.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || st.Holding {
			t.Fatalf("unexpected worker state after resumed turn: rec=%+v st=%+v", rec, st)
		}
	}

	t.Run("running_across_restart_does_not_publish_held_or_sleep", func(t *testing.T) {
		probe := &restoreProbe{state: "post-restart"}
		h, got, child, holder := setupWorker(t, probe)

		if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		h.holders.out(holder, recoveryWorkerReply("Compaction queued; resuming...")...)
		wstestutil.Wait(t, "worker /compact dispatched", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		wstestutil.Wait(t, "worker PendingCompaction stage=running persisted", func() (bool, string) {
			pc := h.record(child.ID).PendingCompaction
			return pc != nil && pc.Resume && pc.Stage == compactStageRunning, fmt.Sprintf("pc=%+v", pc)
		})

		h.restart()
		wstestutil.WaitSignal(t, "rejoin after restart while compacting", h.runner.rejoined)

		// Wait for the rejoined loop to finish replay and reconcile derived holding before negative assertions.
		wstestutil.Wait(t, "rejoined worker finished replay while compacting", func() (bool, string) {
			c := h.runner.conv(child.ID)
			if c == nil {
				return false, "conv missing"
			}
			var ready bool
			c.do(func() {
				ready = !c.replaying && c.holding && c.compacting && c.compactCommand
			})
			return ready, fmt.Sprintf("ready=%v", ready)
		})
		h.quiesce(child.ID)
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("parent received held pre-compaction message across restart: %+v", reps)
		}
		if rec := h.record(child.ID); rec.HolderID != holder {
			t.Fatalf("worker slept prematurely across restart: holder=%q want %q", rec.HolderID, holder)
		}

		compactBoundary(h, child.ID, holder)
		wstestutil.Wait(t, "resumed continue turn sent after live CompactEnd", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 3, fmt.Sprintf("inputs=%d", n)
		})
		resumed := h.userInputs(holder)[2]
		if !strings.Contains(resumed, "restore[post-restart]") || !strings.Contains(resumed, "cause=compaction") || !strings.Contains(resumed, "Continue the work that was pending.") {
			t.Fatalf("resumed turn after restart = %q", resumed)
		}
		if strings.Contains(resumed, "cause=restart") {
			t.Fatalf("resumed turn unexpectedly carried cause=restart: %q", resumed)
		}
		wstestutil.Wait(t, "PendingCompaction cleared after resume sent", func() (bool, string) {
			pc := h.record(child.ID).PendingCompaction
			return pc == nil, fmt.Sprintf("pc=%+v", pc)
		})

		h.holders.out(holder, recoveryWorkerReply("resumed final after restart")...)
		assertResumedChildMail(t, h, got, child, "resumed final after restart")
	})

	t.Run("completed_in_missed_ring_resumes_immediately_after_reattach", func(t *testing.T) {
		probe := &restoreProbe{state: "post-ring"}
		h, got, child, holder := setupWorker(t, probe)

		if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		h.holders.out(holder, recoveryWorkerReply("Compaction queued; resuming...")...)
		wstestutil.Wait(t, "worker /compact dispatched", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})

		h.runner.Close()
		h.holders.restart()
		// Emit CompactStart + CompactEnd into the holder while no daemon runs.
		h.holders.out(holder,
			`{"type":"system","subtype":"status","status":"compacting"}`,
			`{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual"}}`,
			resultLine(),
			stateLine(HarnessIdle),
		)
		h.start()
		wstestutil.WaitSignal(t, "rejoin after offline CompactEnd", h.runner.rejoined)

		wstestutil.Wait(t, "resumed continue turn sent on reattach", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 3, fmt.Sprintf("inputs=%d", n)
		})
		h.quiesce(child.ID)
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("parent settled before resumed turn finished: %+v", reps)
		}
		resumed := h.userInputs(holder)[2]
		if !strings.Contains(resumed, "restore[post-ring]") || !strings.Contains(resumed, "cause=compaction") || !strings.Contains(resumed, "Continue the work that was pending.") {
			t.Fatalf("resumed turn = %q", resumed)
		}

		h.holders.out(holder, recoveryWorkerReply("final after missed CompactEnd")...)
		assertResumedChildMail(t, h, got, child, "final after missed CompactEnd")
	})

	t.Run("queued_mid_turn_before_restart_compacts_and_resumes", func(t *testing.T) {
		probe := &restoreProbe{state: "queued-resume"}
		h, got, child, holder := setupWorker(t, probe)

		if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		wstestutil.Wait(t, "worker PendingCompaction stage=queued persisted", func() (bool, string) {
			pc := h.record(child.ID).PendingCompaction
			return pc != nil && pc.Resume && pc.Stage == compactStageQueued, fmt.Sprintf("pc=%+v", pc)
		})

		h.restart()
		wstestutil.WaitSignal(t, "rejoin with queued compact", h.runner.rejoined)

		h.holders.out(holder, recoveryWorkerReply("Compaction queued; resuming...")...)
		wstestutil.Wait(t, "worker /compact dispatched after turn 1 ended post-restart", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		h.quiesce(child.ID)
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("parent settled before queued /compact ran: %+v", reps)
		}

		compactBoundary(h, child.ID, holder)
		wstestutil.Wait(t, "resumed continue turn sent", func() (bool, string) {
			n := len(h.userInputs(holder))
			return n == 3, fmt.Sprintf("inputs=%d", n)
		})
		h.holders.out(holder, recoveryWorkerReply("final after queued restart")...)
		assertResumedChildMail(t, h, got, child, "final after queued restart")
	})

	t.Run("compact_failed_before_reattach_releases_held_report", func(t *testing.T) {
		probe := &restoreProbe{state: "failed-resume"}
		h, got, child, holder := setupWorker(t, probe)

		if res := h.runner.Compact(h.record(child.ID).WSKey, "", nil); res.Status != "queued" {
			t.Fatal(res)
		}
		consumedMark := h.record(child.ID).TurnMark
		h.holders.out(holder, recoveryWorkerReply("held turn 1 report")...)
		wstestutil.Wait(t, "worker /compact dispatched", func() (bool, string) {
			n := countCompactInputs(h.userInputs(holder))
			return n == 1, fmt.Sprintf("compactInputs=%d", n)
		})
		ctxPre, cancelPre := wstestutil.WaitContext(t)
		defer cancelPre()
		if res, err := h.runner.Wait(ctxPre, child.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "held turn 1 report" {
			t.Fatalf("Turn 1 Wait before failed compact = %+v, err=%v", res, err)
		}

		h.runner.Close()
		h.holders.restart()
		// Compaction turn ends without CompactEnd while daemon is offline.
		h.holders.out(holder, resultLine(), stateLine(HarnessIdle))
		h.start()
		wstestutil.WaitSignal(t, "rejoin after failed compact", h.runner.rejoined)

		// Failed compaction clears PendingCompaction and derived holding without synthesizing fallback mail.
		wstestutil.Wait(t, "PendingCompaction and holding cleared after failed compaction", func() (bool, string) {
			rec := h.record(child.ID)
			st := h.state(child.ID)
			return !st.Holding && rec.PendingCompaction == nil && st.Status == StatusIdle, fmt.Sprintf("holding=%v pc=%+v status=%s", st.Holding, rec.PendingCompaction, st.Status)
		})
		h.quiesce(child.ID)
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("unexpected fallback parent mail after failed compaction: %+v", reps)
		}
		if rec := h.record(child.ID); rec.TurnOpen || rec.LastTurn != nil || consumedMark == 0 || rec.Voided != consumedMark {
			t.Fatalf("unexpected worker record after failed compaction: %+v", rec)
		}
		// The pre-restart Wait above proves local success. Suppressed results
		// are deliberately not restored as terminal settlement after restart.
		c := h.runner.conv(child.ID)
		c.doT(t, func(failf func(string, ...any)) {
			if settled := c.settled; settled.Status == TurnDone {
				failf("suppressed result restored as terminal settlement: %+v", settled)
			}
		})
	})
}
