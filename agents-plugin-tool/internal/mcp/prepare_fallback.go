package mcp

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

const (
	// DefaultPrepareTimeout is the total budget of one prepare call, fallback
	// attempts included. MinPrepareTimeout and MaxPrepareTimeout bound the
	// prepare.timeout_sec setting.
	DefaultPrepareTimeout = 180 * time.Second
	MinPrepareTimeout     = 30 * time.Second
	MaxPrepareTimeout     = 600 * time.Second
	// DefaultPrepareStartupCap is how long an attempt may take to start its
	// turn before the next candidate is tried.
	DefaultPrepareStartupCap = 15 * time.Second
)

// ErrPrepareStartupTimeout marks an attempt that did not start its turn within
// the startup cap.
var ErrPrepareStartupTimeout = errors.New("prepare: attempt did not start in time")

// PrepareClock is the time source of RunPrepareFallback. NewTimer must use the
// same time base as Now.
type PrepareClock interface {
	Now() time.Time
	NewTimer(time.Duration) PrepareTimer
}

// PrepareTimer is a one-shot timer. Stop and C behave as time.Timer's do.
type PrepareTimer interface {
	C() <-chan time.Time
	Stop() bool
}

type realPrepareClock struct{}

type realPrepareTimer struct{ *time.Timer }

func (realPrepareClock) Now() time.Time { return time.Now() }

func (realPrepareClock) NewTimer(d time.Duration) PrepareTimer {
	return realPrepareTimer{time.NewTimer(d)}
}

func (t realPrepareTimer) C() <-chan time.Time { return t.Timer.C }

// PrepareRetryableError marks a failure the next candidate may not share: an
// unavailable or unconfigured harness, a spawn, start, auth, quota,
// rate-limit, or transport failure, an attempt timeout, or a reply that stays
// malformed after local repair.
type PrepareRetryableError struct {
	Reason string
	Err    error
}

func (e *PrepareRetryableError) Error() string {
	if e.Err == nil {
		return "retryable (" + e.Reason + ")"
	}
	return "retryable (" + e.Reason + "): " + e.Err.Error()
}

func (e *PrepareRetryableError) Unwrap() error { return e.Err }

// MarkPrepareRetryable wraps err as retryable for reason. A nil err stays nil.
func MarkPrepareRetryable(reason string, err error) error {
	if err == nil {
		return nil
	}
	return &PrepareRetryableError{Reason: reason, Err: err}
}

// IsPrepareRetryable reports whether err carries a PrepareRetryableError. Any
// other error is not retryable, so a caller or logic bug fails at once instead
// of running on every candidate.
func IsPrepareRetryable(err error) bool {
	var retryable *PrepareRetryableError
	return errors.As(err, &retryable)
}

// PrepareFallbackOptions tunes RunPrepareFallback. The zero value uses the
// defaults and the real clock.
type PrepareFallbackOptions struct {
	// TotalBudget bounds the whole chain. Zero or less is
	// DefaultPrepareTimeout.
	TotalBudget time.Duration
	// MaxBudget, when positive and below TotalBudget, lowers it. Callers should
	// set it from the harness's maximum tool-call timeout minus a safety margin
	// so ws's own budget error returns before the harness aborts the MCP call.
	MaxBudget time.Duration
	// StartupCap bounds the time to markStarted, within the remaining budget.
	// Zero or less is DefaultPrepareStartupCap.
	StartupCap time.Duration
	// Clock replaces the real clock in tests.
	Clock PrepareClock
	// Classify replaces IsPrepareRetryable for errors an attempt returns. It
	// is never asked once the caller's context has ended.
	Classify func(error) bool
}

func (o PrepareFallbackOptions) withDefaults() PrepareFallbackOptions {
	if o.TotalBudget <= 0 {
		o.TotalBudget = DefaultPrepareTimeout
	}
	if o.MaxBudget > 0 && o.MaxBudget < o.TotalBudget {
		o.TotalBudget = o.MaxBudget
	}
	if o.StartupCap <= 0 {
		o.StartupCap = DefaultPrepareStartupCap
	}
	if o.Clock == nil {
		o.Clock = realPrepareClock{}
	}
	if o.Classify == nil {
		o.Classify = IsPrepareRetryable
	}
	return o
}

