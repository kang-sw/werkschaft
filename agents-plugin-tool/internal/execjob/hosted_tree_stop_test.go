package execjob

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The tree-stop exec seam (hosted_tree_stop.go): FenceAgentOwners blocks new
// agent-origin jobs for its owners and snapshots the agent jobs already
// admitted, StopAgentOwner stops those jobs and settles the wakes they owe
// while fenced, and each release lifts only its own call's holds. User-origin
// jobs of a fenced owner are never fenced, stopped or settled by this seam.
// These tests drive every interleaving through the fixture's holder and
// session hooks (spawn, approval and Notify barriers), never through timers.

// treeStopView reads one job's view, failing the test when it is not there.
func treeStopView(t *testing.T, fx *hostedFixture, owner, id string) HostedView {
	t.Helper()
	v, err := fx.h.Get(owner, id)
	if err != nil {
		t.Fatalf("job %s of %s: %v", id, owner, err)
	}
	return v
}

// treeStopWaitView polls a job's view until ok holds, under the unified wait
// budget, and returns the satisfying view.
func treeStopWaitView(t *testing.T, fx *hostedFixture, owner, id, what string, ok func(HostedView) bool) HostedView {
	t.Helper()
	var last HostedView
	wstestutil.Wait(t, what, func() (bool, string) {
		v, err := fx.h.Get(owner, id)
		if err != nil {
			return false, err.Error()
		}
		last = v
		return ok(v), fmt.Sprintf("state=%s notice=%s", v.State, v.Notice)
	})
	return last
}

// treeStopSummary finds one job's summary (the stop-notice outcome lives
// there, not on the stored row).
func treeStopSummary(t *testing.T, fx *hostedFixture, owner, id string) HostedSummary {
	t.Helper()
	for _, s := range fx.h.Jobs(owner) {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("job %s of %s missing from Jobs(%q)", id, owner, owner)
	return HostedSummary{}
}

func treeStopSetOutcome(fx *hostedFixture, outcome NoticeOutcome) {
	fx.sessions.mu.Lock()
	fx.sessions.outcome = outcome
	fx.sessions.mu.Unlock()
}

func treeStopRefusedLaunch(t *testing.T, fx *hostedFixture, req HostedLaunch, want string) {
	t.Helper()
	if _, err := fx.launch(context.Background(), nil, req); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a launch of %+v: %v, want a refusal naming %q", req, err, want)
	}
}

// treeStopWakeSuppressed reads the job's wake-suppression flag under h.mu.
func treeStopWakeSuppressed(fx *hostedFixture, id string) bool {
	fx.h.mu.Lock()
	defer fx.h.mu.Unlock()
	j := fx.h.jobs[id]
	return j != nil && j.wakeSuppressed
}

type treeStopLaunchResult struct {
	view HostedView
	err  error
}

// treeStopGoLaunch runs a launch on its own goroutine and closes done after
// its (buffered) result is sent, so a WaitSignal on done causally precedes
// reading the result.
func treeStopGoLaunch(fx *hostedFixture, req HostedLaunch) (chan treeStopLaunchResult, chan struct{}) {
	result := make(chan treeStopLaunchResult, 1)
	done := make(chan struct{})
	go func() {
		view, err := fx.launch(context.Background(), nil, req)
		result <- treeStopLaunchResult{view: view, err: err}
		close(done)
	}()
	return result, done
}

func treeStopGoStopAgentOwner(fx *hostedFixture, owner string) (chan error, chan struct{}) {
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() {
		result <- fx.h.StopAgentOwner(owner)
		close(done)
	}()
	return result, done
}

