package wsagent

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fakeTreeExec is a treeExecJobs + ExecJobs fake for StopTree tests: it
// counts agent- and user-origin jobs separately, refcounts agent fences
// per operation release, and can gate one owner's StopAgentOwner call on
// a channel barrier so a test can act deterministically mid-cascade.
type fakeTreeExec struct {
	mu           sync.Mutex
	agent        map[string]int
	user         map[string]int
	agentFences  map[string]int
	allFences    map[string]int
	calls        []string
	stopAgentErr map[string]error
	stopAllErr   map[string]error

	onFenceAgent func(ids []string)

	fenceEntered     chan struct{}
	fenceEnteredOnce sync.Once

	gateOwner   string
	gateEntered chan struct{}
	gateRelease chan struct{}
	gateUsed    atomic.Bool
	gateOnce    sync.Once
}

func newFakeTreeExec() *fakeTreeExec {
	return &fakeTreeExec{
		agent:        map[string]int{},
		user:         map[string]int{},
		agentFences:  map[string]int{},
		allFences:    map[string]int{},
		stopAgentErr: map[string]error{},
		stopAllErr:   map[string]error{},
		fenceEntered: make(chan struct{}),
	}
}

func treeStopCounts(m map[string]int) map[string]int {
	out := maps.Clone(m)
	for k, v := range out {
		if v == 0 {
			delete(out, k)
		}
	}
	return out
}

func (f *fakeTreeExec) RunningOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := maps.Clone(f.agent)
	for id, n := range f.user {
		out[id] += n
	}
	return treeStopCounts(out)
}

func (f *fakeTreeExec) RunningAgentOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return treeStopCounts(f.agent)
}

func (f *fakeTreeExec) RunningUserOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return treeStopCounts(f.user)
}

func (f *fakeTreeExec) StopOwner(owner string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stopall "+owner)
	if err := f.stopAllErr[owner]; err != nil {
		return err
	}
	delete(f.agent, owner)
	delete(f.user, owner)
	return nil
}

func (f *fakeTreeExec) FenceOwner(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "fenceall "+owner)
	f.allFences[owner]++
}

func (f *fakeTreeExec) UnfenceOwner(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "unfenceall "+owner)
	if f.allFences[owner] <= 1 {
		delete(f.allFences, owner)
	} else {
		f.allFences[owner]--
	}
}

func (f *fakeTreeExec) FenceAgentOwners(ids []string) (map[string]int, func()) {
	f.fenceEnteredOnce.Do(func() { close(f.fenceEntered) })
	f.mu.Lock()
	hook := f.onFenceAgent
	f.mu.Unlock()
	if hook != nil {
		hook(ids)
	}
	f.mu.Lock()
	live := map[string]int{}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		f.agentFences[id]++
		if n := f.agent[id]; n > 0 {
			live[id] = n
		}
	}
	f.mu.Unlock()
	var once sync.Once
	release := func() {
		once.Do(func() {
			f.mu.Lock()
			defer f.mu.Unlock()
			for id := range seen {
				if f.agentFences[id] <= 1 {
					delete(f.agentFences, id)
				} else {
					f.agentFences[id]--
				}
			}
		})
	}
	return live, release
}

