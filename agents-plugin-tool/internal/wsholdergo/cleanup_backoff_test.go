package wsholdergo

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func waitCleanupRetry(t *testing.T, s *Service, clock *fakeClock, calls *atomic.Int32, attempt int32, delay time.Duration) {
	t.Helper()
	wstestutil.Wait(t, "cleanup retry armed", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		clock.mu.Lock()
		defer clock.mu.Unlock()
		armed := false
		for timer := range clock.timers {
			armed = timer.due.Equal(clock.now.Add(delay))
		}
		return calls.Load() == attempt && len(clock.timers) == 1 && armed && s.cleanupRetry == delay,
			fmt.Sprintf("calls=%d timers=%d backoff=%s", calls.Load(), len(clock.timers), s.cleanupRetry)
	})
}

func TestIdleCleanupBackoffProgressionAndCap(t *testing.T) {
	clock := newClock()
	var calls atomic.Int32
	var allow atomic.Bool
	s := testService(t, Options{Clock: clock, Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
		calls.Add(1)
		if !allow.Load() {
			return errors.New("persistent sharing violation")
		}
		return nil
	}}})
	t.Cleanup(func() { allow.Store(true) })
	clock.Advance(DefaultIdleGrace)
	delays := []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 30 * time.Second, 30 * time.Second, 30 * time.Second}
	for i, delay := range delays {
		attempt := int32(i + 1)
		waitCleanupRetry(t, s, clock, &calls, attempt, delay)
		// The armed timer proves the boundary; simulated time just before
		// it is due must not start another cleanup.
		clock.Advance(delay - time.Nanosecond)
		if calls.Load() != attempt {
			t.Fatalf("retry fired early: calls=%d attempt=%d", calls.Load(), attempt)
		}
		if i == len(delays)-1 {
			allow.Store(true)
		}
		clock.Advance(time.Nanosecond)
	}
	wstestutil.WaitSignal(t, "successful retirement cancels retry", s.Done())
	s.mu.Lock()
	backoff := s.cleanupRetry
	s.mu.Unlock()
	if backoff != 0 || clock.count() != 0 {
		t.Fatalf("successful retirement retained retry: backoff=%s timers=%d", backoff, clock.count())
	}
	clock.Advance(time.Hour)
	if calls.Load() != int32(len(delays)+1) {
		t.Fatalf("cleanup repeated after success: %d", calls.Load())
	}
}

func TestIdleCleanupBackoffShutdownCancelsStaleTimer(t *testing.T) {
	clock := newClock()
	var calls atomic.Int32
	var allow atomic.Bool
	s := testService(t, Options{Clock: clock, Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
		calls.Add(1)
		if !allow.Load() {
			return errors.New("sharing violation")
		}
		return nil
	}}})
	t.Cleanup(func() { allow.Store(true) })
	clock.Advance(DefaultIdleGrace)
	waitCleanupRetry(t, s, clock, &calls, 1, time.Second)
	clock.mu.Lock()
	var stale func()
	for timer := range clock.timers {
		stale = timer.f
	}
	clock.mu.Unlock()
	allow.Store(true)
	r, err := s.Shutdown(testContext(t), ShutdownOptions{})
	if err != nil || !r.ShuttingDown {
		t.Fatalf("shutdown: %+v %v", r, err)
	}
	wstestutil.WaitSignal(t, "shutdown closes retirement", s.Done())
	// Model a callback that was already queued when Stop canceled its timer.
	stale()
	clock.Advance(time.Hour)
	if calls.Load() != 2 || clock.count() != 0 {
		t.Fatalf("stale timer restarted cleanup: calls=%d timers=%d", calls.Load(), clock.count())
	}
}

func TestIdleCleanupBackoffResetsOnActivityAndCleanIdle(t *testing.T) {
	s, err := NewService(Options{Endpoint: endpoint(), Clock: newClock()})
	if err != nil {
		t.Fatal(err)
	}
	s.cleanupRetry = 30 * time.Second
	if _, err := s.reserve(); err != nil {
		t.Fatal(err)
	}
	if s.cleanupRetry != 0 {
		t.Fatal("activity retained cleanup backoff")
	}
	s.mu.Lock()
	s.cleanupRetry = 30 * time.Second
	s.pending = 0
	s.resetIdleLocked()
	backoff, idle := s.cleanupRetry, s.idleAt
	s.mu.Unlock()
	if backoff != 0 || idle.IsZero() {
		t.Fatalf("clean idle did not reset: backoff=%s idle=%v", backoff, idle)
	}
}

// Cancellation must also fence failures that finish after Shutdown has taken
// over retirement, not just an already queued timer after successful cleanup.
func TestIdleCleanupBackoffFailedShutdownCancelsRetry(t *testing.T) {
	for _, inFlight := range []bool{false, true} {
		t.Run(fmt.Sprintf("in-flight=%t", inFlight), func(t *testing.T) {
			clock := newClock()
			var calls atomic.Int32
			var allow atomic.Bool
			entered, release := make(chan struct{}), make(chan struct{})
			var unblock sync.Once
			s := testService(t, Options{Clock: clock, Hooks: Hooks{Cleanup: func(context.Context, Endpoint) error {
				n := calls.Add(1)
				if n == 1 && inFlight {
					close(entered)
					<-release
				}
				if !allow.Load() {
					return errors.New("persistent sharing violation")
				}
				return nil
			}}})
			t.Cleanup(func() { allow.Store(true); unblock.Do(func() { close(release) }) })
			clock.Advance(DefaultIdleGrace)
			var stale func()
			if inFlight {
				wstestutil.WaitSignal(t, "idle cleanup in flight", entered)
			} else {
				waitCleanupRetry(t, s, clock, &calls, 1, time.Second)
				clock.mu.Lock()
				for timer := range clock.timers {
					stale = timer.f
				}
				clock.mu.Unlock()
			}
			ended := make(chan struct{})
			var result ShutdownResult
			var shutdownErr error
			go func() {
				result, shutdownErr = s.Shutdown(testContext(t), ShutdownOptions{})
				close(ended)
			}()
			t.Cleanup(func() {
				unblock.Do(func() { close(release) })
				wstestutil.WaitSignal(t, "failed shutdown joined", ended)
			})
			if inFlight {
				wstestutil.Wait(t, "explicit shutdown fenced idle retirement", func() (bool, string) {
					s.mu.Lock()
					defer s.mu.Unlock()
					return s.shutdownRunning && !s.idleRetirement, fmt.Sprintf("shutdown=%t idle=%t", s.shutdownRunning, s.idleRetirement)
				})
				unblock.Do(func() { close(release) })
			}
			wstestutil.WaitSignal(t, "failed explicit shutdown completed", ended)
			code(t, shutdownErr, "cleanup_failed")
			if result.ShuttingDown || s.State() != "draining" {
				t.Fatalf("failed shutdown lost ownership: %+v state=%s", result, s.State())
			}
			s.mu.Lock()
			backoff := s.cleanupRetry
			s.mu.Unlock()
			before := calls.Load()
			if stale != nil {
				stale()
			}
			clock.Advance(time.Hour)
			if backoff != 0 || clock.count() != 0 || calls.Load() != before {
				t.Fatalf("failed shutdown rearmed idle cleanup: backoff=%s timers=%d calls=%d want=%d", backoff, clock.count(), calls.Load(), before)
			}
			allow.Store(true)
			result, shutdownErr = s.Shutdown(testContext(t), ShutdownOptions{})
			if shutdownErr != nil || !result.ShuttingDown {
				t.Fatalf("explicit cleanup retry failed: %+v %v", result, shutdownErr)
			}
		})
	}
}
