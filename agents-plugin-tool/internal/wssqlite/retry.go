package wssqlite

import (
	"context"
	"errors"
	"time"
)

// OpenInitializationBound gives startup operations headroom independently of
// their shorter contention retry budget. It gates admission, not running SQL.
const OpenInitializationBound = 30 * time.Second

// DriverContext rejects cancelled callers before admitting SQL, then preserves
// context values without allowing cancellation to interrupt the driver. In
// modernc SQLite, interrupted statements can retain handles on Windows.
func DriverContext(ctx context.Context) (context.Context, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return context.WithoutCancel(ctx), nil
}

// RetryPolicy controls replay after store-classified SQLite contention.
// BusyUntil is an absolute deadline shared across an entire open sequence; it
// never prevents the first attempt. MaxAttempts includes the first attempt;
// zero means deadline-only retries when BusyUntil is set. With neither limit,
// only one attempt runs. IsBusy stays store-owned; nil disables retries.
// FixedDelay > 0 replaces the default 10ms exponential backoff capped at 250ms.
type RetryPolicy struct {
	BusyUntil   time.Time
	IsBusy      func(error) bool
	MaxAttempts int
	FixedDelay  time.Duration
}

// Do admits each attempt with the caller context and passes a shielded context
// to fn. Cancellation gates new attempts and backoff only. Callbacks must be
// safe to replay after a busy error. Exhaustion retains the last SQLite error;
// cancellation after contention also retains ctx.Err() for errors.Is.
func (p RetryPolicy) Do(ctx context.Context, fn func(context.Context) error) error {
	delay := 10 * time.Millisecond
	if p.FixedDelay > 0 {
		delay = p.FixedDelay
	}
	var last error
	for attempt := 0; ; attempt++ {
		driverCtx, err := DriverContext(ctx)
		if err != nil {
			return errors.Join(err, last)
		}
		// Recheck after backoff: a timer can fire before a stalled goroutine
		// resumes, by which point the contention window may have closed.
		if attempt > 0 && !p.BusyUntil.IsZero() && !time.Now().Before(p.BusyUntil) {
			return last
		}
		last = fn(driverCtx)
		if last == nil || p.IsBusy == nil || !p.IsBusy(last) {
			return last
		}
		if err := ctx.Err(); err != nil {
			return errors.Join(err, last)
		}
		if (p.MaxAttempts > 0 && attempt >= p.MaxAttempts-1) ||
			(p.MaxAttempts <= 0 && p.BusyUntil.IsZero()) {
			return last
		}
		wait := delay
		if !p.BusyUntil.IsZero() {
			remaining := time.Until(p.BusyUntil)
			if remaining <= 0 {
				return last
			}
			if wait > remaining {
				wait = remaining
			}
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return errors.Join(ctx.Err(), last)
		case <-timer.C:
		}
		if p.FixedDelay <= 0 {
			delay *= 2
			if delay > 250*time.Millisecond {
				delay = 250 * time.Millisecond
			}
		}
	}
}
