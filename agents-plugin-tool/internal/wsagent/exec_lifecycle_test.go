package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsholdertest"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmailbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// fakeExecJobs is the hosted exec jobs as the runner reads them: running
// counts by owner, and the fences and stops it was asked for, in order.
type fakeExecJobs struct {
	mu     sync.Mutex
	counts map[string]int
	calls  []string
	fenced map[string]bool
	// stopErr, by owner, fails that owner's stops: its jobs keep running.
	stopErr map[string]error
	// onOwners, when set, runs at the start of RunningOwners, outside the
	// lock (a test holds the read there).
	onOwners func()
}

func newFakeExecJobs() *fakeExecJobs {
	return &fakeExecJobs{counts: map[string]int{}, fenced: map[string]bool{}}
}

func (f *fakeExecJobs) RunningOwners() map[string]int {
	f.mu.Lock()
	hold := f.onOwners
	f.mu.Unlock()
	if hold != nil {
		hold()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	out := maps.Clone(f.counts)
	for k, v := range out {
		if v == 0 {
			delete(out, k)
		}
	}
	return out
}

func (f *fakeExecJobs) StopOwner(owner string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "stop "+owner)
	if err := f.stopErr[owner]; err != nil {
		return err
	}
	f.counts[owner] = 0
	return nil
}

func (f *fakeExecJobs) FenceOwner(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "fence "+owner)
	f.fenced[owner] = true
}

func (f *fakeExecJobs) UnfenceOwner(owner string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "unfence "+owner)
	delete(f.fenced, owner)
}

func (f *fakeExecJobs) set(owner string, n int) {
	f.mu.Lock()
	f.counts[owner] = n
	f.mu.Unlock()
}

func (f *fakeExecJobs) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

// The one sleep predicate: a running turn, a live job (a harness
// background task or an owned exec job), a held turn, or an awake child
// keeps a session awake; a sleeping child, or a finished child whose
// process merely waits for its own idle stop, does not. idleNow and
// awakeLocked agree on it.
func TestExecSleepPredicateCountsLiveExecJobs(t *testing.T) {
	t.Parallel()
	jobs := newFakeExecJobs()
	r := &Runner{convs: map[string]*conv{}}
	r.BindExecJobs(jobs)
	parent := &conv{r: r, rec: Record{ReplyID: "parent", Lead: true}}
	child := &conv{r: r, rec: Record{ReplyID: "child", Parent: &ParentRef{Kind: ParentLead, ReplyID: "parent"}}}
	r.convs["parent"], r.convs["child"] = parent, child
	if !parent.idleNow() {
		t.Fatal("nothing keeps the parent awake")
	}

	jobs.set("parent", 1)
	r.ExecJobsChanged()
	if parent.idleNow() || !parent.ownsLiveExec() {
		t.Fatal("the parent's own live exec job must keep it awake")
	}
	jobs.set("parent", 0)
	jobs.set("child", 2)
	r.ExecJobsChanged()
	child.mu.Lock()
	awake, keeps := child.awakeLocked(), child.keepsAwakeLocked()
	child.mu.Unlock()
	if !awake || !keeps || parent.idleNow() {
		t.Fatalf("a child's live exec job: awake=%v keeps=%v parent idle=%v", awake, keeps, parent.idleNow())
	}
	jobs.set("child", 0)
	r.ExecJobsChanged()
	// A finished child whose process has not idled out yet: awake for the
	// width cap, asleep for its parent.
	child.proc = &fakeProc{}
	child.mu.Lock()
	awake, keeps = child.awakeLocked(), child.keepsAwakeLocked()
	child.mu.Unlock()
	if !awake || keeps || !parent.idleNow() {
		t.Fatalf("finished child with a process: awake=%v keeps=%v parent idle=%v", awake, keeps, parent.idleNow())
	}
	child.proc = nil
	child.bgTasks = 1
	if parent.idleNow() {
		t.Fatal("a child's background task must keep the parent awake")
	}
}

// Until the daemon binds its hosted exec jobs, a runner that expects them
// counts every conversation as owning a live job: nothing a predecessor
// left running is missed by a held report or the idle timer.
func TestExecJobsDeferredUntilBound(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	if r.execLive("x") != 0 {
		t.Fatal("a runner that expects no jobs counts one")
	}
	r.ExpectExecJobs()
	if r.execLive("x") != 1 {
		t.Fatal("an unbound runner that expects jobs must count one")
	}
	r.ExecJobsChanged()
	if r.execLive("x") != 1 {
		t.Fatal("a change signal before binding must not release the hold")
	}
	r.BindExecJobs(nil)
	if r.execLive("x") != 0 {
		t.Fatal("a daemon without hosted jobs counts none once bound")
	}
}

// Binding reads the counts before they replace the unbound hold: while
// the read runs, every conversation still counts a live job.
func TestExecBindKeepsTheHoldWhileItReads(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	r.ExpectExecJobs()
	jobs := newFakeExecJobs()
	jobs.set("x", 1)
	entered, release := make(chan struct{}), make(chan struct{})
	jobs.onOwners = func() {
		close(entered)
		<-release
	}
	bound := make(chan struct{})
	go func() {
		r.BindExecJobs(jobs)
		close(bound)
	}()
	<-entered
	if n := r.execLive("y"); n != 1 {
		t.Fatalf("a conversation read %d live jobs while the bind read the counts", n)
	}
	close(release)
	<-bound
	if r.execLive("y") != 0 || r.execLive("x") != 1 {
		t.Fatalf("after the bind: y=%d x=%d", r.execLive("y"), r.execLive("x"))
	}
}