// A fenced owner that also has user-origin jobs in the same worktree: the
// snapshot counts only agent jobs, new agent jobs are refused while user
// jobs start, and StopAgentOwner ends only the agent job. Another owner's
// agent job is untouched, and releasing (twice) reopens admission.
func TestHostedFenceAgentOwnersMixedSameOwnerWorktree(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	agent := fx.asyncJob(HostedLaunch{})
	user := fx.asyncJob(HostedLaunch{Origin: OriginUser})
	other := fx.asyncJob(HostedLaunch{Owner: "other"})
	if user.Root != agent.Root || other.Root != agent.Root {
		t.Fatalf("jobs do not share a worktree: agent %q user %q other %q", agent.Root, user.Root, other.Root)
	}
	if s := treeStopSummary(t, fx, "lead", user.ID); s.Origin != OriginUser {
		t.Fatalf("user job origin = %q", s.Origin)
	}

	live, release := fx.h.FenceAgentOwners([]string{"lead", "other", "lead", ""})
	if len(live) != 2 || live["lead"] != 1 || live["other"] != 1 {
		t.Fatalf("fence snapshot = %v, want only the two agent jobs (user excluded, owners deduplicated)", live)
	}
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "stopping its agent jobs")
	user2 := fx.asyncJob(HostedLaunch{Origin: OriginUser})

	if err := fx.h.StopAgentOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if got := treeStopView(t, fx, "lead", agent.ID); got.State != HostedStopped {
		t.Fatalf("agent job state = %s, want stopped", got.State)
	}
	for _, tc := range []struct{ owner, id string }{{"lead", user.ID}, {"lead", user2.ID}, {"other", other.ID}} {
		if got := treeStopView(t, fx, tc.owner, tc.id); got.State != HostedRunning {
			t.Fatalf("job %s of %s state = %s, want still running", tc.id, tc.owner, got.State)
		}
	}
	stops := fx.holders.stops()
	if !slices.Contains(stops, agent.HolderID) {
		t.Fatalf("holder stops = %v, want the agent holder %s among them", stops, agent.HolderID)
	}
	for _, id := range []string{user.HolderID, user2.HolderID, other.HolderID} {
		if slices.Contains(stops, id) {
			t.Fatalf("holder stops = %v, want no stop for untouched holder %s", stops, id)
		}
	}
	if n := fx.sessions.noticeList(); len(n) != 0 {
		t.Fatalf("the agent stop sent notices: %+v", n)
	}

	release()
	release() // idempotent: a second call lifts nothing more
	fx.asyncJob(HostedLaunch{})
}

// A launch admitted before the fence but still waiting for its spawn
// authority never spawns while the fence stands; a user-origin launch of the
// same owner in the same wait proceeds.
func TestHostedFenceAgentOwnersInFlightStartNeverSpawns(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	entered := make(chan struct{})
	gate := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(gate) })
	t.Cleanup(unblock)
	var gateOnce sync.Once
	var immediateCalls atomic.Int32
	fx.sessions.mu.Lock()
	fx.sessions.immediate = func(string) (bool, error) {
		if immediateCalls.Add(1) == 1 {
			gateOnce.Do(func() { close(entered) })
			<-gate
		}
		return true, nil
	}
	fx.sessions.mu.Unlock()

	result, done := treeStopGoLaunch(fx, HostedLaunch{Async: true})
	wstestutil.WaitSignal(t, "agent launch waiting at the spawn authority", entered)

	live, release := fx.h.FenceAgentOwners([]string{"lead"})
	if live["lead"] != 1 {
		t.Fatalf("fence snapshot = %v, want the admitted agent job counted", live)
	}
	// The user's own launch passes the authority and the fence alike.
	user := fx.asyncJob(HostedLaunch{Origin: OriginUser})

	unblock()
	wstestutil.WaitSignal(t, "agent launch answered", done)
	res := <-result
	if !errors.Is(res.err, errAgentFencedBeforeStart) {
		t.Fatalf("the fenced start: %v, want the agent-fence refusal", res.err)
	}
	agentSum := treeStopSummary(t, fx, "lead", res.view.ID)
	if agentSum.State != HostedFailed || agentSum.Origin != OriginAgent {
		t.Fatalf("agent job = %+v, want failed before spawn", agentSum)
	}
	if got := treeStopView(t, fx, "lead", user.ID); got.State != HostedRunning {
		t.Fatalf("user job state = %s, want running", got.State)
	}
	fx.holders.mu.Lock()
	spawned := len(fx.holders.spawned)
	fx.holders.mu.Unlock()
	if spawned != 1 {
		t.Fatalf("spawned holders = %d, want only the user's", spawned)
	}
	release()
	release()
}

