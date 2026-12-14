package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

type acceptClock struct {
	*fakeClock
	mu     sync.Mutex
	delays []time.Duration
}

func newAcceptClock() *acceptClock {
	return &acceptClock{fakeClock: newClock()}
}

func (c *acceptClock) AfterFunc(d time.Duration, f func()) Timer {
	t := c.fakeClock.AfterFunc(d, f)
	c.mu.Lock()
	c.delays = append(c.delays, d)
	c.mu.Unlock()
	return t
}

func (c *acceptClock) waitDelays(t *testing.T, n int) []time.Duration {
	t.Helper()
	var got []time.Duration
	wstestutil.Wait(t, fmt.Sprintf("%d AfterFunc registrations", n), func() (bool, string) {
		c.mu.Lock()
		defer c.mu.Unlock()
		if len(c.delays) >= n {
			got = append([]time.Duration(nil), c.delays...)
			return true, fmt.Sprintf("delays=%v", got)
		}
		return false, fmt.Sprintf("delays=%d want=%d", len(c.delays), n)
	})
	return got
}

func (c *acceptClock) recordedDelays() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.delays...)
}

type acceptStep struct {
	conn net.Conn
	err  error
}

type scriptedListener struct {
	addr     net.Addr
	steps    chan acceptStep
	entered  atomic.Int32
	closeMu  sync.Mutex
	closed   bool
	closedCh chan struct{}
	closeCnt atomic.Int32
}

func newScriptedListener() *scriptedListener {
	return &scriptedListener{
		addr:     &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 41234},
		steps:    make(chan acceptStep),
		closedCh: make(chan struct{}),
	}
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	l.entered.Add(1)
	select {
	case step := <-l.steps:
		return step.conn, step.err
	case <-l.closedCh:
		return nil, net.ErrClosed
	}
}

func (l *scriptedListener) Close() error {
	l.closeCnt.Add(1)
	l.closeMu.Lock()
	defer l.closeMu.Unlock()
	if !l.closed {
		l.closed = true
		close(l.closedCh)
	}
	return nil
}

func (l *scriptedListener) Addr() net.Addr { return l.addr }

func (l *scriptedListener) sendStep(t *testing.T, ctx context.Context, step acceptStep) {
	t.Helper()
	select {
	case l.steps <- step:
	case <-ctx.Done():
		t.Fatalf("timed out sending accept step: %v", ctx.Err())
	}
}

func (l *scriptedListener) waitEntered(t *testing.T, want int32) {
	t.Helper()
	wstestutil.Wait(t, fmt.Sprintf("%d Accept calls", want), func() (bool, string) {
		got := l.entered.Load()
		return got >= want, fmt.Sprintf("entered=%d want=%d", got, want)
	})
}

func startScriptedService(t *testing.T, clock *acceptClock, ln *scriptedListener, hooks Hooks) (*Service, <-chan struct{}, *error) {
	t.Helper()
	ready := make(chan struct{})
	origReady := hooks.Ready
	hooks.Ready = func(ctx context.Context, e Endpoint) error {
		if origReady != nil {
			if err := origReady(ctx, e); err != nil {
				return err
			}
		}
		close(ready)
		return nil
	}
	s, err := NewService(Options{
		Endpoint:  endpoint(),
		Clock:     clock,
		IdleGrace: time.Hour,
		Hooks:     hooks,
	})
	if err != nil {
		t.Fatal(err)
	}
	serveCtx, serveCancel := context.WithCancel(context.Background())
	serveDone := make(chan struct{})
	var serveErr error
	go func() {
		serveErr = s.Serve(serveCtx, ln)
		close(serveDone)
	}()
	t.Cleanup(func() {
		serveCancel()
		ln.Close()
		wstestutil.WaitSignal(t, "scripted service stopped", serveDone)
	})
	wstestutil.WaitSignal(t, "scripted service ready", ready)
	// Serve arms the initial IdleGrace timer before spawning the accept goroutine.
	clock.waitDelays(t, 1)
	return s, serveDone, &serveErr
}

