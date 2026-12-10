package wsagent

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
)

func forceNativeRecoveryCompact(t *testing.T, h *leadHarness, id, holder string) {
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
		c.summaryReason = wslive.TurnAborted
		c.endTurn("", false)
		c.summaryReason = ""
	})
	eventually(t, "native command on original holder", func() bool {
		return slices.Contains(h.userInputs(holder), "/compact")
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

func TestCompactionNativeRecoveryHoldsParentReport(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"timeout", "clean_eof", "fatal_holder_exit"} {
		t.Run(failure, func(t *testing.T) {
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
			forceNativeRecoveryCompact(t, h, worker.ID, holder)
			c.doT(t, func(failf func(string, ...any)) {
				if c.heldRes == nil || c.compactNativeFallback == nil {
					failf("fixture must hold aborted turn with native fallback: held=%v fallback=%+v", c.heldRes != nil, c.compactNativeFallback)
				}
				c.compactTurnRotations = compactTurnRotationCap - 1
			})
			if reports := got.list(); len(reports) != 0 {
				t.Fatalf("report before native recovery: %+v", reports)
			}
			switch failure {
			case "timeout":
				c.do(func() { c.compactTimedOut() })
			case "clean_eof":
				h.holders.exit(holder, 0)
			case "fatal_holder_exit":
				// Drive holder.go -> streamProcess.finish(err) -> Event.Fatal,
				// rather than injecting the clean processExited path directly.
				h.holders.exit(holder, 1)
			}
			next := awaitRecoveryContinuation(t, h, worker.ID, holder)
			if reports := got.list(); len(reports) != 0 {
				t.Fatalf("recovery published an aborted report before resumed completion: %+v", reports)
			}
			c.doT(t, func(failf func(string, ...any)) {
				if !c.turn || c.compactRecoveryHold {
					failf("continuation must run with recovery fence released: turn=%v fence=%v", c.turn, c.compactRecoveryHold)
				}
				if c.compactTurnRotations != compactTurnRotationCap {
					failf("teardown lost the logical turn's rotation cap: rotations=%d", c.compactTurnRotations)
				}
			})
			h.holders.out(next, recoveryWorkerReply("resumed final result")...)
			eventually(t, "one final parent report", func() bool { return len(got.list()) > 0 })
			h.quiesce(worker.ID)
			reports := got.list()
			if len(reports) != 1 || reports[0].Result.Status != TurnDone || reports[0].Result.Message != "resumed final result" {
				t.Fatalf("expected exactly one resumed final report, got %+v", reports)
			}
		})
	}
}

func TestCompactionNativeNoShrinkPreservesDialogAndMetadata(t *testing.T) {
	t.Parallel()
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
					failf("append pre-native dialog: %v", err)
				}
			})
			forceNativeRecoveryCompact(t, h, id, holder)
			h.holders.out(holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":250000}}`, resultLine())
			eventually(t, "native continuation", func() bool {
				for _, input := range h.userInputs(holder) {
					if strings.Contains(input, "Continue the work that was pending.") {
						return true
					}
				}
				return false
			})
			c.do(func() { c.handle(hardUsage(240_000, 320_000)) })
			bt := newBatchTracker("no-shrink")
			toolBoundary(c, &bt, "rotate", 20)
			c.doT(t, func(failf func(string, ...any)) {
				if !c.compactHardInterrupt {
					failf("no-shrink escalation did not interrupt")
				}
				c.summaryReason = wslive.TurnAborted
				c.endTurn("", false)
				c.summaryReason = ""
			})
			next := awaitRecoveryContinuation(t, h, id, holder)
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
					t.Errorf("worker fallback lost pre-native file activity:\n%s", checkpoint)
				}
				if strings.Contains(checkpoint, "Edited files: obsolete.go") || strings.Contains(checkpoint, "package obsolete") {
					t.Errorf("recovery must preserve the older useful cut for post-cut worker fallback:\n%s", checkpoint)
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

func TestCompactionNativeDuplicateSummaryPreservesRecovery(t *testing.T) {
	t.Parallel()
	h, id, holder := wsWorkerHarness(t)
	forceNativeRecoveryCompact(t, h, id, holder)
	c := h.runner.conv(id)
	var fallback *nativeCompactFallback
	c.do(func() { fallback = c.compactNativeFallback })
	prose := make([]string, len(wscompact.ProseFields()))
	prose[3] = "Rejected duplicate summary must have no side effects."
	res := h.runner.CompactWithSummary(h.record(id).WSKey, "", nil, wscompact.DraftFromSummary(&wscompact.LeadSummary{Prose: prose}))
	if res.Status != "queued" || !strings.Contains(res.Reason, "already pending") {
		t.Fatalf("expected duplicate refusal, got %+v", res)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if fallback == nil || c.compactNativeFallback != fallback {
			failf("duplicate erased active native recovery")
		}
		c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed}})
	})
	awaitRecoveryContinuation(t, h, id, holder)
}