// A worker whose session owns a live exec job suppresses TurnDone auto-mail
// and preserves shell-only derived holding while the job runs; when the job
// ends, holding clears without fallback mail synthesis, while terminal errors
// still mail the parent even while holding.
func TestExecWorkerReportHeldWhileItsJobRuns(t *testing.T) {
	t.Parallel()
	h, got := newHeldWorkerHarness(t)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	worker, holder := spawnRecoveryWorker(t, h)
	jobs.set(worker.ID, 1)
	h.runner.ExecJobsChanged()
	h.holders.out(holder, recoveryWorkerReply("started the build; its completion comes as a message")...)
	h.idle(worker.ID)
	c := h.runner.conv(worker.ID)
	wstestutil.Wait(t, "Turn 1 settled while holding for live exec job", func() (bool, string) {
		rec := h.record(worker.ID)
		st := h.state(worker.ID)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
				st.Status == StatusIdle && st.Holding && st.HoldingShell && st.LiveExec,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	c.do(func() {})
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("TurnDone mail went out while the job ran: %+v", mails)
	}
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := h.runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "started the build; its completion comes as a message" {
		t.Fatalf("settled Wait while holding = %+v, err=%v", res, err)
	}

	jobs.set(worker.ID, 0)
	h.runner.ExecJobsChanged()
	wstestutil.Wait(t, "derived holding clears once the job ended", func() (bool, string) {
		st := h.state(worker.ID)
		return !st.Holding && !st.HoldingShell && !st.LiveExec, fmt.Sprintf("st=%+v", st)
	})
	c.do(func() {})
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("unexpected fallback mail synthesized when job ended: %+v", mails)
	}

	// Terminal failures still mail the parent even while a live exec job holds.
	jobs.set(worker.ID, 1)
	h.runner.ExecJobsChanged()
	if _, err := h.runner.Send(worker.ID, "fail while job runs"); err != nil {
		t.Fatal(err)
	}
	// Send enqueues input; wait for holder delivery before simulating its result.
	wstestutil.Wait(t, "holder received second user input", func() (bool, string) {
		inputs := h.userInputs(holder)
		return len(inputs) == 2 && strings.Contains(inputs[1], "fail while job runs"), fmt.Sprintf("inputs=%q", inputs)
	})
	h.holders.out(holder, stateLine(HarnessRunning), `{"type":"result","subtype":"error_during_execution","is_error":true,"result":"build failed"}`, stateLine(HarnessIdle))
	wstestutil.Wait(t, "terminal failure mail while holding for live exec", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	mail := got.lead()[0]
	wantBody := childMailBody(TurnResult{Status: TurnFailed, Error: "build failed"})
	if mail.recipient != leadParent.ReplyID || mail.env.From != "" || mail.env.ReplyTo != wsmailbox.ReplyIDPrefix+worker.ID || mail.env.Content != wantBody {
		t.Fatalf("terminal error child mail = %+v, want replyTo=%q content=%q", mail, wsmailbox.ReplyIDPrefix+worker.ID, wantBody)
	}
	// Mail publication precedes the loop finishing its terminal state update.
	c.do(func() {})
	if st := h.state(worker.ID); !st.Holding || !st.HoldingShell || !st.LiveExec {
		t.Fatalf("worker state after terminal error while exec runs = %+v", st)
	}
	if rec := h.record(worker.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnFailed {
		t.Fatalf("record after terminal error = %+v", rec)
	}
}

// A fresh child's clean TurnDone arrives while exec inventory is still
// deferred: binding publishes the real zero-job count before it settles
// terminally with the original reply mail and stamp.
func TestExecBindReleasesReportsHeldBeforeBinding(t *testing.T) {
	t.Parallel()
	h, got := configureHeldWorkerHarness(t)
	h.opts.heartbeat = time.Hour // Only the bind wake may settle the held report.
	h.start()
	h.runner.ExpectExecJobs()
	worker, holder := spawnRecoveryWorker(t, h)
	h.holders.out(holder, recoveryWorkerReply("done")...)
	h.idle(worker.ID)
	// A change signal while the jobs settle, before binding, must not
	// settle it against the sentinel either.
	h.runner.ExecJobsChanged()
	c := h.runner.conv(worker.ID)
	c.do(func() {})
	if st := h.state(worker.ID); st.Status != StatusIdle || !st.Holding || !st.HoldingShell {
		t.Fatalf("worker state before binding = %+v", st)
	}
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("TurnDone mail went out before the jobs were bound: %+v", mails)
	}
	if res, err := h.runner.Wait(context.Background(), worker.ID, 0); err != nil || res.Status != TurnRunning {
		t.Fatalf("pre-bind Wait = %+v, err=%v, want running", res, err)
	}
	rec := h.record(worker.ID)
	if !rec.TurnOpen || rec.Voided != 0 || rec.LastTurn != nil {
		t.Fatalf("pre-bind record was settled against the sentinel: %+v", rec)
	}
	mark := rec.TurnMark

	h.runner.BindExecJobs(newFakeExecJobs())
	wstestutil.Wait(t, "binding settles the held report terminally", func() (bool, string) {
		rec := h.record(worker.ID)
		st := h.state(worker.ID)
		mails := got.lead()
		return len(mails) == 1 && !rec.TurnOpen && rec.LastTurn != nil && rec.LastTurn.Mark == mark &&
				rec.LastTurn.Result.Status == TurnDone && rec.Voided == 0 && !st.Holding && !st.HoldingShell,
			fmt.Sprintf("mails=%+v rec=%+v st=%+v", mails, rec, st)
	})
	c.do(func() {})
	assertSettledOpenTurnChild(t, h, got, worker.ID, TurnDone, "done", "")
	requireChildStamp(t, h.record(worker.ID), mark, TurnDone)
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := h.runner.Wait(waitCtx, worker.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "done" {
		t.Fatalf("settled Wait after binding = %+v, err=%v", res, err)
	}
}

// An explicit close refuses new exec jobs of the whole tree first, then
// ends each conversation's jobs before it closes, deepest first.
func TestExecCloseFencesThenStopsDeepestFirst(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	parent, _ := spawnRecoveryWorker(t, h)
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "child", Tier: "small", Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(child.ID)
	jobs.set(parent.ID, 1)
	jobs.set(child.ID, 1)
	h.runner.ExecJobsChanged()
	if _, err := h.runner.CloseConversation(parent.ID); err != nil {
		t.Fatal(err)
	}
	want := []string{"fence " + child.ID, "fence " + parent.ID, "stop " + child.ID, "stop " + parent.ID}
	if got := jobs.log(); !slices.Equal(got, want) {
		t.Fatalf("calls = %v, want %v", got, want)
	}
	if h.state(child.ID).Status != StatusClosed || h.state(parent.ID).Status != StatusClosed {
		t.Fatal("both closed")
	}
}

// A job that does not stop keeps its conversation, and every conversation
// above it, open and unfenced; the close says why.
func TestExecCloseKeepsTheTreeOpenWhenAJobDoesNotStop(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	jobs := newFakeExecJobs()
	jobs.stopErr = map[string]error{}
	h.runner.BindExecJobs(jobs)
	parent, _ := spawnRecoveryWorker(t, h)
	child, err := h.runner.Spawn(SpawnSpec{Profile: AgentWorkerProfile(BackendClaude), PermissionLevel: PermissionWorkdirWrite, delegatedAuthority: true, Root: h.root, Prompt: "child", Tier: "small", Parent: &ParentRef{Kind: ParentConversation, ReplyID: parent.ID}})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(child.ID)
	jobs.set(child.ID, 1)
	jobs.stopErr[child.ID] = errors.New("holder did not go")
	h.runner.ExecJobsChanged()
	if _, err := h.runner.CloseConversation(parent.ID); err == nil || !strings.Contains(err.Error(), "did not stop") || !strings.Contains(err.Error(), "holder did not go") {
		t.Fatalf("close over a job that did not stop: %v", err)
	}
	if h.state(child.ID).Status == StatusClosed || h.state(parent.ID).Status == StatusClosed {
		t.Fatal("a conversation closed over a job that may still run")
	}
	jobs.mu.Lock()
	fenced := maps.Clone(jobs.fenced)
	jobs.mu.Unlock()
	if len(fenced) != 0 {
		t.Fatalf("still fenced: %v", fenced)
	}
}

// An explicit close that arrives before the daemon bound the exec jobs a
// predecessor left waits for the binding, then stops the jobs it learned
// of; one that sees no binding in time is refused and closes nothing.
func TestExecCloseWaitsForTheJobsToBind(t *testing.T) {
	h, _ := newHeldWorkerHarness(t)
	h.runner.ExpectExecJobs()
	worker, _ := spawnRecoveryWorker(t, h)
	old := execBindWait
	execBindWait = 50 * time.Millisecond
	t.Cleanup(func() { execBindWait = old })
	if _, err := h.runner.CloseConversation(worker.ID); err == nil || !strings.Contains(err.Error(), "has not restored its exec jobs") {
		t.Fatalf("a close before the jobs bound: %v", err)
	}
	if h.state(worker.ID).Status == StatusClosed {
		t.Fatal("closed over jobs the daemon did not know yet")
	}
	execBindWait = 5 * time.Second
	closed := make(chan error, 1)
	go func() {
		_, err := h.runner.CloseConversation(worker.ID)
		closed <- err
	}()
	select {
	case err := <-closed:
		t.Fatalf("the close went ahead before the jobs bound: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	jobs := newFakeExecJobs()
	jobs.set(worker.ID, 1)
	h.runner.BindExecJobs(jobs)
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the close did not go ahead once the jobs bound")
	}
	if got := jobs.log(); !slices.Contains(got, "stop "+worker.ID) {
		t.Fatalf("the restored job was not stopped: %v", got)
	}
}

// A daemon whose hosted exec jobs did not open (BindExecJobs(nil) after
// ExpectExecJobs) still ends the exec job holders a closing conversation
// owns, and refuses the close while one does not stop, instead of
// reporting the conversation closed over a job that may still run.
func TestExecCloseWithoutOpenJobsStopsTheConversationsHolders(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	h.runner.ExpectExecJobs()
	h.runner.BindExecJobs(nil)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	mine := h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_left-running", "owner": st.ID})
	theirs := h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_another", "owner": "someone-else"})
	h.holders.Scan()

	h.holders.mu.Lock()
	h.holders.stopErr = errors.New("holder busy")
	h.holders.mu.Unlock()
	if _, err := h.runner.CloseConversation(st.ID); err == nil || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("a close over an exec holder that did not stop: %v", err)
	}
	if h.state(st.ID).Status == StatusClosed {
		t.Fatal("closed over an exec job that may still run")
	}

	h.holders.mu.Lock()
	h.holders.stopErr = nil
	h.holders.mu.Unlock()
	if _, err := h.runner.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	h.holders.mu.Lock()
	ops := slices.Clone(h.holders.ops)
	h.holders.mu.Unlock()
	if !slices.Contains(ops, "stop "+mine) || slices.Contains(ops, "stop "+theirs) {
		t.Fatalf("holder ops = %q: want %s stopped and %s kept", ops, mine, theirs)
	}
}

// A daemon whose hosted exec jobs did not open holds a close until its
// first holder scan: before it the listing does not name the exec holders a
// predecessor left, and a close that saw none would report the conversation
// closed while its job runs on. One that sees no scan in time is refused.
func TestExecCloseWithoutOpenJobsWaitsForTheFirstHolderScan(t *testing.T) {
	h := newLeadHarness(t)
	h.start()
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	mine := h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_left-running", "owner": st.ID})
	h.runner.Close()
	h.holders.restart()
	entered, release := h.gateScan()
	defer release()
	h.runner = NewRunner(h.opts)
	h.runner.ExpectExecJobs()
	h.runner.Start(func(string, string) {})
	t.Cleanup(h.runner.Close)
	h.runner.BindExecJobs(nil)
	wait(t, "the first holder scan to start", entered)

	old := execBindWait
	execBindWait = 50 * time.Millisecond
	t.Cleanup(func() { execBindWait = old })
	if _, err := h.runner.CloseConversation(st.ID); err == nil || !strings.Contains(err.Error(), "has not found the exec job holders") {
		t.Fatalf("a close before the first holder scan: %v", err)
	}
	if h.state(st.ID).Status == StatusClosed {
		t.Fatal("closed before the exec holders it owns were found")
	}

	release()
	wait(t, "the first holder scan", h.runner.rejoined)
	if _, err := h.runner.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
	h.holders.mu.Lock()
	ops := slices.Clone(h.holders.ops)
	h.holders.mu.Unlock()
	if !slices.Contains(ops, "stop "+mine) {
		t.Fatalf("holder ops = %q: want %s stopped", ops, mine)
	}
}

// A daemon whose hosted exec jobs did not open refuses a close, retryably,
// while its last holder scan could not read every holder's registration: a
// holder of the closing conversation may run unlisted, so a listing with no
// match does not prove its jobs ended.
func TestExecCloseWithoutOpenJobsRefusesOverAnIncompleteHolderScan(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	h.runner.ExpectExecJobs()
	h.runner.BindExecJobs(nil)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	wait(t, "the first holder scan", h.runner.rejoined)
	h.holders.mu.Lock()
	h.holders.incomplete = true
	h.holders.mu.Unlock()
	if _, err := h.runner.CloseConversation(st.ID); err == nil || !strings.Contains(err.Error(), "has not found the exec job holders") {
		t.Fatalf("a close over an incomplete holder scan: %v", err)
	}
	if h.state(st.ID).Status == StatusClosed {
		t.Fatal("closed over a holder scan that may have missed its exec holder")
	}
	h.holders.mu.Lock()
	h.holders.incomplete = false
	h.holders.mu.Unlock()
	if _, err := h.runner.CloseConversation(st.ID); err != nil {
		t.Fatal(err)
	}
}

// An idle agy worker that owns a live exec job stays in derived holding when
// a child's report opens its successor turn: the suppressed Turn 1 auto-mail
// is not mailed at the successor's send, and once the job ends and Turn 2
// finishes, only Turn 2's ChildMail reaches the parent.
func TestAgyHeldWorkerKeepsItsReportForALiveExecJobAtAChildReport(t *testing.T) {
	t.Parallel()
	h, got := workerRecoveryHarness(t, BackendAgy)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	id, holder := spawnHeldRecoveryWorker(t, h, BackendAgy, "workdir-write")
	jobs.set(id, 1)
	h.runner.ExecJobsChanged()
	completeRecoveryWorker(t, h, BackendAgy, holder)
	c := h.runner.conv(id)
	wstestutil.Wait(t, "Turn 1 settled while holding for live exec job", func() (bool, string) {
		rec := h.record(id)
		st := h.state(id)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
				st.Status == StatusIdle && st.Holding && st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	c.do(func() {})
	if mails := got.list(); len(mails) != 0 {
		t.Fatalf("suppressed Turn 1 mailed while exec ran: %+v", mails)
	}
	c.do(func() {
		c.update(func(rec *Record) { rec.Reports = append(rec.Reports, "child result") })
		c.signalInbox()
	})
	wstestutil.Wait(t, "the child report's successor turn", func() (bool, string) {
		prompts := agyPromptIDs(h, holder)
		return len(prompts) == 2, fmt.Sprintf("prompts=%d", len(prompts))
	})
	c.do(func() {})
	if reps := got.list(); len(reps) != 0 {
		t.Fatalf("suppressed Turn 1 mailed at successor send while its exec job runs: %+v", reps)
	}

	jobs.set(id, 0)
	h.runner.ExecJobsChanged()
	prompt2 := agyPromptIDs(h, holder)[1]
	h.holders.out(holder,
		`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"agy-s1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"successor ack"}}}}`,
		jsonLine(map[string]any{"jsonrpc": "2.0", "id": prompt2, "result": map[string]any{"stopReason": "end_turn"}}))
	wstestutil.Wait(t, "successor Turn 2 child mail", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	rep := got.lead()[0]
	wantBody := childMailBody(TurnResult{Status: TurnDone, Message: "successor ack"})
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != wantBody {
		t.Fatalf("successor child mail = %+v, want replyTo=%q content=%q", rep, wsmailbox.ReplyIDPrefix+id, wantBody)
	}
	h.quiesce(id)
	if st := h.state(id); st.Holding || st.HoldingShell {
		t.Fatalf("worker remained holding after Turn 2 settled = %+v", st)
	}
	if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("worker record after Turn 2 = %+v", rec)
	}
}

// fakeAgentExecJobs extends fakeExecJobs with separate agent-origin counts so
// tests can verify user-origin jobs are excluded from bg exec badges.
type fakeAgentExecJobs struct {
	*fakeExecJobs
	agentCounts map[string]int
}

func (f *fakeAgentExecJobs) RunningAgentOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := maps.Clone(f.agentCounts)
	for k, v := range out {
		if v == 0 {
			delete(out, k)
		}
	}
	return out
}

func (f *fakeAgentExecJobs) setAgent(owner string, n int) {
	f.mu.Lock()
	f.counts[owner] = n
	f.agentCounts[owner] = n
	f.mu.Unlock()
}

func (f *fakeAgentExecJobs) setUserOnly(owner string, n int) {
	f.mu.Lock()
	f.counts[owner] = n
	delete(f.agentCounts, owner)
	f.mu.Unlock()
}

// TestExecSubtreeAndCycleSafety pins recursive 3-level subtree traversal
// (Lead -> Child -> Grandchild), depth/path calculation, and cycle safety.
func TestExecSubtreeAndCycleSafety(t *testing.T) {
	t.Parallel()
	r := &Runner{convs: map[string]*conv{}}
	lead := &conv{r: r, rec: Record{ReplyID: "leadA", Label: "lead-a", Lead: true}}
	child := &conv{r: r, rec: Record{ReplyID: "childA1", Label: "quota-p1-p2", Parent: &ParentRef{Kind: ParentLead, ReplyID: "leadA"}}}
	grand := &conv{r: r, rec: Record{ReplyID: "grandA2", Label: "verify-chromium", Parent: &ParentRef{Kind: ParentConversation, ReplyID: "childA1"}}}
	other := &conv{r: r, rec: Record{ReplyID: "leadB", Label: "lead-b", Lead: true}}
	r.convs["leadA"], r.convs["childA1"], r.convs["grandA2"], r.convs["leadB"] = lead, child, grand, other

	tree := r.Subtree("leadA")
	if len(tree) != 3 {
		t.Fatalf("subtree len = %d, want 3: %+v", len(tree), tree)
	}
	if tree[0].ID != "leadA" || tree[0].Depth != 0 || len(tree[0].Path) != 0 {
		t.Fatalf("node 0 = %+v", tree[0])
	}
	if tree[1].ID != "childA1" || tree[1].Depth != 1 || !slices.Equal(tree[1].Path, []string{"quota-p1-p2"}) {
		t.Fatalf("node 1 = %+v", tree[1])
	}
	if tree[2].ID != "grandA2" || tree[2].Depth != 2 || !slices.Equal(tree[2].Path, []string{"quota-p1-p2", "verify-chromium"}) {
		t.Fatalf("node 2 = %+v", tree[2])
	}

	// Child's subtree contains only itself and grandchild, never its parent.
	sub := r.Subtree("childA1")
	if len(sub) != 2 || sub[0].ID != "childA1" || sub[0].Depth != 0 || sub[1].ID != "grandA2" || sub[1].Depth != 1 {
		t.Fatalf("child subtree = %+v", sub)
	}

	// Artificial cycle in childrenIndex must not loop.
	r.mu.Lock()
	r.childrenIndex[ParentRef{Kind: ParentConversation, ReplyID: "grandA2"}] = map[string]bool{"leadA": true, "childA1": true}
	r.mu.Unlock()
	cycled := r.Subtree("leadA")
	if len(cycled) != 3 {
		t.Fatalf("cycled subtree len = %d, want 3: %+v", len(cycled), cycled)
	}
}

// TestExecGrandchildUpdatesRootLeadHostCountsInRealTime verifies that starting
// and ending a grandchild's agent-origin ws/exec job propagates up the ancestor
// chain and updates the root lead's live Host bg_exec_* counts immediately,
// while user-origin jobs do not affect bg_exec_*.
func TestExecGrandchildUpdatesRootLeadHostCountsInRealTime(t *testing.T) {
	t.Parallel()
	h, _ := newHeldWorkerHarness(t)
	jobs := &fakeAgentExecJobs{fakeExecJobs: newFakeExecJobs(), agentCounts: map[string]int{}}
	h.runner.BindExecJobs(jobs)

	// Start a hosted lead (depth 0), child (depth 1), grandchild (depth 2).
	leadID, _ := h.runLead("hello")
	child, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "child-worker",
		Label:              "child-worker",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentLead, ReplyID: leadID},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(child.ID)
	grand, err := h.runner.Spawn(SpawnSpec{
		Profile:            AgentWorkerProfile(BackendClaude),
		PermissionLevel:    PermissionWorkdirWrite,
		delegatedAuthority: true,
		Root:               h.root,
		Prompt:             "grandchild-worker",
		Label:              "grandchild-worker",
		Tier:               "small",
		Parent:             &ParentRef{Kind: ParentConversation, ReplyID: child.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	h.holder(grand.ID)

	leadConv := h.runner.conv(leadID)
	hostCounts := func() (total, self, desc int) {
		var snapHost *wslive.Host
		leadConv.do(func() {
			snapHost = leadConv.live.st.Snapshot(time.Now().UnixMilli()).Host
		})
		if snapHost == nil {
			return 0, 0, 0
		}
		return snapHost.BgExecCount, snapHost.BgExecSelf, snapHost.BgExecDesc
	}

	// Start 1 job on grandchild -> root lead must update immediately to total=1, self=0, desc=1.
	jobs.setAgent(grand.ID, 1)
	h.runner.ExecJobsChanged()
	eventually(t, "root lead bg exec count after grandchild start", func() bool {
		tot, self, desc := hostCounts()
		return tot == 1 && self == 0 && desc == 1
	})

	// Add 1 job on lead itself + 1 user-only job on child (must be ignored).
	jobs.setAgent(leadID, 1)
	jobs.setUserOnly(child.ID, 2)
	h.runner.ExecJobsChanged()
	eventually(t, "root lead bg exec count with self+grandchild excluding user-only", func() bool {
		tot, self, desc := hostCounts()
		return tot == 2 && self == 1 && desc == 1
	})

	// Finish grandchild job -> root lead updates to total=1, self=1, desc=0.
	jobs.setAgent(grand.ID, 0)
	h.runner.ExecJobsChanged()
	eventually(t, "root lead bg exec count after grandchild exit", func() bool {
		tot, self, desc := hostCounts()
		return tot == 1 && self == 1 && desc == 0
	})

	// Finish lead job -> root lead returns to 0/0/0.
	jobs.setAgent(leadID, 0)
	h.runner.ExecJobsChanged()
	eventually(t, "root lead bg exec count back to zero", func() bool {
		tot, self, desc := hostCounts()
		return tot == 0 && self == 0 && desc == 0
	})
}

// spawnRowAlive reads parent's own live spawn row for child from its loop.
func spawnRowAlive(h *harness, parent, child string) (alive, found bool) {
	c := h.runner.conv(parent)
	if c == nil {
		return false, false
	}
	var snap wslive.Snapshot
	if !c.do(func() { snap = c.live.st.Snapshot(time.Now().UnixMilli()) }) {
		return false, false
	}
	for _, a := range snap.Agents {
		if a.ID == spawnAgentID(child) {
			return a.Alive, true
		}
	}
	return false, false
}

func boundChildLive(children []BoundWorktreeChild, id string) (live, found bool) {
	for _, c := range children {
		if c.Address == AgentAddress(id) {
			return c.Live, true
		}
	}
	return false, false
}

// A waiting child with no turn process that owns an observed live exec job
// stays alive in every read-only liveness projection, while State.Process
// keeps reporting the real process only. The pre-bind sentinel never makes
// it alive, and the job's start and end refresh the parent's spawn row.
func TestExecWaitingChildStaysAliveWithoutProcess(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, b := settledPair(t, h)
	root := canonicalWorktreePath(h.root)
	check := func(phase string, want bool) {
		t.Helper()
		st := h.state(b)
		if st.Process {
			t.Fatalf("%s: State.Process must stay c.proc != nil: %+v", phase, st)
		}
		if st.LiveExec != want || SpawnAgentEvent(st, "k").Alive != want {
			t.Fatalf("%s: LiveExec=%v event alive=%v, want %v", phase, st.LiveExec, SpawnAgentEvent(st, "k").Alive, want)
		}
		if rec, ok := h.runner.AgentRecord(b); !ok || rec.Alive != want {
			t.Fatalf("%s: AgentRecord alive=%v ok=%v, want %v", phase, rec.Alive, ok, want)
		}
		if live, ok := boundChildLive(h.runner.WorktreeChildrenSnapshot(root), b); !ok || live != want {
			t.Fatalf("%s: WorktreeChildrenSnapshot live=%v found=%v, want %v", phase, live, ok, want)
		}
		if live, ok := boundChildLive(h.runner.ActiveChildrenInWorktree(h.root), b); !ok || live != want {
			t.Fatalf("%s: ActiveChildrenInWorktree live=%v found=%v, want %v", phase, live, ok, want)
		}
	}
	// Before the bind every conversation counts the conservative sentinel;
	// the read-only projections must not flicker alive on it.
	h.runner.ExpectExecJobs()
	if h.runner.execLive(b) != 1 {
		t.Fatal("fixture: the unbound runner does not hold the sentinel")
	}
	check("pre-bind", false)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	check("bound idle", false)

	jobs.set(b, 1)
	h.runner.ExecJobsChanged()
	check("exec running", true)
	eventually(t, "the parent's row shows the exec-waiting child alive", func() bool {
		alive, ok := spawnRowAlive(h, a, b)
		return ok && alive
	})
	jobs.set(b, 0)
	h.runner.ExecJobsChanged()
	check("exec ended", false)
	eventually(t, "the parent's row settles once the job ends", func() bool {
		alive, ok := spawnRowAlive(h, a, b)
		return ok && !alive
	})
}

// A daemon start parks quiet children from their records before the exec
// jobs bind. Binding rehydrates the parked children that own a surviving job
// (and their parked ancestors, so the parent's rows refresh), and leaves
// children that own none parked.
func TestExecBindUnparksColdParkedExecOwners(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	a, b := settledPair(t, h)
	idle, ip := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "idle work", Tier: "small", Authority: "read-only"})
	ip.reply("idle done")
	eventually(t, "the idle child's turn settled", func() bool {
		rec := h.record(idle)
		return rec.LastTurn != nil && !rec.TurnOpen
	})
	h.asleep(idle)

	h.runner.Close()
	h.config.ParkIdleChildren = true
	h.runner = NewRunner(h.config)
	h.runner.SetEndpoint(h.endpoint)
	h.runner.ExpectExecJobs()
	h.runner.Start(nil)
	t.Cleanup(h.runner.Close)
	for _, id := range []string{a, b, idle} {
		eventually(t, id+" cold-parked", func() bool { return h.runner.isParked(id) && !h.runner.residentConv(id) })
	}
	if rec, ok := h.runner.AgentRecord(b); !ok || rec.Alive {
		t.Fatalf("a parked child is alive before the bind: %+v ok=%v", rec, ok)
	}

	jobs := newFakeExecJobs()
	jobs.set(b, 1)
	h.runner.BindExecJobs(jobs)
	for _, id := range []string{b, a} {
		if !h.runner.residentConv(id) || h.runner.isParked(id) {
			t.Fatalf("%s was not rehydrated by the bind", id)
		}
	}
	if !h.runner.isParked(idle) || h.runner.residentConv(idle) {
		t.Fatal("a parked child owning no job left the cold park")
	}
	if st := h.state(b); st.Process || !st.LiveExec {
		t.Fatalf("the rehydrated exec owner: %+v", st)
	}
	if rec, ok := h.runner.AgentRecord(b); !ok || !rec.Alive {
		t.Fatalf("the rehydrated exec owner is not alive: %+v ok=%v", rec, ok)
	}
	eventually(t, "the parent's row shows the rehydrated child alive", func() bool {
		alive, ok := spawnRowAlive(h, a, b)
		return ok && alive
	})
}

// descendantActive mirrors the compact agent.list classifier without its
// grant terms.
func TestDescendantActivePredicate(t *testing.T) {
	t.Parallel()
	r := &Runner{}
	live := map[string]int{"exec": 1, "closed-exec": 1}
	r.exec.live.Store(&live)
	interrupted := turnStamp(1, TurnInterrupted)
	for _, tc := range []struct {
		name string
		st   State
		rec  Record
		want bool
	}{
		{"waiting", State{ID: "w", Status: StatusIdle}, Record{}, false},
		{"running", State{ID: "r", Status: StatusRunning}, Record{}, true},
		{"starting", State{ID: "s", Status: StatusIdle, Held: 1}, Record{}, true},
		{"background", State{ID: "bg", Status: StatusIdle, BackgroundTasks: 1}, Record{}, true},
		{"live exec", State{ID: "exec", Status: StatusIdle}, Record{}, true},
		{"held with error", State{ID: "h", Status: StatusIdle, Held: 1, Error: "x"}, Record{}, true},
		{"awaited", State{ID: "aw", Status: StatusIdle}, Record{TurnOpen: true}, true},
		{"unsettled error", State{ID: "e", Status: StatusIdle, Error: "boom"}, Record{}, true},
		{"settled interrupt", State{ID: "si", Status: StatusIdle, Error: "stopped"}, Record{LastTurn: interrupted}, false},
		{"closed", State{ID: "closed-exec", Status: StatusClosed, Error: "boom"}, Record{}, false},
	} {
		if got := r.descendantActive(tc.st, tc.rec); got != tc.want {
			t.Errorf("%s: descendantActive = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A direct child waiting on its own children is reported with an active
// descendant across hops: an exec-waiting grandchild or a running one.
func TestAgentListMarksActiveDescendants(t *testing.T) {
	t.Parallel()
	h, _ := agentHarness(t, nil)
	jobs := newFakeExecJobs()
	h.runner.BindExecJobs(jobs)
	a, b := settledPair(t, h)
	activeDescendant := func() bool {
		t.Helper()
		for _, c := range h.runner.AgentList(h.leadCaller()) {
			if c.Address == AgentAddress(a) {
				if c.State == AgentRunning || c.Activity == nil {
					t.Fatalf("fixture: the direct child is %+v", c)
				}
				return c.Activity.HasActiveDescendant
			}
		}
		t.Fatalf("agent.list lost %s", a)
		return false
	}
	if activeDescendant() {
		t.Fatal("a settled subtree reports an active descendant")
	}
	jobs.set(b, 1)
	h.runner.ExecJobsChanged()
	if !activeDescendant() {
		t.Fatal("an exec-waiting grandchild is not an active descendant")
	}
	jobs.set(b, 0)
	h.runner.ExecJobsChanged()
	if activeDescendant() {
		t.Fatal("the grandchild stays active after its job ended")
	}
	n := h.backend.startCount()
	if _, err := h.runner.Send(b, "more work"); err != nil {
		t.Fatal(err)
	}
	bp := h.backend.waitProc(t, n)
	bp.nextSent(t)
	eventually(t, "the running grandchild marks its parent", activeDescendant)
}

// TestExecEndFromExitDeliversNoticeBeforeReleaseHeld bridges real
// execjob.Hosted (endFromExit via HolderGone) -> Sessions.Notify ->
// wsagent.Runner.AdmitCompletion + ExecJobsChanged -> releaseHeld, pinning that
// Turn 1's interim report ("Waiting for exec_...") is not published prematurely
// when the async job finishes and wakes Turn 2.
func TestExecEndFromExitDeliversNoticeBeforeReleaseHeld(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the job runs /bin/sh; Windows shell handling is covered separately")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatalf("python3: %v", err)
	}
	for _, backend := range []string{BackendClaude, BackendCodex} {
		t.Run(backend, func(t *testing.T) {
			t.Parallel()
			h, got := workerRecoveryHarness(t, backend, backend == BackendCodex)

			stateDir := t.TempDir()
			var hostedRef atomic.Pointer[execjob.Hosted]
			var mgrRef atomic.Pointer[wsholdertest.Host]
			mgr := wsholdertest.New(wsholder.Options{
				Dir:    filepath.Join(stateDir, wsholder.DirName),
				Python: python,
				OnExit: func(desc wsholder.Descriptor, exit wsholder.Exit) error {
					if _, ok := execjob.ExecHolderID(desc.Session); ok {
						if hh := hostedRef.Load(); hh != nil {
							hh.HolderGone(desc, exit)
						}
					}
					return nil
				},
			})
			mgrRef.Store(mgr)
			var stopWG sync.WaitGroup
			mgr.AddSink(endFromExitSink{hosted: &hostedRef, mgr: &mgrRef, stopWG: &stopWG})
			mgr.Scan()
			store, err := execjob.OpenHostedStore(filepath.Join(stateDir, "exec-jobs.sqlite"))
			if err != nil {
				t.Fatal(err)
			}
			hosted, err := execjob.NewHosted(execjob.HostedOptions{
				Holders:   mgr,
				Store:     store,
				Sessions:  measureSessions{r: h.runner},
				ExitDir:   filepath.Join(stateDir, "exec-exits"),
				Window:    30 * time.Second,
				OnRunning: h.runner.ExecJobsChanged,
			})
			if err != nil {
				t.Fatal(err)
			}
			hostedRef.Store(hosted)
			hosted.Start()
			h.runner.BindExecJobs(hosted)
			t.Cleanup(func() {
				h.runner.BindExecJobs(nil)
				_ = hosted.Close()
				for _, info := range mgr.List().Holders {
					_ = mgr.Stop(info.ID)
				}
				mgr.Close()
				stopWG.Wait()
			})

			id, holder := spawnHeldRecoveryWorker(t, h, backend, "workdir-write")
			root := wstestutil.CanonicalTempDir(t)
			req, err := execjob.ShellLaunch(id, "exec.shell", root, "", "cat", os.Environ(), nil)
			if err != nil {
				t.Fatal(err)
			}
			req.Async, req.UserApproved, req.StdinOpen = true, true, true
			job, err := hosted.Launch(context.Background(), make(chan struct{}), req)
			if err != nil || job.Outcome != execjob.OutcomeAsync {
				t.Fatalf("launch = %+v, %v", job, err)
			}

			// Complete Turn 1 while the async exec job is running: its interim
			// TurnDone mail must be suppressed while derived holding is active.
			if backend == BackendClaude {
				h.holders.out(holder, replyLine("u1", "Waiting for "+job.ID), resultLine(), stateLine(HarnessIdle))
			} else {
				h.holders.out(holder, codexSyntheticEnd("t1", "Waiting for "+job.ID, "completed"))
			}
			wstestutil.Wait(t, "Turn 1 settled while holding for live exec", func() (bool, string) {
				rec := h.record(id)
				st := h.state(id)
				return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
						st.Status == StatusIdle && st.Holding && st.HoldingShell,
					fmt.Sprintf("rec=%+v st=%+v", rec, st)
			})
			h.runner.conv(id).do(func() {})
			if reps := got.list(); len(reps) != 0 {
				t.Fatalf("Turn 1 published while exec runs: %+v", reps)
			}

			// Close job stdin so the process exits and HolderGone -> endFromExit
			// calls Notify (AdmitCompletion) before OnRunning (ExecJobsChanged).
			if _, err := hosted.Write(id, job.ID, nil, true); err != nil {
				t.Fatalf("close job stdin: %v", err)
			}
			wantNotice := "[ws exec] " + job.ID
			if backend == BackendClaude {
				wstestutil.Wait(t, "Turn 2 receives exec completion notice", func() (bool, string) {
					inputs := h.holders.inputs(holder, "")
					return slices.ContainsFunc(inputs, func(s string) bool {
						return strings.Contains(s, wantNotice)
					}), fmt.Sprintf("inputs=%q", inputs)
				})
			} else {
				wstestutil.Wait(t, "Turn 2 receives exec completion notice", func() (bool, string) {
					inputs := h.holders.acpInputs(holder, "turn/start")
					return slices.ContainsFunc(inputs, func(s json.RawMessage) bool {
						return strings.Contains(string(s), wantNotice)
					}), fmt.Sprintf("acpInputs=%d", len(inputs))
				})
			}
			// Sync the worker loop so refreshHolding/inboxChanged has run.
			h.runner.conv(id).do(func() {})
			if reps := got.list(); len(reps) != 0 {
				t.Fatalf("Turn 1 interim body leaked on exec completion: %+v", reps)
			}

			if backend == BackendClaude {
				h.holders.out(holder, stateLine(HarnessRunning), replyLine("u2", "Final report after exec"), resultLine(), stateLine(HarnessIdle))
			} else {
				h.holders.out(holder, codexSyntheticEnd("t2", "Final report after exec", "completed"))
			}
			wstestutil.Wait(t, "Turn 2 final child mail published", func() (bool, string) {
				mails := got.lead()
				return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
			})
			rep := got.lead()[0]
			wantBody := childMailBody(TurnResult{Status: TurnDone, Message: "Final report after exec"})
			if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+id || rep.env.Content != wantBody {
				t.Fatalf("published child mail = %+v, want replyTo=%q content=%q", rep, wsmailbox.ReplyIDPrefix+id, wantBody)
			}
			h.quiesce(id)
			waitCtx, waitCancel := wstestutil.WaitContext(t)
			defer waitCancel()
			if res, err := h.runner.Wait(waitCtx, id, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "Final report after exec" {
				t.Fatalf("Wait after Turn 2 = %+v, err=%v", res, err)
			}
			if rec := h.record(id); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
				t.Fatalf("record after Turn 2 = %+v", rec)
			}
			if st := h.state(id); st.Holding || st.HoldingShell {
				t.Fatalf("worker holding after Turn 2 = %+v", st)
			}
		})
	}
}

// endFromExitSink forwards non-exit holder events to Hosted.HolderEvent and
// routes exit events through Hosted.HolderGone so endFromExit runs directly.
type endFromExitSink struct {
	hosted *atomic.Pointer[execjob.Hosted]
	mgr    *atomic.Pointer[wsholdertest.Host]
	stopWG *sync.WaitGroup
}

func (s endFromExitSink) HolderEvent(id string, ev wsholder.Event) {
	hh := s.hosted.Load()
	if hh == nil {
		return
	}
	if ev.Event == "exit" {
		if mgr := s.mgr.Load(); mgr != nil {
			for _, info := range mgr.List().Holders {
				if info.ID == id {
					hh.HolderGone(wsholder.Descriptor{ID: info.ID, Session: info.Session}, wsholder.Exit{
						ExitCode:  ev.ExitCode,
						Signal:    ev.Signal,
						Reason:    ev.Reason,
						Detail:    ev.Detail,
						StoppedAt: ev.StoppedAt,
					})
					s.stopWG.Add(1)
					go func() {
						defer s.stopWG.Done()
						_ = mgr.Stop(id)
					}()
					return
				}
			}
		}
	}
	hh.HolderEvent(id, ev)
}

// TestRestartNonDurableHeldWorkerWakesOnInboxExecNotice verifies that a
// processless non-durable child restarted after Turn 1 suppressed its auto-mail
// while holding, with an unread exec completion notice sitting only in c.inbox
// (empty Queued/Reports), wakes Turn 2 on startup and mails only Turn 2 instead
// of leaking Turn 1.
func TestRestartNonDurableHeldWorkerWakesOnInboxExecNotice(t *testing.T) {
	t.Parallel()
	h, got := childHarness(t)
	ex := newFakeExecJobs()
	h.runner.BindExecJobs(ex)
	w := h.spawnWorker("medium")
	p1 := h.backend.waitProc(t, 0)
	p1.nextSent(t)
	ex.set(w.ID, 1)
	h.runner.ExecJobsChanged()
	p1.reply("Waiting for exec_restart_1")
	wstestutil.Wait(t, "Turn 1 settled while holding for live exec", func() (bool, string) {
		rec := h.record(w.ID)
		st := h.state(w.ID)
		return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
				st.Status == StatusIdle && st.Holding && st.HoldingShell,
			fmt.Sprintf("rec=%+v st=%+v", rec, st)
	})
	h.runner.conv(w.ID).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 published while exec ran: %+v", reps)
	}
	inbox := h.runner.conv(w.ID).inbox
	h.runner.Close()

	ex.set(w.ID, 0)
	notice := sampleExecNotice("exec_restart_1", "echo done", "ok")
	if _, _, err := wsinbox.Send(inbox, wsinbox.Entry{
		Parts:   []string{notice},
		Steer:   true,
		EventID: "exec:exec_restart_1:exit",
	}, h.config.Now()); err != nil {
		t.Fatalf("wsinbox.Send: %v", err)
	}

	h.start()
	h.runner.BindExecJobs(ex)
	p2 := h.backend.waitProc(t, 1)
	turn2 := p2.nextSent(t)
	if !strings.Contains(turn2, "exec_restart_1") || !strings.Contains(turn2, "echo done") {
		t.Fatalf("Turn 2 prompt = %q, want exec completion notice", turn2)
	}
	h.runner.conv(w.ID).do(func() {})
	if reps := got.lead(); len(reps) != 0 {
		t.Fatalf("Turn 1 interim body leaked across restart: %+v", reps)
	}
	p2.reply("Final report after restart")
	wstestutil.Wait(t, "Turn 2 final child mail published", func() (bool, string) {
		mails := got.lead()
		return len(mails) == 1, fmt.Sprintf("mails=%+v", mails)
	})
	rep := got.lead()[0]
	wantBody := childMailBody(TurnResult{Status: TurnDone, Message: "Final report after restart"})
	if rep.recipient != leadParent.ReplyID || rep.env.From != "" || rep.env.ReplyTo != wsmailbox.ReplyIDPrefix+w.ID || rep.env.Content != wantBody {
		t.Fatalf("published child mail = %+v, want replyTo=%q content=%q", rep, wsmailbox.ReplyIDPrefix+w.ID, wantBody)
	}
	h.settledLoop(w.ID)
	waitCtx, waitCancel := wstestutil.WaitContext(t)
	defer waitCancel()
	if res, err := h.runner.Wait(waitCtx, w.ID, time.Until(wstestutil.WaitDeadline(t))); err != nil || res.Status != TurnDone || res.Message != "Final report after restart" {
		t.Fatalf("Wait after Turn 2 = %+v, err=%v", res, err)
	}
	if rec := h.record(w.ID); rec.TurnOpen || rec.LastTurn == nil || rec.LastTurn.Result.Status != TurnDone {
		t.Fatalf("record after Turn 2 = %+v", rec)
	}
	if st := h.state(w.ID); st.Holding || st.HoldingShell {
		t.Fatalf("worker holding after Turn 2 = %+v", st)
	}
}

// TestExecNoticeRefusedWakePublishesHeldReport verifies that when a worker
// with a pending or queued <ws:exec> completion notice has its wake refused at
// admission, wakeRefused=true keeps pending exec notices from latching derived
// holding true once the live exec job clears, without synthesizing fallback
// mail.
func TestExecNoticeRefusedWakePublishesHeldReport(t *testing.T) {
	t.Run("AdmitCompletionThenExecExit", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, nil)
		ex := newFakeExecJobs()
		h.runner.BindExecJobs(ex)

		parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		w, wp := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "worker", Tier: "small", Authority: "workdir-write"})

		ex.set(w, 1)
		h.runner.ExecJobsChanged()
		wp.reply("Waiting for exec_refused_live")
		wstestutil.Wait(t, "Turn 1 settled while holding for live exec", func() (bool, string) {
			rec := h.record(w)
			st := h.state(w)
			return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
					st.Status == StatusIdle && st.Holding && st.HoldingShell,
				fmt.Sprintf("rec=%+v st=%+v", rec, st)
		})
		wp.exit()
		wstestutil.Wait(t, "worker process exited", func() (bool, string) {
			st := h.state(w)
			return !st.Process, fmt.Sprintf("st=%+v", st)
		})

		if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
			t.Fatalf("SetPermissionLevel(parent): %v", err)
		}
		owner, err := h.runner.ExecOwner(w)
		if err != nil {
			t.Fatalf("ExecOwner: %v", err)
		}
		notice := sampleExecNotice("exec_refused_live", "echo done", "ok")
		if out, err := h.runner.AdmitCompletion(w, owner.Gen, "exec:exec_refused_live:exit", notice); err != nil || out != CompletionAccepted {
			t.Fatalf("AdmitCompletion = %v, %v", out, err)
		}
		wstestutil.Wait(t, "exec notice wake refused", func() (bool, string) {
			st := h.state(w)
			return !st.Process && strings.Contains(st.Error, "above the parent's current level read-only"), fmt.Sprintf("st=%+v", st)
		})
		if st := h.state(w); !st.Holding || !st.HoldingShell {
			t.Fatalf("worker holding cleared before exec job ended: %+v", st)
		}
		h.runner.conv(w).do(func() {})
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("child mail sent while exec job still ran: %+v", reps)
		}

		ex.set(w, 0)
		h.runner.ExecJobsChanged()
		wstestutil.Wait(t, "holding cleared after wake refusal and exec job end", func() (bool, string) {
			st := h.state(w)
			return !st.Holding && !st.HoldingShell && !st.LiveExec, fmt.Sprintf("st=%+v", st)
		})
		h.runner.conv(w).do(func() {})
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("unexpected fallback mail synthesized after wake refusal: %+v", reps)
		}
		if rec := h.record(w); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != 1 {
			t.Fatalf("worker record after wake refusal = %+v", rec)
		}
	})

	t.Run("QueuedExecNoticeOnSendFailure", func(t *testing.T) {
		t.Parallel()
		h, got := agentHarness(t, nil)
		ex := newFakeExecJobs()
		h.runner.BindExecJobs(ex)

		parent, _ := h.agentRunning(h.leadCaller(), AgentSpawnRequest{Prompt: "parent", Tier: "medium", Authority: "workdir-write"})
		w, wp := h.agentRunning(h.holderOf(parent), AgentSpawnRequest{Prompt: "worker", Tier: "small", Authority: "workdir-write"})

		ex.set(w, 1)
		h.runner.ExecJobsChanged()
		wp.reply("Waiting for exec_queued_refused")
		wstestutil.Wait(t, "Turn 1 settled while holding for live exec", func() (bool, string) {
			rec := h.record(w)
			st := h.state(w)
			return !rec.TurnOpen && rec.LastTurn == nil && rec.Voided == 1 &&
					st.Status == StatusIdle && st.Holding && st.HoldingShell,
				fmt.Sprintf("rec=%+v st=%+v", rec, st)
		})

		if _, err := h.runner.SetPermissionLevel(parent, PermissionReadOnly); err != nil {
			t.Fatalf("SetPermissionLevel(parent): %v", err)
		}
		gate := h.backend.gateSends(t)
		h.backend.setFailSends(1)
		owner, err := h.runner.ExecOwner(w)
		if err != nil {
			t.Fatalf("ExecOwner: %v", err)
		}
		notice := sampleExecNotice("exec_queued_refused", "echo done", "ok")
		if out, err := h.runner.AdmitCompletion(w, owner.Gen, "exec:exec_queued_refused:exit", notice); err != nil || out != CompletionAccepted {
			t.Fatalf("AdmitCompletion = %v, %v", out, err)
		}
		gate.awaitEntered(t)
		ex.set(w, 0)
		h.runner.ExecJobsChanged()
		gate.release()

		wstestutil.Wait(t, "queued exec notice wake refused and holding cleared", func() (bool, string) {
			st := h.state(w)
			return !st.Process && !st.Holding && !st.HoldingShell &&
					strings.Contains(st.Error, "above the parent's current level read-only"),
				fmt.Sprintf("st=%+v", st)
		})
		h.runner.conv(w).do(func() {})
		if reps := got.list(); len(reps) != 0 {
			t.Fatalf("unexpected fallback mail synthesized after queued wake refusal: %+v", reps)
		}
		if rec := h.record(w); rec.TurnOpen || rec.LastTurn != nil || rec.Voided != 1 {
			t.Fatalf("worker record after queued wake refusal = %+v", rec)
		}
	})
}

