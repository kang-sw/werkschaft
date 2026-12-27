package wstasks

import (
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// taskRig runs a collector on a fake clock, fake timers and fake sources.
type taskRig struct {
	t *testing.T
	c Collector

	mu      sync.Mutex
	now     time.Time
	timers  []*fakeTimer
	sources []*fakeSource
	// armDelay passes on the clock each time a timer is armed or reset, as if
	// the caller were preempted right after it.
	armDelay time.Duration

	// Set before the first request. They run inside the source calls.
	onHost      func(*hostReading)
	onProcesses func() error
}

type fakeTimer struct {
	rig   *taskRig
	due   time.Time
	armed bool
	fire  func()
}

type fakeSource struct {
	rig                   *taskRig
	busy                  atomic.Bool
	hosts, passes, closes atomic.Int32
	ticks                 uint64
}

func newTaskRig(t *testing.T) *taskRig {
	r := &taskRig{t: t, now: epoch}
	r.c.clock = func() time.Time {
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.now
	}
	r.c.after = func(d time.Duration, fire func()) idleTimer {
		r.mu.Lock()
		defer r.mu.Unlock()
		timer := &fakeTimer{rig: r, due: r.now.Add(d), armed: true, fire: fire}
		r.timers = append(r.timers, timer)
		r.now = r.now.Add(r.armDelay)
		return timer
	}
	r.c.open = func() source {
		r.mu.Lock()
		defer r.mu.Unlock()
		s := &fakeSource{rig: r}
		r.sources = append(r.sources, s)
		return s
	}
	return r
}

func (f *fakeTimer) Reset(d time.Duration) bool {
	f.rig.mu.Lock()
	defer f.rig.mu.Unlock()
	was := f.armed
	f.due, f.armed = f.rig.now.Add(d), true
	f.rig.now = f.rig.now.Add(f.rig.armDelay)
	return was
}

func (f *fakeTimer) Stop() bool {
	f.rig.mu.Lock()
	defer f.rig.mu.Unlock()
	was := f.armed
	f.armed = false
	return was
}

// elapse moves the clock and leaves due timers waiting, as if their callbacks
// were late.
func (r *taskRig) elapse(d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.now = r.now.Add(d)
}

// advance moves the clock and runs the timers that are due.
func (r *taskRig) advance(d time.Duration) {
	r.mu.Lock()
	r.now = r.now.Add(d)
	var due []*fakeTimer
	for _, timer := range r.timers {
		if timer.armed && !timer.due.After(r.now) {
			timer.armed = false
			due = append(due, timer)
		}
	}
	r.mu.Unlock()
	for _, timer := range due {
		timer.fire()
	}
}

func (r *taskRig) source(i int) *fakeSource {
	r.t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if i >= len(r.sources) {
		r.t.Fatalf("%d sources, want number %d", len(r.sources), i)
	}
	return r.sources[i]
}

func (r *taskRig) snapshot(processes, history bool) Snapshot {
	r.t.Helper()
	s, err := r.c.Snapshot(processes, history, nil, nil)
	if err != nil {
		r.t.Fatal(err)
	}
	return s
}

func (r *taskRig) wantCalls(hosts, passes int32) {
	r.t.Helper()
	if s := r.source(0); s.hosts.Load() != hosts || s.passes.Load() != passes {
		r.t.Errorf("%d host samples and %d process passes, want %d and %d", s.hosts.Load(), s.passes.Load(), hosts, passes)
	}
}

func (r *taskRig) current() *view {
	r.c.mu.Lock()
	defer r.c.mu.Unlock()
	return r.c.view
}

// use reports calls that overlap or follow Close.
func (s *fakeSource) use() func() {
	if s.busy.Swap(true) {
		s.rig.t.Error("overlapping source calls")
	}
	if s.closes.Load() > 0 {
		s.rig.t.Error("source used after Close")
	}
	return func() { s.busy.Store(false) }
}

func (s *fakeSource) host(now time.Time) hostReading {
	defer s.use()()
	s.hosts.Add(1)
	s.ticks += 100
	r := hostReading{
		aggregate: wsostelemetry.HostSample{At: now, Status: wsostelemetry.StatusOK, MemTotalBytes: 100, MemUsedBytes: 50, MemPct: 50, Disk: true},
		cores:     []cpuTicks{{total: s.ticks, busy: s.ticks / 4}, {total: s.ticks, busy: s.ticks / 2}},
		rx:        s.ticks, tx: s.ticks, networkOK: true,
	}
	if s.rig.onHost != nil {
		s.rig.onHost(&r)
	}
	return r
}

func (s *fakeSource) processes() ([]processReading, error) {
	defer s.use()()
	s.passes.Add(1)
	if s.rig.onProcesses != nil {
		if err := s.rig.onProcesses(); err != nil {
			return nil, err
		}
	}
	return []processReading{proc(os.Getpid(), 1), proc(1<<30, 1)}, nil
}

func (s *fakeSource) Close() error {
	defer s.use()()
	s.closes.Add(1)
	return nil
}

// Gate 1.
func TestTaskCollectorIdle(t *testing.T) {
	r := newTaskRig(t)
	before := runtime.NumGoroutine()
	for range 3600 {
		r.advance(second)
	}
	if after := runtime.NumGoroutine(); after > before {
		t.Errorf("goroutines grew from %d to %d", before, after)
	}
	if r.current() != nil || len(r.sources) != 0 || len(r.timers) != 0 {
		t.Errorf("idle collector has view %v, %d sources, %d timers", r.current(), len(r.sources), len(r.timers))
	}
	r.c.Close()
	if _, err := r.c.Snapshot(false, false, nil, nil); !errors.Is(err, ErrClosed) || len(r.sources) != 0 {
		t.Errorf("after Close: %v with %d sources", err, len(r.sources))
	}
}

// Gate 2.
func TestTaskCollectorSingleFlight(t *testing.T) {
	r := newTaskRig(t)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	r.onProcesses = func() error {
		close(entered)
		<-release
		return nil
	}
	ring := wsostelemetry.NewRing(wsostelemetry.RingBucket, 100)
	ring.Put(wsostelemetry.SeriesPoint{TS: epoch.UnixMilli(), CPUPct: 7})

	const callers = 24
	var hooks atomic.Int32
	answers, errs := make([]Snapshot, callers), make([]error, callers)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			answers[i], errs[i] = r.c.Snapshot(true, i%2 == 0, ring, func() Attribution {
				hooks.Add(1)
				return Attribution{}
			})
		}()
	}
	go func() { wg.Wait(); close(done) }()
	wstestutil.WaitSignal(t, "process pass", entered)
	wstestutil.Wait(t, "all callers to join", func() (bool, string) {
		r.c.mu.Lock()
		defer r.c.mu.Unlock()
		return r.c.view.users == callers, ""
	})
	// The host sample is ready, so a host request does not wait for the pass.
	if s := r.snapshot(false, false); s.Tree != nil {
		t.Error("host request returned a tree")
	}
	// A pass longer than the reuse window still serves everyone who waited.
	r.advance(5 * second)
	unblock()
	wstestutil.WaitSignal(t, "answers", done)

	r.wantCalls(1, 1)
	if hooks.Load() != 1 {
		t.Errorf("%d attribution calls, want 1", hooks.Load())
	}
	for i, s := range answers {
		if errs[i] != nil || s.Tree != answers[0].Tree || s.Tree == nil || s.TS != epoch.UnixMilli() {
			t.Fatalf("caller %d got %+v, %v", i, s, errs[i])
		}
		if (s.History != nil) != (i%2 == 0) {
			t.Errorf("caller %d history %v", i, s.History)
		}
		if s.History != nil && (len(s.History.Aggregate) != 1 || len(s.History.Live) != 1) {
			t.Errorf("caller %d history %+v", i, s.History)
		}
	}
}

