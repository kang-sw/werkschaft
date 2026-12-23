package wsagent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Pool-owned (pre-router) ephemeral lifecycle gates. The production attempt
// budget exercised here is preRouterBudget (300s) against the pool default
// DefaultEphemeralStartupTimeout (120s); expiry behaviour uses a scaled
// short budget through the same production path instead of waiting minutes.
// All synchronization uses causal barriers (entered/closed/result channels,
// gate-waiter predicates, a fake clock, or ShortTimeout helpers) — no sleeps
// or elapsed-time assertions.

var errWarmStartFailed = errors.New("warm start failed")

// warmShortAttemptBudget is a scaled stand-in for the 300s attempt budget:
// it drives the identical expiry path in the pool within a test's reach.
const warmShortAttemptBudget = 200 * time.Millisecond

type warmStartCall struct {
	idx             int
	spec            StartSpec
	ctx             context.Context
	enteredAt       time.Time
	hasDeadline     bool
	deadline        time.Time
	entered         chan struct{}
	closed          chan struct{} // closed when the fake process is Closed
	sawCtxDone      chan struct{} // closed when a cooperative handler sees ctx end
	ctxErrAtRelease error
	proc            *fakeEphemeralProcess
}

func (c *warmStartCall) newProc() *fakeEphemeralProcess {
	p := newFakeEphemeralProcess(c.idx, true)
	p.onClose = func(*fakeEphemeralProcess) { close(c.closed) }
	c.proc = p
	return p
}

type warmFakeBackend struct {
	mu      sync.Mutex
	calls   []*warmStartCall
	handler func(*warmStartCall) (Process, error)
}

func (b *warmFakeBackend) Start(ctx context.Context, spec StartSpec) (Process, error) {
	b.mu.Lock()
	call := &warmStartCall{
		idx:        len(b.calls) + 1,
		spec:       spec,
		ctx:        ctx,
		enteredAt:  time.Now(),
		entered:    make(chan struct{}),
		closed:     make(chan struct{}),
		sawCtxDone: make(chan struct{}),
	}
	call.deadline, call.hasDeadline = ctx.Deadline()
	b.calls = append(b.calls, call)
	handler := b.handler
	b.mu.Unlock()
	close(call.entered)
	if handler == nil {
		return call.newProc(), nil
	}
	return handler(call)
}

func (b *warmFakeBackend) call(idx int) *warmStartCall {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.calls[idx-1]
}

func warmCall(t *testing.T, b *warmFakeBackend, idx int) *warmStartCall {
	t.Helper()
	wstestutil.Wait(t, "backend start call exists", func() (bool, string) {
		return b.count() >= idx, "starts recorded so far below wanted index"
	})
	return b.call(idx)
}

func (b *warmFakeBackend) count() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.calls)
}

// warmBlockHandler blocks the first Start on release; later starts succeed
// immediately. Cooperative handlers also unblock on ctx cancellation (and
// signal sawCtxDone); noncooperative handlers ignore ctx entirely, modelling
// a backend stuck in a handshake that never observes cancellation promptly.
func warmBlockHandler(release <-chan struct{}, cooperative bool) func(*warmStartCall) (Process, error) {
	return func(call *warmStartCall) (Process, error) {
		if call.idx != 1 {
			return call.newProc(), nil
		}
		if cooperative {
			select {
			case <-release:
				return call.newProc(), nil
			case <-call.ctx.Done():
				close(call.sawCtxDone)
				return nil, call.ctx.Err()
			}
		}
		<-release
		call.ctxErrAtRelease = call.ctx.Err()
		return call.newProc(), nil
	}
}

func warmPool(t *testing.T, backend Backend, tune func(*EphemeralPoolOptions)) *EphemeralPool {
	t.Helper()
	opts := EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendAgy: backend},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	}
	if tune != nil {
		tune(&opts)
	}
	pool := NewEphemeralPool(opts)
	t.Cleanup(func() { _ = pool.Close() })
	return pool
}

