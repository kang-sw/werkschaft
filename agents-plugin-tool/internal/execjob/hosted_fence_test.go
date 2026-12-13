package execjob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// A worktree with a running job refuses its release; with none, the fence
// refuses new jobs there (also in a subdirectory) until it lifts, while
// jobs elsewhere start.
func TestHostedFenceRootRefusesLiveJobsAndNewOnes(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	wt := filepath.Join(t.TempDir(), "wt")
	other := filepath.Join(t.TempDir(), "other")
	// A launch's places must exist: one that cannot be resolved is refused.
	for _, d := range []string{filepath.Join(wt, "sub"), filepath.Join(wt, "deep"), other} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Root: wt, Cwd: filepath.Join(wt, "sub"), Async: true})
	if err != nil {
		t.Fatal(err)
	}
	if n := fx.h.LiveIn(wt); n != 1 {
		t.Fatalf("LiveIn = %d", n)
	}
	if _, err := fx.h.FenceRoot(wt); err == nil || !strings.Contains(err.Error(), "1 exec job(s) still run") {
		t.Fatalf("FenceRoot with a live job: %v", err)
	}
	if _, err := fx.h.Stop("lead", v.ID); err != nil {
		t.Fatal(err)
	}
	unfence, err := fx.h.FenceRoot(wt)
	if err != nil {
		t.Fatalf("FenceRoot after the stop: %v", err)
	}
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Root: wt, Async: true}); err == nil || !strings.Contains(err.Error(), "being released or removed") {
		t.Fatalf("a launch into a fenced worktree: %v", err)
	}
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Root: other, Cwd: filepath.Join(wt, "deep"), Async: true}); err == nil || !strings.Contains(err.Error(), "being released or removed") {
		t.Fatalf("a launch whose cwd lies in the fenced worktree: %v", err)
	}
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Root: other, Async: true}); err != nil {
		t.Fatalf("a launch elsewhere: %v", err)
	}
	unfence()
	unfence() // idempotent
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Root: wt, Async: true}); err != nil {
		t.Fatalf("a launch after the fence lifted: %v", err)
	}
}

// A fence names its holder's reason in the refusal of a new hosted or
// legacy job: an acquisition's fence says the worktree is being acquired,
// a release's keeps its wording, and while fences overlap the refusal
// names the latest one still held.
func TestFenceRefusalNamesItsReason(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	wt := gitRoot(t)
	legacy := func() error {
		_, err := Launch(LaunchOptions{Root: wt, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
		return err
	}
	assertReason := func(when, want string) {
		t.Helper()
		if _, err := fx.launch(context.Background(), nil, HostedLaunch{Root: wt, Async: true}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: hosted refusal = %v, want %q", when, err, want)
		}
		if err := legacy(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: legacy refusal = %v, want %q", when, err, want)
		}
	}

	fence := func(reason string) func() {
		t.Helper()
		unHosted, err := fx.h.FenceRootAs(wt, reason)
		if err != nil {
			t.Fatal(err)
		}
		unLegacy, err := FenceLegacyRootAs(wt, reason)
		if err != nil {
			t.Fatal(err)
		}
		return func() { unHosted(); unLegacy() }
	}

	acq := fence(FenceAcquiring)
	assertReason("acquisition fence", "being acquired")
	// Overlapping fences: a refusal names the latest one still held, so
	// lifting either leaves the other's reason, never a lifted one's.
	rel := fence(FenceReleasing)
	assertReason("release fence over an acquisition fence", "being released or removed")
	rel()
	assertReason("acquisition fence after the release fence lifted", "being acquired")
	acq()

	rel = fence(FenceReleasing)
	assertReason("release fence", "being released or removed")
	acq = fence(FenceAcquiring)
	assertReason("acquisition fence over a release fence", "being acquired")
	acq()
	assertReason("release fence after the acquisition fence lifted", "being released or removed")
	rel()
	if err := legacy(); err != nil {
		t.Fatalf("a legacy launch after the fences lifted: %v", err)
	}
}

// A closing owner's jobs end through StopOwner (no notice), its new jobs
// are refused while fenced, and one that passed admission while waiting
// for approval never starts its process.
func TestHostedOwnerFenceAndStopOwner(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	a, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	b, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	keep, err := fx.launch(context.Background(), nil, HostedLaunch{Owner: "other", Async: true})
	if err != nil {
		t.Fatal(err)
	}
	fx.h.FenceOwner("lead")
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true}); err == nil || !strings.Contains(err.Error(), "closing") {
		t.Fatalf("a fenced owner's launch: %v", err)
	}
	fx.h.StopOwner("lead")
	for _, id := range []string{a.ID, b.ID} {
		if v, _ := fx.h.Get("lead", id); v.State != HostedStopped {
			t.Fatalf("job %s state %s", id, v.State)
		}
	}
	if v, _ := fx.h.Get("other", keep.ID); v.State != HostedRunning {
		t.Fatalf("another owner's job: %s", v.State)
	}
	if n := fx.h.LiveCount("lead"); n != 0 {
		t.Fatalf("live after StopOwner: %d", n)
	}
	if len(fx.sessions.noticeList()) != 0 {
		t.Fatalf("a stop sent notices: %+v", fx.sessions.noticeList())
	}
	fx.h.UnfenceOwner("lead")
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true}); err != nil {
		t.Fatalf("an unfenced owner's launch: %v", err)
	}

	// Admitted, then the owner closes while the start waits on the live
	// mode: the process never runs.
	release := make(chan struct{})
	fx.sessions.mu.Lock()
	fx.sessions.immediate = func(string) (bool, error) {
		<-release
		return true, nil
	}
	fx.sessions.mu.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := fx.launch(context.Background(), nil, HostedLaunch{Owner: "other", Async: true})
		done <- err
	}()
	eventuallyExec(t, "the admitted job", func() bool { return fx.h.LiveCount("other") == 2 })
	fx.h.FenceOwner("other")
	fx.h.StopOwner("other")
	close(release)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "closed before the job started") {
		t.Fatalf("a start after the close: %v", err)
	}
	if n := fx.h.LiveCount("other"); n != 0 {
		t.Fatalf("live after the refused start: %d", n)
	}
}