// A stop that lands while the holder hand-over (Spawn) is still running
// waits for it and ends the process it started: StopAgentOwner suppresses
// wakes first, then joins the hand-over outside h.mu.
func TestHostedStopAgentOwnerWaitsForInFlightSpawn(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	entered := make(chan struct{})
	releaseSpawn := make(chan struct{})
	unblock := sync.OnceFunc(func() { close(releaseSpawn) })
	t.Cleanup(unblock)
	var spawnOnce sync.Once
	fx.holders.mu.Lock()
	fx.holders.beforeSpawn = func(string) {
		spawnOnce.Do(func() { close(entered) })
		<-releaseSpawn
	}
	fx.holders.mu.Unlock()

	result, launchDone := treeStopGoLaunch(fx, HostedLaunch{Async: true})
	wstestutil.WaitSignal(t, "spawn hand-over entered", entered)
	jobs := fx.h.Jobs("lead")
	if len(jobs) != 1 {
		t.Fatalf("jobs at the spawn barrier = %+v, want the one admitted job", jobs)
	}
	job := jobs[0]
	holderID := treeStopView(t, fx, "lead", job.ID).HolderID
	if holderID == "" {
		t.Fatalf("job %s has no holder at the spawn barrier", job.ID)
	}

	live, release := fx.h.FenceAgentOwners([]string{"lead"})
	if live["lead"] != 1 {
		t.Fatalf("fence snapshot = %v, want the spawning job counted", live)
	}
	stopErr, stopDone := treeStopGoStopAgentOwner(fx, "lead")
	// Wake suppression is StopAgentOwner's first section: observing it proves
	// the stop snapshotted this job and is now settling it without h.mu.
	wstestutil.Wait(t, "stop suppresses the job's wakes", func() (bool, string) {
		return treeStopWakeSuppressed(fx, job.ID), "not suppressed yet"
	})
	// The spawn is causally still held, so no holder was spawned or stopped.
	fx.holders.mu.Lock()
	spawned, stops := len(fx.holders.spawned), len(fx.holders.stopped)
	fx.holders.mu.Unlock()
	if spawned != 0 || stops != 0 {
		t.Fatalf("at the spawn barrier: spawned %d holders, stopped %d", spawned, stops)
	}

	unblock()
	wstestutil.WaitSignal(t, "agent stop finished", stopDone)
	if err := <-stopErr; err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "launch finished", launchDone)
	<-result
	if got := treeStopView(t, fx, "lead", job.ID); got.State != HostedStopped {
		t.Fatalf("job state = %s, want stopped after the hand-over", got.State)
	}
	if !slices.Contains(fx.holders.stops(), holderID) || fx.holders.spawnOf(holderID).Argv == nil {
		t.Fatalf("the spawned holder was not stopped after its spawn: stops %v", fx.holders.stops())
	}
	if n := fx.h.LiveCount("lead"); n != 0 {
		t.Fatalf("live after the stop = %d", n)
	}
	release()
}

// Nested agent fences and the all-origin close fence overlap without
// disturbing each other: releasing one agent fence (even twice) leaves the
// other and the close fence standing, and lifting the close fence leaves an
// agent fence standing.
func TestHostedTreeStopOverlappingFencesReleaseOnlyOwn(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	fx.asyncJob(HostedLaunch{})

	live1, release1 := fx.h.FenceAgentOwners([]string{"lead"})
	live2, release2 := fx.h.FenceAgentOwners([]string{"lead"})
	if live1["lead"] != 1 || live2["lead"] != 1 {
		t.Fatalf("nested snapshots = %v / %v, want 1 each", live1, live2)
	}
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "stopping its agent jobs")

	fx.h.FenceOwner("lead") // the all-origin close fence
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "closing")
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true, Origin: OriginUser}, "closing")

	release2()
	release2() // idempotent
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "closing")
	release1()
	release1()
	// Both agent releases left the close fence exactly as it was.
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "closing")
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true, Origin: OriginUser}, "closing")

	fx.h.UnfenceOwner("lead")
	// The agent fences really are gone: a new agent job starts.
	fx.asyncJob(HostedLaunch{})

	// Reverse direction: lifting the close fence must not lift an agent fence.
	live3, release3 := fx.h.FenceAgentOwners([]string{"lead"})
	if live3["lead"] != 2 {
		t.Fatalf("snapshot = %v, want both running agent jobs", live3)
	}
	fx.h.FenceOwner("lead")
	fx.h.UnfenceOwner("lead")
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "stopping its agent jobs")
	fx.asyncJob(HostedLaunch{Origin: OriginUser}) // the agent fence never covers the user

	release3()
	release3()
	fx.asyncJob(HostedLaunch{})
}