func warmPreRouterSpec() AcquireSpec {
	return AcquireSpec{
		Harness:        BackendAgy,
		Model:          "flash",
		Effort:         "low",
		Mode:           PureOneShot,
		SystemPrompt:   "warm",
		IdleTTL:        10 * time.Minute,
		startupTimeout: preRouterBudget,
	}
}

func warmGate(t *testing.T) (chan struct{}, func()) {
	t.Helper()
	ch := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(ch) }) }
	t.Cleanup(release)
	return ch, release
}

type warmExecResult struct {
	text string
	err  error
}

func warmExecuteAsync(pool *EphemeralPool, ctx context.Context, req EphemeralRequest) chan warmExecResult {
	done := make(chan warmExecResult, 1)
	go func() {
		text, err := pool.Execute(ctx, req)
		done <- warmExecResult{text: text, err: err}
	}()
	return done
}

func warmEnsureWarmAsync(pool *EphemeralPool, ctx context.Context, spec AcquireSpec) chan error {
	done := make(chan error, 1)
	go func() { done <- pool.EnsureWarm(ctx, spec) }()
	return done
}

func warmWritePayload(t *testing.T, call *warmStartCall) string {
	t.Helper()
	dir := call.spec.ephemeralStateDir
	if dir == "" {
		t.Fatal("StartSpec.ephemeralStateDir was empty, want isolated state dir")
	}
	if err := os.WriteFile(filepath.Join(dir, "payload"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func warmWaitDirGone(t *testing.T, dir string) {
	t.Helper()
	wstestutil.Wait(t, "ephemeral state dir removed", func() (bool, string) {
		_, err := os.Stat(dir)
		if os.IsNotExist(err) {
			return true, "removed"
		}
		if err != nil {
			return false, err.Error()
		}
		return false, "state dir still present: " + dir
	})
}

func warmSends(t *testing.T, call *warmStartCall) []string {
	t.Helper()
	if call.proc == nil {
		t.Fatalf("start call %d produced no process", call.idx)
	}
	call.proc.mu.Lock()
	defer call.proc.mu.Unlock()
	return append([]string(nil), call.proc.sends...)
}

func warmAssertClosed(t *testing.T, call *warmStartCall) {
	t.Helper()
	wstestutil.WaitSignal(t, "fake process closed", call.closed)
}

func warmAssertNotClosed(t *testing.T, call *warmStartCall) {
	t.Helper()
	select {
	case <-call.closed:
		t.Fatalf("process %d was closed, want still warm", call.idx)
	default:
	}
}

// The first caller leaves (cancels) while its pool-owned start is in flight;
// a second caller queued behind the single-flight gate must join the same
// start (Start count stays 1), the late success is installed as the warm
// slot, and later calls reuse that one process.
func TestEphemeralPoolWarmCanceledCallerLateInstallSingleFlightAndReuse(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	ctx1, cancel1 := context.WithCancel(context.Background())
	res1 := warmExecuteAsync(pool, ctx1, EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "first Start entered", warmCall(t, backend, 1).entered)

	res2 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "second"})
	waitForGateWaiters(t, pool, 1)
	if got := backend.count(); got != 1 {
		t.Fatalf("starts while second caller queued = %d, want single-flight 1", got)
	}

	cancel1()
	if r := waitValue(t, "canceled first caller", res1); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("first caller err = %v, want context.Canceled", r.err)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts after first caller canceled = %d, want 1", got)
	}

	release()
	if r := waitValue(t, "queued second caller", res2); r.err != nil || r.text != "p1:second" {
		t.Fatalf("second caller = (%q, %v), want p1:second", r.text, r.err)
	}
	call1 := warmCall(t, backend, 1)
	if got := backend.count(); got != 1 {
		t.Fatalf("starts after late install = %d, want 1", got)
	}
	if sends := warmSends(t, call1); !slices.Equal(sends, []string{"second"}) {
		t.Fatalf("sends = %v, want only the queued caller's prompt", sends)
	}
	// The process context handed to Start carries no deadline and survived
	// the caller's cancellation; the attempt deadline is the 300s budget.
	if call1.hasDeadline {
		t.Fatal("Backend.Start ctx has a deadline, want none (deadline lives on the attempt)")
	}
	if call1.ctxErrAtRelease != nil {
		t.Fatalf("Start ctx err at release = %v, want nil (caller cancel must not cancel procCtx)", call1.ctxErrAtRelease)
	}
	if off := call1.spec.ephemeralStartupDeadline.Sub(call1.enteredAt); off <= 2*time.Minute || off > preRouterBudget {
		t.Fatalf("attempt deadline offset = %v, want in (2m, %v]", off, preRouterBudget)
	}
	warmAssertNotClosed(t, call1)

	r3, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "third"})
	if err != nil || r3 != "p1:third" {
		t.Fatalf("reuse call = (%q, %v), want p1:third", r3, err)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts after reuse = %d, want 1", got)
	}
}