func (f *fakeTreeExec) StopAgentOwner(owner string) error {
	f.mu.Lock()
	f.calls = append(f.calls, "stopagent "+owner)
	gateOwner, gateEntered, gateRelease := f.gateOwner, f.gateEntered, f.gateRelease
	f.mu.Unlock()
	if gateOwner == owner && gateEntered != nil && f.gateUsed.CompareAndSwap(false, true) {
		f.gateOnce.Do(func() { close(gateEntered) })
		<-gateRelease
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.stopAgentErr[owner]; err != nil {
		return err
	}
	delete(f.agent, owner)
	return nil
}

func (f *fakeTreeExec) setAgent(owner string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n == 0 {
		delete(f.agent, owner)
	} else {
		f.agent[owner] = n
	}
}

func (f *fakeTreeExec) setUser(owner string, n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if n == 0 {
		delete(f.user, owner)
	} else {
		f.user[owner] = n
	}
}

// gateStopAgentOwner makes the first StopAgentOwner(owner) call block
// until releaseGate. entered closes when that call is parked there.
func (f *fakeTreeExec) gateStopAgentOwner(t *testing.T, owner string) (entered <-chan struct{}, release func()) {
	t.Helper()
	enteredCh := make(chan struct{})
	releaseCh := make(chan struct{})
	f.mu.Lock()
	f.gateOwner, f.gateEntered, f.gateRelease = owner, enteredCh, releaseCh
	f.mu.Unlock()
	var once sync.Once
	release = func() { once.Do(func() { close(releaseCh) }) }
	t.Cleanup(release)
	return enteredCh, release
}

func (f *fakeTreeExec) snapshot() (agent, user, agentFences, allFences map[string]int, calls []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return treeStopCounts(f.agent), treeStopCounts(f.user), maps.Clone(f.agentFences), maps.Clone(f.allFences), slices.Clone(f.calls)
}

func (f *fakeTreeExec) assertNoFences(t *testing.T) {
	t.Helper()
	_, _, agentFences, _, _ := f.snapshot()
	if len(agentFences) != 0 {
		t.Fatalf("agent fences left behind: %v", agentFences)
	}
}

type treeStopTree struct {
	lead, child, grand string
	peer               string
}

type treeStopFixture struct {
	h          *leadHarness
	exec       *fakeTreeExec
	tree       treeStopTree
	leadHolder string
}

// treeStopFixtureOption configures the harness before its runner
// starts: options that touch Options must apply here, because each
// conversation loop reads them once at loop start.
type treeStopFixtureOption func(*leadHarness)

// withoutAmbientHeartbeat pins the loop heartbeat to an hour. A test
// that parks a conversation behind a hand-set pendingSettlement needs
// it: the default 50ms heartbeat retries that settlement, an empty
// settlementRetry completes, and the buffered inbox signal then kicks
// a turn that consumes the held input before the test's barrier.
func withoutAmbientHeartbeat(h *leadHarness) { h.opts.heartbeat = time.Hour }

// newTreeStopFixture builds a settled lead with a live ParentLead child
// and a live ParentConversation grandchild, all with processes under
// fake holders, plus the fake originating exec counts bound.
func newTreeStopFixture(t *testing.T, opts ...treeStopFixtureOption) *treeStopFixture {
	t.Helper()
	h, _ := configureHeldWorkerHarness(t)
	fake := newFakeTreeExec()
	h.execJobs = fake
	for _, opt := range opts {
		opt(h)
	}
	h.start()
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
	peerID, _ := h.settledLead()
	return &treeStopFixture{h: h, exec: fake, tree: treeStopTree{lead: leadID, child: childID, grand: grandID, peer: peerID}, leadHolder: leadHolder}
}

// newLoneTreeStopFixture builds a settled lead with NO descendants,
// plus an independent settled peer lead. Safe-only success cases use
// it instead of sleeping a whole subtree: a descendant stopped
// process-by-process can still deliver its completion report to the
// lead after settleRoot's poll observes an idle lead (the report is
// in flight outside the queues the poll inspects), which starts a
// fresh turn and turns the expected stop into a 409. With no
// descendants nothing can report to the lone lead after
// settledLead's idle wait, so its self-safe idle state is stable.
func newLoneTreeStopFixture(t *testing.T) *treeStopFixture {
	t.Helper()
	h, _ := configureHeldWorkerHarness(t)
	fake := newFakeTreeExec()
	h.execJobs = fake
	h.start()
	leadID, leadHolder := h.settledLead()
	peerID, _ := h.settledLead()
	return &treeStopFixture{h: h, exec: fake, tree: treeStopTree{lead: leadID, peer: peerID}, leadHolder: leadHolder}
}

func (fx *treeStopFixture) stopTreeAsync(id string, safeOnly bool) (chan StopTreeResult, chan error) {
	resCh := make(chan StopTreeResult, 1)
	errCh := make(chan error, 1)
	go func() {
		_, res, err := fx.h.runner.StopTree(id, safeOnly)
		resCh <- res
		errCh <- err
	}()
	return resCh, errCh
}

func (fx *treeStopFixture) awaitStopTree(id string, safeOnly bool) (StopTreeResult, error) {
	return func() (StopTreeResult, error) {
		_, res, err := fx.h.runner.StopTree(id, safeOnly)
		return res, err
	}()
}

func (fx *treeStopFixture) assertProcesses(t *testing.T, wantProcess map[string]bool) {
	t.Helper()
	for id, want := range wantProcess {
		if got := fx.h.state(id).Process; got != want {
			t.Errorf("session %s Process = %v, want %v", id, got, want)
		}
	}
}

func (fx *treeStopFixture) assertRunnerFencesReleased(t *testing.T) {
	t.Helper()
	fx.h.runner.mu.Lock()
	treeFences := maps.Clone(fx.h.runner.treeFences)
	barriers := maps.Clone(fx.h.runner.treeBarriers)
	fx.h.runner.mu.Unlock()
	if len(treeFences) != 0 {
		t.Fatalf("tree spawn fences left behind: %v", treeFences)
	}
	if len(barriers) != 0 {
		t.Fatalf("tree wake barriers left behind: %v", barriers)
	}
	fx.exec.assertNoFences(t)
}

// settleRoot ends every report turn sleeping descendants delivered to
// the lead, returning it to self-safe idle. A turn generation gets
// exactly one end batch; the poll only passes when the loop has no
// turn, held, queued, or signalled work left that could start one.
// A report still in flight outside those queues can nevertheless
// start a turn after the poll passes, so a caller expecting a
// safe-only stop to SUCCEED must not rely on this poll alone: use
// newLoneTreeStopFixture (no descendants, no reports) there.
func (fx *treeStopFixture) settleRoot(t *testing.T) {
	t.Helper()
	wsKey := fx.h.record(fx.tree.lead).WSKey
	sentFor := ^uint64(0)
	eventually(t, "lead self-safe with no pending report work", func() bool {
		c := fx.h.runner.resident(fx.tree.lead)
		if c == nil {
			return false
		}
		var turn bool
		var mark uint64
		var work int
		if !c.do(func() {
			c.mu.Lock()
			turn = c.turn
			mark = c.turnMark
			work = c.held + len(c.rec.Queued) + len(c.rec.Mail) + len(c.mailC) + len(c.inboxC)
			c.mu.Unlock()
		}) {
			return false
		}
		if turn {
			if mark != sentFor {
				sentFor = mark
				fx.h.holders.out(fx.leadHolder, replyLine("treestop-settle", "ok"), resultLine(), stateLine(HarnessIdle))
			}
			return false
		}
		if work > 0 || len(fx.h.mail.waiting(wsKey)) > 0 {
			return false
		}
		return fx.h.state(fx.tree.lead).SafeStop
	})
}

func (fx *treeStopFixture) sleepProcess(t *testing.T, id string) {
	t.Helper()
	if _, err := fx.h.runner.stop(id, false); err != nil {
		t.Fatalf("single stop %s: %v", id, err)
	}
	eventually(t, "process to end", func() bool { return !fx.h.state(id).Process })
}

// TestStopTreeCascadeDeepestFirstMixedEdges is the core cascade: a
// ParentLead child and its ParentConversation grandchild (plus a second
// child branch) stop leaf-to-root, endpoints are reversed BFS order,
// conversations stay open, and every temporary fence is released.
func TestStopTreeCascadeDeepestFirstMixedEdges(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	// A second child branch pins sibling order: BFS levels sorted, full
	// reversal for retirement.
	st, err := fx.h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               fx.h.root,
		Prompt:             "tree-child-b",
		Label:              "tree-child-b",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: fx.tree.lead},
	})
	if err != nil {
		t.Fatal(err)
	}
	fx.h.holder(st.ID)
	childB := st.ID

	if st := fx.h.state(fx.tree.lead); !st.HasLiveTree {
		t.Fatalf("live tree not projected before stop: %+v", st)
	}
	gotState, res, err := fx.h.runner.StopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	// Retirement order is the exact reverse of the deterministic BFS
	// collection (siblings sorted by conversation id).
	var wantStopped []string
	for _, n := range fx.h.runner.treeNodes(fx.tree.lead) {
		wantStopped = append([]string{n.id}, wantStopped...)
	}
	if !slices.Equal(res.Stopped, wantStopped) {
		t.Fatalf("Stopped = %v, want deepest-first %v", res.Stopped, wantStopped)
	}
	if len(res.Failed) != 0 || len(res.Skipped) != 0 {
		t.Fatalf("Stopped-only cascade expected, got skipped=%v failed=%+v", res.Skipped, res.Failed)
	}
	_, _, _, _, calls := fx.exec.snapshot()
	var agentStops []string
	for _, c := range calls {
		if strings.HasPrefix(c, "stopagent ") {
			agentStops = append(agentStops, strings.TrimPrefix(c, "stopagent "))
		}
		if strings.HasPrefix(c, "stopall ") {
			t.Fatalf("tree stop used all-origin StopOwner: %v", calls)
		}
	}
	if !slices.Equal(agentStops, wantStopped) {
		t.Fatalf("exec settlement order = %v, want %v (calls %v)", agentStops, wantStopped, calls)
	}
	fx.assertProcesses(t, map[string]bool{
		fx.tree.lead: false, fx.tree.child: false, fx.tree.grand: false, childB: false, fx.tree.peer: true,
	})
	if gotState.HasLiveTree {
		t.Fatalf("returned state still projects a live tree: %+v", gotState)
	}
	for _, id := range wantStopped {
		if rec := fx.h.record(id); rec.ClosedAt != "" {
			t.Fatalf("session %s was closed by StopTree: %+v", id, rec.ClosedAt)
		}
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeChildOnlyStopsOnlyThatSubtree: holding stop on a child row
// stops its subtree and leaves the root lead and an independent peer
// running.
func TestStopTreeChildOnlyStopsOnlyThatSubtree(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	res, err := fx.awaitStopTree(fx.tree.child, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{fx.tree.grand, fx.tree.child}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("child-row Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertProcesses(t, map[string]bool{
		fx.tree.lead: true, fx.tree.child: false, fx.tree.grand: false, fx.tree.peer: true,
	})
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeSkippedAsleepAndExecOnlyStopped: an asleep descendant with
// no work is skipped; an asleep descendant owning a running agent job is
// reported stopped after its job settles.
func TestStopTreeSkippedAsleepAndExecOnlyStopped(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.sleepProcess(t, fx.tree.grand)
	fx.sleepProcess(t, fx.tree.child)
	fx.settleRoot(t)
	fx.exec.setAgent(fx.tree.child, 1)
	fx.h.runner.ExecJobsChanged()

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{fx.tree.child, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want %v (exec-only child then root)", res.Stopped, want)
	}
	if want := []string{fx.tree.grand}; !slices.Equal(res.Skipped, want) {
		t.Fatalf("Skipped = %v, want %v", res.Skipped, want)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v, want none", res.Failed)
	}
	agent, _, _, _, _ := fx.exec.snapshot()
	if len(agent) != 0 {
		t.Fatalf("agent jobs left running: %v", agent)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeUserOriginExecUntouched: agent-origin jobs settle while a
// user-origin job sharing the same owner keeps running, and the
// all-origin StopOwner close path is never used.
func TestStopTreeUserOriginExecUntouched(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	fx.exec.setAgent(fx.tree.child, 1)
	fx.exec.setUser(fx.tree.child, 1)
	fx.exec.setUser(fx.tree.lead, 2)
	fx.h.runner.ExecJobsChanged()

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("Failed = %+v, want none", res.Failed)
	}
	agent, user, _, _, calls := fx.exec.snapshot()
	if len(agent) != 0 {
		t.Fatalf("agent jobs left: %v", agent)
	}
	if user[fx.tree.child] != 1 || user[fx.tree.lead] != 2 {
		t.Fatalf("user-origin jobs disturbed: %v", user)
	}
	for _, c := range calls {
		if strings.HasPrefix(c, "stopall ") || strings.HasPrefix(c, "fenceall ") {
			t.Fatalf("tree stop touched the all-origin close fence/stop: %v", calls)
		}
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeExecFailurePartialReleasesAndResumes: one owner's agent
// stop failure lands in failed (stage exec), independent nodes still
// stop, fences release, and the failed session resumes on a fresh send.
func TestStopTreeExecFailurePartialReleasesAndResumes(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	boom := errors.New("exec stop wedged")
	fx.exec.setAgent(fx.tree.child, 1)
	fx.exec.stopAgentErr[fx.tree.child] = boom
	fx.h.runner.ExecJobsChanged()

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != fx.tree.child || res.Failed[0].Stage != "exec" || !strings.Contains(res.Failed[0].Error, boom.Error()) {
		t.Fatalf("Failed = %+v, want one exec failure for child", res.Failed)
	}
	// The child's process still retired; only the exec stage failed. It
	// must not be reported stopped.
	if slices.Contains(res.Stopped, fx.tree.child) {
		t.Fatalf("failed node reported stopped: %v", res.Stopped)
	}
	if want := []string{fx.tree.grand, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want independent nodes %v", res.Stopped, want)
	}
	fx.assertRunnerFencesReleased(t)

	// Resumability after partial failure: a fresh send starts a process.
	if _, err := fx.h.runner.Send(fx.tree.child, "resume after partial tree stop"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "failed node to resume", func() bool { return fx.h.state(fx.tree.child).Process })
}

// failingCloseProc fails its process Close: retirement evidence must
// refuse to call the node stopped.
type failingCloseProc struct {
	Process
	holderProcess
	err error
}

func (p failingCloseProc) Close() error { return p.err }

func TestStopTreeProcessCloseErrorReportedFailed(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	grand := fx.h.runner.conv(fx.tree.grand)
	boom := errors.New("process close wedged")
	if !grand.do(func() {
		grand.mu.Lock()
		defer grand.mu.Unlock()
		grand.proc = failingCloseProc{Process: grand.proc, holderProcess: grand.proc.(holderProcess), err: boom}
	}) {
		t.Fatal("grandchild loop ended before proc wrap")
	}

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != fx.tree.grand || res.Failed[0].Stage != "process" || !strings.Contains(res.Failed[0].Error, boom.Error()) {
		t.Fatalf("Failed = %+v, want one process failure for grandchild", res.Failed)
	}
	if slices.Contains(res.Stopped, fx.tree.grand) {
		t.Fatalf("close-failed node reported stopped: %v", res.Stopped)
	}
	if want := []string{fx.tree.child, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want independent nodes %v", res.Stopped, want)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeRetainedSummaryReportedFailed: a node whose retired-holder
// compaction summary is still pending cannot be claimed stopped; the
// summary error lands in failed and independent nodes continue.
func TestStopTreeRetainedSummaryReportedFailed(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	child := fx.h.runner.conv(fx.tree.child)
	child.do(func() {
		child.mu.Lock()
		defer child.mu.Unlock()
		child.proc = nil
		child.summaryPending = &pendingRotation{retired: true}
	})
	defer child.do(func() {
		child.mu.Lock()
		child.summaryPending = nil
		child.mu.Unlock()
	})

	res, err := fx.awaitStopTree(fx.tree.lead, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].ID != fx.tree.child || res.Failed[0].Stage != "process" || !strings.Contains(res.Failed[0].Error, errTreeRetainedSummary.Error()) {
		t.Fatalf("Failed = %+v, want retained-summary process failure for child", res.Failed)
	}
	if want := []string{fx.tree.grand, fx.tree.lead}; !slices.Equal(res.Stopped, want) {
		t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
	}
	fx.assertRunnerFencesReleased(t)
}

// TestStopTreeSafeOnlyConflictsAndSuccess pins the direct safe-only
// contract: self-unsafe, a live child, a pending descendant spawn, or a
// live subtree agent job each refuse with the legacy 409 and stop
// nothing; a clean idle root stops alone.
func TestStopTreeSafeOnlyConflictsAndSuccess(t *testing.T) {
	t.Parallel()
	t.Run("clean success", func(t *testing.T) {
		// A lone lead has no descendants whose completion reports
		// could wake it between settling and the safe-only check, so
		// the clean stop is deterministic (see newLoneTreeStopFixture).
		fx := newLoneTreeStopFixture(t)
		res, err := fx.awaitStopTree(fx.tree.lead, true)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{fx.tree.lead}; !slices.Equal(res.Stopped, want) {
			t.Fatalf("safe-only Stopped = %v, want %v", res.Stopped, want)
		}
		if fx.h.state(fx.tree.lead).Process || !fx.h.state(fx.tree.peer).Process {
			t.Fatalf("safe-only stop states: lead proc=%v peer proc=%v", fx.h.state(fx.tree.lead).Process, fx.h.state(fx.tree.peer).Process)
		}
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("live child conflicts", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		res, err := fx.awaitStopTree(fx.tree.lead, true)
		if !isConflict(err) {
			t.Fatalf("safe-only err = %v, want 409", err)
		}
		if len(res.Stopped) != 0 {
			t.Fatalf("conflict stopped something: %+v", res)
		}
		fx.assertProcesses(t, map[string]bool{fx.tree.lead: true, fx.tree.child: true, fx.tree.grand: true})
		fx.assertRunnerFencesReleased(t)
	})
	t.Run("pending descendant spawn conflicts", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		_, release, err := fx.h.runner.reserveSpawnWidth(ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child})
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		if _, err := fx.awaitStopTree(fx.tree.lead, true); !isConflict(err) {
			t.Fatalf("safe-only with pending spawn err = %v, want 409", err)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped the root process")
		}
	})
	t.Run("subtree agent exec conflicts", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		fx.exec.setAgent(fx.tree.child, 1)
		fx.h.runner.ExecJobsChanged()
		if _, err := fx.awaitStopTree(fx.tree.lead, true); !isConflict(err) {
			t.Fatalf("safe-only with subtree agent exec err = %v, want 409", err)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped the root process")
		}
		agent, _, _, _, _ := fx.exec.snapshot()
		if agent[fx.tree.child] != 1 {
			t.Fatalf("conflict disturbed the accepted job: %v", agent)
		}
	})
	t.Run("user exec alone does not conflict", func(t *testing.T) {
		// Lone-lead setup for the same reason as clean success: the
		// user-origin job sits on the root itself (subtree user-origin
		// exclusion is pinned by TestHasLiveTreeProjection), and no
		// descendant report can wake the root before the check.
		fx := newLoneTreeStopFixture(t)
		fx.exec.setUser(fx.tree.lead, 1)
		fx.h.runner.ExecJobsChanged()
		res, err := fx.awaitStopTree(fx.tree.lead, true)
		if err != nil {
			t.Fatal(err)
		}
		if want := []string{fx.tree.lead}; !slices.Equal(res.Stopped, want) {
			t.Fatalf("Stopped = %v, want %v", res.Stopped, want)
		}
		_, user, _, _, _ := fx.exec.snapshot()
		if user[fx.tree.lead] != 1 {
			t.Fatalf("safe-only stop disturbed the user-origin job: %v", user)
		}
	})
	t.Run("self busy conflicts", func(t *testing.T) {
		fx := newTreeStopFixture(t)
		fx.sleepProcess(t, fx.tree.grand)
		fx.sleepProcess(t, fx.tree.child)
		fx.settleRoot(t)
		root := fx.h.runner.conv(fx.tree.lead)
		root.do(func() {
			root.mu.Lock()
			root.turn = true
			root.mu.Unlock()
		})
		defer root.do(func() {
			root.mu.Lock()
			root.turn = false
			root.mu.Unlock()
		})
		if _, err := fx.awaitStopTree(fx.tree.lead, true); !isConflict(err) {
			t.Fatalf("safe-only self-busy err = %v, want 409", err)
		}
		if !fx.h.state(fx.tree.lead).Process {
			t.Fatal("conflict stopped the root process")
		}
	})
}

// TestStopTreeUnknownRoot: cascade refuses an unknown root; safe-only
// answers the legacy conflict.
func TestStopTreeUnknownRoot(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	if _, _, err := r.StopTree("nope", false); !errors.Is(err, errUnknown) {
		t.Fatalf("cascade unknown err = %v, want errUnknown", err)
	}
	if _, _, err := r.StopTree("nope", true); !isConflict(err) {
		t.Fatalf("safe-only unknown err = %v, want 409", err)
	}
}

// TestHasLiveTreeProjection pins State/SessionMeta separation: SafeStop
// stays self-only while HasLiveTree follows live descendants, pending
// spawns, and agent exec — never a hired/layout peer.
func TestHasLiveTreeProjection(t *testing.T) {
	t.Parallel()
	fx := newTreeStopFixture(t)
	st := fx.h.state(fx.tree.lead)
	if !st.SafeStop || !st.HasLiveTree {
		t.Fatalf("settled lead with live child: SafeStop=%v HasLiveTree=%v, want true/true", st.SafeStop, st.HasLiveTree)
	}
	if meta, ok := fx.h.runner.SessionMeta(fx.tree.lead); !ok || !meta.SafeStop || !meta.HasLiveTree {
		t.Fatalf("meta = %+v ok=%v, want SafeStop and HasLiveTree", meta, ok)
	}
	if fx.h.state(fx.tree.peer).HasLiveTree {
		t.Fatal("peer lead projects the other tree")
	}

	fx.sleepProcess(t, fx.tree.grand)
	fx.sleepProcess(t, fx.tree.child)
	fx.settleRoot(t)
	if fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("asleep subtree still projects HasLiveTree")
	}

	_, release, err := fx.h.runner.reserveSpawnWidth(ParentRef{Kind: ParentConversation, ReplyID: fx.tree.child})
	if err != nil {
		t.Fatal(err)
	}
	if !fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("pending descendant spawn not projected")
	}
	release()
	if fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("released reservation still projects HasLiveTree")
	}

	fx.exec.setUser(fx.tree.child, 1)
	fx.h.runner.ExecJobsChanged()
	if fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("user-origin job projects HasLiveTree")
	}
	fx.exec.setAgent(fx.tree.child, 1)
	fx.h.runner.ExecJobsChanged()
	if !fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("subtree agent job not projected")
	}
	fx.exec.setAgent(fx.tree.child, 0)
	fx.exec.setAgent(fx.tree.lead, 1)
	fx.h.runner.ExecJobsChanged()
	if !fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("root's own agent job not projected")
	}
	fx.exec.setAgent(fx.tree.lead, 0)
	fx.exec.setUser(fx.tree.lead, 0)
	fx.exec.setUser(fx.tree.child, 0)
	fx.h.runner.ExecJobsChanged()
	if fx.h.state(fx.tree.lead).HasLiveTree {
		t.Fatal("cleared jobs still project HasLiveTree")
	}
}

