package wsagent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func forceDirectRotationCompact(t *testing.T, h *leadHarness, id string, prepare func(*conv)) {
	t.Helper()
	c := h.runner.conv(id)
	c.do(func() {
		c.compactHard = wsconfig.Threshold{Tokens: 200_000}
		c.handle(hardUsage(250_000, 320_000))
	})
	bt := newBatchTracker("recovery")
	toolBoundary(c, &bt, "interrupt", 1)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.compactHardInterrupt {
			failf("hard overflow did not interrupt the active turn")
		}
		if prepare != nil {
			prepare(c)
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
}

func awaitRecoveryContinuation(t *testing.T, h *leadHarness, id, previous string) string {
	t.Helper()
	eventually(t, "fallback holder receives continuation", func() bool {
		next := h.holder(id)
		if next == "" || next == previous {
			return false
		}
		for _, input := range h.userInputs(next) {
			if strings.Contains(input, "Continue the work that was pending.") {
				return true
			}
		}
		return false
	})
	// Synchronize with the loop after Send, so teardown and report release have
	// completed before testing the observable parent report stream.
	h.quiesce(id)
	return h.holder(id)
}

func TestCompactionDirectRotationHoldsParentReport(t *testing.T) {
	h, got := configureHeldWorkerHarness(t)
	reg := h.opts.Backends[BackendClaude]
	reg.Catalog = ClaudeCatalog()
	h.opts.Backends[BackendClaude] = reg
	resolver := wsconfig.NewResolver(h.opts.Config, nil, nil, nil)
	if err := resolver.Set(wsconfig.ItemCompactionWorkerMode, wsconfig.CompactionModeWS, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	h.start()
	worker, holder := spawnRecoveryWorker(t, h)
	c := h.runner.conv(worker.ID)
	forceDirectRotationCompact(t, h, worker.ID, func(c *conv) {
		c.compactTurnRotations = compactTurnRotationCap - 1
	})
	next := awaitRecoveryContinuation(t, h, worker.ID, holder)
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("ws worker unexpectedly used native /compact: %q", h.userInputs(holder))
	}
	if reports := got.list(); len(reports) != 0 {
		t.Fatalf("rotation published an aborted report before resumed completion: %+v", reports)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn || c.compactRecoveryHold {
			failf("continuation must run with recovery fence released: turn=%v fence=%v", c.turn, c.compactRecoveryHold)
		}
		if c.compactTurnRotations != compactTurnRotationCap {
			failf("rotation lost the logical turn's rotation cap: rotations=%d", c.compactTurnRotations)
		}
	})
	h.holders.out(next, recoveryWorkerReply("resumed final result")...)
	eventually(t, "one final parent report", func() bool { return len(got.list()) > 0 })
	h.quiesce(worker.ID)
	reports := got.list()
	if len(reports) != 1 || reports[0].Result.Status != TurnDone || reports[0].Result.Message != "resumed final result" {
		t.Fatalf("expected exactly one resumed final report, got %+v", reports)
	}
}

func TestCompactionDirectRotationPreservesDialogAndMetadata(t *testing.T) {
	for _, role := range []string{"lead", "worker"} {
		t.Run(role, func(t *testing.T) {
			var h *leadHarness
			var id, holder string
			if role == "lead" {
				h = compactionHarness(t)
				id, holder = h.runLead("work")
			} else {
				h, id, holder = wsWorkerHarness(t)
			}
			c := h.runner.conv(id)
			if err := os.WriteFile(filepath.Join(h.root, "retained.go"), []byte("package retained\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(h.root, "obsolete.go"), []byte("package obsolete\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if err := wslive.AppendRing(filepath.Join(c.dir, "ring"), []wslive.RingEntry{
					{Kind: wslive.RingUser, Text: "pre-cut context before useful cut 260101-feat-obsolete"},
					{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Calls: 1, CallArgs: []wslive.ToolCallArgs{{Name: "edit_file", ArgsPreview: "obsolete.go"}}}}}},
					{Kind: wslive.RingCompact},
					{Kind: wslive.RingUser, Text: `<skill name="ws:lead-run"> Implement 261130-fix-native-recovery. Preserve the signed protocol.`},
					{Kind: wslive.RingReply, Text: "Decision: retain every approved instruction."},
					{Kind: wslive.RingTools, Tools: &wslive.ToolSummary{Calls: 1, Batches: []wslive.ToolBatch{{Calls: 1, CallArgs: []wslive.ToolCallArgs{{Name: "edit_file", ArgsPreview: "retained.go"}}}}}},
				}); err != nil {
					failf("append pre-rotation dialog: %v", err)
				}
			})
			forceDirectRotationCompact(t, h, id, nil)
			next := awaitRecoveryContinuation(t, h, id, holder)
			if countCompactInputs(h.userInputs(holder)) != 0 {
				t.Fatalf("%s unexpectedly used native /compact: %q", role, h.userInputs(holder))
			}
			checkpoint := h.userInputs(next)[0]
			for _, want := range []string{
				"Preserve the signed protocol.", "Decision: retain every approved instruction.",
				"- Active ticket: 261130-fix-native-recovery", "- Active playbook: lead-run",
			} {
				if !strings.Contains(checkpoint, want) {
					t.Errorf("rotated %s checkpoint missing %q:\n%s", role, want, checkpoint)
				}
			}
			if role == "worker" {
				if !strings.Contains(checkpoint, "Edited files: retained.go") || !strings.Contains(checkpoint, "package retained") {
					t.Errorf("worker rotation lost post-cut file activity:\n%s", checkpoint)
				}
				if strings.Contains(checkpoint, "Edited files: obsolete.go") || strings.Contains(checkpoint, "package obsolete") {
					t.Errorf("rotation must preserve the older useful cut for post-cut worker checkpoint:\n%s", checkpoint)
				}
			}
			// Rolling <dialog> still carries pre-cut dialog across the useful cut
			// while post-cut metadata prefers 261130-fix-native-recovery over 260101-feat-obsolete.
			if !strings.Contains(checkpoint, "pre-cut context before useful cut") {
				t.Errorf("rolling dialog should retain pre-cut context within budget:\n%s", checkpoint)
			}
		})
	}
}