// A failed StopAgentOwner (the holder did not go) still releases only its
// own fences on the caller's cleanup path: the nested fence keeps refusing
// agent launches after the outer release, both releases reopen admission,
// and the failed job's later natural completion wakes normally because its
// suppression was lifted as it settled.
func TestHostedTreeStopStopFailureReleasesOnlyOwnFences(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	v := fx.asyncJob(HostedLaunch{})
	fx.holders.mu.Lock()
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()
	t.Cleanup(func() {
		fx.holders.mu.Lock()
		fx.holders.stopErr = nil
		fx.holders.mu.Unlock()
	})

	_, release1 := fx.h.FenceAgentOwners([]string{"lead"})
	_, release2 := fx.h.FenceAgentOwners([]string{"lead"})
	err := fx.h.StopAgentOwner("lead")
	if err == nil || !strings.Contains(err.Error(), v.ID) || !strings.Contains(err.Error(), "holder busy") {
		t.Fatalf("StopAgentOwner over a holder that did not go: %v", err)
	}
	if got := treeStopView(t, fx, "lead", v.ID); got.State != HostedRunning {
		t.Fatalf("job state = %s, want still running after the failed stop", got.State)
	}

	release1()
	release1()
	treeStopRefusedLaunch(t, fx, HostedLaunch{Async: true}, "stopping its agent jobs")
	release2()
	release2()
	w := fx.asyncJob(HostedLaunch{}) // admission reopened on the failure path too

	fx.holders.exit(v.HolderID, 0)
	got := treeStopWaitView(t, fx, "lead", v.ID, "natural completion after the failed stop", func(view HostedView) bool {
		return view.Notice == NoticeDelivered
	})
	if got.State != HostedExited {
		t.Fatalf("job state = %s, want exited", got.State)
	}
	if n := fx.sessions.noticeList(); len(n) != 1 || n[0].event != "exec:"+v.ID+":exit" {
		t.Fatalf("notices = %+v, want the one natural completion notice", n)
	}

	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	if err := fx.h.StopAgentOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if got := treeStopView(t, fx, "lead", w.ID); got.State != HostedStopped {
		t.Fatalf("second job state = %s, want stopped", got.State)
	}
}

// Natural completions that land while the fence stands are settled by
// StopAgentOwner: a deferred completion becomes suppressed (and stays so
// after the release and a retry pass), while a completion already delivered
// keeps its admitted mail.
func TestHostedTreeStopNaturalCompletionDuringFence(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	deferredJob := fx.asyncJob(HostedLaunch{})
	deliveredJob := fx.asyncJob(HostedLaunch{})

	live, release := fx.h.FenceAgentOwners([]string{"lead"})
	if live["lead"] != 2 {
		t.Fatalf("fence snapshot = %v, want both agent jobs", live)
	}
	treeStopSetOutcome(fx, NoticeDeferred)
	fx.holders.exit(deferredJob.HolderID, 0)
	treeStopWaitView(t, fx, "lead", deferredJob.ID, "deferred completion pending", func(view HostedView) bool {
		return view.Notice == NoticePending
	})
	treeStopSetOutcome(fx, 0)
	fx.holders.exit(deliveredJob.HolderID, 0)
	treeStopWaitView(t, fx, "lead", deliveredJob.ID, "accepted completion delivered", func(view HostedView) bool {
		return view.Notice == NoticeDelivered
	})

	if err := fx.h.StopAgentOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if got := treeStopView(t, fx, "lead", deferredJob.ID); got.Notice != NoticeSuppressed {
		t.Fatalf("deferred completion notice = %q, want suppressed", got.Notice)
	}
	if row, ok := fx.store.row(deferredJob.ID); !ok || row.Notice != NoticeSuppressed {
		t.Fatalf("stored deferred row = %+v, %v, want the suppressed state saved", row, ok)
	}
	if got := treeStopView(t, fx, "lead", deliveredJob.ID); got.Notice != NoticeDelivered {
		t.Fatalf("delivered completion notice = %q, want delivered (its mail stays)", got.Notice)
	}

	release()
	release()
	fx.h.deliverPending() // a retry pass after the release resurrects nothing
	if got := treeStopView(t, fx, "lead", deferredJob.ID); got.Notice != NoticeSuppressed {
		t.Fatalf("deferred completion notice after the retry pass = %q", got.Notice)
	}
	if n := fx.sessions.noticeList(); len(n) != 1 || n[0].event != "exec:"+deliveredJob.ID+":exit" {
		t.Fatalf("notices = %+v, want only the already-delivered completion", n)
	}
	fx.asyncJob(HostedLaunch{})
}

