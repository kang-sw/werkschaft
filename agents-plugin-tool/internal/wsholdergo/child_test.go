package wsholdergo

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	timers map[*fakeTimer]bool
}
type fakeTimer struct {
	clock  *fakeClock
	due    time.Time
	f      func()
	active bool
}

func newClock() *fakeClock {
	return &fakeClock{now: time.Unix(1000, 0), timers: make(map[*fakeTimer]bool)}
}
func (c *fakeClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *fakeClock) AfterFunc(d time.Duration, f func()) Timer {
	c.mu.Lock()
	defer c.mu.Unlock()
	t := &fakeTimer{c, c.now.Add(d), f, true}
	c.timers[t] = true
	return t
}
func (t *fakeTimer) Stop() bool {
	t.clock.mu.Lock()
	defer t.clock.mu.Unlock()
	v := t.active
	t.active = false
	delete(t.clock.timers, t)
	return v
}
func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
	for {
		c.mu.Lock()
		var next *fakeTimer
		for t := range c.timers {
			if !t.due.After(c.now) && (next == nil || t.due.Before(next.due)) {
				next = t
			}
		}
		if next != nil {
			next.active = false
			delete(c.timers, next)
		}
		c.mu.Unlock()
		if next == nil {
			return
		}
		next.f()
	}
}
func (c *fakeClock) count() int { c.mu.Lock(); defer c.mu.Unlock(); return len(c.timers) }

type fakeInput struct {
	mu       sync.Mutex
	data     []byte
	closed   bool
	maxWrite int
}

func (p *fakeInput) Write(b []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return 0, io.ErrClosedPipe
	}
	n := len(b)
	if p.maxWrite > 0 && n > p.maxWrite {
		n = p.maxWrite
	}
	p.data = append(p.data, b[:n]...)
	return n, nil
}
func (p *fakeInput) Close() error { p.mu.Lock(); p.closed = true; p.mu.Unlock(); return nil }

type fakeProcess struct {
	in                   fakeInput
	out, errout          *io.PipeReader
	outWriter, errWriter *io.PipeWriter
	wait                 chan struct{}
	waitEntered          chan struct{}
	closed               chan struct{}
	once                 sync.Once
	waits, closes        atomic.Int32
	mu                   sync.Mutex
	signalErr            error
	closeErr             error
	cleanupReady         chan struct{}
	signals              []string
}

func newProcess() *fakeProcess {
	o, ow := io.Pipe()
	e, ew := io.Pipe()
	return &fakeProcess{out: o, outWriter: ow, errout: e, errWriter: ew, wait: make(chan struct{}), waitEntered: make(chan struct{}), closed: make(chan struct{}), cleanupReady: make(chan struct{})}
}
func (p *fakeProcess) PID() int              { return 42 }
func (p *fakeProcess) Stdin() io.WriteCloser { return &p.in }
func (p *fakeProcess) Stdout() io.ReadCloser { return p.out }
func (p *fakeProcess) Stderr() io.ReadCloser { return p.errout }
func (p *fakeProcess) Wait() ExitStatus {
	p.waits.Add(1)
	close(p.waitEntered)
	<-p.wait
	return ExitStatus{Code: 0}
}
func (p *fakeProcess) finish() {
	p.once.Do(func() { p.outWriter.Close(); p.errWriter.Close(); close(p.wait) })
}
func (p *fakeProcess) SignalTree(s string) error {
	p.mu.Lock()
	p.signals = append(p.signals, s)
	err := p.signalErr
	p.mu.Unlock()
	if err == nil {
		p.finish()
	}
	return err
}
func (p *fakeProcess) Close() error {
	p.closes.Add(1)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closeErr != nil {
		return p.closeErr
	}
	select {
	case <-p.closed:
	default:
		close(p.closed)
	}
	return nil
}
func (p *fakeProcess) CleanupReady() <-chan struct{} { return p.cleanupReady }