func TestTaskCollectorReuse(t *testing.T) {
	r := newTaskRig(t)
	at := func(d time.Duration) int64 { return epoch.Add(d).UnixMilli() }
	for _, step := range []struct {
		advance        time.Duration
		processes      bool
		hosts, passes  int32
		hostTS, treeTS int64
	}{
		{0, false, 1, 0, at(0), 0},
		{600 * time.Millisecond, true, 1, 1, at(0), at(600 * time.Millisecond)},
		{400 * time.Millisecond, false, 1, 1, at(0), 0},
		{time.Millisecond, true, 2, 1, at(1001 * time.Millisecond), at(600 * time.Millisecond)},
		{600 * time.Millisecond, true, 2, 2, at(1001 * time.Millisecond), at(1601 * time.Millisecond)},
		{2 * second, false, 3, 2, at(3601 * time.Millisecond), 0},
	} {
		r.advance(step.advance)
		s := r.snapshot(step.processes, false)
		r.wantCalls(step.hosts, step.passes)
		if s.Host.TS != step.hostTS || (s.Tree != nil) != step.processes || s.Tree != nil && s.Tree.TS != step.treeTS {
			t.Errorf("at %v: host %d, tree %+v, want %+v", r.now.Sub(epoch), s.Host.TS, s.Tree, step)
		}
	}

	// Reuse adds no live point, and old answers never change.
	old := r.snapshot(true, true)
	before, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(r.snapshot(false, true).History.Live); n != 3 {
		t.Errorf("%d live points for 3 host samples", n)
	}
	for range 70 {
		r.advance(2 * second)
		r.snapshot(true, true)
	}
	if after, _ := json.Marshal(old); string(after) != string(before) {
		t.Error("a returned snapshot changed")
	}
	plain, _ := json.Marshal(r.snapshot(false, false))
	for _, key := range []string{"processes", "process_status", "history"} {
		if strings.Contains(string(plain), `"`+key+`"`) {
			t.Errorf("host answer has %q", key)
		}
	}
}

