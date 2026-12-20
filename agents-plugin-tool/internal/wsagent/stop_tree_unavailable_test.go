package wsagent

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// degradedTreeStopFixture is a treeStopFixture on a daemon whose
// hosted exec jobs did not open: ExpectExecJobs followed by
// BindExecJobs(nil), production's degraded binding. Its treeStopFixture
// exec fake stays nil; the promoted sleep/settle helpers need only h.
type degradedTreeStopFixture struct {
	treeStopFixture
}

func newDegradedTreeStopFixture(t *testing.T) *degradedTreeStopFixture {
	t.Helper()
	h, _ := configureHeldWorkerHarness(t)
	h.start()
	h.runner.ExpectExecJobs()
	h.runner.BindExecJobs(nil)
	leadID, leadHolder := h.settledLead()
	spawn := func(parent *ParentRef, label string) string {
		t.Helper()
		st, err := h.runner.Spawn(SpawnSpec{
			Profile:            AgentWorkerProfile(BackendClaude),
			PermissionLevel:    PermissionWorkdirWrite,
			delegatedAuthority: true,
			Root:               h.root,
			Prompt:             label,
			Label:              label,
			Tier:               "small",
			Parent:             parent,
		})
		if err != nil {
			t.Fatalf("Spawn(%s): %v", label, err)
		}
		h.holder(st.ID)
		return st.ID
	}
	childID := spawn(&ParentRef{Kind: ParentLead, ReplyID: leadID}, "tree-child")
	grandID := spawn(&ParentRef{Kind: ParentConversation, ReplyID: childID}, "tree-grand")
	wait(t, "the first holder scan", h.runner.rejoined)
	return &degradedTreeStopFixture{treeStopFixture: treeStopFixture{
		h:          h,
		tree:       treeStopTree{lead: leadID, child: childID, grand: grandID},
		leadHolder: leadHolder,
	}}
}

// addExecHolder registers a predecessor's exec holder for owner, as a
// daemon restart's first scan would find it.
func (fx *degradedTreeStopFixture) addExecHolder(owner string) string {
	fx.h.t.Helper()
	id := fx.h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_left-running", "owner": owner})
	fx.h.holders.Scan()
	return id
}

func (fx *degradedTreeStopFixture) assertExecHolderPreserved(t *testing.T, holderID string) {
	t.Helper()
	if slices.Contains(fx.h.holders.opList(), "stop "+holderID) {
		t.Fatalf("exec holder %s was stopped: ops %v", holderID, fx.h.holders.opList())
	}
	for _, info := range fx.h.holders.List().Holders {
		if info.ID == holderID {
			return
		}
	}
	t.Fatalf("exec holder %s no longer listed", holderID)
}

func (fx *degradedTreeStopFixture) assertDegradedFencesReleased(t *testing.T) {
	t.Helper()
	fx.h.runner.mu.Lock()
	treeFences := len(fx.h.runner.treeFences)
	barriers := len(fx.h.runner.treeBarriers)
	fx.h.runner.mu.Unlock()
	fx.h.runner.webResearch.mu.Lock()
	webFences := len(fx.h.runner.webResearch.treeFenced)
	fx.h.runner.webResearch.mu.Unlock()
	if treeFences != 0 || barriers != 0 || webFences != 0 {
		t.Fatalf("fences left behind: spawn=%d barriers=%d web=%d", treeFences, barriers, webFences)
	}
}

// A degraded bound-nil daemon with no holder of its own in the tree
// stops cleanly: unrelated and non-exec holders are preserved and
// never fail the cascade.
func TestStopTreeDegradedBoundNilWithoutOwnHoldersStopsCleanly(t *testing.T) {
	t.Parallel()
	fx := newDegradedTreeStopFixture(t)
	unrelated := fx.addExecHolder("someone-else")
	nonExec := fx.h.holders.add(map[string]string{"kind": "session", "owner": fx.tree.child})
	fx.h.holders.Scan()

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v, want none", res.Failed)
	}
	if want := []string{fx.tree.grand, fx.tree.child, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})
	fx.assertExecHolderPreserved(t, unrelated)
	fx.assertExecHolderPreserved(t, nonExec)
	fx.assertDegradedFencesReleased(t)
}