type fakeSplitExecJobs struct {
	*fakeExecJobs
	agentCounts map[string]int
	userCounts  map[string]int
}

func (f *fakeSplitExecJobs) RunningAgentOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.agentCounts)
}

func (f *fakeSplitExecJobs) RunningUserOwners() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.userCounts)
}

func TestExecLiveAgentAndUserCountsSeparation(t *testing.T) {
	t.Parallel()

	var nilRunner *Runner
	if got := nilRunner.ExecLiveAgentCounts(); got == nil || len(got) != 0 {
		t.Fatalf("nil ExecLiveAgentCounts = %#v, want empty map", got)
	}
	if got := nilRunner.ExecLiveUserCounts(); got == nil || len(got) != 0 {
		t.Fatalf("nil ExecLiveUserCounts = %#v, want empty map", got)
	}

	// Runner with plain ExecJobs (lacking userExecJobs/agentExecJobs):
	// agent falls back to RunningOwners, user stays empty.
	plain := newFakeExecJobs()
	plain.set("lead", 2)
	rPlain := &Runner{convs: map[string]*conv{}}
	rPlain.BindExecJobs(plain)
	if got := rPlain.ExecLiveCounts(); got["lead"] != 2 {
		t.Fatalf("plain ExecLiveCounts = %v", got)
	}
	if got := rPlain.ExecLiveAgentCounts(); got["lead"] != 2 {
		t.Fatalf("plain ExecLiveAgentCounts = %v, want fallback 2", got)
	}
	if got := rPlain.ExecLiveUserCounts(); len(got) != 0 {
		t.Fatalf("plain ExecLiveUserCounts = %v, want empty", got)
	}

	// Runner with split ExecJobs + active web research:
	// web research merges into live + liveAgent, never into liveUser.
	f := newResearchTestFixture(t, nil)
	call := startResearchTestCall(f, context.Background(), nil, f.req)
	start := receiveResearch(t, "research start", f.backend.starts)
	wstestutil.WaitSignal(t, "research prompt", start.proc.sent)

	split := &fakeSplitExecJobs{
		fakeExecJobs: newFakeExecJobs(),
		agentCounts:  map[string]int{f.owner: 1, "child": 2},
		userCounts:   map[string]int{f.owner: 3, "child": 1},
	}
	split.set(f.owner, 4)
	split.set("child", 3)
	f.h.runner.BindExecJobs(split)

	if got := f.h.runner.ExecLiveCounts(); got[f.owner] != 5 || got["child"] != 3 {
		t.Fatalf("ExecLiveCounts = %v, want owner=5 (4+1 research) child=3", got)
	}
	if got := f.h.runner.ExecLiveAgentCounts(); got[f.owner] != 2 || got["child"] != 2 {
		t.Fatalf("ExecLiveAgentCounts = %v, want owner=2 (1+1 research) child=2", got)
	}
	users := f.h.runner.ExecLiveUserCounts()
	if users[f.owner] != 3 || users["child"] != 1 {
		t.Fatalf("ExecLiveUserCounts = %v, want owner=3 child=1 (no research)", users)
	}
	// Cloned snapshot: mutating returned maps does not affect runner state.
	users[f.owner] = 99
	if f.h.runner.ExecLiveUserCounts()[f.owner] != 3 {
		t.Fatal("ExecLiveUserCounts returned mutable shared map")
	}

	// ExecJobsChanged updates liveUser when user job drops.
	split.mu.Lock()
	split.counts[f.owner] = 1
	split.userCounts[f.owner] = 0
	delete(split.userCounts, f.owner)
	split.mu.Unlock()
	f.h.runner.ExecJobsChanged()

	if got := f.h.runner.ExecLiveCounts()[f.owner]; got != 2 {
		t.Fatalf("ExecLiveCounts after drop = %d, want 2 (1 agent + 1 research)", got)
	}
	if got := f.h.runner.ExecLiveAgentCounts()[f.owner]; got != 2 {
		t.Fatalf("ExecLiveAgentCounts after user drop = %d, want 2", got)
	}
	if got := f.h.runner.ExecLiveUserCounts()[f.owner]; got != 0 {
		t.Fatalf("ExecLiveUserCounts after user drop = %d, want 0", got)
	}

	start.proc.reply(researchAnswer)
	reply := receiveResearch(t, "research done", call)
	if reply.err != nil {
		t.Fatalf("research reply err = %v", reply.err)
	}
	assertResearchCleaned(t, start)
}

// An exec holder whose child exited with the acknowledgement pending does not
// hold a close; the same answer joined with another failure still does.
func TestExecCloseExitAckPendingHolder(t *testing.T) {
	t.Parallel()
	h := newLeadHarness(t)
	h.start()
	h.runner.ExpectExecJobs()
	h.runner.BindExecJobs(nil)
	st := h.lead(BackendClaude, LeadOptions{PermissionMode: "default"})
	mine := h.holders.add(map[string]string{"kind": "exec", "exec_id": "exec_left-running", "owner": st.ID})
	h.holders.Scan()

	setHolderStopErr(h.holders, ackPendingJoined())
	if _, err := h.runner.CloseConversation(st.ID); !errors.Is(err, errAckPendingOther) || h.state(st.ID).Status == StatusClosed {
		t.Fatalf("a close over a joined stop failure: %v", err)
	}
	setHolderStopErr(h.holders, wsholder.ErrExitAckPending)
	if _, err := h.runner.CloseConversation(st.ID); err != nil {
		t.Fatalf("a close over an exited exec child: %v", err)
	}
	if n := h.holders.opCount("stop " + mine); n != 2 {
		t.Fatalf("exec holder stops = %d, want one per close: %v", n, h.holders.opList())
	}
}