func TestAcceptBackoffProgressionCapAndReset(t *testing.T) {
	clock := newAcceptClock()
	ln := newScriptedListener()
	s, serveDone, serveErr := startScriptedService(t, clock, ln, Hooks{})
	opCtx := testContext(t)

	s.mu.Lock()
	gen0, timer0 := s.timerGeneration, s.timer
	s.mu.Unlock()

	wantDelays := []time.Duration{
		250 * time.Millisecond,
		500 * time.Millisecond,
		time.Second,
		2 * time.Second,
		4 * time.Second,
		8 * time.Second,
		16 * time.Second,
		30 * time.Second,
		30 * time.Second,
		30 * time.Second,
	}
	for i, want := range wantDelays {
		ln.sendStep(t, opCtx, acceptStep{err: transientAcceptSample()})
		delays := clock.waitDelays(t, i+2)
		if got := delays[i+1]; got != want {
			t.Fatalf("attempt %d backoff = %s, want %s (all=%v)", i+1, got, want, delays)
		}
		if s.State() != "accepting" {
			t.Fatalf("transient error %d changed state to %q", i+1, s.State())
		}
		select {
		case <-s.Done():
			t.Fatalf("transient error %d closed service", i+1)
		default:
		}
		s.mu.Lock()
		gen, timer := s.timerGeneration, s.timer
		s.mu.Unlock()
		if gen != gen0 || timer != timer0 {
			t.Fatalf("accept backoff disturbed Service timer: gen=%d->%d timerChanged=%t", gen0, gen, timer != timer0)
		}
		if ln.closeCnt.Load() != 0 {
			t.Fatalf("transient error %d closed listener", i+1)
		}
		// Advance to 1ns before due: the backoff timer must remain armed and
		// Accept must not retry early.
		clock.Advance(want - time.Nanosecond)
		if got := ln.entered.Load(); got != int32(i+1) {
			t.Fatalf("Accept retried early at %s: entered=%d want=%d", want-time.Nanosecond, got, i+1)
		}
		if clock.count() != 2 {
			t.Fatalf("expected idle + backoff timers before expiry, got %d", clock.count())
		}
		clock.Advance(time.Nanosecond)
		ln.waitEntered(t, int32(i+2))
	}

	// A successful Accept resets the backoff sequence back to 250ms.
	a, b := net.Pipe()
	t.Cleanup(func() { a.Close(); b.Close() })
	b.Close()
	ln.sendStep(t, opCtx, acceptStep{conn: a})
	ln.waitEntered(t, int32(len(wantDelays)+2))
	if got := len(clock.recordedDelays()); got != len(wantDelays)+1 {
		t.Fatalf("successful Accept armed unexpected timer: count=%d want=%d", got, len(wantDelays)+1)
	}

	ln.sendStep(t, opCtx, acceptStep{err: transientAcceptSample()})
	delays := clock.waitDelays(t, len(wantDelays)+2)
	if got := delays[len(delays)-1]; got != 250*time.Millisecond {
		t.Fatalf("post-Accept backoff = %s, want 250ms", got)
	}
	clock.Advance(250 * time.Millisecond)
	ln.waitEntered(t, int32(len(wantDelays)+3))

	ln.sendStep(t, opCtx, acceptStep{err: net.ErrClosed})
	wstestutil.WaitSignal(t, "service retired on net.ErrClosed", s.Done())
	wstestutil.WaitSignal(t, "Serve returned", serveDone)
	if *serveErr != nil {
		t.Fatalf("Serve returned %v, want nil", *serveErr)
	}
}