// EnsureWarm resident-makes the exact slot with no prompt, no reset and no
// turn; the warm slot then honours the 10-minute idle TTL (fake clock):
// still resident at 9m, reused, evicted once 10m idle has elapsed.
func TestEphemeralPoolWarmEnsureWarmNoInferenceReuseAndTTL(t *testing.T) {
	clock := &warmFakeClock{now: time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)}
	backend := &warmFakeBackend{}
	pool := warmPool(t, backend, func(o *EphemeralPoolOptions) { o.Now = clock.Now })
	spec := warmPreRouterSpec()

	if err := pool.EnsureWarm(context.Background(), spec); err != nil {
		t.Fatalf("EnsureWarm: %v", err)
	}
	if err := pool.EnsureWarm(context.Background(), spec); err != nil {
		t.Fatalf("second EnsureWarm: %v", err)
	}
	call1 := warmCall(t, backend, 1)
	if got := backend.count(); got != 1 {
		t.Fatalf("starts = %d, want 1", got)
	}
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("EnsureWarm sent prompts %v, want no inference", sends)
	}
	call1.proc.mu.Lock()
	resets := call1.proc.resets
	call1.proc.mu.Unlock()
	if resets != 0 {
		t.Fatalf("EnsureWarm resets = %d, want 0", resets)
	}
	if pool.startupBudgetFor(spec) != preRouterBudget {
		t.Fatalf("warm budget = %v, want %v", pool.startupBudgetFor(spec), preRouterBudget)
	}

	clock.advance(9 * time.Minute)
	if evicted := pool.SweepIdle(); evicted != 0 {
		t.Fatalf("SweepIdle at 9m idle evicted %d, want 0 (10m TTL)", evicted)
	}
	warmAssertNotClosed(t, call1)

	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "hello"})
	if err != nil || text != "p1:hello" {
		t.Fatalf("Execute on warmed slot = (%q, %v), want p1:hello", text, err)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts after warmed Execute = %d, want 1", got)
	}

	// lastUsed was refreshed by the Execute above (fake now = +9m); a full
	// 10m of idleness after it must evict process and state dir.
	clock.advance(10 * time.Minute)
	if evicted := pool.SweepIdle(); evicted != 1 {
		t.Fatalf("SweepIdle after 10m idle evicted %d, want 1", evicted)
	}
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, call1.spec.ephemeralStateDir)
}