// A retained exec holder of a subtree owner cannot be classified by
// origin (its session records kind and owner only), so the hold
// reports it as a failed exec stage for that owner, preserves every
// holder, still retires processes, and stops independent nodes. The
// HTTP response must tell that truth under tree_stopped.
func TestStopTreeDegradedBoundNilRetainedHolderFailsExecOnly(t *testing.T) {
	t.Parallel()
	fx := newDegradedTreeStopFixture(t)
	matched := fx.addExecHolder(fx.tree.child)
	unrelated := fx.addExecHolder("someone-else")

	res := treeStopPost(t, &fx.treeStopFixture, fx.tree.lead, map[string]any{"tree": true})
	out := treeStopDecode(t, res)
	if out["tree_stopped"] != true {
		t.Fatalf("tree_stopped = %v, want true: %s", out["tree_stopped"], res.body)
	}
	failed := failedEntries(t, out)
	if len(failed) != 1 || failed[0]["id"] != fx.tree.child || failed[0]["stage"] != "exec" {
		t.Fatalf("failed = %+v, want one exec failure for child", failed)
	}
	if msg, _ := failed[0]["error"].(string); !strings.Contains(msg, "origin") {
		t.Fatalf("failed error = %q, want unclassifiable-origin wording", msg)
	}
	stopped := stringList(t, out, "stopped")
	if want := []string{fx.tree.grand, fx.tree.lead}; !slices.Equal(stopped, want) {
		t.Fatalf("stopped = %v, want independent nodes %v", stopped, want)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false})
	fx.assertExecHolderPreserved(t, matched)
	fx.assertExecHolderPreserved(t, unrelated)
	fx.assertDegradedFencesReleased(t)

	// Resumability after the partial failure: fences are gone, so a
	// fresh send starts the failed node's process again.
	if _, err := fx.h.runner.Send(fx.tree.child, "resume after degraded tree stop"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed node to resume", func() bool { return fx.h.state(fx.tree.child).Process })
}

// Safe-only tree stop on a degraded bound-nil daemon conflicts
// (non-mutating 409) when a retained exec holder belongs to the root,
// even though the empty exec mirror alone would pass the fast check.
func TestStopTreeDegradedBoundNilSafeOnlyConflictIsNonMutating(t *testing.T) {
	t.Parallel()
	fx := newDegradedTreeStopFixture(t)
	fx.sleepProcess(t, fx.tree.grand)
	fx.sleepProcess(t, fx.tree.child)
	fx.settleRoot(t)
	matched := fx.addExecHolder(fx.tree.lead)

	res, err := fx.awaitStopTree(fx.tree.lead, true)
	if !isConflict(err) {
		t.Fatalf("safe-only err = %v, want 409", err)
	}
	if len(res.Stopped) != 0 {
		t.Fatalf("conflict stopped something: %+v", res)
	}
	httpRes := treeStopPost(t, &fx.treeStopFixture, fx.tree.lead, map[string]any{"safe_only": true, "tree": true})
	if httpRes.status != http.StatusConflict || !strings.Contains(httpRes.body, "session no longer safe to stop") {
		t.Fatalf("safe+tree HTTP conflict = %d %s", httpRes.status, httpRes.body)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: false, fx.tree.grand: false})
	fx.assertExecHolderPreserved(t, matched)
	fx.assertDegradedFencesReleased(t)
}