// A completion Notify already in flight when StopAgentOwner settles: the
// settle waits for the delivery without holding h.mu, a deferred admission
// is recorded suppressed instead of arming the retry that would re-wake the
// owner after the release, and mail an accepted admission already delivered
// stays delivered.
func TestHostedStopAgentOwnerInFlightNotify(t *testing.T) {
	for _, tc := range []struct {
		name       string
		outcome    NoticeOutcome
		wantNotice string
		wantMail   int
	}{
		{"deferred admission is suppressed", NoticeDeferred, NoticeSuppressed, 0},
		{"accepted admission keeps its mail", 0, NoticeDelivered, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := newHostedFixture(t, 10*time.Millisecond)
			v := fx.asyncJob(HostedLaunch{})
			entered := make(chan struct{})
			gate := make(chan struct{})
			unblock := sync.OnceFunc(func() { close(gate) })
			t.Cleanup(unblock)
			var notifyOnce sync.Once
			treeStopSetOutcome(fx, tc.outcome)
			fx.sessions.mu.Lock()
			fx.sessions.beforeNotify = func(eventID string) {
				if eventID == "exec:"+v.ID+":exit" {
					notifyOnce.Do(func() { close(entered) })
					<-gate
				}
			}
			fx.sessions.mu.Unlock()

			exitDone := make(chan struct{})
			go func() {
				defer close(exitDone)
				fx.holders.exit(v.HolderID, 0)
			}()
			wstestutil.WaitSignal(t, "completion Notify in flight", entered)

			live, release := fx.h.FenceAgentOwners([]string{"lead"})
			if live["lead"] != 1 {
				t.Fatalf("fence snapshot = %v, want the job counted through its first notice attempt", live)
			}
			stopErr, stopDone := treeStopGoStopAgentOwner(fx, "lead")
			// Suppression is observable only because the settling stop does
			// not hold h.mu while it waits for the in-flight delivery.
			wstestutil.Wait(t, "stop suppresses wakes around the in-flight Notify", func() (bool, string) {
				return treeStopWakeSuppressed(fx, v.ID), "not suppressed yet"
			})

			unblock()
			wstestutil.WaitSignal(t, "exit delivery finished", exitDone)
			wstestutil.WaitSignal(t, "agent stop finished", stopDone)
			if err := <-stopErr; err != nil {
				t.Fatal(err)
			}
			if got := treeStopView(t, fx, "lead", v.ID); got.Notice != tc.wantNotice {
				t.Fatalf("notice = %q, want %q", got.Notice, tc.wantNotice)
			}
			if n := fx.sessions.noticeList(); len(n) != tc.wantMail || (tc.wantMail == 1 && n[0].event != "exec:"+v.ID+":exit") {
				t.Fatalf("notices = %+v, want %d mail(s) for the exit event", n, tc.wantMail)
			}

			release()
			release()
			fx.h.deliverPending()
			if got := treeStopView(t, fx, "lead", v.ID); got.Notice != tc.wantNotice {
				t.Fatalf("notice after release and a retry pass = %q, want %q", got.Notice, tc.wantNotice)
			}
			if n := fx.sessions.noticeList(); len(n) != tc.wantMail {
				t.Fatalf("notices after release = %+v, want %d", n, tc.wantMail)
			}
			fx.asyncJob(HostedLaunch{})
		})
	}
}