// Gate 3 without work in flight.
func TestTaskCollectorExpiry(t *testing.T) {
	r := newTaskRig(t)
	r.snapshot(true, false)
	r.advance(2 * second)
	if s := r.snapshot(true, true); *s.Host.Cores[0] != 25 || *s.Host.RX != 50 || len(s.History.Live) != 2 || rowOf(t, s.Tree, os.Getpid()).Role != "ws-mcp" {
		t.Errorf("warm snapshot %+v", s)
	}
	r.advance(idleRelease - 1)
	if r.current() == nil {
		t.Fatal("released too early")
	}
	r.snapshot(false, false) // renews the view
	r.advance(idleRelease - 1)
	if r.current() == nil || len(r.timers) != 1 {
		t.Fatalf("a request did not renew the timer, %d timers", len(r.timers))
	}
	// A timer that fired just before a renewal must not release the view.
	r.timers[0].fire()
	if r.current() == nil {
		t.Fatal("a stale timer released the view")
	}
	r.advance(1)
	if r.current() != nil || r.source(0).closes.Load() != 1 {
		t.Fatalf("view %v, %d closes after expiry", r.current(), r.source(0).closes.Load())
	}

	// The next view starts cold.
	s := r.snapshot(true, true)
	if len(s.History.Live) != 1 || s.Host.RX != nil || s.Host.Status["network"] != warming || rowOf(t, s.Tree, os.Getpid()).Status.CPU != warming {
		t.Errorf("after expiry %+v", s)
	}
	r.timers[0].fire()
	if r.current() == nil {
		t.Error("the old timer released the new view")
	}
	r.c.Close()
	r.c.Close()
	if r.current() != nil || r.source(1).closes.Load() != 1 || r.timers[1].armed {
		t.Errorf("view %v, %d closes, timer armed %v after Close", r.current(), r.source(1).closes.Load(), r.timers[1].armed)
	}
	if _, err := r.c.Snapshot(true, true, nil, nil); !errors.Is(err, ErrClosed) || len(r.sources) != 2 {
		t.Errorf("after Close: %v with %d sources", err, len(r.sources))
	}
}