// Async prewarm: EnsureWarm's caller may leave while Start is in flight; the
// pool-owned finisher still installs the success, and a follow-up EnsureWarm
// (queued on the gate until publication) observes the warm slot with no
// second Start and no inference.
func TestEphemeralPoolWarmEnsureWarmCanceledCallerAsyncInstalls(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	ctx, cancel := context.WithCancel(context.Background())
	done := warmEnsureWarmAsync(pool, ctx, spec)
	wstestutil.WaitSignal(t, "prewarm Start entered", warmCall(t, backend, 1).entered)
	cancel()
	if err := waitValue(t, "canceled EnsureWarm", done); !errors.Is(err, context.Canceled) {
		t.Fatalf("EnsureWarm err = %v, want context.Canceled", err)
	}

	release()
	if err := pool.EnsureWarm(context.Background(), spec); err != nil {
		t.Fatalf("follow-up EnsureWarm: %v", err)
	}
	call1 := warmCall(t, backend, 1)
	if got := backend.count(); got != 1 {
		t.Fatalf("starts = %d, want 1 (late prewarm install must be reused)", got)
	}
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("prewarm sends = %v, want none", sends)
	}
	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "hi"})
	if err != nil || text != "p1:hi" {
		t.Fatalf("Execute after prewarm = (%q, %v), want p1:hi", text, err)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts after warmed Execute = %d, want 1", got)
	}
}

// A failed prewarm installs nothing, cleans up its process and state dir,
// and a later EnsureWarm retries with a fresh start that succeeds.
func TestEphemeralPoolWarmEnsureWarmFailureCleanupAndRetry(t *testing.T) {
	backend := &warmFakeBackend{handler: func(call *warmStartCall) (Process, error) {
		if call.idx == 1 {
			if err := os.WriteFile(filepath.Join(call.spec.ephemeralStateDir, "payload"), []byte("x"), 0o600); err != nil {
				return nil, err
			}
			return call.newProc(), errWarmStartFailed
		}
		return call.newProc(), nil
	}}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	err := pool.EnsureWarm(context.Background(), spec)
	if !errors.Is(err, errWarmStartFailed) {
		t.Fatalf("EnsureWarm err = %v, want wrapped errWarmStartFailed", err)
	}
	call1 := warmCall(t, backend, 1)
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, call1.spec.ephemeralStateDir)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("failed prewarm sends = %v, want none", sends)
	}

	if err := pool.EnsureWarm(context.Background(), spec); err != nil {
		t.Fatalf("retry EnsureWarm: %v", err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts after retry = %d, want 2", got)
	}
	text, err2 := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "hi"})
	if err2 != nil || text != "p2:hi" {
		t.Fatalf("Execute after retry = (%q, %v), want p2:hi", text, err2)
	}
}

// Late failure after caller cancellation: the canceled Execute has already
// returned when the gated backend finally returns a process together with
// an error. The pool-owned finisher must clean up both (process closed,
// state dir removed), install nothing, and leave the slot usable for a
// successful fresh retry.
func TestEphemeralPoolWarmLateFailureAfterCallerCancelCleanupAndRetry(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: func(call *warmStartCall) (Process, error) {
		if call.idx != 1 {
			return call.newProc(), nil
		}
		<-releaseCh
		return call.newProc(), errWarmStartFailed
	}}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	ctx, cancel := context.WithCancel(context.Background())
	res := warmExecuteAsync(pool, ctx, EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := warmWritePayload(t, call1)

	cancel()
	if r := waitValue(t, "canceled caller", res); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("caller err = %v, want context.Canceled", r.err)
	}

	// The caller is gone; only now release the backend's late (proc, err).
	release()
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, dir1)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("late-failure proc sends = %v, want none", sends)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts = %d, want 1", got)
	}

	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "retry"})
	if err != nil || text != "p2:retry" {
		t.Fatalf("fresh retry = (%q, %v), want p2:retry", text, err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts after retry = %d, want 2", got)
	}
}

// Close after the caller has canceled: the pool-owned attempt is cancelled
// by pool shutdown, the gate is released, and the backend's late success is
// cleaned up off-slot (process closed, state dir removed), never installed.
func TestEphemeralPoolWarmCloseAfterCallerCancelCleansLateProcAndStateDir(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	ctx, cancel := context.WithCancel(context.Background())
	res := warmExecuteAsync(pool, ctx, EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := warmWritePayload(t, call1)

	cancel()
	if r := waitValue(t, "canceled caller", res); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("caller err = %v, want context.Canceled", r.err)
	}

	closeDone := make(chan error, 1)
	go func() { closeDone <- pool.Close() }()
	release()
	if err := waitValue(t, "pool Close", closeDone); err != nil {
		t.Fatalf("pool.Close: %v", err)
	}
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, dir1)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("sends = %v, want none (stale late proc must never serve)", sends)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts = %d, want 1", got)
	}
}