func endpoint() Endpoint {
	return Endpoint{ID: "0123456789abcdef0123456789abcdef", Kind: "core", ProtocolVersion: 1, BinaryHash: fmt.Sprintf("%064x", 1), Token: fmt.Sprintf("%064x", 2)}
}
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 0))
	t.Cleanup(cancel)
	return ctx
}
func testService(t *testing.T, o Options) *Service {
	t.Helper()
	if o.Endpoint.ID == "" {
		o.Endpoint = endpoint()
	}
	s, err := NewService(o)
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ready := make(chan struct{})
	original := s.opts.Hooks.Ready
	s.opts.Hooks.Ready = func(ctx context.Context, e Endpoint) error {
		if original != nil {
			if err := original(ctx, e); err != nil {
				return err
			}
		}
		close(ready)
		return nil
	}
	ended := make(chan struct{})
	var serveErr error
	go func() { serveErr = s.Serve(context.Background(), ln); close(ended) }()
	t.Cleanup(func() {
		zero := int64(0)
		go s.Shutdown(context.Background(), ShutdownOptions{&zero})
		wstestutil.WaitSignal(t, "service cleanup", ended)
		if serveErr != nil {
			t.Error(serveErr)
		}
	})
	wstestutil.WaitSignal(t, "service ready", ready)
	wstestutil.Wait(t, "initial timer armed", func() (bool, string) { s.mu.Lock(); defer s.mu.Unlock(); return !s.idleAt.IsZero(), s.state })
	return s
}
func testClient(t *testing.T, s *Service) *Client {
	t.Helper()
	c, err := Dial(testContext(t), s.Endpoint())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}
func fakeSpec(t *testing.T, id string) SpawnSpec {
	t.Helper()
	return SpawnSpec{ChildID: id, Kind: "exec", Cwd: t.TempDir(), Argv: []string{"fixture"}, Env: []string{}}
}
func reserveSpec(t *testing.T, s *Service) SpawnSpec {
	t.Helper()
	id, err := s.reserve()
	if err != nil {
		t.Fatal(err)
	}
	return fakeSpec(t, id)
}
func waitState(t *testing.T, s *Service, id, state string) Status {
	t.Helper()
	var v Status
	wstestutil.Wait(t, "child "+state, func() (bool, string) {
		var err error
		v, err = s.status(id)
		return err == nil && v.State == state, fmt.Sprintf("%+v %v", v, err)
	})
	return v
}
func code(t *testing.T, err error, want string) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != want {
		t.Fatalf("error=%v, want %s", err, want)
	}
}

func TestSpawnValidationDedupAndHighWater(t *testing.T) {
	clock := newClock()
	p := newProcess()
	var starts atomic.Int32
	s := testService(t, Options{Clock: clock, Limits: Limits{TerminalEntries: 1}, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { starts.Add(1); return p, nil })})
	spec := reserveSpec(t, s)
	badSpec := spec
	badSpec.Env = nil
	_, err := s.spawn(testContext(t), nil, badSpec)
	code(t, err, "validation")
	if starts.Load() != 0 {
		t.Fatal("invalid spec admitted")
	}
	spec.Env = []string{"Z=2", "A=1"}
	spec.Session = []byte(`{ "b":2,"a":1 }`)
	v, err := s.spawn(testContext(t), nil, spec)
	if err != nil {
		t.Fatal(err)
	}
	duplicate := spec
	duplicate.Env = []string{"A=1", "Z=2"}
	duplicate.Session = []byte(`{"a":1,"b":2}`)
	if _, err = s.spawn(testContext(t), nil, duplicate); err != nil {
		t.Fatal(err)
	}
	duplicate.Argv = []string{"different"}
	_, err = s.spawn(testContext(t), nil, duplicate)
	code(t, err, "id_conflict")
	if starts.Load() != 1 || v.AttachmentEpoch != 1 {
		t.Fatalf("starts=%d status=%+v", starts.Load(), v)
	}
	p.finish()
	waitState(t, s, spec.ChildID, "exited")
	if err = s.ack(spec.ChildID); err != nil {
		t.Fatal(err)
	}
	if err = s.ack(spec.ChildID); err != nil {
		t.Fatal(err)
	}
	// A failed second launch evicts the first result, but cannot recycle its ID.
	s.opts.Starter = StartFunc(func(context.Context, SpawnSpec) (Process, error) { return nil, errors.New("failure") })
	second := reserveSpec(t, s)
	if _, err = s.spawn(testContext(t), nil, second); err != nil {
		t.Fatal(err)
	}
	waitState(t, s, second.ChildID, "exited")
	_, err = s.spawn(testContext(t), nil, spec)
	code(t, err, "result_expired")
	var typed *Error
	errors.As(err, &typed)
	if !typed.Uncertain {
		t.Fatal("expired outcome was not uncertain")
	}
	if p.waits.Load() != 1 || p.closes.Load() != 1 {
		t.Fatalf("waits=%d closes=%d", p.waits.Load(), p.closes.Load())
	}
}