// Gate 3 with work in flight.
func TestTaskCollectorInFlight(t *testing.T) {
	for _, tt := range []struct {
		name     string
		shutdown bool
	}{{"idle", false}, {"shutdown", true}} {
		t.Run(tt.name, func(t *testing.T) {
			r := newTaskRig(t)
			entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(release) }) }
			t.Cleanup(unblock)
			r.onProcesses = func() error {
				close(entered)
				<-release
				return nil
			}
			var late Snapshot
			var lateErr error
			hooked := false
			go func() {
				defer close(done)
				late, lateErr = r.c.Snapshot(true, true, nil, func() Attribution { hooked = true; return Attribution{} })
			}()
			wstestutil.WaitSignal(t, "process pass", entered)

			if tt.shutdown {
				r.c.Close()
			} else {
				r.advance(idleRelease)
			}
			old := r.source(0)
			if r.current() != nil || old.closes.Load() != 0 {
				t.Fatalf("view %v, %d closes during the pass", r.current(), old.closes.Load())
			}
			if !tt.shutdown {
				// A new view does not wait for the old one.
				r.snapshot(false, false)
			}
			next := r.current()
			unblock()
			wstestutil.WaitSignal(t, "late answer", done)

			if old.closes.Load() != 1 || r.current() != next {
				t.Errorf("%d closes, view %p, want 1 and %p", old.closes.Load(), r.current(), next)
			}
			if tt.shutdown {
				if !errors.Is(lateErr, ErrClosed) || hooked || len(r.sources) != 1 {
					t.Errorf("late answer %v, attribution %v, %d sources", lateErr, hooked, len(r.sources))
				}
				return
			}
			if lateErr != nil || late.Tree == nil || late.Tree.Status != measured {
				t.Errorf("late answer %+v, %v", late, lateErr)
			}
			if s := r.snapshot(false, true); next.tree != nil || len(s.History.Live) != 1 || s.Host.TS != epoch.Add(idleRelease).UnixMilli() {
				t.Errorf("new view was changed by the late answer: %+v", s)
			}
			r.c.Close()
			if r.source(1).closes.Load() != 1 {
				t.Error("new source was not closed")
			}
		})
	}
}

// Time may pass between arming the timer and the rest of the request. The
// callback must still find the view idle, or nothing releases it.
func TestTaskCollectorSlowArming(t *testing.T) {
	for _, tt := range []struct {
		name  string
		renew bool
	}{{"open", false}, {"renew", true}} {
		t.Run(tt.name, func(t *testing.T) {
			r := newTaskRig(t)
			if tt.renew {
				r.snapshot(false, false)
				r.advance(5 * second)
			}
			r.armDelay = second
			r.snapshot(false, false)
			r.advance(idleRelease - r.armDelay) // the timer is due now
			if r.current() != nil || r.source(0).closes.Load() != 1 {
				t.Errorf("view %v, %d closes when the timer fired", r.current(), r.source(0).closes.Load())
			}
		})
	}
}

// A request that arrives before a late callback must not revive an idle view.
func TestTaskCollectorLateExpiry(t *testing.T) {
	r := newTaskRig(t)
	r.snapshot(true, false)
	r.elapse(idleRelease - 1)
	r.snapshot(false, false)
	first := r.current()
	if len(r.sources) != 1 {
		t.Fatalf("%d sources before the view was idle", len(r.sources))
	}

	r.elapse(idleRelease)
	s := r.snapshot(true, true)
	next := r.current()
	if next == first || r.source(0).closes.Load() != 1 {
		t.Fatalf("same view %v, %d closes of the idle source", next == first, r.source(0).closes.Load())
	}
	if len(s.History.Live) != 1 || s.Host.RX != nil || rowOf(t, s.Tree, os.Getpid()).Status.CPU != warming {
		t.Errorf("the idle view's state was reused: %+v", s)
	}
	r.timers[0].fire()
	if r.current() != next || r.source(0).closes.Load() != 1 || r.source(1).closes.Load() != 0 {
		t.Errorf("the late callback changed view %p to %p", next, r.current())
	}
}