// InvalidateHarness after the caller has canceled: the pending pool-owned
// attempt is cancelled promptly, the gate frees for a fresh start while the
// old backend is still blocked, and its late stale success is cleaned up
// (process + state dir) without disturbing the fresh warm slot.
func TestEphemeralPoolWarmInvalidateAfterCallerCancelLateStaleSuccessCleanup(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	ctx, cancel := context.WithCancel(context.Background())
	res := warmExecuteAsync(pool, ctx, EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := warmWritePayload(t, call1)

	cancel()
	if r := waitValue(t, "canceled caller", res); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("caller err = %v, want context.Canceled", r.err)
	}
	if evicted := pool.InvalidateHarness(BackendAgy); evicted != 0 {
		t.Fatalf("InvalidateHarness evicted %d idle slots, want 0 (slot busy with pending start)", evicted)
	}

	res2 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "fresh"})
	if r := waitValue(t, "fresh Execute after invalidation", res2); r.err != nil || r.text != "p2:fresh" {
		t.Fatalf("fresh Execute = (%q, %v), want p2:fresh", r.text, r.err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts = %d, want 2 (fresh retry while first backend still blocked)", got)
	}

	release()
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, dir1)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("stale proc sends = %v, want none", sends)
	}
	warmAssertNotClosed(t, warmCall(t, backend, 2))

	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "again"})
	if err != nil || text != "p2:again" {
		t.Fatalf("reuse of fresh slot = (%q, %v), want p2:again", text, err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts after reuse = %d, want 2", got)
	}
}

// InvalidateHarness with the caller still present: the in-flight pool-owned
// attempt is cancelled promptly (the waiting caller observes cancellation),
// the gate frees, and the backend's late stale success is cleaned up instead
// of being installed under the pre-invalidation epoch.
func TestEphemeralPoolWarmInvalidateWithCallerPresentLateStaleSuccessCleanup(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()

	res := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := warmWritePayload(t, call1)

	pool.InvalidateHarness(BackendAgy)
	if r := waitValue(t, "caller present at invalidation", res); !errors.Is(r.err, context.Canceled) {
		t.Fatalf("caller err = %v, want context.Canceled", r.err)
	}

	res2 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "fresh"})
	if r := waitValue(t, "fresh Execute after invalidation", res2); r.err != nil || r.text != "p2:fresh" {
		t.Fatalf("fresh Execute = (%q, %v), want p2:fresh", r.text, r.err)
	}

	release()
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, dir1)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("stale proc sends = %v, want none", sends)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts = %d, want 2", got)
	}
}

