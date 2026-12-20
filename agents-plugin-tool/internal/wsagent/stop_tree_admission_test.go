package wsagent

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// closedTreeDone is a loop-less conv's dead loop signal: c.do reports
// the loop never ran instead of blocking on a nil channel.
func closedTreeDone() chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

// gatedCascade starts StopTree with the root's agent settlement gated
// (leaf-to-root order means every descendant is already retired while
// all operation fences still stand) and waits at that causal barrier.
func gatedCascade(t *testing.T, fx *treeStopFixture) (resCh chan StopTreeResult, errCh chan error, release func()) {
	t.Helper()
	entered, release := fx.exec.gateStopAgentOwner(t, fx.tree.lead)
	resCh, errCh = fx.stopTreeAsync(fx.tree.lead, false)
	wstestutil.WaitSignal(t, "cascade parked at root exec settlement", entered)
	return resCh, errCh, release
}

func awaitCascade(t *testing.T, resCh chan StopTreeResult, errCh chan error) StopTreeResult {
	t.Helper()
	var res StopTreeResult
	var err error
	done := make(chan struct{})
	go func() {
		res = <-resCh
		err = <-errCh
		close(done)
	}()
	wstestutil.WaitSignal(t, "cascade to finish", done)
	if err != nil {
		t.Fatalf("StopTree: %v", err)
	}
	return res
}

func pendingSpawnCount(r *Runner, parent ParentRef) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.pendingSpawns[parent]
}

// TestStopTreeSpawnReservedBeforeFenceSettlesAndRecollects: a spawn
// reserved before fencing publishes while settlement waits; the
// recollection fences it, retirement includes it deepest-first, and
// lock-needing callbacks progress throughout the settlement wait.
func TestStopTreeSpawnReservedBeforeFenceSettlesAndRecollects(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	claimLocked, release, err := fx.h.runner.reserveParentSpawn(parent)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	resCh, errCh := fx.stopTreeAsync(fx.tree.lead, false)
	wstestutil.WaitSignal(t, "cascade to fence agent admission", fx.exec.fenceEntered)

	// Settlement holds no lock a callback needs: a loop step on the
	// root, a state read, and an unrelated reservation all complete
	// while the reserved spawn is still in flight.
	root := fx.h.runner.conv(fx.tree.lead)
	loopDone := make(chan struct{})
	go func() {
		root.do(func() {})
		close(loopDone)
	}()
	wstestutil.WaitSignal(t, "root loop step during settlement", loopDone)
	if st := fx.h.state(fx.tree.lead); !st.HasLiveTree {
		t.Fatalf("state during settlement lost the tree: %+v", st)
	}
	_, relOther, err := fx.h.runner.reserveParentSpawn(ParentRef{Kind: ParentLead, ReplyID: fx.tree.peer})
	if err != nil {
		t.Fatalf("unrelated reservation during settlement: %v", err)
	}
	relOther()

	// Publish the reserved child exactly as a spawn registration does:
	// resident conv + child index, then the slot hands off.
	pub := &conv{r: fx.h.runner, rec: Record{ReplyID: "tree-published", Parent: &ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}}, done: closedTreeDone()}
	fx.h.runner.mu.Lock()
	fx.h.runner.convs[pub.rec.ReplyID] = pub
	fx.h.runner.indexChildLocked(pub.rec)
	claimLocked()
	fx.h.runner.mu.Unlock()
	defer func() {
		fx.h.runner.mu.Lock()
		delete(fx.h.runner.convs, pub.rec.ReplyID)
		fx.h.runner.mu.Unlock()
	}()

	res := awaitCascade(t, resCh, errCh)
	// BFS [lead, child, grand, published]; retirement reverses it. The
	// published child has no loop or process, so it lands in skipped —
	// the proof it was recollected and fenced is its presence at all.
	if !slices.Contains(res.Skipped, pub.rec.ReplyID) {
		t.Fatalf("published child missing from cascade: stopped=%v skipped=%v failed=%+v", res.Stopped, res.Skipped, res.Failed)
	}
	if want := []string{fx.tree.grand, fx.tree.child, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertRunnerFencesReleased(t)

	// The publication's slot is spent; a fresh spawn reservation works.
	if _, rel, err := fx.h.runner.reserveParentSpawn(parent); err != nil {
		t.Fatalf("reservation after cascade: %v", err)
	} else {
		rel()
	}
}