// An incomplete holder scan on a degraded bound-nil daemon fails the
// whole tree stop closed with one explicit refusal before any node
// retires; the operation's fences release on that error path, and a
// retry over a complete scan reports the retained holder per owner.
func TestStopTreeDegradedBoundNilIncompleteScanRefusesClosed(t *testing.T) {
	t.Parallel()
	fx := newDegradedTreeStopFixture(t)
	matched := fx.addExecHolder(fx.tree.child)
	fx.h.holders.set(func() { fx.h.holders.incomplete = true })

	_, res, err := fx.h.runner.StopTree(fx.tree.lead, false)
	if !errors.Is(err, errExecUnscanned) {
		t.Fatalf("incomplete-scan stop err = %v, want errExecUnscanned", err)
	}
	if len(res.Failed) != 0 || len(res.Stopped) != 0 {
		t.Fatalf("incomplete-scan stop reported %+v, want empty", res)
	}
	fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
	fx.assertExecHolderPreserved(t, matched)
	fx.assertDegradedFencesReleased(t)

	fx.h.holders.set(func() { fx.h.holders.incomplete = false })
	res, err = fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != fx.tree.child || res.Failed[0].Stage != "exec" {
		t.Fatalf("retry Failed = %+v, want one exec failure for child", res.Failed)
	}
	if want := []string{fx.tree.grand, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("retry Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertExecHolderPreserved(t, matched)
	fx.assertDegradedFencesReleased(t)
}

// The degraded snapshot itself: one List per call, kind+owner matching
// only, incomplete scans refused; a runner expecting no hosted jobs
// and a healthy bound source never scan at all.
func TestStopTreeDegradedSnapshotGuards(t *testing.T) {
	t.Parallel()
	fx := newDegradedTreeStopFixture(t)
	fx.addExecHolder(fx.tree.child)
	fx.addExecHolder(fx.tree.child)
	fx.addExecHolder("someone-else")
	fx.h.holders.add(map[string]string{"kind": "session", "owner": fx.tree.child})
	fx.h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_no-owner"})
	fx.h.holders.Scan()

	var lists atomic.Int64
	fx.h.holders.set(func() { fx.h.holders.listHook = func() { lists.Add(1) } })
	ids := []string{fx.tree.lead, fx.tree.child, fx.tree.grand}
	unknown, err := fx.h.runner.degradedTreeExecUnknown(ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(unknown) != 1 || unknown[fx.tree.child] != 2 {
		t.Fatalf("unknown = %v, want child's two exec holders only", unknown)
	}
	if got := lists.Load(); got != 1 {
		t.Fatalf("holder listings during one snapshot = %d, want 1", got)
	}

	fx.h.holders.set(func() { fx.h.holders.incomplete = true })
	lists.Store(0)
	if _, err := fx.h.runner.degradedTreeExecUnknown(ids); !errors.Is(err, errExecUnscanned) {
		t.Fatalf("incomplete snapshot err = %v, want errExecUnscanned", err)
	}
	if got := lists.Load(); got != 1 {
		t.Fatalf("holder listings during incomplete snapshot = %d, want 1", got)
	}
	fx.h.holders.set(func() {
		fx.h.holders.incomplete = false
		fx.h.holders.listHook = nil
	})

	// Minimal unstarted runners isolate the source-shape distinction:
	// neither a never-deferred runner nor a healthy bound one scans.
	h := newLeadHarness(t)
	h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_left-running", "owner": "child"})
	h.holders.Scan()
	var plainLists atomic.Int64
	h.holders.set(func() { h.holders.listHook = func() { plainLists.Add(1) } })

	r := NewRunner(h.opts)
	unknown, err = r.degradedTreeExecUnknown([]string{"child"})
	if err != nil || len(unknown) != 0 {
		t.Fatalf("runner expecting no jobs: unknown=%v err=%v", unknown, err)
	}
	r.ExpectExecJobs()
	r.exec.bound.Store(true)
	src := ExecJobs(newFakeExecJobs())
	r.exec.src.Store(&src)
	unknown, err = r.degradedTreeExecUnknown([]string{"child"})
	if err != nil || len(unknown) != 0 {
		t.Fatalf("healthy bound runner: unknown=%v err=%v", unknown, err)
	}
	if got := plainLists.Load(); got != 0 {
		t.Fatalf("non-degraded runners listed holders %d times, want 0", got)
	}

	// Degraded but holderless: no manager exists to name a holder.
	opts := h.opts
	opts.Holders = nil
	r2 := NewRunner(opts)
	r2.ExpectExecJobs()
	r2.exec.bound.Store(true)
	unknown, err = r2.degradedTreeExecUnknown([]string{"child"})
	if err != nil || len(unknown) != 0 {
		t.Fatalf("degraded holderless runner: unknown=%v err=%v", unknown, err)
	}
}