// The attempt budget is independent of any caller's deadline: a caller whose
// short deadline expires leaves the 300s pool-owned attempt (and its
// deadline-free procCtx) alive for late installation, while an ordinary
// caller on the default pool gets the 120s default attempt deadline.
func TestEphemeralPoolWarmAttemptIndependentOfCallerDeadlineAndDefaults(t *testing.T) {
	t.Run("preRouter300SurvivesCallerDeadline", func(t *testing.T) {
		releaseCh, release := warmGate(t)
		backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
		pool := warmPool(t, backend, nil)
		spec := warmPreRouterSpec()

		ctx, cancel := wstestutil.ShortTimeoutContext(t, time.Second)
		defer cancel()
		res := warmExecuteAsync(pool, ctx, EphemeralRequest{Acquire: spec, Prompt: "first"})
		wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
		call1 := warmCall(t, backend, 1)

		if r := waitValue(t, "caller deadline expiry", res); !errors.Is(r.err, context.DeadlineExceeded) {
			t.Fatalf("caller err = %v, want context.DeadlineExceeded", r.err)
		}
		if call1.hasDeadline {
			t.Fatal("Backend.Start ctx has a deadline, want none")
		}
		if off := call1.spec.ephemeralStartupDeadline.Sub(call1.enteredAt); off <= 2*time.Minute || off > preRouterBudget {
			t.Fatalf("attempt deadline offset = %v, want in (2m, %v]", off, preRouterBudget)
		}

		release()
		if err := pool.EnsureWarm(context.Background(), spec); err != nil {
			t.Fatalf("EnsureWarm after caller deadline: %v", err)
		}
		if call1.ctxErrAtRelease != nil {
			t.Fatalf("Start ctx err at release = %v, want nil (caller deadline must not cancel procCtx)", call1.ctxErrAtRelease)
		}
		if got := backend.count(); got != 1 {
			t.Fatalf("starts = %d, want 1 (attempt installed despite caller deadline)", got)
		}
	})

	t.Run("default120AttemptDeadline", func(t *testing.T) {
		backend := &warmFakeBackend{}
		pool := warmPool(t, backend, nil)
		if DefaultEphemeralStartupTimeout != 2*time.Minute {
			t.Fatalf("DefaultEphemeralStartupTimeout = %v, want 2m", DefaultEphemeralStartupTimeout)
		}
		if preRouterBudget != 5*time.Minute {
			t.Fatalf("preRouterBudget = %v, want 5m", preRouterBudget)
		}
		if got := pool.startupBudgetFor(warmPreRouterSpec()); got != preRouterBudget {
			t.Fatalf("startupBudgetFor(pre-router spec) = %v, want %v", got, preRouterBudget)
		}
		if got := pool.startupBudgetFor(AcquireSpec{Harness: BackendAgy}); got != DefaultEphemeralStartupTimeout {
			t.Fatalf("startupBudgetFor(default spec) = %v, want %v", got, DefaultEphemeralStartupTimeout)
		}

		spec := AcquireSpec{Harness: BackendAgy, Model: "flash", Effort: "low", Mode: PureOneShot}
		text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "hi"})
		if err != nil || text != "p1:hi" {
			t.Fatalf("Execute = (%q, %v), want p1:hi", text, err)
		}
		call1 := warmCall(t, backend, 1)
		if call1.hasDeadline {
			t.Fatal("Backend.Start ctx has a deadline, want none")
		}
		if off := call1.spec.ephemeralStartupDeadline.Sub(call1.enteredAt); off <= time.Minute || off > DefaultEphemeralStartupTimeout {
			t.Fatalf("default attempt deadline offset = %v, want in (1m, %v]", off, DefaultEphemeralStartupTimeout)
		}
	})
}

// Queue budget vs attempt budget: a pre-router caller queued behind a busy
// slot waits out the per-spec budget, not a short pool default (scaled here
// with a 150ms pool default), while a default caller queued on the same pool
// times out at that pool default. Behavioural counterpart of the
// startupBudgetFor value assertions in the deadline test.
func TestEphemeralPoolWarmQueueBudgetDistinctFromPoolDefault(t *testing.T) {
	const shortPoolDefault = 150 * time.Millisecond
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, func(o *EphemeralPoolOptions) { o.StartupTimeout = shortPoolDefault })
	spec := warmPreRouterSpec()

	res1 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "holder"})
	wstestutil.WaitSignal(t, "holder Start entered", warmCall(t, backend, 1).entered)

	// Queue the 300s-budget caller first, then an ordinary default-budget
	// caller on the same key behind it. The default caller's own pool-default
	// DeadlineExceeded is the causal barrier proving the short default has
	// lapsed while the pre-router caller ahead of it must still be queued:
	// if the pre-router queue were clipped to the pool default it would have
	// timed out first (FIFO), ahead of the default caller.
	res2 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "second"})
	waitForGateWaiters(t, pool, 1)
	defaultSpec := spec
	defaultSpec.startupTimeout = 0
	resDefault := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: defaultSpec, Prompt: "default"})
	waitForGateWaiters(t, pool, 2)
	if r := waitValue(t, "default-budget caller behind pre-router caller", resDefault); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("default caller err = %v, want context.DeadlineExceeded at pool default", r.err)
	}
	select {
	case r := <-res2:
		t.Fatalf("queued pre-router caller finished early: (%q, %v)", r.text, r.err)
	default:
	}

	release()
	if r := waitValue(t, "holder", res1); r.err != nil || r.text != "p1:holder" {
		t.Fatalf("holder = (%q, %v), want p1:holder", r.text, r.err)
	}
	if r := waitValue(t, "queued pre-router caller", res2); r.err != nil || r.text != "p1:second" {
		t.Fatalf("queued pre-router caller = (%q, %v), want p1:second", r.text, r.err)
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("starts = %d, want 1", got)
	}
}