// TestStopTreeSpawnWhileFencedRefusedNothingReserved: while the cascade
// holds its fences, a new spawn admission is refused 409 at once and
// reserves nothing; after release the same admission succeeds.
func TestStopTreeSpawnWhileFencedRefusedNothingReserved(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	before := pendingSpawnCount(fx.h.runner, parent)
	claim, rel, err := fx.h.runner.reserveParentSlot(parent, false)
	if !isConflict(err) {
		t.Fatalf("spawn while fenced err = %v (claim %v), want 409 conflict", err, claim != nil)
	}
	if rel != nil {
		rel()
	}
	if got := pendingSpawnCount(fx.h.runner, parent); got != before {
		t.Fatalf("refused spawn reserved a slot: before=%d after=%d", before, got)
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	claim, rel, err = fx.h.runner.reserveParentSlot(parent, false)
	if err != nil {
		t.Fatalf("reservation after release: %v", err)
	}
	_ = claim
	rel()
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeSafeOnlyAdmissionBetweenCheckAndStopConflicts: work
// admitted at the fence (between the fast check and the process stop)
// turns a tree safe-only stop into the legacy 409, stops nothing, and
// leaves the accepted job intact.
func TestStopTreeSafeOnlyAdmissionBetweenCheckAndStopConflicts(t *testing.T) {
	t.Parallel()
	t.Run("agent job lands at fence", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		fx.exec.onFenceAgent = func(ids []string) {
			fx.exec.setAgent(fx.tree.child, 1)
		}
		_, err := fx.awaitStopTree(fx.tree.lead, true)
		if !isConflict(err) {
			t.Fatalf("safe-only err = %v, want 409", err)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped the root process")
		}
		agent, _, _, _, _ := fx.exec.snapshot()
		if agent[fx.tree.child] != 1 {
			t.Fatalf("accepted job disturbed by conflict: %v", agent)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("child publishes at fence", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		var pub *conv
		fx.exec.onFenceAgent = func(ids []string) {
			pub = &conv{r: fx.h.runner, rec: Record{ReplyID: "tree-late-pub", Parent: &ParentRef{Kind: ParentLead, ReplyID: fx.tree.lead}}, done: closedTreeDone()}
			pub.procMirror.Store(true)
			fx.h.runner.mu.Lock()
			fx.h.runner.convs[pub.rec.ReplyID] = pub
			fx.h.runner.indexChildLocked(pub.rec)
			fx.h.runner.mu.Unlock()
		}
		defer func() {
			if pub != nil {
				fx.h.runner.mu.Lock()
				delete(fx.h.runner.convs, pub.rec.ReplyID)
				fx.h.runner.mu.Unlock()
			}
		}()
		_, err := fx.awaitStopTree(fx.tree.lead, true)
		if !isConflict(err) {
			t.Fatalf("safe-only err = %v, want 409", err)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped the root process")
		}
		fx.assertRunnerFencesReleased(t)
	})
}

// TestStopTreeOverlappingStopTreesReleaseOnlyOwn: a second cascade runs
// to completion while the first is gated mid-retirement; its release
// must not lift the first cascade's fences, and the first release then
// leaves nothing behind.
func TestStopTreeOverlappingStopTreesReleaseOnlyOwn(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh1, errCh1, release1 := gatedCascade(t, fx)

	// Second cascade: its root settlement is not gated (gate spent).
	res2, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.Failed) != 0 {
		t.Fatalf("second cascade Failed = %+v", res2.Failed)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})

	// The first cascade still owns its fences: spawn admission stays
	// refused even though the second cascade released its own holds.
	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	if _, _, err := fx.h.runner.reserveParentSlot(parent, false); !isConflict(err) {
		t.Fatalf("spawn after second release err = %v, want first cascade's fence still refusing 409", err)
	}
	_, _, agentFences, _, _ := fx.exec.snapshot()
	if len(agentFences) == 0 {
		t.Fatal("first cascade's agent fence was lifted by the second release")
	}

	release1()
	res1 := awaitCascade(t, resCh1, errCh1)
	_ = res1
	fx.assertRunnerFencesReleased(t)

	// Resumable afterwards.
	if _, err := fx.h.runner.Send(fx.tree.lead, "resume after overlapping stops"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "lead resumes", func() bool { return fx.h.state(fx.tree.lead).Process })
}

// TestStopTreeOverlappingClosePreservesPermanentFence: a committed
// CloseConversation landing mid-cascade keeps its permanent all-origin
// fence after the tree stop releases only its own holds; the closed
// node stays closed while its ancestors resume.
func TestStopTreeOverlappingClosePreservesPermanentFence(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	if _, err := fx.h.runner.CloseConversation(fx.tree.grand); err != nil {
		t.Fatalf("overlapping close of grandchild: %v", err)
	}
	release()
	res := awaitCascade(t, resCh, errCh)
	_ = res

	_, _, _, allFences, _ := fx.exec.snapshot()
	if allFences[fx.tree.grand] == 0 {
		t.Fatalf("permanent close fence lifted by tree release: %v", allFences)
	}
	fx.assertRunnerFencesReleased(t)
	if rec := fx.h.record(fx.tree.grand); rec.ClosedAt == "" {
		t.Fatalf("grandchild reopened by tree stop release: %+v", rec.ClosedAt)
	}
	if _, err := fx.h.runner.Send(fx.tree.grand, "must not wake closed"); err == nil {
		t.Fatal("send to closed grandchild admitted")
	}
	if _, err := fx.h.runner.Send(fx.tree.lead, "resume root after close overlap"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "root resumes", func() bool { return fx.h.state(fx.tree.lead).Process })
}

// TestStopTreeOverlappingCloseFailureRollsBackOnlyCloseFence: a close
// that fails mid-cascade rolls back its own temporary fence while the
// tree cascade's fences stay standing until its own release.
func TestStopTreeOverlappingCloseFailureRollsBackOnlyCloseFence(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	fx.exec.mu.Lock()
	fx.exec.stopAllErr[fx.tree.grand] = errors.New("close exec stop wedged")
	fx.exec.mu.Unlock()
	if _, err := fx.h.runner.CloseConversation(fx.tree.grand); err == nil {
		t.Fatal("close with wedged exec stop succeeded")
	}
	_, _, _, allFences, _ := fx.exec.snapshot()
	if allFences[fx.tree.grand] != 0 {
		t.Fatalf("failed close left its temporary fence: %v", allFences)
	}
	parent := ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child}
	if _, _, err := fx.h.runner.reserveParentSlot(parent, false); !isConflict(err) {
		t.Fatalf("spawn after close rollback err = %v, want tree fence still refusing", err)
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("tree Failed = %+v", res.Failed)
	}
	fx.assertRunnerFencesReleased(t)
	if rec := fx.h.record(fx.tree.grand); rec.ClosedAt != "" {
		t.Fatalf("failed close still closed the grandchild: %q", rec.ClosedAt)
	}
}