// A close that lands while a job's process is being handed to its holder
// waits for the hand-over and ends the process it started: no process runs
// after StopOwner returns.
func TestHostedStopOwnerWaitsForAnInFlightSpawn(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	entered, release := make(chan string, 1), make(chan struct{})
	fx.holders.mu.Lock()
	fx.holders.beforeSpawn = func(id string) {
		entered <- id
		<-release
	}
	fx.holders.mu.Unlock()
	launched := make(chan error, 1)
	go func() {
		_, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
		launched <- err
	}()
	holder := <-entered
	fx.h.FenceOwner("lead")
	stopped := make(chan error, 1)
	go func() { stopped <- fx.h.StopOwner("lead") }()
	select {
	case err := <-stopped:
		t.Fatalf("StopOwner returned while the spawn ran: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	<-launched
	if !slices.Contains(fx.holders.stops(), holder) || fx.holders.spawnOf(holder).Argv == nil {
		t.Fatalf("the spawned holder was not stopped after its spawn: stops %v", fx.holders.stops())
	}
	if n := fx.h.LiveCount("lead"); n != 0 {
		t.Fatalf("live after StopOwner: %d", n)
	}
}

// A close that lands while a job's holder is still launching ends the job
// at once and, once the holder is up, stops it unspawned.
func TestHostedStopOwnerEndsAJobWhoseHolderIsLaunching(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	entered, release := make(chan struct{}, 1), make(chan struct{})
	fx.holders.mu.Lock()
	fx.holders.beforeLaunch = func() {
		entered <- struct{}{}
		<-release
	}
	fx.holders.mu.Unlock()
	launched := make(chan error, 1)
	go func() {
		_, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
		launched <- err
	}()
	<-entered
	fx.h.FenceOwner("lead")
	if err := fx.h.StopOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if n := fx.h.LiveCount("lead"); n != 0 {
		t.Fatalf("StopOwner returned with the job live: %d", n)
	}
	close(release)
	if err := <-launched; err == nil || !strings.Contains(err.Error(), "closed before the job started") {
		t.Fatalf("launch after the close: %v", err)
	}
	eventuallyExec(t, "the unspawned holder's stop", func() bool { return len(fx.holders.stops()) == 1 })
	fx.holders.mu.Lock()
	spawned := len(fx.holders.spawned)
	fx.holders.mu.Unlock()
	if spawned != 0 {
		t.Fatal("a job whose owner closed during its holder launch spawned")
	}
}

// A holder that does not go fails StopOwner: the job may still run, and
// the close must not report success.
func TestHostedStopOwnerReportsAHolderThatDidNotGo(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil {
		t.Fatal(err)
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()
	if err := fx.h.StopOwner("lead"); err == nil || !strings.Contains(err.Error(), v.ID) || !strings.Contains(err.Error(), "holder busy") {
		t.Fatalf("StopOwner over a holder that did not go: %v", err)
	}
	if got, _ := fx.h.Get("lead", v.ID); got.State != HostedRunning {
		t.Fatalf("job state %s", got.State)
	}
}

// A legacy launch is counted from its admission: a worktree release that
// lands after the process started and before the job entered the active
// set is refused, and a fenced worktree refuses new legacy launches.
func TestLegacyLaunchCountsBeforeItsActiveEntry(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	entered, release := make(chan struct{}), make(chan struct{})
	beforeLegacyActive = func() {
		close(entered)
		<-release
	}
	t.Cleanup(func() { beforeLegacyActive = nil })
	done := make(chan error, 1)
	go func() {
		_, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
		done <- err
	}()
	<-entered
	if got := ActiveRoots()[filepath.Clean(root)]; got != 0 {
		t.Fatalf("the job is active already (%d): the window under test is gone", got)
	}
	if _, err := FenceLegacyRoot(root); err == nil || !strings.Contains(err.Error(), "1 exec job(s) still run") {
		t.Fatalf("a release between the start and the active entry: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	beforeLegacyActive = nil
	unfence, err := FenceLegacyRoot(root)
	if err != nil {
		t.Fatalf("fence after the job ended: %v", err)
	}
	if _, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}}); err == nil || !strings.Contains(err.Error(), "being released or removed") {
		t.Fatalf("a legacy launch into a fenced worktree: %v", err)
	}
	unfence()
	if _, err := Launch(LaunchOptions{Root: root, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}}); err != nil {
		t.Fatalf("a legacy launch after the fence lifted: %v", err)
	}
}

// A spawn that fails after its child may have started (its remaining
// input failed) ends the job only once its holder's stop is confirmed:
// while the holder stays, the job runs, its owner's close reports it, and
// a later stop retries the holder.
func TestHostedFailedSpawnRunsUntilItsHolderStops(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.holders.mu.Lock()
	fx.holders.spawnErr = errors.New("holder: the child started, but its input was not delivered: broken pipe")
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err == nil || !strings.Contains(err.Error(), "did not stop") {
		t.Fatalf("launch over a failed spawn whose holder stayed: %v", err)
	}
	if got := fx.h.RunningOwners()["lead"]; got != 1 {
		t.Fatalf("running jobs of the owner = %d, want the job whose holder stayed", got)
	}
	if err := fx.h.StopOwner("lead"); err == nil || !strings.Contains(err.Error(), "holder busy") {
		t.Fatalf("StopOwner over the job whose holder stayed: %v", err)
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	if err := fx.h.StopOwner("lead"); err != nil {
		t.Fatal(err)
	}
	if got := fx.h.RunningOwners()["lead"]; got != 0 {
		t.Fatalf("running jobs after the holder stopped = %d", got)
	}
	if v.ID != "" {
		if got, _ := fx.h.Get("lead", v.ID); !got.Terminal() {
			t.Fatalf("job state after the stop %s", got.State)
		}
	}
}

// A legacy call rooted at the primary checkout whose working directory is
// a worktree nested beneath it counts in that worktree too, from its
// admission through its run: releasing the nested worktree is refused.
func TestLegacyLaunchCountsInItsWorkingDirectorysWorktree(t *testing.T) {
	t.Setenv("WS_CACHE_HOME", filepath.Join(t.TempDir(), "cache"))
	root := gitRoot(t)
	nested := filepath.Join(root, ".ws-pool", "nested")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	beforeLegacyActive = func() {
		close(entered)
		<-release
	}
	t.Cleanup(func() { beforeLegacyActive = nil })
	done := make(chan error, 1)
	go func() {
		_, err := Launch(LaunchOptions{Root: root, WorkingDir: nested, Cmd: os.Args[0], Args: []string{"-test.run=TestHelperProcess", "--", "ok"}, Env: map[string]string{"GO_WANT_HELPER_PROCESS": "1"}})
		done <- err
	}()
	<-entered
	if _, err := FenceLegacyRoot(nested); err == nil || !strings.Contains(err.Error(), "1 exec job(s) still run") {
		t.Fatalf("releasing the worktree a launch runs in: %v", err)
	}
	// Counted once although it is in the primary too.
	if _, err := FenceLegacyRoot(root); err == nil || !strings.Contains(err.Error(), "1 exec job(s) still run") {
		t.Fatalf("releasing the primary: %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	active.Store("test-nested", &activeJob{root: root, wd: nested})
	defer active.Delete("test-nested")
	if _, err := FenceLegacyRoot(nested); err == nil || !strings.Contains(err.Error(), "1 exec job(s) still run") {
		t.Fatalf("releasing the worktree a running job works in: %v", err)
	}
}

// A job stopped while its holder launched is not pruned, and its id not
// freed, until that holder is confirmed gone: the holder writes the exit
// copy at the job id's path as it goes, which a later job under the same
// id would read as its own.
func TestHostedJobStoppedDuringItsHolderLaunchStaysUntilTheHolderGoes(t *testing.T) {
	for _, holderGoes := range []bool{false, true} {
		t.Run(fmt.Sprintf("holder goes %v", holderGoes), func(t *testing.T) {
			fx := newHostedFixture(t, time.Second)
			// Retention orders millisecond timestamps, then IDs. Advance a
			// logical clock so later quick jobs cannot tie the stopped job's
			// age and make this test depend on random ID ordering.
			var ticks atomic.Int64
			ticks.Store(time.Now().UnixMilli())
			fx.h.opts.Now = func() time.Time { return time.UnixMilli(ticks.Add(1)) }
			fx.h.opts.MaxHistoryJobs = HostedMaxJobs - 1
			entered, release := make(chan struct{}, 1), make(chan struct{})
			fx.holders.mu.Lock()
			fx.holders.beforeLaunch = func() {
				entered <- struct{}{}
				<-release
			}
			fx.holders.mu.Unlock()
			launched := make(chan HostedView, 1)
			go func() {
				v, _ := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
				launched <- v
			}()
			<-entered
			if err := fx.h.StopOwner("lead"); err != nil {
				t.Fatal(err)
			}
			fx.holders.mu.Lock()
			fx.holders.beforeLaunch = nil
			if !holderGoes {
				fx.holders.stopErr = errors.New("holder busy")
			}
			fx.holders.mu.Unlock()
			close(release)
			v := <-launched
			if v.ID == "" {
				t.Fatal("no view of the stopped job")
			}
			eventuallyExec(t, "the late holder's stop attempt", func() bool {
				fx.holders.mu.Lock()
				defer fx.holders.mu.Unlock()
				return fx.holders.stopCalls > 0
			})
			if holderGoes {
				eventuallyExec(t, "the pin to lift", func() bool {
					fx.h.mu.Lock()
					defer fx.h.mu.Unlock()
					return !fx.h.jobs[v.ID].holderPinned
				})
			}
			// Finished jobs fill the cap; a holder that does not go keeps
			// failing its retried stops meanwhile. For the retired holder,
			// hold its store deletion at a known boundary: launch completion
			// closes done before the exit callback saves and prunes the row.
			deleteEntered, deleteRelease := make(chan struct{}), make(chan struct{})
			releaseDelete := sync.OnceFunc(func() { close(deleteRelease) })
			if holderGoes {
				fx.store.mu.Lock()
				fx.store.duringDelete = func(ids []string) {
					if slices.Contains(ids, v.ID) {
						close(deleteEntered)
						<-deleteRelease
					}
				}
				fx.store.mu.Unlock()
			}
			fx.quickJobs()
			filled := make(chan struct{})
			go func() {
				defer close(filled)
				for i := 0; i < HostedMaxJobs; i++ {
					fx.launchFinished()
				}
			}()
			t.Cleanup(func() {
				releaseDelete()
				waitExecSignal(t, "retention fixture launches joined", filled)
			})
			if holderGoes {
				waitExecSignal(t, "retired holder's row selected for deletion", deleteEntered)
				releaseDelete()
				// Selection removes the resident row before Store.Delete returns.
				// Wait for the durable result, not merely the launch or pin lift.
				eventuallyExec(t, "retired holder's row deleted", func() bool {
					fx.store.mu.Lock()
					defer fx.store.mu.Unlock()
					return slices.Contains(fx.store.deleted, v.ID)
				})
			}
			waitExecSignal(t, "retention fixture filled the history cap", filled)
			fx.store.mu.Lock()
			dropped := slices.Contains(fx.store.deleted, v.ID)
			fx.store.mu.Unlock()
			if dropped == !holderGoes {
				t.Fatalf("dropped %v with the holder gone %v", dropped, holderGoes)
			}
		})
	}
}

// A late holder whose stop failed is retried with backoff until it goes,
// which lifts its job's pin with no further stop asked for.
func TestHostedRetiredHolderStopIsRetriedUntilItGoes(t *testing.T) {
	fx := newFastRetireFixture(t, time.Second)
	t.Cleanup(func() { fx.h.Close() })
	entered, release := make(chan struct{}), make(chan struct{})
	fx.holders.mu.Lock()
	fx.holders.beforeLaunch = func() {
		close(entered)
		<-release
	}
	fx.holders.mu.Unlock()
	launched := make(chan HostedView, 1)
	go func() {
		v, _ := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
		launched <- v
	}()
	<-entered
	if err := fx.h.StopOwner("lead"); err != nil {
		t.Fatal(err)
	}
	fx.holders.mu.Lock()
	fx.holders.beforeLaunch = nil
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()
	close(release)
	v := <-launched
	eventuallyExec(t, "a retried stop", func() bool {
		fx.holders.mu.Lock()
		defer fx.holders.mu.Unlock()
		return fx.holders.stopCalls >= 3
	})
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	eventuallyExec(t, "the pin to lift", func() bool {
		fx.h.mu.Lock()
		defer fx.h.mu.Unlock()
		return !fx.h.jobs[v.ID].holderPinned
	})
}

// Ended jobs waiting for their holders to stop count toward the job cap,
// so pins cannot grow the jobs past it.
func TestHostedPinnedJobsCountTowardTheCap(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	fx.h.mu.Lock()
	for i := 0; i < HostedMaxJobs; i++ {
		id := fmt.Sprintf("exec_pinned-%d", i)
		j := &hostedJob{done: make(chan struct{}), out: fx.h.rings.NewJob(""), holderPinned: true}
		j.row = HostedJobRow{ID: id, Owner: "lead", State: HostedStopped, EndedAt: int64(i + 1)}
		close(j.done)
		fx.h.jobs[id] = j
		fx.h.retentionRefreshLocked(j)
	}
	fx.h.mu.Unlock()
	if _, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true}); err == nil || !strings.Contains(err.Error(), "wait for their holders to stop") {
		t.Fatalf("a launch over %d pinned jobs: %v", HostedMaxJobs, err)
	}
	fx.h.mu.Lock()
	n := len(fx.h.jobs)
	fx.h.mu.Unlock()
	if n != HostedMaxJobs {
		t.Fatalf("jobs = %d, want %d", n, HostedMaxJobs)
	}
}

// The cap counts every id that stays taken together: undeletable dropped
// rows plus pinned ended jobs refuse a launch once they fill it, and bare
// reserved ids count toward live admission independently of finished history.
func TestHostedCapCountsTombstonesPinsAndReservationsTogether(t *testing.T) {
	half := HostedMaxJobs / 2
	t.Run("tombstones and pins", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		fx.store.mu.Lock()
		fx.store.failDelete = true
		fx.store.mu.Unlock()
		fx.h.mu.Lock()
		for i := 0; i < half; i++ {
			fx.h.deleting[fmt.Sprintf("exec_dropped-%d", i)] = &tombstone{}
			id := fmt.Sprintf("exec_pinned-%d", i)
			j := &hostedJob{done: make(chan struct{}), out: fx.h.rings.NewJob(""), holderPinned: true}
			j.row = HostedJobRow{ID: id, Owner: "lead", State: HostedStopped, EndedAt: int64(i + 1)}
			close(j.done)
			fx.h.jobs[id] = j
			fx.h.retentionRefreshLocked(j)
		}
		fx.h.mu.Unlock()
		_, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
		if err == nil || !strings.Contains(err.Error(), "could not be deleted") || !strings.Contains(err.Error(), "wait for their holders to stop") {
			t.Fatalf("a launch over %d undeletable rows and %d pinned jobs: %v", half, half, err)
		}
	})
	t.Run("reservations in the prune", func(t *testing.T) {
		fx := newHostedFixture(t, time.Second)
		fx.quickJobs()
		for i := 0; i < half; i++ {
			fx.launchFinished()
		}
		reserved := half + half/2
		fx.h.mu.Lock()
		for i := 0; i < reserved; i++ {
			fx.h.retiring[fmt.Sprintf("exec_reserved-%d", i)] = 1
		}
		fx.h.mu.Unlock()
		fx.launchFinished()
		fx.h.mu.Lock()
		jobs := len(fx.h.jobs)
		fx.h.mu.Unlock()
		if jobs != half+1 {
			t.Fatalf("finished history was charged to live reservations: %d jobs", jobs)
		}
		fx.h.mu.Lock()
		for i := reserved; i < HostedMaxJobs; i++ {
			fx.h.retiring[fmt.Sprintf("exec_reserved-%d", i)] = 1
		}
		fx.h.mu.Unlock()
		if _, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true}); err == nil {
			t.Fatal("full live reservations admitted a job")
		}
	})
}

