package wsagent

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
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
	wstestutil.Wait(t, "fallback holder receives continuation", func() (bool, string) {
		next := h.holder(id)
		if next == "" || next == previous {
			return false, fmt.Sprintf("holder=%q previous=%q", next, previous)
		}
		inputs := h.userInputs(next)
		for _, input := range inputs {
			if strings.Contains(input, "Continue the work that was pending.") {
				return true, "continuation received"
			}
		}
		return false, fmt.Sprintf("holder=%q inputs=%d", next, len(inputs))
	})
	// Synchronize with the loop after Send, so teardown and holding updates have
	// completed before testing the observable parent mail stream.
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
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("rotation delivered an aborted child mail before resumed completion: %+v", mails)
	}
	c.doT(t, func(failf func(string, ...any)) {
		if !c.turn {
			failf("continuation must run: turn=%v", c.turn)
		}
		if c.compactTurnRotations != compactTurnRotationCap {
			failf("rotation lost the logical turn's rotation cap: rotations=%d", c.compactTurnRotations)
		}
	})
	h.holders.out(next, recoveryWorkerReply("resumed final result")...)
	wstestutil.Wait(t, "one final parent child mail", func() (bool, string) {
		mails := got.list()
		return len(mails) == 1, fmt.Sprintf("mails=%d", len(mails))
	})
	h.quiesce(worker.ID)
	mails := got.list()
	if len(mails) != 1 || mails[0].recipient != leadParent.ReplyID || mails[0].env.From != "" || mails[0].env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || mails[0].env.Content != "resumed final result" {
		t.Fatalf("expected exactly one resumed final child mail, got %+v", mails)
	}
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	if res, err := h.runner.Wait(ctx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "resumed final result" {
		t.Fatalf("resumed Wait = %+v, err=%v", res, err)
	}
	if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone || h.state(worker.ID).Holding {
		t.Fatalf("unexpected worker state after resumed turn: rec=%+v holding=%v", rec, h.state(worker.ID).Holding)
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
				// Fallback rereads are a path + line-count index, never file bodies.
				if !strings.Contains(checkpoint, "Edited files: retained.go") || !strings.Contains(checkpoint, "- retained.go (1 line)") || strings.Contains(checkpoint, "package retained") {
					t.Errorf("worker rotation lost post-cut file activity:\n%s", checkpoint)
				}
				if strings.Contains(checkpoint, "Edited files: obsolete.go") || strings.Contains(checkpoint, "- obsolete.go (") {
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
	wstestutil.Wait(t, "natural-end direct rotation settled", func() (bool, string) {
		next := h.holder(id)
		st := h.state(id)
		return next != "" && next != holder && st.Status == StatusIdle && !st.Compacting, fmt.Sprintf("next=%q status=%s compacting=%v", next, st.Status, st.Compacting)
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
	wstestutil.Wait(t, "B completes after recovery", func() (bool, string) {
		st := h.state(id)
		return st.Status == StatusIdle, "status=" + st.Status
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
		if c.summaryPending == nil || !c.compactCommand || c.holding {
			t.Errorf("unexpected pending summary state: summaryPending=%v compactCommand=%v holding=%v", c.summaryPending != nil, c.compactCommand, c.holding)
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