func TestAcceptBackoffExitsOnDoneAndSurvivesDraining(t *testing.T) {
	t.Run("shutdown-during-pending-backoff", func(t *testing.T) {
		clock := newAcceptClock()
		ln := newScriptedListener()
		s, serveDone, serveErr := startScriptedService(t, clock, ln, Hooks{})
		opCtx := testContext(t)

		ln.sendStep(t, opCtx, acceptStep{err: transientAcceptSample()})
		delays := clock.waitDelays(t, 2)
		if delays[1] != 250*time.Millisecond {
			t.Fatalf("backoff = %s, want 250ms", delays[1])
		}
		res, err := s.Shutdown(opCtx, ShutdownOptions{})
		if err != nil || !res.ShuttingDown {
			t.Fatalf("Shutdown = %+v, %v", res, err)
		}
		wstestutil.WaitSignal(t, "service done", s.Done())
		wstestutil.WaitSignal(t, "Serve exits during pending backoff", serveDone)
		if *serveErr != nil {
			t.Fatalf("Serve returned %v, want nil", *serveErr)
		}
		if clock.count() != 0 {
			t.Fatalf("pending backoff timer was not stopped on s.done: timers=%d", clock.count())
		}
	})

	t.Run("draining-and-ctx-cancel-keep-retrying-until-done", func(t *testing.T) {
		clock := newAcceptClock()
		ln := newScriptedListener()
		cleanupEntered := make(chan struct{})
		cleanupRelease := make(chan struct{})
		var releaseOnce sync.Once
		t.Cleanup(func() { releaseOnce.Do(func() { close(cleanupRelease) }) })

		ready := make(chan struct{})
		s, err := NewService(Options{
			Endpoint:  endpoint(),
			Clock:     clock,
			IdleGrace: time.Hour,
			Hooks: Hooks{
				Ready: func(context.Context, Endpoint) error { close(ready); return nil },
				Cleanup: func(context.Context, Endpoint) error {
					close(cleanupEntered)
					<-cleanupRelease
					return nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		serveCtx, serveCancel := context.WithCancel(context.Background())
		serveDone := make(chan struct{})
		var serveErr error
		go func() {
			serveErr = s.Serve(serveCtx, ln)
			close(serveDone)
		}()
		t.Cleanup(func() {
			serveCancel()
			releaseOnce.Do(func() { close(cleanupRelease) })
			ln.Close()
			wstestutil.WaitSignal(t, "draining service stopped", serveDone)
		})
		wstestutil.WaitSignal(t, "service ready", ready)
		clock.waitDelays(t, 1)

		// Cancel Serve's ctx while Cleanup holds retirement in "draining" so
		// s.done remains open; transient Accept errors must still back off and retry.
		serveCancel()
		wstestutil.WaitSignal(t, "cleanup entered", cleanupEntered)
		if s.State() != "draining" {
			t.Fatalf("state = %q, want draining", s.State())
		}

		opCtx := testContext(t)
		ln.sendStep(t, opCtx, acceptStep{err: transientAcceptSample()})
		delays := clock.waitDelays(t, 2)
		if delays[1] != 250*time.Millisecond {
			t.Fatalf("first draining backoff = %s, want 250ms", delays[1])
		}
		clock.Advance(250 * time.Millisecond)
		ln.waitEntered(t, 2)

		ln.sendStep(t, opCtx, acceptStep{err: transientAcceptSample()})
		delays = clock.waitDelays(t, 3)
		if delays[2] != 500*time.Millisecond {
			t.Fatalf("second draining backoff = %s, want 500ms", delays[2])
		}
		select {
		case <-serveDone:
			t.Fatal("Serve exited before s.done closed")
		default:
		}

		releaseOnce.Do(func() { close(cleanupRelease) })
		wstestutil.WaitSignal(t, "service done", s.Done())
		wstestutil.WaitSignal(t, "Serve exited after s.done", serveDone)
		if serveErr != nil {
			t.Fatalf("Serve returned %v, want nil", serveErr)
		}
		if clock.count() != 0 {
			t.Fatalf("timers leaked after s.done: %d", clock.count())
		}
	})
}

func TestAcceptNonTransientAndErrClosedTriggerImmediateRetirement(t *testing.T) {
	cases := []struct {
		name string
		err  error
	}{
		{name: "net-err-closed", err: net.ErrClosed},
		{name: "operror-net-err-closed", err: &net.OpError{Op: "accept", Net: "tcp", Err: net.ErrClosed}},
		{name: "closed-takes-precedence-over-transient", err: errors.Join(transientAcceptSample(), net.ErrClosed)},
		{name: "unknown-error", err: errors.New("fatal accept failure")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			clock := newAcceptClock()
			ln := newScriptedListener()
			s, serveDone, serveErr := startScriptedService(t, clock, ln, Hooks{})
			opCtx := testContext(t)

			ln.sendStep(t, opCtx, acceptStep{err: tc.err})
			wstestutil.WaitSignal(t, "service done", s.Done())
			wstestutil.WaitSignal(t, "Serve exited", serveDone)
			if *serveErr != nil {
				t.Fatalf("Serve returned %v, want nil", *serveErr)
			}
			if delays := clock.recordedDelays(); len(delays) != 1 {
				t.Fatalf("non-transient error armed backoff timer: delays=%v", delays)
			}
			if ln.closeCnt.Load() == 0 {
				t.Fatal("retirement did not close listener")
			}
		})
	}
}