// A job stopped while LaunchWith still runs is pinned from the start of
// that launch: admissions meanwhile neither prune it nor free its id, since
// the holder being launched will write the exit copy at that id's path.
func TestHostedJobStoppedInsideItsHolderLaunchIsNotPrunedMeanwhile(t *testing.T) {
	fx := newHostedFixture(t, time.Second)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	fx.holders.mu.Lock()
	fx.holders.beforeLaunch = func() {
		first := false
		once.Do(func() { first = true })
		if first {
			close(entered)
			<-release
		}
	}
	fx.holders.mu.Unlock()
	launched := make(chan HostedView, 1)
	go func() {
		v, _ := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
		launched <- v
	}()
	<-entered
	if err := fx.h.StopOwner("lead"); err != nil {
		t.Fatal(err)
	}
	var id string
	fx.h.mu.Lock()
	for have := range fx.h.jobs {
		id = have
	}
	fx.h.mu.Unlock()
	fx.quickJobs()
	for i := 0; i < HostedMaxJobs; i++ {
		fx.launchFinished()
	}
	fx.h.mu.Lock()
	_, kept := fx.h.jobs[id]
	fx.h.mu.Unlock()
	fx.store.mu.Lock()
	dropped := slices.Contains(fx.store.deleted, id)
	fx.store.mu.Unlock()
	if !kept || dropped {
		t.Fatalf("job %s stopped inside its holder launch: kept %v, row deleted %v", id, kept, dropped)
	}
	close(release)
	if v := <-launched; v.ID != id {
		t.Fatalf("the blocked launch answered job %q, want %q", v.ID, id)
	}
}