// TestStopTreeSettlementAbortsOnShutdownReleasesFences: BeginShutdown
// during spawn settlement aborts the wait with errRunnerStopping and
// releases every fence the operation owns.
func TestStopTreeSettlementAbortsOnShutdownReleasesFences(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	_, releaseSpawn, err := fx.h.runner.reserveParentSpawn(ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child})
	if err != nil {
		t.Fatal(err)
	}
	defer releaseSpawn()

	resCh, errCh := fx.stopTreeAsync(fx.tree.lead, false)
	wstestutil.WaitSignal(t, "cascade to fence before settlement", fx.exec.fenceEntered)
	fx.h.runner.BeginShutdown()

	var stopErr error
	done := make(chan struct{})
	go func() {
		<-resCh
		stopErr = <-errCh
		close(done)
	}()
	wstestutil.WaitSignal(t, "settlement abort", done)
	if !errors.Is(stopErr, errRunnerStopping) {
		t.Fatalf("settlement abort err = %v, want errRunnerStopping", stopErr)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeExecBindingDelayedProgresses: while StopTree waits for
// the deferred exec binding (before any lifecycle lock), loop
// callbacks and unrelated reservations progress; binding then lets
// the cascade run deepest-first.
func TestStopTreeExecBindingDelayedProgresses(t *testing.T) {
	t.Parallel()
	h, _ := configureHeldWorkerHarness(t)
	h.start()
	leadID, _ := h.settledLead()
	childSt, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "binding-child",
		Label:              "binding-child",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: leadID},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(childSt.ID)
	h.runner.ExpectExecJobs()

	fx := &treeStopFixture{h: h, exec: newFakeTreeExec(), tree: treeStopTree{lead: leadID, child: childSt.ID}}
	resCh, errCh := fx.stopTreeAsync(leadID, false)
	// Causal proof the cascade is parked in the binding wait: the
	// runner allocates its boundC only for a waiter.
	eventually(t, "StopTree parked awaiting exec binding", func() bool {
		h.runner.exec.boundMu.Lock()
		defer h.runner.exec.boundMu.Unlock()
		return h.runner.exec.boundC != nil
	})
	root := h.runner.conv(leadID)
	loopDone := make(chan struct{})
	go func() {
		root.do(func() {})
		close(loopDone)
	}()
	wstestutil.WaitSignal(t, "root loop step during binding wait", loopDone)
	_, rel, err := h.runner.reserveParentSpawn(ParentRef{Kind: ParentLead, ReplyID: leadID})
	if err != nil {
		t.Fatalf("reservation during binding wait: %v", err)
	}
	rel()

	h.runner.BindExecJobs(fx.exec)
	res := awaitCascade(t, resCh, errCh)
	if want := []string{childSt.ID, leadID}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeFreshSendDuringCascadeWakesOnRelease: a genuine send
// admitted while the cascade bars a stopped leaf is kept, starts
// nothing until the release, then wakes the leaf.
func TestStopTreeFreshSendDuringCascadeWakesOnRelease(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	if _, err := fx.h.runner.Send(fx.tree.grand, "fresh send during tree stop"); err != nil {
		t.Fatalf("Send during cascade: %v", err)
	}
	fx.h.quiesce(fx.tree.grand)
	if fx.h.state(fx.tree.grand).Process {
		t.Fatal("barred leaf restarted its process mid-cascade")
	}
	// Conversation and queued input survive the stop.
	if rec := fx.h.record(fx.tree.grand); rec.ClosedAt != "" {
		t.Fatalf("leaf closed by cascade: %q", rec.ClosedAt)
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	eventually(t, "sealed fresh send to wake leaf on release", func() bool { return fx.h.state(fx.tree.grand).Process })
}

// TestStopTreeFreshPageInputDuringCascadeWakesOnRelease: a committed
// PageInput during the cascade is genuine fresh work — kept while
// barred and woken by the release.
func TestStopTreeFreshPageInputDuringCascadeWakesOnRelease(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	inbox := wsinbox.Dir(wsdashboard.SessionDir(fx.h.dir, fx.tree.child))
	err := fx.h.runner.PageInput(fx.tree.child, func() bool {
		if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{User: true, Parts: []string{"page input during tree stop"}}, fx.h.opts.Now()); err != nil {
			t.Errorf("wsinbox.Send: %v", err)
			return false
		}
		return true
	})
	if err != nil {
		t.Fatalf("PageInput during cascade: %v", err)
	}
	fx.h.quiesce(fx.tree.child)
	if fx.h.state(fx.tree.child).Process {
		t.Fatal("barred child restarted its process mid-cascade")
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	eventually(t, "sealed page input to wake child on release", func() bool { return fx.h.state(fx.tree.child).Process })
}

// TestStopTreeFreshMailDuringCascadePreservedAndWakes: mailbox mail
// claimed during the cascade stays in the record behind the barrier
// and is delivered by the release wake.
func TestStopTreeFreshMailDuringCascadePreservedAndWakes(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	resCh, errCh, release := gatedCascade(t, fx)

	key := fx.h.record(fx.tree.grand).WSKey
	fx.h.mail.deliverFrom(key, fx.tree.lead, "mail during tree stop")
	// The claim happens in the leaf loop's own step, racing any single
	// quiesce: wait until it lands in the record or the held inbox.
	grand := fx.h.runner.conv(fx.tree.grand)
	claimedText := func() bool {
		for _, m := range fx.h.record(fx.tree.grand).Mail {
			if strings.Contains(m, "mail during tree stop") {
				return true
			}
		}
		held, err := wsinbox.Held(grand.inbox)
		if err != nil {
			return false
		}
		for _, rec := range held {
			for _, part := range rec.Entry.Parts {
				if strings.Contains(part, "mail during tree stop") {
					return true
				}
			}
		}
		return false
	}
	eventually(t, "mail claimed behind the barrier", claimedText)
	fx.h.quiesce(fx.tree.grand)
	if fx.h.state(fx.tree.grand).Process {
		t.Fatal("barred leaf restarted on mail mid-cascade")
	}

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	eventually(t, "fresh mail to wake leaf on release", func() bool { return fx.h.state(fx.tree.grand).Process })
}

// TestStopTreeAutomaticNoticeStaysResidual: an exec completion notice
// admitted during the cascade (job completing naturally + system
// notice) does not re-wake the stopped tree after unfencing; a later
// genuine send wakes it and the notice is still held in the inbox.
func TestStopTreeAutomaticNoticeStaysResidual(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.exec.setAgent(fx.tree.child, 1)
	fx.h.runner.ExecJobsChanged()
	resCh, errCh, release := gatedCascade(t, fx)

	// Natural completion during the cascade, then its notice lands.
	fx.exec.setAgent(fx.tree.child, 0)
	fx.h.runner.ExecJobsChanged()
	if _, err := fx.h.runner.sendFrom(fx.tree.grand, "exec job finished", false, "", true); err != nil {
		t.Fatalf("system notice during cascade: %v", err)
	}
	fx.h.quiesce(fx.tree.grand)

	release()
	res := awaitCascade(t, resCh, errCh)
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})

	conv := fx.h.runner.conv(fx.tree.grand)
	held, err := wsinbox.Held(conv.inbox)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, rec := range held {
		for _, part := range rec.Entry.Parts {
			if strings.Contains(part, "exec job finished") {
				found = true
			}
		}
	}
	if !found {
		t.Fatalf("automatic notice not preserved in inbox; held=%+v", held)
	}

	// A genuine wake rides later; the tree was not woken by the notice.
	if _, err := fx.h.runner.Send(fx.tree.grand, "genuine wake after notice"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "genuine send to wake leaf", func() bool { return fx.h.state(fx.tree.grand).Process })
}

// TestStopTreeSettlementWaiterCleanup: after a cascade, no settlement
// waiter or broadcast channel is left registered on the runner.
func TestStopTreeSettlementWaiterCleanup(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v", res.Failed)
	}
	fx.h.runner.mu.Lock()
	waiters := fx.h.runner.spawnWaiters
	channel := fx.h.runner.spawnChangeC
	fx.h.runner.mu.Unlock()
	if waiters != 0 || channel != nil {
		t.Fatalf("settlement leftovers: waiters=%d channel=%v, want 0/nil", waiters, channel != nil)
	}
}