// Deferred wakes owed before the fence (a completion notice and a user-stop
// notice, both past their first attempt and therefore absent from the fence
// snapshot) are still settled by StopAgentOwner, and neither resurrects when
// the retry passes run after the release.
func TestHostedTreeStopDeferredNoticesSettled(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	treeStopSetOutcome(fx, NoticeDeferred)

	completion := fx.asyncJob(HostedLaunch{})
	fx.holders.exit(completion.HolderID, 0)
	treeStopWaitView(t, fx, "lead", completion.ID, "deferred completion pending", func(view HostedView) bool {
		return view.Notice == NoticePending
	})

	userStopped := fx.asyncJob(HostedLaunch{})
	sum, err := fx.h.StopByUser("lead", userStopped.ID)
	if err != nil || sum.StopNotice != StopNoticePending {
		t.Fatalf("user stop = %+v, %v, want its notice deferred pending", sum, err)
	}
	if n := fx.sessions.noticeList(); len(n) != 0 {
		t.Fatalf("deferred notices delivered mail early: %+v", n)
	}

	live, release := fx.h.FenceAgentOwners([]string{"lead"})
	if live["lead"] != 0 {
		t.Fatalf("fence snapshot = %v, want no first-attempt holds left to count", live)
	}
	if err := fx.h.StopAgentOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if got := treeStopView(t, fx, "lead", completion.ID); got.Notice != NoticeSuppressed {
		t.Fatalf("completion notice = %q, want suppressed", got.Notice)
	}
	if got := treeStopSummary(t, fx, "lead", userStopped.ID); got.StopNotice != StopNoticeClosed {
		t.Fatalf("user-stop notice = %q, want closed", got.StopNotice)
	}

	treeStopSetOutcome(fx, 0)
	release()
	release()
	fx.h.deliverPending()
	if again, err := fx.h.StopByUser("lead", userStopped.ID); err != nil || again.StopNotice != StopNoticeClosed {
		t.Fatalf("user-stop retry after the release = %+v, %v, want still closed", again, err)
	}
	if got := treeStopView(t, fx, "lead", completion.ID); got.Notice != NoticeSuppressed {
		t.Fatalf("completion notice after the retry passes = %q, want suppressed", got.Notice)
	}
	if n := fx.sessions.noticeList(); len(n) != 0 {
		t.Fatalf("settled notices woke the owner after the release: %+v", n)
	}
	fx.asyncJob(HostedLaunch{})
}

// The abort path (a fence taken for a check that loses, released without
// StopAgentOwner) touches nothing: running jobs keep running, deferred
// completion and user-stop notices keep their retries, and the next retry
// pass after the release delivers each exactly once.
func TestHostedTreeStopConflictAbortPreservesNotices(t *testing.T) {
	fx := newHostedFixture(t, 10*time.Millisecond)
	treeStopSetOutcome(fx, NoticeDeferred)

	completion := fx.asyncJob(HostedLaunch{})
	fx.holders.exit(completion.HolderID, 0)
	treeStopWaitView(t, fx, "lead", completion.ID, "deferred completion pending", func(view HostedView) bool {
		return view.Notice == NoticePending
	})
	userStopped := fx.asyncJob(HostedLaunch{})
	if sum, err := fx.h.StopByUser("lead", userStopped.ID); err != nil || sum.StopNotice != StopNoticePending {
		t.Fatalf("user stop = %+v, %v, want its notice deferred pending", sum, err)
	}
	running := fx.asyncJob(HostedLaunch{})

	live, release := fx.h.FenceAgentOwners([]string{"lead"})
	if live["lead"] != 1 {
		t.Fatalf("fence snapshot = %v, want only the running job counted", live)
	}
	release()
	release()

	if got := treeStopView(t, fx, "lead", running.ID); got.State != HostedRunning {
		t.Fatalf("running job state = %s, want untouched by the abort", got.State)
	}
	if got := treeStopView(t, fx, "lead", completion.ID); got.Notice != NoticePending {
		t.Fatalf("completion notice = %q, want still pending after the abort", got.Notice)
	}
	if got := treeStopSummary(t, fx, "lead", userStopped.ID); got.StopNotice != StopNoticePending {
		t.Fatalf("user-stop notice = %q, want still pending after the abort", got.StopNotice)
	}

	treeStopSetOutcome(fx, 0)
	fx.h.deliverPending()
	if got := treeStopView(t, fx, "lead", completion.ID); got.Notice != NoticeDelivered {
		t.Fatalf("completion notice after the retry pass = %q, want delivered", got.Notice)
	}
	if got := treeStopSummary(t, fx, "lead", userStopped.ID); got.StopNotice != StopNoticeSent {
		t.Fatalf("user-stop notice after the retry pass = %q, want sent", got.StopNotice)
	}
	notices := fx.sessions.noticeList()
	if len(notices) != 2 {
		t.Fatalf("notices = %+v, want exactly the two preserved retries", notices)
	}
	events := []string{notices[0].event, notices[1].event}
	want := []string{"exec:" + completion.ID + ":exit", "exec:" + userStopped.ID + ":stopped-by-user"}
	slices.Sort(events)
	slices.Sort(want)
	if !slices.Equal(events, want) {
		t.Fatalf("notice events = %v, want %v", events, want)
	}
	fx.asyncJob(HostedLaunch{})
}