func TestCompactionDirectRotationNaturalEndThenNewTask(t *testing.T) {
	h, id, holder := wsWorkerHarness(t)
	c := h.runner.conv(id)
	c.do(func() {
		// This is the natural turn's final usage, not a live zero-tool
		// overflow sample (which now correctly requests an EMS interrupt).
		ev := hardUsage(250_000, 320_000)
		ev.FinalUsage = true
		c.handle(ev)
	})
	h.holders.out(holder, resultLine())
	eventually(t, "natural-end direct rotation settled", func() bool {
		next := h.holder(id)
		return next != "" && next != holder && h.state(id).Status == StatusIdle && !h.state(id).Compacting
	})
	next1 := h.holder(id)
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("natural-end ws worker used native /compact: %q", h.userInputs(holder))
	}
	if len(h.userInputs(next1)) != 0 {
		t.Fatalf("natural-end resume=false rotation unexpectedly sent continuation: %q", h.userInputs(next1))
	}
	h.send(id, "Task B: preserve this new instruction and finish B.")
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactNativeFallback != nil {
			failf("ordinary task B retained task A's native recovery")
		}
		c.handle(hardUsage(250_000, 320_000))
	})
	bt := newBatchTracker("task-b")
	toolBoundary(c, &bt, "interrupt-b", 30)
	c.doT(t, func(failf func(string, ...any)) {
		if !c.compactHardInterrupt {
			failf("task B must follow its own hard overflow recovery")
		}
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	next2 := awaitRecoveryContinuation(t, h, id, next1)
	if !strings.Contains(h.userInputs(next2)[0], "Task B: preserve this new instruction and finish B.") {
		t.Fatal("task B context missing from resumed checkpoint")
	}
	h.holders.out(next2, recoveryWorkerReply("B completed")...)
	eventually(t, "B completes after recovery", func() bool { return h.state(id).Status == StatusIdle })
}

func TestCompactionNativeResetClearsFallback(t *testing.T) {
	h, id, _ := wsWorkerHarness(t)
	c := h.runner.conv(id)
	c.doT(t, func(failf func(string, ...any)) {
		c.compactNativeFallback = &nativeCompactFallback{awaitingUsage: true, preTokens: 250_000}
		c.apply(wslive.Event{Kind: wslive.KindReset})
		if c.compactNativeFallback != nil {
			failf("KindReset retained native recovery from cleared conversation")
		}
		c.apply(wslive.Event{Kind: wslive.KindTurnStart})
		c.handle(hardUsage(240_000, 320_000))
		if c.compactPending != nil && c.compactPending.fromNativeNoShrink {
			failf("reset conversation escalated a stale native cut")
		}
	})
}

func TestPooledSummaryDirectRotationBoundary(t *testing.T) {
	h := compactionHarness(t)
	pool := newControlledSummaryPool()
	installPooledSummary(t, h.runner, pool)
	id, holder := h.runLead("retain the original task")
	c := h.runner.conv(id)
	forceDirectRotationCompact(t, h, id, nil)
	awaitSummaryRequest(t, pool)
	c.do(func() {
		if c.summaryPending == nil || !c.compactHoldsReport() {
			t.Error("missing pending summary hold")
		}
	})
	close(pool.release)
	next := awaitRecoveryContinuation(t, h, id, holder)
	if countCompactInputs(h.userInputs(holder)) != 0 {
		t.Fatalf("pooled rotation unexpectedly used native /compact: %q", h.userInputs(holder))
	}
	payload := strings.Join(h.userInputs(next), "\n")
	if !strings.Contains(payload, "pooled unique checkpoint") {
		t.Fatal(payload)
	}
	select {
	case <-pool.called:
		t.Fatal("multiple summaries for one rotation")
	default:
	}
}
