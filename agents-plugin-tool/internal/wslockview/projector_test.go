package wslockview

import (
	"bufio"
	"context"
	"fmt"
	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wstestutil"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/kang-sw/devenv/internal/execjob"
	"github.com/kang-sw/devenv/internal/wslock"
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
	cmd := exec.Command(os.Args[0], "-test.run=^TestDomainFixture$")
	cmd.Env = append(os.Environ(), "WSLOCKVIEW_FIXTURE=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	d, err := wslock.StartDomain(cmd, uuid.NewString())
	if err != nil {
		t.Fatal(err)
	}
	joined := false
	t.Cleanup(func() {
		_ = d.Fence(context.Background())
		_ = input.Close()
		if !joined {
			_ = cmd.Wait()
		}
		_ = d.Close()
	})
	ready := make(chan struct{})
	var line string
	var readErr error
	go func() { line, readErr = bufio.NewReader(output).ReadString('\n'); close(ready) }()
	wstestutil.WaitSignal(t, "supervisor ready", ready)
	if readErr != nil || line != "ready\n" {
		t.Fatal(line, readErr)
	}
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
	_ = cmd.Wait()
	joined = true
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