// Attempt expiry (scaled short budget): the attempt's procCtx is cancelled,
// its state dir is cleaned up once the cooperative backend returns, and the
// next caller starts fresh successfully.
func TestEphemeralPoolWarmAttemptExpiryCooperativeCleanupAndFreshRetry(t *testing.T) {
	releaseCh, _ := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, true)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()
	spec.startupTimeout = warmShortAttemptBudget

	res := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := call1.spec.ephemeralStateDir

	if r := waitValue(t, "attempt expiry", res); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("caller err = %v, want context.DeadlineExceeded from attempt expiry", r.err)
	}
	wstestutil.WaitSignal(t, "procCtx cancelled at attempt expiry", call1.sawCtxDone)
	warmWaitDirGone(t, dir1)

	fresh := warmPreRouterSpec()
	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: fresh, Prompt: "retry"})
	if err != nil || text != "p2:retry" {
		t.Fatalf("fresh retry = (%q, %v), want p2:retry", text, err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts = %d, want 2", got)
	}
}

// Attempt expiry with a noncooperative backend: even though Start never
// returns (and ignores cancellation), expiry releases the slot gate so the
// next caller starts fresh immediately; when the blocked backend finally
// returns its late success, it is cleaned up off-slot (process + state dir)
// and never displaces the fresh warm slot.
func TestEphemeralPoolWarmAttemptExpiryNoncooperativeLateSuccessDoesNotHoldGate(t *testing.T) {
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: warmBlockHandler(releaseCh, false)}
	pool := warmPool(t, backend, nil)
	spec := warmPreRouterSpec()
	spec.startupTimeout = warmShortAttemptBudget

	res := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: spec, Prompt: "first"})
	wstestutil.WaitSignal(t, "Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	dir1 := warmWritePayload(t, call1)

	if r := waitValue(t, "attempt expiry", res); !errors.Is(r.err, context.DeadlineExceeded) {
		t.Fatalf("caller err = %v, want context.DeadlineExceeded from attempt expiry", r.err)
	}

	fresh := warmPreRouterSpec()
	res2 := warmExecuteAsync(pool, context.Background(), EphemeralRequest{Acquire: fresh, Prompt: "fresh"})
	if r := waitValue(t, "fresh Execute while first backend blocked", res2); r.err != nil || r.text != "p2:fresh" {
		t.Fatalf("fresh Execute = (%q, %v), want p2:fresh (gate must be free)", r.text, r.err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts = %d, want 2", got)
	}

	release()
	warmAssertClosed(t, call1)
	warmWaitDirGone(t, dir1)
	if sends := warmSends(t, call1); len(sends) != 0 {
		t.Fatalf("late stale proc sends = %v, want none", sends)
	}
	warmAssertNotClosed(t, warmCall(t, backend, 2))

	text, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: fresh, Prompt: "again"})
	if err != nil || text != "p2:again" {
		t.Fatalf("reuse of fresh slot = (%q, %v), want p2:again", text, err)
	}
	if got := backend.count(); got != 2 {
		t.Fatalf("starts after reuse = %d, want 2", got)
	}
}

type warmFakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *warmFakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *warmFakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