// A job stopped right after its admission, before its launch reaches
// LaunchWith, is pinned already: admissions in that window neither prune it
// nor free its id for the holder the launch still starts under it.
func TestHostedJobStoppedBeforeItsHolderLaunchIsNotPrunedMeanwhile(t *testing.T) {
	fx := &hostedFixture{t: t, holders: newFakeExecHolders(), sessions: newFakeExecSessions(), store: newMemHostedStore(), exitDir: t.TempDir()}
	var armed atomic.Bool
	var id string
	var kept, dropped bool
	fx.onRunning = func() {
		if !armed.CompareAndSwap(true, false) {
			return
		}
		fx.h.mu.Lock()
		for have := range fx.h.jobs {
			id = have
		}
		fx.h.mu.Unlock()
		if err := fx.h.StopOwner("lead"); err != nil {
			t.Error(err)
		}
		// It is the oldest finished job by its end: the prune's first pick.
		time.Sleep(5 * time.Millisecond)
		fx.quickJobs()
		for i := 0; i < HostedMaxJobs; i++ {
			fx.launchFinished()
		}
		fx.h.mu.Lock()
		_, kept = fx.h.jobs[id]
		fx.h.mu.Unlock()
		fx.store.mu.Lock()
		dropped = slices.Contains(fx.store.deleted, id)
		fx.store.mu.Unlock()
	}
	fx.open(time.Second)
	armed.Store(true)
	v, _ := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if !kept || dropped {
		t.Fatalf("job %s stopped before its holder launch: kept %v, row deleted %v", id, kept, dropped)
	}
	if v.ID != id {
		t.Fatalf("the launch answered job %q, want %q", v.ID, id)
	}
	eventuallyExec(t, "the late holder's stop to lift the pin", func() bool {
		fx.h.mu.Lock()
		defer fx.h.mu.Unlock()
		j := fx.h.jobs[id]
		return j != nil && !j.holderPinned
	})
}

