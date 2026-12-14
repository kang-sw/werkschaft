package wsagent

import (
	"fmt"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func setupCompletedNoResumeLead(t *testing.T, probe *restoreProbe, hint string) (*leadHarness, string, string) {
	t.Helper()
	h := newLeadQueueHarness(t, false, probe)
	id, h1 := startActiveLeadTurn(t, h, "initial task")
	key := h.record(id).WSKey

	resume := false
	if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
		t.Fatalf("CompactWithHint = %+v, want queued", res)
	}
	h.holders.out(h1, turnLines("sess-1", "u1", "turn done")...)
	var h2 string
	wstestutil.Wait(t, "completed resume=false rotation", func() (bool, string) {
		rec := h.record(id)
		h2 = rec.HolderID
		return h2 != "" && h2 != h1 && rec.HostPID != 0 && rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageCompleted,
			fmt.Sprintf("holder=%q pc=%+v", h2, rec.PendingCompaction)
	})
	h.quiesce(id)
	if got := h.userInputs(h2); len(got) != 0 {
		t.Fatalf("completed resume=false sent premature continuation: %q", got)
	}
	return h, id, h2
}

func TestLeadCompactionRestartQueue_LifecycleCleanup(t *testing.T) {
	t.Parallel()

	t.Run("interrupt_clears_queued_keeps_completed", func(t *testing.T) {
		t.Parallel()
		h := newLeadQueueHarness(t, false, nil)
		id, h1 := startActiveLeadTurn(t, h, "interrupt task")
		key := h.record(id).WSKey
		resume := true
		if res := h.runner.CompactWithHint(key, "", &resume, "interrupt-hint"); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, "interrupt-hint")

		if _, _, err := h.runner.Interrupt(id); err != nil {
			t.Fatalf("Interrupt: %v", err)
		}
		wstestutil.Wait(t, "Interrupt cleared queued PendingCompaction", func() (bool, string) {
			rec := h.record(id)
			c := h.runner.conv(id)
			var pendingNil bool
			if c != nil {
				c.do(func() { pendingNil = c.compactPending == nil })
			}
			return pendingNil && rec.PendingCompaction == nil, fmt.Sprintf("pendingNil=%v pc=%+v", pendingNil, rec.PendingCompaction)
		})
		h.holders.out(h1, turnLines("sess-1", "u1", "interrupted")...)
		h.idle(id)

		// Verify restart after Interrupt does not resurrect dropped queued compaction.
		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			if c2.compactPending != nil || c2.rec.PendingCompaction != nil {
				failf("interrupted queued compaction survived restart: pending=%+v pc=%+v", c2.compactPending, c2.rec.PendingCompaction)
			}
		})

		// Separately, Interrupt never removes a Stage==completed handoff note.
		probe := &restoreProbe{state: "completed-interrupt"}
		const hint = "keep-completed-on-interrupt"
		hDone, idDone, h2 := setupCompletedNoResumeLead(t, probe, hint)
		if _, _, err := hDone.runner.Interrupt(idDone); err != nil {
			t.Fatalf("Interrupt completed: %v", err)
		}
		hDone.quiesce(idDone)
		pc := hDone.record(idDone).PendingCompaction
		if pc == nil || pc.Stage != compactStageCompleted || !strings.Contains(pc.Note, hint) {
			t.Fatalf("Interrupt removed completed handoff: %+v", pc)
		}
		hDone.send(idDone, "after interrupt")
		wstestutil.Wait(t, "retained completed note delivered after interrupt", func() (bool, string) {
			return len(hDone.userInputs(h2)) == 1, fmt.Sprintf("inputs=%d", len(hDone.userInputs(h2)))
		})
		if !strings.Contains(hDone.userInputs(h2)[0], hint) {
			t.Fatalf("retained completed note missing hint %q: %q", hint, hDone.userInputs(h2)[0])
		}
		hDone.holders.out(h2, turnLines("sess-2", "u2", "done")...)
		hDone.idle(idDone)
	})

	t.Run("stop_clears_queued_keeps_completed", func(t *testing.T) {
		t.Parallel()
		h := newLeadQueueHarness(t, false, nil)
		id, _ := startActiveLeadTurn(t, h, "stop task")
		key := h.record(id).WSKey
		resume := true
		if res := h.runner.CompactWithHint(key, "", &resume, "stop-hint"); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, "stop-hint")

		if _, err := h.runner.Stop(id); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		wstestutil.Wait(t, "Stop cleared queued PendingCompaction", func() (bool, string) {
			rec := h.record(id)
			c := h.runner.conv(id)
			var pendingNil bool
			if c != nil {
				c.do(func() { pendingNil = c.compactPending == nil })
			}
			return pendingNil && rec.HolderID == "" && rec.PendingCompaction == nil, fmt.Sprintf("holder=%q pc=%+v", rec.HolderID, rec.PendingCompaction)
		})

		probe := &restoreProbe{state: "completed-stop"}
		const hint = "keep-completed-on-stop"
		hDone, idDone, _ := setupCompletedNoResumeLead(t, probe, hint)
		if _, err := hDone.runner.Stop(idDone); err != nil {
			t.Fatalf("Stop completed: %v", err)
		}
		wstestutil.Wait(t, "Stop finished on completed session", func() (bool, string) {
			return hDone.record(idDone).HolderID == "", hDone.record(idDone).HolderID
		})
		pc := hDone.record(idDone).PendingCompaction
		if pc == nil || pc.Stage != compactStageCompleted || !strings.Contains(pc.Note, hint) {
			t.Fatalf("Stop removed completed handoff: %+v", pc)
		}
		hDone.send(idDone, "after stop")
		h3 := hDone.holder(idDone)
		wstestutil.Wait(t, "retained completed note delivered after stop", func() (bool, string) {
			return len(hDone.userInputs(h3)) == 1, fmt.Sprintf("inputs=%d", len(hDone.userInputs(h3)))
		})
		if !strings.Contains(hDone.userInputs(h3)[0], hint) {
			t.Fatalf("retained completed note missing hint %q: %q", hint, hDone.userInputs(h3)[0])
		}
		hDone.holders.out(h3, turnLines("sess-3", "u2", "done")...)
		hDone.idle(idDone)
	})

	t.Run("process_exited_clears_queued_keeps_completed", func(t *testing.T) {
		t.Parallel()
		h := newLeadQueueHarness(t, false, nil)
		id, h1 := startActiveLeadTurn(t, h, "exit task")
		key := h.record(id).WSKey
		resume := true
		if res := h.runner.CompactWithHint(key, "", &resume, "exit-hint"); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, "exit-hint")

		h.holders.exit(h1, 1)
		wstestutil.Wait(t, "processExited cleared queued PendingCompaction", func() (bool, string) {
			rec := h.record(id)
			c := h.runner.conv(id)
			var pendingNil bool
			if c != nil {
				c.do(func() { pendingNil = c.compactPending == nil })
			}
			return pendingNil && rec.HolderID == "" && rec.PendingCompaction == nil, fmt.Sprintf("holder=%q pc=%+v", rec.HolderID, rec.PendingCompaction)
		})

		probe := &restoreProbe{state: "completed-exit"}
		const hint = "keep-completed-on-exit"
		hDone, idDone, h2 := setupCompletedNoResumeLead(t, probe, hint)
		hDone.holders.exit(h2, 1)
		wstestutil.Wait(t, "holder exit settled on completed session", func() (bool, string) {
			return hDone.record(idDone).HolderID == "", hDone.record(idDone).HolderID
		})
		pc := hDone.record(idDone).PendingCompaction
		if pc == nil || pc.Stage != compactStageCompleted || !strings.Contains(pc.Note, hint) {
			t.Fatalf("processExited removed completed handoff: %+v", pc)
		}
		hDone.send(idDone, "after exit")
		h3 := hDone.holder(idDone)
		wstestutil.Wait(t, "retained completed note delivered after exit", func() (bool, string) {
			return len(hDone.userInputs(h3)) == 1, fmt.Sprintf("inputs=%d", len(hDone.userInputs(h3)))
		})
		if !strings.Contains(hDone.userInputs(h3)[0], hint) {
			t.Fatalf("retained completed note missing hint %q: %q", hint, hDone.userInputs(h3)[0])
		}
		hDone.holders.out(h3, turnLines("sess-3", "u2", "done")...)
		hDone.idle(idDone)
	})

	t.Run("clearPendingCompactionResume_keeps_queued_when_compactPending_active", func(t *testing.T) {
		t.Parallel()
		h := newLeadQueueHarness(t, false, nil)
		id, _ := startActiveLeadTurn(t, h, "active pending task")
		key := h.record(id).WSKey
		c := h.runner.conv(id)
		c.do(func() { c.compactInternalTurn = true })
		resume := true
		if res := h.runner.CompactWithHint(key, "", &resume, "keep-stage-hint"); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		c.doT(t, func(failf func(string, ...any)) {
			pc := c.rec.PendingCompaction
			if pc == nil || pc.Stage != compactStageQueued || !pc.Resume || !pc.ResumeInternal {
				failf("precondition PendingCompaction = %+v, want stage=queued resume=true internal=true", pc)
				return
			}
			c.clearPendingCompactionResume()
			after := c.rec.PendingCompaction
			if after == nil || after.Stage != compactStageQueued || after.Resume || after.ResumeInternal || after.Hint != "keep-stage-hint" {
				failf("clearPendingCompactionResume with active compactPending = %+v, want stage=queued resume=false internal=false hint kept", after)
			}
		})
	})
}