// TestLaunchFailureRecordsStarterDetail: a child whose Starter refused ends
// with the refusal as the launch failure's Detail, in the spawn's status and
// in the terminal event on the wire.
func TestLaunchFailureRecordsStarterDetail(t *testing.T) {
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return nil, errors.New("starter refused") })})
	c := testClient(t, s)
	log := collect(t, c)
	spec := reserveSpec(t, s)
	v, err := c.Spawn(testContext(t), spec)
	if err != nil {
		t.Fatal(err)
	}
	if v.State != "exited" || v.Exit == nil || v.Exit.Code != -1 || v.Exit.Reason != "launch_failed" {
		t.Fatalf("spawn status = %+v", v)
	}
	if v.Exit.Detail != "starter refused" {
		t.Fatalf("spawn exit detail = %q", v.Exit.Detail)
	}
	events := log.waitExit(t, spec.ChildID)
	var exit *ExitStatus
	for _, e := range events {
		if e.Op == "exit" {
			exit = e.Exit
		}
	}
	if exit == nil || exit.Reason != "launch_failed" || exit.Detail != "starter refused" {
		t.Fatalf("terminal event exit = %+v", exit)
	}
}

func TestIdleExitSpawnRace(t *testing.T) {
	t.Run("spawn wins idle fence", func(t *testing.T) {
		clock := newClock()
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		s := testService(t, Options{Clock: clock, Hooks: Hooks{BeforeIdleFence: func() { once.Do(func() { close(entered); <-release }) }}})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(release) }) })
		advanced := make(chan struct{})
		go func() { clock.Advance(DefaultIdleGrace); close(advanced) }()
		wstestutil.WaitSignal(t, "idle fence reached", entered)
		id, err := s.reserve()
		if err != nil {
			t.Fatal(err)
		}
		releaseOnce.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "clock callback completed", advanced)
		if s.State() != "accepting" {
			t.Fatal("admitted reservation lost idle race")
		}
		clock.Advance(20 * time.Second)
		_, err = s.status(id)
		code(t, err, "result_expired")
		clock.Advance(DefaultIdleGrace)
		wstestutil.WaitSignal(t, "idle exit", s.Done())
	})
	t.Run("drain wins", func(t *testing.T) {
		clock := newClock()
		s := testService(t, Options{Clock: clock})
		clock.Advance(DefaultIdleGrace)
		wstestutil.WaitSignal(t, "idle exit", s.Done())
		_, err := s.reserve()
		code(t, err, "draining")
	})
	t.Run("pending OS launch counts", func(t *testing.T) {
		clock := newClock()
		p := newProcess()
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { close(entered); <-release; return p, nil })})
		t.Cleanup(func() { once.Do(func() { close(release) }) })
		spec := reserveSpec(t, s)
		finished := make(chan struct{})
		go func() { s.spawn(context.Background(), nil, spec); close(finished) }()
		wstestutil.WaitSignal(t, "launch pending", entered)
		clock.Advance(2 * DefaultUnconsumedGrace)
		if s.State() != "accepting" {
			t.Fatal("pending launch discarded")
		}
		once.Do(func() { close(release) })
		wstestutil.WaitSignal(t, "spawn replied", finished)
		waitState(t, s, spec.ChildID, "running")
	})
}

func TestDualGraceAckAndConnectedIdle(t *testing.T) {
	t.Run("unconsumed retention", func(t *testing.T) {
		clock := newClock()
		p := newProcess()
		s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
		spec := reserveSpec(t, s)
		s.spawn(testContext(t), nil, spec)
		p.finish()
		waitState(t, s, spec.ChildID, "exited")
		clock.Advance(DefaultIdleGrace + time.Minute)
		if s.State() != "accepting" {
			t.Fatal("unconsumed exit lost")
		}
		clock.Advance(DefaultUnconsumedGrace)
		wstestutil.WaitSignal(t, "unconsumed grace expired", s.Done())
	})
	t.Run("last ack resets from ack", func(t *testing.T) {
		clock := newClock()
		p := newProcess()
		s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
		spec := reserveSpec(t, s)
		s.spawn(testContext(t), nil, spec)
		p.finish()
		waitState(t, s, spec.ChildID, "exited")
		clock.Advance(DefaultUnconsumedGrace - time.Minute)
		if err := s.ack(spec.ChildID); err != nil {
			t.Fatal(err)
		}
		clock.Advance(time.Minute)
		if s.State() != "accepting" {
			t.Fatal("ack retained expired deadline")
		}
		clock.Advance(DefaultIdleGrace - time.Minute)
		wstestutil.WaitSignal(t, "ack idle grace", s.Done())
	})
	t.Run("connection cannot keep empty holder alive", func(t *testing.T) {
		clock := newClock()
		s := testService(t, Options{Clock: clock})
		c := testClient(t, s)
		clock.Advance(DefaultIdleGrace)
		wstestutil.WaitSignal(t, "empty attached service exits", s.Done())
		wstestutil.WaitSignal(t, "client EOF", c.Done())
	})
}