// Replacing an idle view leaves its source open for the request still in it.
func TestTaskCollectorLateExpiryInFlight(t *testing.T) {
	r := newTaskRig(t)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
	var once sync.Once
	unblock := func() { once.Do(func() { close(release) }) }
	t.Cleanup(unblock)
	r.onProcesses = func() error {
		close(entered)
		<-release
		return nil
	}
	var lateErr error
	go func() {
		defer close(done)
		_, lateErr = r.c.Snapshot(true, false, nil, nil)
	}()
	wstestutil.WaitSignal(t, "process pass", entered)

	old := r.source(0)
	r.elapse(idleRelease)
	answered := make(chan struct{})
	var nextErr error
	go func() {
		defer close(answered)
		_, nextErr = r.c.Snapshot(false, false, nil, nil)
	}()
	// A request that revived the old view would wait for the blocked pass.
	wstestutil.WaitSignal(t, "answer from a new view", answered)
	next := r.current()
	if nextErr != nil {
		t.Fatal(nextErr)
	}
	if len(r.sources) != 2 || old.closes.Load() != 0 {
		t.Fatalf("%d sources, %d closes during the pass", len(r.sources), old.closes.Load())
	}
	unblock()
	wstestutil.WaitSignal(t, "late answer", done)
	if lateErr != nil || old.closes.Load() != 1 || r.current() != next {
		t.Errorf("late answer %v, %d closes, view %p, want %p", lateErr, old.closes.Load(), r.current(), next)
	}
}

func TestTaskCollectorProcessFailure(t *testing.T) {
	r := newTaskRig(t)
	var fail error
	r.onProcesses = func() error { return fail }
	hooks := 0
	next := func() *Tree {
		t.Helper()
		s, err := r.c.Snapshot(true, false, nil, func() Attribution { hooks++; return Attribution{} })
		if err != nil {
			t.Fatal(err)
		}
		if s.Host.Status["memory"] != measured {
			t.Errorf("host status %v", s.Host.Status)
		}
		return s.Tree
	}
	if tree := next(); tree.Status != measured || len(tree.Processes) != 2 || tree.Attribution != "complete" {
		t.Fatalf("first tree %+v", tree)
	}
	for _, tt := range []struct {
		err    error
		status string
	}{{os.ErrPermission, failed}, {os.ErrPermission, failed}, {errors.ErrUnsupported, unsupported}} {
		r.advance(2 * second)
		fail = tt.err
		tree := next()
		if tree.Status != tt.status || tree.Processes == nil || len(tree.Processes) != 0 || tree.Total != 0 ||
			tree.Attribution != "degraded" || tree.TS != r.now.UnixMilli() {
			t.Errorf("%v: %+v", tt.err, tree)
		}
		if next() != tree {
			t.Errorf("%v: a failed pass was not reused", tt.err)
		}
	}
	r.wantCalls(4, 4)
	if hooks != 1 {
		t.Errorf("%d attribution calls, want 1", hooks)
	}
	fail = nil
	r.advance(2 * second)
	if tree := next(); tree.Status != measured || len(tree.Processes) != 2 {
		t.Errorf("recovered tree %+v", tree)
	}
	// Without the hook the tree says that attribution is incomplete.
	r.advance(2 * second)
	if tree := r.snapshot(true, false).Tree; tree.Attribution != "degraded" || tree.Status != measured {
		t.Errorf("tree without a hook %+v", tree)
	}
}

// The zero value uses the real clock, timer and source.
func TestTaskCollectorNative(t *testing.T) {
	var c Collector
	t.Cleanup(c.Close)
	s, err := c.Snapshot(true, true, nil, func() Attribution { return Attribution{} })
	if err != nil {
		t.Fatal(err)
	}
	if s.Host.OS != runtime.GOOS || s.Host.CoreCount < 1 || s.Host.Status["memory"] != measured || s.Host.Status["cpu"] != warming {
		t.Errorf("host %+v", s.Host)
	}
	if s.Tree.Status != measured || rowOf(t, s.Tree, os.Getpid()).Role != "ws-mcp" {
		t.Errorf("tree status %q", s.Tree.Status)
	}
	if _, err := json.Marshal(s); err != nil {
		t.Error(err)
	}
	c.Close()
	if _, err := c.Snapshot(false, false, nil, nil); !errors.Is(err, ErrClosed) {
		t.Errorf("after Close: %v", err)
	}
}