func TestLeadCompactionRestartQueue_QueuedRecordInvariantAcrossMidTurnEvents(t *testing.T) {
	t.Parallel()

	t.Run("mid_turn_native_compact_failed_preserves_queued_across_restart", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "midturn-compact-failed"}
		h := newLeadHarness(t)
		reg := h.opts.Backends[BackendClaude]
		reg.Backend = replaySentinelBackend{ClaudeBackend: ClaudeBackend{Command: fakeHarness("claude")}}
		reg.Catalog = ClaudeCatalog()
		h.opts.Backends[BackendClaude] = reg
		h.opts.RestoreBundle = probe.render
		h.start()

		id, h1 := startActiveLeadTurn(t, h, "task with midturn compact fail")
		key := h.record(id).WSKey
		resume := true
		const hint = "survive-midturn-compact-failed"
		if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, hint)

		// Emit a mid-turn native CompactStart + CommandError (CompactFailed) while the turn stays open.
		h.holders.out(h1, `{"type":"ws_test_compact_start"}`, `{"type":"ws_test_command_error","error":"native mid-turn compact failed"}`)
		c1 := h.runner.conv(id)
		wstestutil.Wait(t, "mid-turn CompactFailed applied while turn remains open", func() (bool, string) {
			var turn, compacting bool
			c1.do(func() { turn, compacting = c1.turn, c1.compacting })
			return turn && !compacting, fmt.Sprintf("turn=%v compacting=%v", turn, compacting)
		})
		waitHolderSeqApplied(t, h, id, h1)

		c1.doT(t, func(failf func(string, ...any)) {
			if c1.compactPending == nil {
				failf("mid-turn CompactFailed cleared c.compactPending")
			}
			pc := c1.rec.PendingCompaction
			if pc == nil || pc.Stage != compactStageQueued || !pc.Resume || pc.Hint != hint {
				failf("mid-turn CompactFailed corrupted queued PendingCompaction: %+v", pc)
			}
		})

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			if c2.compactPending == nil || !c2.compactPending.resume || c2.compactPending.hint != hint {
				failf("restarted compactPending = %+v, want resume=true hint=%q", c2.compactPending, hint)
			}
		})

		h.holders.out(h1, turnLines("sess-1", "u1", "turn ends after compact failed")...)
		var h2 string
		wstestutil.Wait(t, "queued compaction ran after turn end", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && len(h.userInputs(h2)) == 1, fmt.Sprintf("h2=%q", h2)
		})
		cont := h.userInputs(h2)[0]
		if !strings.Contains(cont, "Continue the work that was pending.") || !strings.Contains(cont, hint) {
			t.Fatalf("continuation = %q, want Continue + hint %q", cont, hint)
		}
		h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
		h.idle(id)
	})

	t.Run("settle_native_reconcile_clears_resume_preserves_queued_across_restart", func(t *testing.T) {
		t.Parallel()
		probe := &restoreProbe{state: "settle-native-reconcile"}
		h := newLeadQueueHarness(t, false, probe)
		id, h1 := startActiveLeadTurn(t, h, "task with settleNativeReconcile")
		key := h.record(id).WSKey

		resume := true
		const hint = "survive-settle-native-reconcile"
		if res := h.runner.CompactWithHint(key, "", &resume, hint); res.Status != "queued" {
			t.Fatalf("CompactWithHint = %+v, want queued", res)
		}
		assertPersistedLeadQueued(t, h, id, true, hint)

		c1 := h.runner.conv(id)
		c1.doT(t, func(failf func(string, ...any)) {
			req := c1.compactPending
			if req == nil {
				failf("missing compactPending")
				return
			}
			// Simulate native auto-compaction claiming reconcileOwnsResume on the
			// active mid-turn queued request, then settling with a final reply before
			// restart (and before turn-end rotation).
			req.resume = false
			c1.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactStart})
			c1.compactEvent(wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactEnd, Trigger: wslive.TriggerAuto})
			if !req.nativeReconcile || !req.reconcileOwnsResume || !req.resume {
				failf("reconcileNativeAutoCompaction did not claim resume: %+v", req)
				return
			}
			c1.reply = "settled final answer"
			c1.settleNativeReconcile(false, false, "")
			if req.resume {
				failf("settleNativeReconcile did not clear req.resume")
				return
			}
			pc := c1.rec.PendingCompaction
			if pc == nil || pc.Stage != compactStageQueued || pc.Resume || pc.ResumeInternal || pc.Hint != hint {
				failf("settleNativeReconcile did not preserve queued record with resume=false: %+v", pc)
			}
		})

		h.restart()
		c2 := waitReplaySettled(t, h, id)
		c2.doT(t, func(failf func(string, ...any)) {
			if c2.compactPending == nil || c2.compactPending.resume || c2.compactPending.hint != hint {
				failf("restarted compactPending = %+v, want resume=false hint=%q", c2.compactPending, hint)
			}
		})

		h.holders.out(h1, turnLines("sess-1", "u1", "turn ends")...)
		var h2 string
		wstestutil.Wait(t, "queued compaction rotated with resume=false", func() (bool, string) {
			rec := h.record(id)
			h2 = rec.HolderID
			return h2 != "" && h2 != h1 && rec.HostPID != 0 && rec.PendingCompaction != nil && rec.PendingCompaction.Stage == compactStageCompleted,
				fmt.Sprintf("h2=%q pc=%+v", h2, rec.PendingCompaction)
		})
		h.quiesce(id)
		if got := h.userInputs(h2); len(got) != 0 {
			t.Fatalf("resume=false rotation sent continuation: %q", got)
		}
		h.send(id, "next input after settle")
		wstestutil.Wait(t, "next input carries checkpoint and hint", func() (bool, string) {
			return len(h.userInputs(h2)) == 1, fmt.Sprintf("inputs=%d", len(h.userInputs(h2)))
		})
		got := h.userInputs(h2)[0]
		if !strings.Contains(got, "restore[settle-native-reconcile]") || !strings.Contains(got, hint) || strings.Contains(got, "Continue the work that was pending.") {
			t.Fatalf("next input after settleNativeReconcile = %q", got)
		}
		h.holders.out(h2, turnLines("sess-2", "u2", "done")...)
		h.idle(id)
	})
}