func TestCompactionNativeNaturalEndThenNewTask(t *testing.T) {
	t.Parallel()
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
	eventually(t, "natural-end native compaction", func() bool { return slices.Contains(h.userInputs(holder), "/compact") })
	c.doT(t, func(failf func(string, ...any)) {
		if c.compactNativeFallback == nil || c.compactNativeFallback.resume {
			failf("natural-end fixture must retain resume=false recovery")
		}
	})
	h.holders.out(holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":250000}}`, resultLine())
	eventually(t, "native compaction settled", func() bool { return h.state(id).Status == StatusIdle && !h.state(id).Compacting })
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
		if c.compactNativeFallback == nil || !c.compactNativeFallback.resume {
			failf("task B's interrupted work must resume")
		}
	})
	// Fail B's native compact so the rotated checkpoint must include B's input.
	c.do(func() { c.handle(Event{Live: &wslive.Event{Kind: wslive.KindCompact, Phase: wslive.CompactFailed}}) })
	next := awaitRecoveryContinuation(t, h, id, holder)
	if !strings.Contains(h.userInputs(next)[0], "Task B: preserve this new instruction and finish B.") {
		t.Fatal("task B context missing from resumed checkpoint")
	}
	h.holders.out(next, recoveryWorkerReply("B completed")...)
	eventually(t, "B completes after recovery", func() bool { return h.state(id).Status == StatusIdle })
}

func TestCompactionNativeResetClearsFallback(t *testing.T) {
	t.Parallel()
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

func TestCompactionNativeRecoveryCompanionCrashNotification(t *testing.T) {
	t.Parallel()
	for _, failure := range []string{"clean_eof", "fatal_holder_exit"} {
		for _, abandon := range []bool{false, true} {
			name := failure + "/resumed"
			if abandon {
				name = failure + "/abandoned"
			}
			t.Run(name, func(t *testing.T) {
				h := compactionHarness(t)
				id, holder := h.runLead("work")
				c := h.runner.conv(id)
				forceNativeRecoveryCompact(t, h, id, holder)
				var crashes []string
				c.do(func() {
					c.update(func(rec *Record) {
						rec.CompanionRole = companionRoleWork
						if abandon {
							rec.Profile = "missing-recovery-profile"
						}
					})
					h.runner.opts.OnCompanionClose = func(role, replyID, key, reason string) {
						crashes = append(crashes, reason)
					}
				})
				code := 0
				if failure == "fatal_holder_exit" {
					code = 1
				}
				h.holders.exit(holder, code)
				if abandon {
					eventually(t, "failed recovery publishes companion crash", func() bool {
						n := 0
						c.do(func() { n = len(crashes) })
						return n > 0
					})
					c.doT(t, func(failf func(string, ...any)) {
						if len(crashes) != 1 || crashes[0] != "crash" || c.compactRecoveryHold {
							failf("abandoned recovery must notify once and lift its fence: crashes=%v fence=%v", crashes, c.compactRecoveryHold)
						}
					})
				} else {
					awaitRecoveryContinuation(t, h, id, holder)
					c.doT(t, func(failf func(string, ...any)) {
						if len(crashes) != 0 {
							failf("resumed companion lost its live binding to crash callback: %v", crashes)
						}
					})
				}
			})
		}
	}
}

func TestPooledSummaryNativeRecoveryBoundary(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"timeout", "no-shrink"} {
		t.Run(kind, func(t *testing.T) {
			h := compactionHarness(t)
			pool := newControlledSummaryPool()
			installPooledSummary(t, h.runner, pool)
			id, holder := h.runLead("retain the original task")
			c := h.runner.conv(id)
			forceNativeRecoveryCompact(t, h, id, holder)
			select {
			case <-pool.called:
				t.Fatal("summary before actual rotation")
			default:
			}
			if kind == "timeout" {
				c.do(func() { c.compactTimedOut() })
			} else {
				h.holders.out(holder, `{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"auto","pre_tokens":250000}}`, resultLine())
				eventually(t, "native continuation", func() bool {
					return strings.Contains(strings.Join(h.userInputs(holder), "\n"), "Continue the work that was pending.")
				})
				c.do(func() { c.handle(hardUsage(240_000, 320_000)) })
				bt := newBatchTracker("pooled-no-shrink")
				toolBoundary(c, &bt, "rotate", 20)
				c.do(func() { c.summaryReason = wslive.TurnAborted; c.endTurn("", false); c.summaryReason = "" })
			}
			awaitSummaryRequest(t, pool)
			c.do(func() {
				if c.summaryPending == nil || !c.compactHoldsReport() {
					t.Error("missing pending summary hold")
				}
			})
			close(pool.release)
			next := awaitRecoveryContinuation(t, h, id, holder)
			payload := strings.Join(h.userInputs(next), "\n")
			if !strings.Contains(payload, "pooled unique checkpoint") {
				t.Fatal(payload)
			}
			select {
			case <-pool.called:
				t.Fatal("multiple summaries for one rotation")
			default:
			}
		})
	}
}