func TestShutdownPartialAndEventualReap(t *testing.T) {
	clock := newClock()
	p := newProcess()
	p.signalErr = refusal("process", "injected tree failure")
	var cleaned atomic.Int32
	var s *Service
	s = testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil }), Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
		if s.State() != "draining" {
			t.Error("cleanup did not observe draining")
		}
		cleaned.Add(1)
		return nil
	}}})
	spec := reserveSpec(t, s)
	s.spawn(testContext(t), nil, spec)
	zero := int64(0)
	r, err := s.Shutdown(testContext(t), ShutdownOptions{&zero})
	if err != nil || r.ShuttingDown || len(r.Remaining) != 1 {
		t.Fatalf("result=%+v err=%v", r, err)
	}
	if cleaned.Load() != 0 || s.State() != "draining" {
		t.Fatal("partial shutdown cleaned ownership")
	}
	_, err = s.reserve()
	code(t, err, "draining")
	p.mu.Lock()
	p.signalErr = nil
	p.mu.Unlock()
	p.finish()
	wstestutil.WaitSignal(t, "eventual reap closes holder", s.Done())
	if cleaned.Load() != 1 || p.waits.Load() != 1 {
		t.Fatalf("cleanup=%d waits=%d", cleaned.Load(), p.waits.Load())
	}
}

func TestFailedCloseRetainsOwnership(t *testing.T) {
	clock := newClock()
	p := newProcess()
	p.closeErr = errors.New("injected ownership completion error")
	s := testService(t, Options{Clock: clock, Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	// Always release the failure before the service's registered cleanup joins.
	t.Cleanup(func() {
		p.mu.Lock()
		p.closeErr = nil
		p.mu.Unlock()
		select {
		case <-p.cleanupReady:
		default:
			close(p.cleanupReady)
		}
	})
	spec := reserveSpec(t, s)
	s.spawn(testContext(t), nil, spec)
	p.finish()
	waitState(t, s, spec.ChildID, "cleanup_pending")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := s.Shutdown(ctx, ShutdownOptions{})
	if err == nil && r.ShuttingDown {
		t.Fatal("failed Close reported fully shut down")
	}
	if s.State() != "draining" {
		t.Fatal("ownership failure did not retain draining")
	}
	clock.Advance(2 * DefaultUnconsumedGrace)
	if s.State() == "closed" {
		t.Fatal("grace dropped owned tree")
	}
	p.mu.Lock()
	p.closeErr = nil
	p.mu.Unlock()
	close(p.cleanupReady)
	wstestutil.WaitSignal(t, "completion event retries cleanup", s.Done())
	if p.waits.Load() != 1 {
		t.Fatal("cleanup retry waited direct child twice")
	}
}

func TestInputPartialWritesEOFAndEpochFence(t *testing.T) {
	p := newProcess()
	p.in.maxWrite = 2
	s := testService(t, Options{Starter: StartFunc(func(context.Context, SpawnSpec) (Process, error) { return p, nil })})
	a, b := testClient(t, s), testClient(t, s)
	ctx := testContext(t)
	id, err := a.Reserve(ctx)
	if err != nil {
		t.Fatal(err)
	}
	v, err := a.Spawn(ctx, fakeSpec(t, id))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Stdin(ctx, id, v.AttachmentEpoch, []byte("accepted"), false); err != nil {
		t.Fatal(err)
	}
	f, err := b.Attach(ctx, id, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Stdin(ctx, id, v.AttachmentEpoch, []byte("stale"), false)
	code(t, err, "detached")
	if _, err = b.Stdin(ctx, id, f.AttachmentEpoch, []byte("-last"), true); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Stdin(ctx, id, f.AttachmentEpoch, nil, true); err != nil {
		t.Fatal(err)
	}
	_, err = b.Stdin(ctx, id, f.AttachmentEpoch, []byte("late"), false)
	code(t, err, "input_closed")
	wstestutil.Wait(t, "partial writes and ordered EOF", func() (bool, string) {
		p.in.mu.Lock()
		defer p.in.mu.Unlock()
		return p.in.closed && bytes.Equal(p.in.data, []byte("accepted-last")), string(p.in.data)
	})
	if err = a.Close(); err != nil {
		t.Fatal(err)
	}
	if v, err = b.Status(ctx, id); err != nil || v.State != "running" {
		t.Fatalf("disconnect stopped child: %+v %v", v, err)
	}
}
