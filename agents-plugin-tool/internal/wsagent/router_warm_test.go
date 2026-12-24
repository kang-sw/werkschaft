package wsagent

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// routerWarmFakePool is a SupervisorPool + routerWarmer double for the
// fire-and-forget prewarm triggers. EnsureWarm optionally blocks on a gate
// so a test can prove the trigger (toggle, registration, late wiring)
// returned while the warm-up was still in flight; every call records its
// spec and context deadline. Execute returns a scripted decision.
type routerWarmFakePool struct {
	mu       sync.Mutex
	calls    []routerWarmCall
	execs    []EphemeralRequest
	entered  chan struct{}
	done     chan struct{}
	gate     chan struct{}
	released sync.Once
	warmErr  error
}

type routerWarmCall struct {
	spec        AcquireSpec
	at          time.Time
	deadline    time.Time
	hasDeadline bool
}

func newRouterWarmFakePool(gated bool) *routerWarmFakePool {
	p := &routerWarmFakePool{
		entered: make(chan struct{}, 8),
		done:    make(chan struct{}, 8),
	}
	if gated {
		p.gate = make(chan struct{})
	}
	return p
}

func (p *routerWarmFakePool) release() {
	p.released.Do(func() {
		if p.gate != nil {
			close(p.gate)
		}
	})
}

func (p *routerWarmFakePool) EnsureWarm(ctx context.Context, spec AcquireSpec) error {
	deadline, ok := ctx.Deadline()
	p.mu.Lock()
	p.calls = append(p.calls, routerWarmCall{spec: spec, at: time.Now(), deadline: deadline, hasDeadline: ok})
	gate, err := p.gate, p.warmErr
	p.mu.Unlock()
	p.entered <- struct{}{}
	if gate != nil {
		select {
		case <-gate:
		case <-ctx.Done():
			err = ctx.Err()
		}
	}
	p.done <- struct{}{}
	return err
}

func (p *routerWarmFakePool) Execute(_ context.Context, req EphemeralRequest) (string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.execs = append(p.execs, req)
	return routerDecision("explore_new"), nil
}

func (p *routerWarmFakePool) SupportsHarness(string) bool { return true }

func (p *routerWarmFakePool) warmCalls() []routerWarmCall {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]routerWarmCall(nil), p.calls...)
}

func (p *routerWarmFakePool) classifications() []EphemeralRequest {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]EphemeralRequest(nil), p.execs...)
}

// checkRouterWarmSpec pins the pre-router acquire contract on a recorded
// EnsureWarm call: the 10-minute router idle TTL, the 300s startup budget
// (both on the spec and on the warm context), and the one-shot tiny mode.
func checkRouterWarmSpec(t *testing.T, call routerWarmCall) {
	t.Helper()
	if call.spec.IdleTTL != 10*time.Minute {
		t.Fatalf("warm IdleTTL = %v, want 10m (userRouter.idleTTL)", call.spec.IdleTTL)
	}
	if call.spec.startupTimeout != preRouterBudget || preRouterBudget != 300*time.Second {
		t.Fatalf("warm startupTimeout = %v (budget %v), want 300s", call.spec.startupTimeout, preRouterBudget)
	}
	if !call.hasDeadline {
		t.Fatal("warm context has no deadline, want the 300s preRouterBudget")
	}
	if off := call.deadline.Sub(call.at); off <= 290*time.Second || off > preRouterBudget {
		t.Fatalf("warm context budget = %v, want in (290s, %v]", off, preRouterBudget)
	}
	if call.spec.Mode != PureOneShot || strings.TrimSpace(call.spec.Model) == "" || call.spec.SystemPrompt != routerInstructions {
		t.Fatalf("warm spec = %+v, want the tiny one-shot router spec", call.spec)
	}
}

