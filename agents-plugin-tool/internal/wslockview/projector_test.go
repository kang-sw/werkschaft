package wslockview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeObserver struct {
	capacity   int
	attempts   []wslock.Attempt
	reaped     []string
	beforeReap func()
}

func (f *fakeObserver) Snapshot(context.Context) (wslock.Snapshot, error) {
	return wslock.Snapshot{Capacity: f.capacity, Attempts: f.attempts}, nil
}
func (f *fakeObserver) ReapIfDead(_ context.Context, id string) (bool, error) {
	if f.beforeReap != nil {
		f.beforeReap()
	}
	f.reaped = append(f.reaped, id)
	kept := []wslock.Attempt{}
	dead := false
	for _, a := range f.attempts {
		if a.ID == id && a.Liveness == wslock.Dead {
			dead = true
			continue
		}
		kept = append(kept, a)
	}
	f.attempts = kept
	return dead, nil
}
func (f *fakeObserver) Close() error                        { return nil }
func (f *fakeObserver) Fence(context.Context, string) error { return nil }
func fixture(t *testing.T) (*Projector, *fakeObserver) {
	t.Helper()
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "build"), 0700); err != nil {
		t.Fatal(err)
	}
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := p.Close(); err != nil {
			t.Error(err)
		}
	})
	f := &fakeObserver{}
	p.lanes["build"] = f
	return p, f
}
func TestProjectionJoinsCountsAndRevision(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{
		{ID: "holder", Phase: "held", Liveness: wslock.Alive},
		{ID: "waiter", Phase: "waiting", Liveness: wslock.Alive, Position: 1},
		{ID: "unknown", Phase: "waiting", Liveness: wslock.Unknown, Position: 2},
	}
	p.Track("holder", execjob.LockMeta{ExecID: "job", Owner: "session", Lane: "BUILD", ETA: "1m"})
	if err := p.Wake(WakeMeta{Domain: "waiter", Lane: "build", Profile: "external", Notice: "exclusive", Remote: []byte(`{"host":"remote"}`)}); err != nil {
		t.Fatal(err)
	}
	s, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lanes) != 1 || s.Lanes[0].Holders[0].ExecID != "job" || s.Lanes[0].Holders[0].Owner != "session" {
		t.Fatal(s)
	}
	if a := s.Lanes[0].Waiters[0]; !a.External || a.Owner != "unknown external" || a.Notice != "exclusive" {
		t.Fatal(a)
	}
	n, k, q := p.Counts()
	if n != 1 || k != 1 || q != 2 {
		t.Fatal(n, k, q)
	}
	if state, pos := p.Status("BUILD", "waiter"); state != "queued" || pos != 1 {
		t.Fatal(state, pos)
	}
	if state, pos := p.Status("build", "holder"); state != "running" || pos != 0 {
		t.Fatal(state, pos)
	}
	rev := p.Revision()
	for i := 0; i < 10; i++ {
		if err = p.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	if rev != p.Revision() {
		t.Fatal("unchanged view bumped revision")
	}
	s.Lanes[0].Holders[0].Owner = "mutated"
	s.Lanes[0].Waiters[0].Remote[0] = 'x'
	s, err = p.State()
	if err != nil || s.Lanes[0].Holders[0].Owner != "session" || s.Lanes[0].Waiters[0].Remote[0] != '{' {
		t.Fatal(s, err)
	}
	f.attempts = nil
	if err = p.Refresh(); err != nil {
		t.Fatal(err)
	}
	if len(p.wakes) != 0 {
		t.Fatal("absent domain wake retained")
	}
	if p.Revision() != rev+1 {
		t.Fatal("missing change revision")
	}
}
func TestUntrackReapsBeforeForgetting(t *testing.T) {
	for _, live := range []wslock.Liveness{wslock.Dead, wslock.Alive, wslock.Unknown} {
		t.Run(map[wslock.Liveness]string{wslock.Dead: "dead", wslock.Alive: "alive", wslock.Unknown: "unknown"}[live], func(t *testing.T) {
			p, f := fixture(t)
			f.attempts = []wslock.Attempt{{ID: "domain", Phase: "held", Liveness: live}}
			p.Track("domain", execjob.LockMeta{Lane: "build", Owner: "session"})
			f.beforeReap = func() {
				if _, ok := p.own["domain"]; !ok {
					t.Error("forgot metadata before reap")
				}
			}
			rev := p.Revision()
			p.Untrack("domain")
			if len(f.reaped) != 1 || f.reaped[0] != "domain" {
				t.Fatal(f.reaped)
			}
			if _, ok := p.own["domain"]; ok {
				t.Fatal("retained hosted metadata")
			}
			s, err := p.State()
			if err != nil {
				t.Fatal(err)
			}
			if live == wslock.Dead {
				if len(s.Lanes) != 0 {
					t.Fatal(s)
				}
			} else {
				if len(s.Lanes) != 1 || !s.Lanes[0].Holders[0].External {
					t.Fatal(s)
				}
			}
			if p.Revision() <= rev {
				t.Fatal("lifecycle did not refresh")
			}
		})
	}
}
func TestHeldLaneSteadyStateNoOpensOrReads(t *testing.T) {
	root := t.TempDir()
	lane, err := wslock.New(filepath.Join(root, "build"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer lane.Close()
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, err = p.State(); err != nil {
		t.Fatal(err)
	}
	observer := p.lanes["build"].(*wslock.Lock)
	before := observer.CountFileIO()
	rev := p.Revision()
	for i := 0; i < 100; i++ {
		if _, err = p.State(); err != nil {
			t.Fatal(err)
		}
	}
	after := observer.CountFileIO()
	if after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatal(before, after)
	}
	if rev != p.Revision() {
		t.Fatal("idle revision changed")
	}
	if err = p.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = p.State(); err != os.ErrClosed {
		t.Fatal(err)
	}
}

type countingCloseObserver struct {
	observer
	closes   int
	closeErr error
}

func (o *countingCloseObserver) Close() error {
	o.closes++
	return errors.Join(o.observer.Close(), o.closeErr)
}

func TestRemovedLaneObserverEvictionAndRecreation(t *testing.T) {
	p, f := fixture(t)
	removed := &countingCloseObserver{observer: f}
	p.lanes["build"] = removed
	if err := os.Mkdir(filepath.Join(p.root, "retained"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	retained := p.lanes["retained"].(*wslock.Lock)
	before := retained.CountFileIO()
	if err := os.Remove(filepath.Join(p.root, "build")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if err := p.Refresh(); err != nil {
			t.Fatal(err)
		}
	}
	if p.lanes["build"] != nil || removed.closes != 1 {
		t.Fatalf("obsolete observer retained or closed repeatedly: cached=%v closes=%d", p.lanes["build"], removed.closes)
	}
	if after := retained.CountFileIO(); p.lanes["retained"] != retained || after.Opens != before.Opens || after.Reads != before.Reads {
		t.Fatalf("retained observer reopened or reread: before=%+v after=%+v", before, after)
	}
	if err := os.Mkdir(filepath.Join(p.root, "build"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	fresh, ok := p.lanes["build"].(*wslock.Lock)
	if !ok {
		t.Fatalf("recreated lane did not open a fresh observer: %T", p.lanes["build"])
	}
	if _, err := fresh.Snapshot(context.Background()); err != nil {
		t.Fatal(err)
	}
	recreated := &countingCloseObserver{observer: fresh}
	p.lanes["build"] = recreated
	for i := 0; i < 2; i++ {
		if err := p.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if removed.closes != 1 || recreated.closes != 1 {
		t.Fatalf("close ownership: removed=%d recreated=%d", removed.closes, recreated.closes)
	}
}

func TestRemovedLaneObserverListingFailurePreservesObservers(t *testing.T) {
	for _, failure := range []string{"seek", "read-dir"} {
		t.Run(failure, func(t *testing.T) {
			p, f := fixture(t)
			cached := &countingCloseObserver{observer: f}
			p.lanes["build"] = cached
			if err := p.Refresh(); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(p.root, "build")); err != nil {
				t.Fatal(err)
			}
			// A regular file permits Seek but rejects ReadDir on every platform.
			bad, err := os.CreateTemp(t.TempDir(), "listing")
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = bad.Close() })
			if failure == "seek" {
				if err := bad.Close(); err != nil {
					t.Fatal(err)
				}
			}
			original := p.directory
			p.directory = bad
			t.Cleanup(func() { p.directory = original })
			listings := p.rootListings
			if err := p.Refresh(); err == nil {
				t.Fatal("failed listing returned success")
			}
			if failure == "read-dir" && p.rootListings != listings+1 {
				t.Fatal("fixture did not reach ReadDir")
			}
			if p.lanes["build"] != cached || cached.closes != 0 {
				t.Fatalf("failed listing evicted observer: cached=%v closes=%d", p.lanes["build"], cached.closes)
			}
			p.directory = original
			if err := p.Refresh(); err != nil {
				t.Fatal(err)
			}
			if p.lanes["build"] != nil || cached.closes != 1 {
				t.Fatal("authoritative retry did not clean up observer")
			}
		})
	}
}

func TestRemovedLaneObserverCloseErrorsPreserveHealthyProjection(t *testing.T) {
	p, f := fixture(t)
	f.attempts = []wslock.Attempt{
		{ID: "holder", Phase: "held", Liveness: wslock.Alive},
		{ID: "waiter", Phase: "waiting", Liveness: wslock.Alive, Position: 1},
	}
	obsolete := []*countingCloseObserver{}
	for _, name := range []string{"old-a", "old-b"} {
		if err := os.Mkdir(filepath.Join(p.root, name), 0700); err != nil {
			t.Fatal(err)
		}
		o := &countingCloseObserver{observer: &fakeObserver{attempts: []wslock.Attempt{{ID: name, Phase: "held", Liveness: wslock.Alive}}}}
		p.lanes[name] = o
		obsolete = append(obsolete, o)
	}
	obsolete[0].closeErr = errors.New("cleanup failed")
	if err := p.Refresh(); err != nil {
		t.Fatal(err)
	}
	rev, hudRev := p.Revision(), p.HUDLockRevision()
	for _, name := range []string{"old-a", "old-b"} {
		if err := os.Remove(filepath.Join(p.root, name)); err != nil {
			t.Fatal(err)
		}
	}
	if err := p.Refresh(); err != nil || p.lastErr != nil {
		t.Fatalf("cleanup poisoned refresh: err=%v lastErr=%v", err, p.lastErr)
	}
	for _, o := range obsolete {
		if o.closes != 1 {
			t.Fatalf("obsolete observer close count=%d", o.closes)
		}
	}
	if len(p.lanes) != 1 || p.lanes["build"] != f || len(p.state.Lanes) != 1 || p.state.Lanes[0].Name != "build" || p.Revision() != rev+1 {
		t.Fatalf("healthy projection not committed: %+v", p.state)
	}
	hudChangesDomains(t, p, hudRev, "old-a", "old-b")
	hosts := p.CachedLockHosts([]string{"remote"}, p.now)
	if !hosts[0].Fresh || hosts[0].Running != 1 || hosts[0].Waiting != 1 {
		t.Fatalf("healthy host observation unavailable: %+v", hosts)
	}
	if q := p.CachedLockQueue("", "build", "waiter"); q.State != "queued" || !q.ObservedWaiting || q.Position != 1 {
		t.Fatalf("healthy queue observation unavailable: %+v", q)
	}
	if err := p.Refresh(); err != nil || p.Revision() != rev+1 {
		t.Fatalf("unchanged refresh changed revision: %v", err)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	for _, o := range obsolete {
		if o.closes != 1 {
			t.Fatal("Projector.Close retried detached observer")
		}
	}
}

func TestRemovedLaneObserverSweepPrecedesSnapshotFailure(t *testing.T) {
	p, f := fixture(t)
	removed := &countingCloseObserver{observer: &fakeObserver{}}
	p.lanes["obsolete"] = removed
	failure := errors.New("retained snapshot failed")
	retained := &hudChangesFailObserver{fakeObserver: *f, err: failure}
	p.lanes["build"] = retained
	if err := p.Refresh(); !errors.Is(err, failure) || !errors.Is(p.lastErr, failure) {
		t.Fatalf("retained snapshot failure lost: err=%v lastErr=%v", err, p.lastErr)
	}
	if p.lanes["obsolete"] != nil || removed.closes != 1 || p.lanes["build"] != retained {
		t.Fatalf("snapshot failure bypassed sweep: lanes=%v closes=%d", p.lanes, removed.closes)
	}
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	if removed.closes != 1 {
		t.Fatal("Projector.Close retried detached observer")
	}
}

func TestDomainFixture(t *testing.T) {
	if os.Getenv("WSLOCKVIEW_FIXTURE") != "1" {
		return
	}
	if err := wslock.InitializeSupervisor(); err != nil {
		os.Exit(2)
	}
	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}
func TestActivePeerCachingAndDeadReap(t *testing.T) {
	d := realViewDomain(t)
	root := t.TempDir()
	controller, err := wslock.New(filepath.Join(root, "build"), wslock.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer controller.Close()
	lease, err := controller.Acquire(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Release()
	p, err := New(root)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	id := d.Identity().Domain
	p.Track(id, execjob.LockMeta{Lane: "build", Owner: "session"})
	observer := p.lanes["build"].(*wslock.Lock)
	before := observer.CountFileIO()
	for i := 0; i < 20; i++ {
		if _, err = p.State(); err != nil {
			t.Fatal(err)
		}
	}
	after := observer.CountFileIO()
	if before.Opens != after.Opens || before.Reads != after.Reads {
		t.Fatal(before, after)
	}
	p.Untrack(id)
	if d.Probe() != wslock.Alive {
		t.Fatal("live domain fenced")
	}
	p.Track(id, execjob.LockMeta{Lane: "build", Owner: "session"})
	if err = d.Fence(context.Background()); err != nil {
		t.Fatal(err)
	}
	// Observe exit through the public lifecycle instead of cmd.Wait: on
	// Unix the domain waiter reaps, on Windows Probe reports the exited
	// handle and the helper cleanup performs the sole caller-owned Wait.
	wstestutil.Wait(t, "supervisor dead", func() (bool, string) {
		liveness := d.Probe()
		return liveness == wslock.Dead, fmt.Sprint(liveness)
	})
	p.Untrack(id)
	s, err := p.State()
	if err != nil || len(s.Lanes) != 0 {
		t.Fatal(s, err)
	}
}

func TestProjectionWave2aMultiSlotPriorityAndCopy(t *testing.T) {
	p, f := fixture(t)
	f.capacity = 3
	f.attempts = []wslock.Attempt{
		{ID: "h0", Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityUser},
		{ID: "h1", Phase: "held", Liveness: wslock.Alive, Capacity: 3, Slot: 1, Slots: []int{1}},
		{ID: "w0", Phase: "waiting", Liveness: wslock.Alive, Position: 1, Capacity: 3, Exclusive: true, Priority: wslock.PriorityUser},
	}
	p.Track("h0", execjob.LockMeta{ExecID: "exec_h0", Owner: "lead", Lane: "build", Priority: wslock.PriorityUser, JobBreakaway: true})
	if err := p.Wake(WakeMeta{Domain: "h0", Lane: "build", Notice: "wslock: job_breakaway enabled", Capacity: 3, Slot: 0, Slots: []int{0}, Priority: wslock.PriorityUser}); err != nil {
		t.Fatal(err)
	}
	s, err := p.State()
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Lanes) != 1 || s.Lanes[0].Capacity != 3 || len(s.Lanes[0].Holders) != 2 || len(s.Lanes[0].Waiters) != 1 {
		t.Fatalf("%+v", s)
	}
	h0, h1, w0 := s.Lanes[0].Holders[0], s.Lanes[0].Holders[1], s.Lanes[0].Waiters[0]
	if h0.ID != "h0" || h0.Capacity != 3 || h0.Slot != 0 || len(h0.Slots) != 1 || h0.Slots[0] != 0 || h0.Priority != wslock.PriorityUser || !h0.JobBreakaway {
		t.Fatalf("h0 = %+v", h0)
	}
	if h1.ID != "h1" || h1.Slot != 1 || len(h1.Slots) != 1 || h1.Slots[0] != 1 || h1.JobBreakaway {
		t.Fatalf("h1 = %+v", h1)
	}
	if w0.ID != "w0" || !w0.Exclusive || w0.Priority != wslock.PriorityUser {
		t.Fatalf("w0 = %+v", w0)
	}
	// Caller mutation of returned Slots must not alias the cached snapshot.
	s.Lanes[0].Holders[0].Slots[0] = 99
	s2, err := p.State()
	if err != nil || s2.Lanes[0].Holders[0].Slots[0] != 0 {
		t.Fatalf("Slots aliased cache: %+v %v", s2, err)
	}
}

// Untrack can run while the killed supervisor is still alive or unknown.
// A later read must retry cleanup after OS death without requiring another stop.
func TestUntrackRetriesReapAfterSupervisorExit(t *testing.T) {
	for _, initial := range []wslock.Liveness{wslock.Alive, wslock.Unknown} {
		t.Run(fmt.Sprint(initial), func(t *testing.T) {
			p, f := fixture(t)
			f.attempts = []wslock.Attempt{{ID: "retired", Phase: "held", Liveness: initial}}
			p.Track("retired", execjob.LockMeta{Lane: "build"})
			p.Untrack("retired")
			if len(f.reaped) != 1 || len(f.attempts) != 1 {
				t.Fatalf("premature cleanup: reaped=%v attempts=%v", f.reaped, f.attempts)
			}
			f.attempts[0].Liveness = wslock.Dead
			state, err := p.State()
			if err != nil || len(state.Lanes) != 0 || len(p.reapPending) != 0 {
				t.Fatalf("retired domain remained: state=%+v pending=%v err=%v", state, p.reapPending, err)
			}
			if len(f.reaped) != 2 {
				t.Fatalf("cleanup was not retried: %v", f.reaped)
			}
		})
	}
}
