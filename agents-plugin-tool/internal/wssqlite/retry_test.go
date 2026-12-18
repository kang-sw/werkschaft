package wssqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDriverContextPreservesValuesAndShieldsAdmittedSQL(t *testing.T) {
	type key struct{}
	ctx, cancel := context.WithDeadline(context.WithValue(context.Background(), key{}, "trace"), wstestutil.WaitDeadline(t))
	defer cancel()
	driver, err := DriverContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cancel()
	if _, ok := driver.Deadline(); ok || driver.Done() != nil || driver.Err() != nil {
		t.Fatal("driver inherited caller deadline or cancellation")
	}
	if got := driver.Value(key{}); got != "trace" {
		t.Fatalf("driver value = %v, want trace", got)
	}
	if _, err := DriverContext(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("admission after cancellation = %v", err)
	}
}

type expiredInitContext struct {
	context.Context
	done <-chan struct{}
}

func (expiredInitContext) Deadline() (time.Time, bool) { return time.Unix(1, 0), true }
func (c expiredInitContext) Done() <-chan struct{}     { return c.done }
func (expiredInitContext) Err() error                  { return context.DeadlineExceeded }

func TestRetryExpiredInitializationRejectsFirstAttempt(t *testing.T) {
	done := make(chan struct{})
	close(done)
	ctx := expiredInitContext{context.Background(), done}
	err := (RetryPolicy{BusyUntil: wstestutil.WaitDeadline(t)}).Do(ctx, func(context.Context) error {
		t.Fatal("entered SQL after initialization expired")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired initialization = %v", err)
	}
}

func TestRetryContentionLimits(t *testing.T) {
	busy := errors.New("busy")
	other := errors.New("invalid SQL")
	live := wstestutil.WaitDeadline(t)
	for _, tt := range []struct {
		name      string
		until     time.Time
		max       int
		failure   error
		wantCalls int
	}{
		{"expired busy window still admits first attempt", time.Unix(1, 0), 0, busy, 1},
		{"non-busy error", live, 3, other, 1},
		{"attempt cap includes first call", live, 3, busy, 3},
		{"no retry budget", time.Time{}, 0, busy, 1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := RetryPolicy{
				BusyUntil:   tt.until,
				MaxAttempts: tt.max,
				IsBusy:      func(err error) bool { return errors.Is(err, busy) },
			}
			calls := 0
			err := p.Do(context.Background(), func(context.Context) error {
				calls++
				if calls > tt.wantCalls {
					t.Fatalf("unexpected attempt %d", calls)
				}
				return tt.failure
			})
			if calls != tt.wantCalls || !errors.Is(err, tt.failure) {
				t.Fatalf("attempts = %d, err = %v, want %d and %v", calls, err, tt.wantCalls, tt.failure)
			}
		})
	}
}

func TestRetryDeadlineOnlyAdmitsShieldedReplay(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p := RetryPolicy{BusyUntil: wstestutil.WaitDeadline(t), IsBusy: func(error) bool { return true }}
	calls := 0
	err := p.Do(ctx, func(driver context.Context) error {
		calls++
		if driver.Done() != nil {
			t.Fatal("attempt received cancellable context")
		}
		if calls == 1 {
			return errors.New("locked")
		}
		cancel()
		return driver.Err()
	})
	if err != nil || calls != 2 {
		t.Fatalf("admitted replay = %v after %d calls", err, calls)
	}
}

// Done is first consulted by the backoff select, after the busy result.
type cancelOnBackoff struct {
	context.Context
	cancel context.CancelFunc
}

func (c cancelOnBackoff) Done() <-chan struct{} {
	c.cancel()
	return c.Context.Done()
}

func TestRetryCancellationDuringBackoffKeepsBothCauses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	busy := errors.New("busy")
	p := RetryPolicy{MaxAttempts: 2, IsBusy: func(err error) bool { return errors.Is(err, busy) }}
	calls := 0
	err := p.Do(cancelOnBackoff{ctx, cancel}, func(context.Context) error {
		calls++
		if ctx.Err() != nil {
			t.Fatal("cancelled before backoff or retried after cancellation")
		}
		return busy
	})
	if calls != 1 || !errors.Is(err, busy) || !errors.Is(err, context.Canceled) {
		t.Fatalf("attempts = %d, err = %v, want one attempt and both causes", calls, err)
	}
}