// A holder that registered but could not be attached fails the launch and
// is stopped, its job pinned (not pruned, its id not drawn) until that stop
// is confirmed.
func TestHostedHolderLaunchThatFailsToAttachStopsTheHolder(t *testing.T) {
	fx := newFastRetireFixture(t, time.Second)
	t.Cleanup(func() { fx.h.Close() })
	fx.holders.mu.Lock()
	fx.holders.attachErr = errors.New("attach refused")
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err == nil || !strings.Contains(err.Error(), "attach refused") {
		t.Fatalf("a launch whose holder did not attach: %+v, %v", v, err)
	}
	fx.holders.mu.Lock()
	fx.holders.attachErr = nil
	var holder string
	for id := range fx.holders.live {
		holder = id
	}
	fx.holders.mu.Unlock()
	eventuallyExec(t, "a stop attempt on the unattached holder", func() bool {
		fx.holders.mu.Lock()
		defer fx.holders.mu.Unlock()
		return fx.holders.stopCalls > 0
	})
	fx.quickJobs()
	for i := 0; i < HostedMaxJobs; i++ {
		fx.launchFinished()
	}
	fx.store.mu.Lock()
	dropped := slices.Contains(fx.store.deleted, v.ID)
	fx.store.mu.Unlock()
	if dropped {
		t.Fatal("the failed job was pruned while its holder still runs")
	}
	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	eventuallyExec(t, "the unattached holder's stop", func() bool { return slices.Contains(fx.holders.stops(), holder) })
	eventuallyExec(t, "the pin to lift", func() bool {
		fx.h.mu.Lock()
		defer fx.h.mu.Unlock()
		j := fx.h.jobs[v.ID]
		return j != nil && !j.holderPinned
	})
}