// TestTreeSubtreeMixedHarnessProjectionExclusion is the bare-runner
// lineage projection: ParentLead and ParentConversation edges traverse
// regardless of backend, BFS order is deterministic with cycles cut,
// and a parentless peer (hired/layout-only) never joins the tree.
func TestTreeSubtreeMixedHarnessProjectionExclusion(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	mk := func(id, backend string, parent *ParentRef) *conv {
		c := &conv{r: r, rec: Record{ReplyID: id, Backend: backend, Parent: parent}}
		r.convs[id] = c
		return c
	}
	lead := mk("root", BackendClaude, nil)
	_ = lead
	mk("pi-child", "pi", &ParentRef{Kind: ParentLead, ReplyID: "root"})
	mk("agy-child", "agy", &ParentRef{Kind: ParentLead, ReplyID: "root"})
	mk("codex-grand", "codex", &ParentRef{Kind: ParentConversation, ReplyID: "pi-child"})
	mk("claude-grand", BackendClaude, &ParentRef{Kind: ParentConversation, ReplyID: "agy-child"})
	peer := mk("hired-peer", "pi", nil)
	peer.procMirror.Store(true)
	for id, c := range r.convs {
		r.mu.Lock()
		r.indexChildLocked(c.rec)
		_ = id
		r.mu.Unlock()
	}

	nodes := r.treeNodes("root")
	var ids []string
	for _, n := range nodes {
		ids = append(ids, n.id)
	}
	want := []string{"root", "agy-child", "pi-child", "claude-grand", "codex-grand"}
	if !slices.Equal(ids, want) {
		t.Fatalf("treeNodes = %v, want BFS %v", ids, want)
	}
	if r.hasLiveTree("root") {
		t.Fatal("hired peer's live process projected into root's tree")
	}
	// A live mixed-harness descendant counts regardless of backend.
	r.convs["codex-grand"].procMirror.Store(true)
	if !r.hasLiveTree("root") {
		t.Fatal("live codex grandchild not projected")
	}
	r.convs["codex-grand"].procMirror.Store(false)
	// Pending spawn under a descendant counts.
	r.pendingSpawns = map[ParentRef]int{{Kind: ParentConversation, ReplyID: "agy-child"}: 1}
	if !r.hasLiveTree("root") {
		t.Fatal("pending spawn under descendant not projected")
	}
	delete(r.pendingSpawns, ParentRef{Kind: ParentConversation, ReplyID: "agy-child"})
	// Agent exec on a descendant counts; mirror only, no disk.
	agent := map[string]int{"claude-grand": 1}
	r.exec.liveAgent.Store(&agent)
	if !r.hasLiveTree("root") {
		t.Fatal("descendant agent exec not projected")
	}
	// Cycle edges stay cut.
	r.mu.Lock()
	r.indexChildLocked(Record{ReplyID: "root", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "codex-grand"}})
	r.mu.Unlock()
	nodes = r.treeNodes("root")
	ids = ids[:0]
	for _, n := range nodes {
		ids = append(ids, n.id)
	}
	if !slices.Equal(ids, want) {
		t.Fatalf("cycled treeNodes = %v, want %v", ids, want)
	}
}