// Fire-and-forget prewarm triggers: a committed OFF->ON toggle, late router
// wiring for an already-enabled resident lead, and enabled-session
// initialization (reopen). Each gated EnsureWarm proves its trigger
// returned before the warm-up finished; a failed warm stays silent and the
// later classification still succeeds on the same slot key.
func TestRouterWarmTriggers(t *testing.T) {
	t.Run("toggleOnSilentFailureThenClassificationSameKey", func(t *testing.T) {
		f := newSilentFixture(t)
		r, id := f.runner, f.lead.ReplyID
		pool := newRouterWarmFakePool(true)
		pool.warmErr = errWarmStartFailed
		t.Cleanup(pool.release)
		r.SetUserRouter(pool, nil)
		// Toggle ON returns while EnsureWarm is still gated; the entered
		// signal below is only reachable after the toggle committed.
		enableRouter(t, r, id, true)
		wstestutil.WaitSignal(t, "toggle prewarm entered", pool.entered)
		calls := pool.warmCalls()
		if len(calls) != 1 {
			t.Fatalf("warm calls after toggle = %d, want 1 (disabled wiring must not warm)", len(calls))
		}
		checkRouterWarmSpec(t, calls[0])
		pool.release()
		wstestutil.WaitSignal(t, "toggle prewarm finished", pool.done)
		// The warm failure was silent: classification still succeeds and
		// uses the exact AcquireSpec key the warm-up attempted.
		if route := r.ClassifyPageInput(context.Background(), id, routerQuestion("Where is the parser?")); route == nil {
			t.Fatal("classification after silent prewarm failure produced no candidate")
		}
		execs := pool.classifications()
		if len(execs) != 1 || execs[0].Acquire != calls[0].spec {
			t.Fatalf("classification acquire = %+v, want the warm spec %+v", execs, calls[0].spec)
		}
		if got := pool.warmCalls(); len(got) != 1 {
			t.Fatalf("warm calls after classification = %d, want 1", len(got))
		}
		f.quiet(t)
	})

	t.Run("lateRouterWiring", func(t *testing.T) {
		f := newSilentFixture(t)
		r, id := f.runner, f.lead.ReplyID
		// Enabled before any router is wired: the toggle cannot warm yet.
		enableRouter(t, r, id, true)
		pool := newRouterWarmFakePool(true)
		t.Cleanup(pool.release)
		// Late wiring returns while the prewarm is still gated.
		r.SetUserRouter(pool, nil)
		wstestutil.WaitSignal(t, "late-wiring prewarm entered", pool.entered)
		calls := pool.warmCalls()
		if len(calls) != 1 {
			t.Fatalf("warm calls after late wiring = %d, want 1", len(calls))
		}
		checkRouterWarmSpec(t, calls[0])
		pool.release()
		wstestutil.WaitSignal(t, "late-wiring prewarm finished", pool.done)
	})

	t.Run("enabledSessionReopen", func(t *testing.T) {
		f := newSilentFixture(t)
		r, id := f.runner, f.lead.ReplyID
		enableRouter(t, r, id, true)
		pool := newRouterWarmFakePool(true)
		t.Cleanup(pool.release)
		r.SetUserRouter(pool, nil)
		wstestutil.WaitSignal(t, "initial prewarm entered", pool.entered)
		pool.release()
		wstestutil.WaitSignal(t, "initial prewarm finished", pool.done)
		if _, err := r.CloseConversation(id); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Reopen(id); err != nil {
			t.Fatal(err)
		}
		wstestutil.WaitSignal(t, "reopen prewarm entered", pool.entered)
		wstestutil.WaitSignal(t, "reopen prewarm finished", pool.done)
		calls := pool.warmCalls()
		if len(calls) != 2 {
			t.Fatalf("warm calls after reopen = %d, want 2 (late wiring + enabled init)", len(calls))
		}
		checkRouterWarmSpec(t, calls[1])
		if calls[1].spec != calls[0].spec {
			t.Fatalf("reopen warm spec %+v differs from initial %+v, want the same slot key", calls[1].spec, calls[0].spec)
		}
	})
}

// Real-pool cold path: late wiring starts a gated cold Start through the
// real EphemeralPool, a classification queued behind it reuses the single
// late-installed process, and the fake backend answers the decision.
func TestRouterWarmRealPoolColdStartClassification(t *testing.T) {
	f := newSilentFixture(t)
	r, id := f.runner, f.lead.ReplyID
	releaseCh, release := warmGate(t)
	backend := &warmFakeBackend{handler: func(call *warmStartCall) (Process, error) {
		<-releaseCh
		proc := call.newProc()
		proc.onSend = func(fp *fakeEphemeralProcess, _ string) {
			fp.events <- Event{Live: &wslive.Event{Kind: wslive.KindReply, Text: routerDecision("explore_new"), Final: true}}
			fp.events <- Event{TurnEnd: true}
		}
		return proc, nil
	}}
	pool := NewEphemeralPool(EphemeralPoolOptions{
		Backends:      map[string]Backend{BackendClaude: backend},
		ScratchRoot:   t.TempDir(),
		SweepInterval: -1,
	})
	defer func() { _ = pool.Close() }()

	enableRouter(t, r, id, true)
	// Late wiring fire-and-forgets the cold prewarm and returns while the
	// backend Start is still gated.
	r.SetUserRouter(pool, nil)
	wstestutil.WaitSignal(t, "real pool cold Start entered", warmCall(t, backend, 1).entered)
	call1 := warmCall(t, backend, 1)
	if call1.hasDeadline {
		t.Fatal("pool-owned Start ctx has a deadline, want none (the attempt deadline lives on the spec)")
	}
	if off := call1.spec.ephemeralStartupDeadline.Sub(call1.enteredAt); off <= 2*time.Minute || off > preRouterBudget {
		t.Fatalf("cold attempt deadline offset = %v, want in (2m, %v]", off, preRouterBudget)
	}

	results := make(chan wsdashboard.PageRoute, 1)
	go func() {
		results <- r.ClassifyPageInput(context.Background(), id, routerQuestion("Where is the parser?"))
	}()
	// Causal barrier: the classification is queued on the slot gate before
	// the cold start is released, so it must join the same attempt.
	waitForGateWaiters(t, pool, 1)
	release()
	route, _ := wstestutil.WaitSignalOr(t, "cold classification candidate", nil, results)
	if route == nil {
		t.Fatal("cold classification produced no candidate")
	}
	if got := backend.count(); got != 1 {
		t.Fatalf("backend starts = %d, want 1 (warm + classification share the cold start)", got)
	}
	sends := warmSends(t, call1)
	if len(sends) != 1 || !strings.Contains(sends[0], "Where is the parser?") {
		t.Fatalf("classification sends = %q, want one classifier prompt on the cold process", sends)
	}
	f.quiet(t)
}