// A predecessor's holders that a new daemon's start stops keep their exec
// ids reserved until the stop is confirmed: one no job owns keeps its id
// from being drawn, one of an ended job keeps that job from being pruned.
// Once the stops go through, the reservations lift.
func TestHostedStartReservesTheIDsOfHoldersItStops(t *testing.T) {
	prevKey := newExecKey
	t.Cleanup(func() { newExecKey = prevKey })

	fx := newFastRetireFixture(t, 5*time.Second)
	ended, _ := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	_ = fx.h.Close()
	code := 0
	row, _ := fx.store.row(ended.ID)
	row.State, row.ExitCode, row.EndedAt = HostedExited, &code, 1
	_ = fx.store.Put(row)
	fx.holders.mu.Lock()
	fx.holders.live["h-orphan"] = json.RawMessage(`{"kind":"exec","exec_id":"exec_orphan-id"}`)
	fx.holders.stopErr = errors.New("holder busy")
	fx.holders.mu.Unlock()

	fx.open(5 * time.Second)
	t.Cleanup(func() { fx.h.Close() })
	draws := []string{"orphan-id", "fresh-id"}
	newExecKey = func() (string, error) {
		key := draws[0]
		if len(draws) > 1 {
			draws = draws[1:]
		}
		return key, nil
	}
	v, err := fx.launch(context.Background(), nil, HostedLaunch{Async: true})
	if err != nil || v.ID != "exec_fresh-id" {
		t.Fatalf("a launch while the orphan holder is stopped: %q, %v", v.ID, err)
	}
	newExecKey = prevKey
	fx.quickJobs()
	for i := 0; i < HostedMaxJobs; i++ {
		fx.launchFinished()
	}
	fx.store.mu.Lock()
	dropped := slices.Contains(fx.store.deleted, ended.ID)
	fx.store.mu.Unlock()
	if dropped {
		t.Fatal("the ended job whose holder is still being stopped was pruned")
	}

	fx.holders.mu.Lock()
	fx.holders.stopErr = nil
	fx.holders.mu.Unlock()
	eventuallyExec(t, "the reservations to lift", func() bool {
		fx.h.mu.Lock()
		defer fx.h.mu.Unlock()
		return len(fx.h.retiring) == 0
	})
}