// RunPrepareFallback runs attempt on each candidate in order until one
// succeeds, and returns its value and candidate. On failure it returns the
// last candidate tried.
//
// One deadline covers the whole chain; each attempt gets what is left of it.
// attempt must call markStarted on the runner's first turn activity (the
// prompt was accepted), the same event that ends phase 1 of an EphemeralPool
// call. Until then the attempt is also bounded by StartupCap; an attempt that
// passes it is canceled and the next candidate is tried. After markStarted
// only the chain deadline applies, so a slow turn that is already running is
// not cut at StartupCap. markStarted is safe to call more than once and from
// any goroutine.
//
// An error moves on to the next candidate only when it is retryable
// (IsPrepareRetryable, or opts.Classify) and budget is left. Any other error
// is returned at once. When the caller's ctx ends, its error is returned and
// nothing more is tried, whatever the attempt reported. A spent budget returns
// an error matching context.DeadlineExceeded.
//
// attempt runs on the calling goroutine and must return soon after its context
// ends; RunPrepareFallback waits for it, so two candidates never run at once.
// context.Cause of the attempt's context says why it ended. A value attempt
// returns without an error is kept even if its context ended meanwhile.
func RunPrepareFallback[T any](ctx context.Context, candidates []PrepareCandidate, opts PrepareFallbackOptions, attempt func(ctx context.Context, candidate PrepareCandidate, markStarted func()) (T, error)) (T, PrepareCandidate, error) {
	var zero T
	var last PrepareCandidate
	if err := ctx.Err(); err != nil {
		return zero, last, err
	}
	if len(candidates) == 0 {
		return zero, last, ErrNoPrepareCandidate
	}
	opts = opts.withDefaults()
	deadline := opts.Clock.Now().Add(opts.TotalBudget)
	var failures []error
	for _, candidate := range candidates {
		remaining := deadline.Sub(opts.Clock.Now())
		if remaining <= 0 {
			return zero, last, prepareBudgetError(opts.TotalBudget, failures)
		}
		last = candidate
		value, expired, err := runPrepareAttempt(ctx, candidate, opts, deadline, remaining, attempt)
		if err == nil {
			return value, candidate, nil
		}
		if ctxErr := ctx.Err(); ctxErr != nil {
			return zero, candidate, ctxErr
		}
		startupExpired := errors.Is(expired, ErrPrepareStartupTimeout)
		if startupExpired {
			err = MarkPrepareRetryable("startup_timeout", fmt.Errorf("%w: %w", expired, err))
		}
		failures = append(failures, fmt.Errorf("%s (%s %s): %w", candidate.Step, candidate.Backend, candidate.Model, err))
		if errors.Is(expired, context.DeadlineExceeded) {
			return zero, candidate, prepareBudgetError(opts.TotalBudget, failures)
		}
		if !startupExpired && !opts.Classify(err) {
			return zero, candidate, err
		}
	}
	return zero, last, fmt.Errorf("prepare: every candidate failed: %w", errors.Join(failures...))
}

func prepareBudgetError(budget time.Duration, failures []error) error {
	spent := fmt.Errorf("prepare: total budget %s spent: %w", budget, context.DeadlineExceeded)
	return errors.Join(append([]error{spent}, failures...)...)
}

// runPrepareAttempt runs one attempt under its timers. expired says which
// limit ended it, nil when none did. Its timers and watcher are gone when it
// returns, also when attempt panics.
func runPrepareAttempt[T any](ctx context.Context, candidate PrepareCandidate, opts PrepareFallbackOptions, deadline time.Time, remaining time.Duration, attempt func(context.Context, PrepareCandidate, func()) (T, error)) (value T, expired, err error) {
	guard := newPrepareAttemptGuard(ctx, opts, deadline, remaining)
	defer func() { expired = guard.finish() }()
	value, err = attempt(guard.ctx, candidate, guard.markStarted)
	return value, nil, err
}

// prepareDeadlineContext reports the chain deadline to code that plans by
// Deadline. The guard's chain timer, not this value, ends the context.
type prepareDeadlineContext struct {
	context.Context
	deadline time.Time
}

func (c prepareDeadlineContext) Deadline() (time.Time, bool) {
	if parent, ok := c.Context.Deadline(); ok && parent.Before(c.deadline) {
		return parent, true
	}
	return c.deadline, true
}

// prepareAttemptGuard cancels one attempt when the chain deadline passes, or
// when the startup cap passes before markStarted.
type prepareAttemptGuard struct {
	ctx      context.Context
	cancel   context.CancelCauseFunc
	chain    PrepareTimer
	startup  PrepareTimer // nil when the chain deadline comes first
	finished chan struct{}
	joined   chan struct{}

	mu      sync.Mutex
	started bool
	expired error
}

func newPrepareAttemptGuard(ctx context.Context, opts PrepareFallbackOptions, deadline time.Time, remaining time.Duration) *prepareAttemptGuard {
	attemptCtx, cancel := context.WithCancelCause(ctx)
	g := &prepareAttemptGuard{
		ctx: prepareDeadlineContext{attemptCtx, deadline}, cancel: cancel,
		chain:    opts.Clock.NewTimer(remaining),
		finished: make(chan struct{}), joined: make(chan struct{}),
	}
	if opts.StartupCap < remaining {
		g.startup = opts.Clock.NewTimer(opts.StartupCap)
	}
	go g.watch()
	return g
}

func (g *prepareAttemptGuard) watch() {
	defer close(g.joined)
	var startup <-chan time.Time
	if g.startup != nil {
		startup = g.startup.C()
	}
	for {
		select {
		case <-g.finished:
			return
		case <-g.chain.C():
			g.expire(context.DeadlineExceeded)
			return
		case <-startup:
			if g.expire(ErrPrepareStartupTimeout) {
				return
			}
			startup = nil // markStarted won; only the chain deadline is left
		}
	}
}

// expire ends the attempt for cause. A started attempt has no startup cap.
func (g *prepareAttemptGuard) expire(cause error) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.started && cause == ErrPrepareStartupTimeout {
		return false
	}
	g.expired = cause
	g.cancel(cause)
	return true
}

func (g *prepareAttemptGuard) markStarted() {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.started || g.expired != nil {
		return
	}
	g.started = true
	if g.startup != nil {
		g.startup.Stop()
	}
}

// finish stops the timers, joins the watcher, and returns the limit that ended
// the attempt.
func (g *prepareAttemptGuard) finish() error {
	g.chain.Stop()
	if g.startup != nil {
		g.startup.Stop()
	}
	close(g.finished)
	<-g.joined
	g.cancel(nil)
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.expired
}
