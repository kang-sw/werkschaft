package wsagent

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Guard tests for the stop-admission repairs over 79500f10da: cascade
// root/node admission (closed, silent, parked, migrating, and
// board-route roots and nodes are rejected before anything is
// touched), in-flight process starts past the tree-barrier check,
// safe-only pending-spawn detection at the fence, deferred wakes
// behind a transient barrier, and a direct spawn's first Send not
// sealing fresh work. Every wait is causal (gated exec settlement,
// loop gates, waiter registration); no timing sleeps.

// execCallsFrom reports the fake exec calls recorded since mark.
func execCallsFrom(fx *treeStopFixture, mark int) []string {
	_, _, _, _, calls := fx.exec.snapshot()
	if mark > len(calls) {
		return nil
	}
	return calls[mark:]
}

func execCallMark(fx *treeStopFixture) int {
	_, _, _, _, calls := fx.exec.snapshot()
	return len(calls)
}

// TestStopTreeGuardRootAdmissionRejectsBeforeTouching pins cascade
// root eligibility: migration-fenced, board-route-busy, silent,
// closed, parked, and unknown roots are rejected with open/act
// semantics and no descendant process or exec job is touched.
func TestStopTreeGuardRootAdmissionRejectsBeforeTouching(t *testing.T) {
	t.Run("migration fenced root", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		fx.h.runner.fenceMigrationDestination(fx.tree.lead)
		mark := execCallMark(fx)
		_, _, err := fx.h.runner.StopTree(fx.tree.lead, false)
		if !isConflict(err) {
			t.Fatalf("StopTree err = %v, want migration 409", err)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
		if calls := execCallsFrom(fx, mark); len(calls) != 0 {
			t.Fatalf("rejected root touched exec: %v", calls)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("board route root", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		root := fx.h.runner.conv(fx.tree.lead)
		root.boardRoute.Store(&boardRoute{})
		defer root.boardRoute.Store(nil)
		mark := execCallMark(fx)
		_, _, err := fx.h.runner.StopTree(fx.tree.lead, false)
		if !errors.Is(err, ErrConversationBusy) {
			t.Fatalf("StopTree err = %v, want ErrConversationBusy", err)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
		if calls := execCallsFrom(fx, mark); len(calls) != 0 {
			t.Fatalf("busy root touched exec: %v", calls)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("silent root", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		root := fx.h.runner.conv(fx.tree.lead)
		root.do(func() { root.silent = &silentReport{backend: BackendClaude, leadID: fx.tree.lead} })
		defer root.do(func() { root.silent = nil })
		mark := execCallMark(fx)
		_, _, err := fx.h.runner.StopTree(fx.tree.lead, false)
		if !errors.Is(err, errClosed) {
			t.Fatalf("StopTree err = %v, want errClosed for silent root", err)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
		if calls := execCallsFrom(fx, mark); len(calls) != 0 {
			t.Fatalf("silent root touched exec: %v", calls)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("closed root", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		r := fx.h.runner
		root := r.conv(fx.tree.lead)
		rec := fx.h.record(fx.tree.lead)
		rec.ClosedAt = "2026-12-20T00:00:00Z"
		r.mu.Lock()
		delete(r.convs, fx.tree.lead)
		r.closed[fx.tree.lead] = rec
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.convs[fx.tree.lead] = root
			delete(r.closed, fx.tree.lead)
			r.mu.Unlock()
		}()
		mark := execCallMark(fx)
		_, _, err := r.StopTree(fx.tree.lead, false)
		if !isConflict(err) {
			t.Fatalf("StopTree err = %v, want closed 409", err)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.child: true, fx.tree.grand: true})
		if calls := execCallsFrom(fx, mark); len(calls) != 0 {
			t.Fatalf("closed root touched exec: %v", calls)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("parked root is not revived", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		r := fx.h.runner
		root := r.conv(fx.tree.lead)
		r.mu.Lock()
		delete(r.convs, fx.tree.lead)
		if r.parked == nil {
			r.parked = map[string]bool{}
		}
		r.parked[fx.tree.lead] = true
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.convs[fx.tree.lead] = root
			delete(r.parked, fx.tree.lead)
			r.mu.Unlock()
		}()
		mark := execCallMark(fx)
		_, _, err := r.StopTree(fx.tree.lead, false)
		if !errors.Is(err, errUnknown) {
			t.Fatalf("StopTree err = %v, want errUnknown for parked root without revival", err)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.child: true, fx.tree.grand: true})
		if calls := execCallsFrom(fx, mark); len(calls) != 0 {
			t.Fatalf("parked root touched exec: %v", calls)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("unknown root", func(t *testing.T) {
		t.Parallel()
		fx := newTreeStopFixture(t)
		_, _, err := fx.h.runner.StopTree("tree-nope", false)
		if !errors.Is(err, errUnknown) {
			t.Fatalf("StopTree err = %v, want errUnknown", err)
		}
		fx.assertRunnerFencesReleased(t)
	})
}

// TestStopTreeGuardSilentDescendantStillCascades: root eligibility
// refuses a silent root, but a silent worker descendant of an
// eligible root is retired like any other live child.
func TestStopTreeGuardSilentDescendantStillCascades(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	grand := fx.h.runner.conv(fx.tree.grand)
	grand.do(func() { grand.silent = &silentReport{backend: BackendClaude, leadID: fx.tree.lead} })

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v, want silent descendant cascaded", res.Failed)
	}
	if !slices.Contains(res.Stopped, fx.tree.grand) {
		t.Fatalf("Stopped = %v, want silent grandchild stopped", res.Stopped)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardPerNodeRecheck: a root that races board-route,
// migration, or closed between collection and its own retirement
// (deterministically gated at the child's exec settlement, so the
// root is the last node) is a partial process failure; already
// retired descendants stay stopped and fences still release.
func TestStopTreeGuardPerNodeRecheck(t *testing.T) {
	run := func(t *testing.T, race func(fx *treeStopFixture) (cleanup func()), wantSubstr string) {
		t.Helper()
		fx := newTreeStopFixture(t)
		entered, release := fx.exec.gateStopAgentOwner(t, fx.tree.child)
		resCh, errCh := fx.stopTreeAsync(fx.tree.lead, false)
		wstestutil.WaitSignal(t, "cascade parked at child exec settlement", entered)
		cleanup := race(fx)
		if cleanup == nil {
			cleanup = func() {}
		}
		defer cleanup()
		release()
		res := awaitCascade(t, resCh, errCh)
		if len(res.Failed) != 1 || res.Failed[0].ID != fx.tree.lead || res.Failed[0].Stage != "process" || !strings.Contains(res.Failed[0].Error, wantSubstr) {
			t.Fatalf("Failed = %+v, want one process failure for root containing %q", res.Failed, wantSubstr)
		}
		if want := []string{fx.tree.grand, fx.tree.child}; !slices.Equal(res.Stopped, want) {
			t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("guarded root process was retired")
		}
		fx.assertRunnerFencesReleased(t)
	}
	t.Run("board route race", func(t *testing.T) {
		t.Parallel()
		run(t, func(fx *treeStopFixture) func() {
			root := fx.h.runner.conv(fx.tree.lead)
			root.boardRoute.Store(&boardRoute{})
			return func() { root.boardRoute.Store(nil) }
		}, ErrConversationBusy.Error())
	})
	t.Run("migration race", func(t *testing.T) {
		t.Parallel()
		run(t, func(fx *treeStopFixture) func() {
			fx.h.runner.fenceMigrationDestination(fx.tree.lead)
			return nil
		}, "unavailable during migration")
	})
	t.Run("closed race", func(t *testing.T) {
		t.Parallel()
		run(t, func(fx *treeStopFixture) func() {
			root := fx.h.runner.conv(fx.tree.lead)
			root.mu.Lock()
			root.closed = true
			root.mu.Unlock()
			return func() {
				root.mu.Lock()
				root.closed = false
				root.mu.Unlock()
			}
		}, errClosed.Error())
	})
}

// TestStopTreeGuardInflightStartCountsAsLiveTree: a descendant start
// admitted before the fence (procStarting) is live-tree work for the
// safe-only predicate even though no process is published yet.
func TestStopTreeGuardInflightStartCountsAsLiveTree(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.sleepProcess(t, fx.tree.grand)
	fx.sleepProcess(t, fx.tree.child)
	fx.settleRoot(t)
	child := fx.h.runner.conv(fx.tree.child)
	child.procStarting.Add(1)
	defer child.procStarting.Add(-1)
	if !fx.h.runner.hasLiveTree(fx.tree.lead) {
		t.Fatal("hasLiveTree missed the in-flight descendant start")
	}
	_, err := fx.awaitStopTree(fx.tree.lead, true)
	if !isConflict(err) {
		t.Fatalf("safe-only err = %v, want 409 for in-flight start", err)
	}
	if !fx.h.state(fx.tree.lead).Process {
		t.Fatal("safe-only conflict stopped the root")
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardStartAttemptBarrierProtocol pins the admission
// protocol itself: a processless start under an installed barrier
// returns errTreeWakeBarrier, leaves no in-flight count behind, and
// marks the wake deferred for the release.
func TestStopTreeGuardStartAttemptBarrierProtocol(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.sleepProcess(t, fx.tree.child)
	child := fx.h.runner.conv(fx.tree.child)
	r := fx.h.runner
	r.mu.Lock()
	r.fenceTreeWakeLocked([]string{fx.tree.child})
	r.mu.Unlock()
	err := child.startProcessAttempt(nil)
	if !errors.Is(err, errTreeWakeBarrier) {
		t.Fatalf("startProcessAttempt err = %v, want errTreeWakeBarrier", err)
	}
	if n := child.procStarting.Load(); n != 0 {
		t.Fatalf("procStarting = %d after barred attempt, want 0", n)
	}
	if !child.treeWakeDeferred.Load() {
		t.Fatal("barred attempt did not mark the wake deferred")
	}
	r.unfenceTreeWake([]string{fx.tree.child})
	if child.treeWakeDeferred.Load() {
		t.Fatal("barrier release did not consume the deferred wake")
	}
	fx.h.quiesce(fx.tree.child)
	if fx.h.state(fx.tree.child).Process {
		t.Fatal("barred start published a process with no held input")
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardSettleWaitsInflightStart: cascade settlement
// waits for a start admitted before the fence instead of retiring
// around it; the start's finish broadcast releases the wait.
func TestStopTreeGuardSettleWaitsInflightStart(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	child := fx.h.runner.conv(fx.tree.child)
	child.procStarting.Add(1)
	done := make(chan struct{})
	var settleErr error
	go func() {
		settleErr = fx.h.runner.settleTreeSpawns(fx.tree.lead)
		close(done)
	}()
	eventually(t, "settlement waiter registered", func() bool {
		fx.h.runner.mu.Lock()
		defer fx.h.runner.mu.Unlock()
		return fx.h.runner.spawnWaiters > 0
	})
	child.procStarting.Add(-1)
	fx.h.runner.broadcastSpawnChange()
	wstestutil.WaitSignal(t, "settlement to finish after start released", done)
	if settleErr != nil {
		t.Fatalf("settleTreeSpawns err = %v", settleErr)
	}
}

// TestStopTreeGuardSafePendingSpawnAtFenceConflicts: a reservation
// visible at fence install (arrived between the fast check and the
// fence) turns safe-only settlement into a non-mutating 409 — the
// settle loop must refuse, not wait the reservation away. The test
// holds the reservation, so any wait would deadlock the test.
func TestStopTreeGuardSafePendingSpawnAtFenceConflicts(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	r := fx.h.runner
	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	_, releaseSpawn, err := r.reserveParentSpawn(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSpawn()

	op := r.newTreeStopOp()
	op.safeOnly = true
	op.safeBase = map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true}
	if _, err := op.settleFenced(fx.tree.lead); !isConflict(err) {
		op.release()
		t.Fatalf("settleFenced err = %v, want 409 for pending spawn at fence", err)
	}
	op.release()
	if got := pendingSpawnCount(r, parent); got != 1 {
		t.Fatalf("pending spawn disturbed by conflict: count=%d, want 1", got)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardSafeExpansionAtFenceConflicts: a descendant
// published after the fast-check snapshot (its reservation predates
// the fence) fences as an expansion and conflicts safe-only.
func TestStopTreeGuardSafeExpansionAtFenceConflicts(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	r := fx.h.runner
	var pub *conv
	defer func() {
		if pub != nil {
			r.mu.Lock()
			delete(r.convs, pub.rec.ReplyID)
			r.mu.Unlock()
		}
	}()
	pub = &conv{r: r, rec: Record{ReplyID: "tree-guard-pub", Parent: &ParentRef{Kind: ParentLead, ReplyID: fx.tree.lead}}, done: closedTreeDone()}
	r.mu.Lock()
	r.convs[pub.rec.ReplyID] = pub
	r.indexChildLocked(pub.rec)
	r.mu.Unlock()

	op := r.newTreeStopOp()
	op.safeOnly = true
	// Snapshot precedes the publication: the base has no pub.
	op.safeBase = map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true}
	if _, err := op.settleFenced(fx.tree.lead); !isConflict(err) {
		op.release()
		t.Fatalf("settleFenced err = %v, want 409 for expansion at fence", err)
	}
	op.release()
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardSafeOnlyPendingBeforeCallConflicts: a reservation
// already known at the fast check is a non-mutating 409 through the
// public safe-only entry, with the reservation and processes intact.
func TestStopTreeGuardSafeOnlyPendingBeforeCallConflicts(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.sleepProcess(t, fx.tree.grand)
	fx.sleepProcess(t, fx.tree.child)
	fx.settleRoot(t)
	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	_, releaseSpawn, err := fx.h.runner.reserveParentSpawn(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSpawn()
	if _, err := fx.awaitStopTree(fx.tree.lead, true); !isConflict(err) {
		t.Fatalf("safe-only err = %v, want 409 for known pending spawn", err)
	}
	if !fx.h.state(fx.tree.lead).Process {
		t.Fatal("conflict stopped the root")
	}
	if got := pendingSpawnCount(fx.h.runner, parent); got != 1 {
		t.Fatalf("pending spawn disturbed: count=%d, want 1", got)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeGuardSafeTransientBarrierResignalsDeferredWake: a
// pre-barrier send (and, in the subtest, an automatic system notice)
// to a sleeping child whose kick is barred by the transient
// safe-only fence is re-signaled at release — the child is never
// retired or latched by a safe-only stop, so the deferred wake must
// not strand until an unrelated signal.
func TestStopTreeGuardSafeTransientBarrierResignalsDeferredWake(t *testing.T) {
	run := func(t *testing.T, admit func(fx *treeStopFixture)) {
		t.Helper()
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)

		// Gate the child's loop so the admission below is provably
		// pre-barrier: its kick cannot run until we release the gate,
		// by when the safe-only fence stands.
		child := fx.h.runner.conv(fx.tree.child)
		entered := make(chan struct{})
		gate := make(chan struct{})
		var once sync.Once
		releaseLoop := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(releaseLoop)
		go func() {
			child.do(func() {
				close(entered)
				<-gate
			})
		}()
		wstestutil.WaitSignal(t, "child loop gated", entered)

		admit(fx)

		// Park the safe-only fence at exec fencing (spawn/barrier
		// fences already stand) so the barred kick below is observed
		// deterministically, not raced against the whole stop.
		fenceEntered := make(chan struct{})
		fenceRelease := make(chan struct{})
		var fenceOnce, releaseOnce sync.Once
		releaseFence := func() { releaseOnce.Do(func() { close(fenceRelease) }) }
		t.Cleanup(releaseFence)
		fx.exec.onFenceAgent = func(ids []string) {
			fenceOnce.Do(func() { close(fenceEntered) })
			<-fenceRelease
		}
		resCh, errCh := fx.stopTreeAsync(fx.tree.lead, true)
		wstestutil.WaitSignal(t, "safe-only fences installed", fenceEntered)
		releaseLoop()
		wstestutil.Wait(t, "child kick barred behind transient barrier", func() (bool, string) {
			st := fx.h.state(fx.tree.child)
			return child.treeWakeDeferred.Load(), fmt.Sprintf("deferred=%v barrier=%d proc=%v latched=%v resident=%v inboxSignals=%d",
				child.treeWakeDeferred.Load(), child.treeBarrier.Load(), st.Process, child.treeWakeLatched.Load(),
				fx.h.runner.resident(fx.tree.child) == child, len(child.inboxC))
		})
		releaseFence()

		res := awaitCascade(t, resCh, errCh)
		if len(res.Failed) != 0 || !slices.Equal(res.Stopped, []string{fx.tree.lead}) {
			t.Fatalf("safe-only result = %+v, want root stopped only", res)
		}
		eventually(t, "deferred wake to start child after safe release", func() bool {
			return fx.h.state(fx.tree.child).Process
		})
		fx.assertRunnerFencesReleased(t)
	}
	t.Run("pre-barrier send", func(t *testing.T) {
		t.Parallel()
		run(t, func(fx *treeStopFixture) {
			if _, err := fx.h.runner.Send(fx.tree.child, "pre-barrier wake"); err != nil {
				t.Fatalf("pre-barrier send: %v", err)
			}
		})
	})
	t.Run("pre-barrier automatic notice", func(t *testing.T) {
		t.Parallel()
		run(t, func(fx *treeStopFixture) {
			if _, err := fx.h.runner.sendFrom(fx.tree.child, "automatic notice", false, "", true); err != nil {
				t.Fatalf("pre-barrier notice: %v", err)
			}
		})
	})
}

// TestStopTreeGuardSpawnFirstSendNotFresh: a direct spawn's first
// Send, enqueued through spawned()'s sendWhile spawnPending and
// accepted before fencing (its reservation predates the fence),
// does not seal fresh work: the barrier release must not resurrect
// the latched child, while a genuine later Send still wakes it.
func TestStopTreeGuardSpawnFirstSendNotFresh(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	grand := fx.h.runner.conv(fx.tree.grand)
	grand.do(func() {
		grand.mu.Lock()
		grand.spawnPending = true
		grand.mu.Unlock()
	})
	before := grand.treeFreshSeq.Load()
	if _, err := fx.h.runner.send(fx.tree.grand, "initial prompt", false); err != nil {
		t.Fatalf("spawn first send: %v", err)
	}
	if got := grand.treeFreshSeq.Load(); got != before {
		t.Fatalf("spawn first Send sealed fresh work: seq %d -> %d, want unchanged", before, got)
	}
	// spawned() clears spawnPending once its send is enqueued.
	grand.do(func() {
		grand.mu.Lock()
		grand.spawnPending = false
		grand.mu.Unlock()
	})

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	fx.h.quiesce(fx.tree.grand)
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})
	if !grand.treeWakeLatched.Load() {
		t.Fatal("grandchild latch lost at release; first Send treated as the wake")
	}

	if _, err := fx.h.runner.Send(fx.tree.grand, "genuine wake"); err != nil {
		t.Fatalf("genuine send after cascade: %v", err)
	}
	eventually(t, "genuine send to wake grandchild", func() bool { return fx.h.state(fx.tree.grand).Process })
	fx.assertRunnerFencesReleased(t)
}
