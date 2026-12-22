package wsagent

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdashboard"
	"github.com/kang-sw/devenv/internal/wsinbox"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Acceptance coverage for genuine pre-card failures (ticket sections 3-4):
// broken explorer/board specs and classifier failures publish one
// runtime_failure marker, ordinary skips and cancellations never do, and
// every pre-admission decline falls back to exactly one ordinary Lead
// delivery. Post-card worker failures publish a failed card only.

func routerFailureCount(t *testing.T, r *Runner, id, reason string) uint64 {
	t.Helper()
	sum := r.RouterPreExecute(id)
	if sum == nil {
		t.Fatal("missing pre-execute summary")
	}
	return sum.Counts[reason]
}

func checkRouterNoFailureMarker(t *testing.T, r *Runner, id string) {
	t.Helper()
	if snap := r.RouterHistory(id); snap.RuntimeFailure != nil {
		t.Fatalf("unexpected runtime failure marker %+v", snap.RuntimeFailure)
	}
}

func checkRouterFailureMarker(t *testing.T, r *Runner, id, reason string) wsdashboard.RouterSnapshot {
	t.Helper()
	snap := r.RouterHistory(id)
	if snap.RuntimeFailure == nil || snap.RuntimeFailure.Reason != reason || snap.RuntimeFailure.ID == "" {
		t.Fatalf("runtime failure = %+v, want %q", snap.RuntimeFailure, reason)
	}
	return snap
}

// checkRouterFallbackOnce commits a declined (nil-route) staged message with
// no admit callback and proves exactly one ordinary record is published.
func checkRouterFallbackOnce(t *testing.T, staged *wsinbox.StagedMessage) {
	t.Helper()
	dir := wsinbox.Dir(t.TempDir())
	id, routed, err := staged.Commit(dir, true, nil)
	if err != nil || routed || id == "" {
		t.Fatalf("fallback commit = %q routed=%v err=%v", id, routed, err)
	}
	held, err := wsinbox.Held(dir)
	if err != nil || len(held) != 1 || held[0].ID() != id {
		t.Fatalf("fallback held %+v err=%v", held, err)
	}
	if _, _, err := staged.Commit(dir, true, nil); err == nil {
		t.Fatal("second fallback commit succeeded")
	}
}

// newBrokenExploreFixture builds a router fixture whose explore:small spec
// genuinely fails (backend cannot isolate native tools and declares no
// silent prompt handler), while the Lead itself stays live.
func newBrokenExploreFixture(t *testing.T) *routerFixture {
	t.Helper()
	s := newSilentFixtureWithCutover(t, &ExecCutoverSupport{RejectTools: []string{"shell"}})
	f := &routerFixture{s, newFakeSupervisorPool(), s.runner.resident(s.lead.ReplyID)}
	if f.c == nil {
		t.Fatal("missing resident Lead")
	}
	enableRouter(t, f.runner, f.c.id, true)
	f.lead = f.c.record()
	return f
}

func TestRouterFailureExploreSpecEligibility(t *testing.T) {
	f := newBrokenExploreFixture(t)
	r, id := f.runner, f.c.id
	live, err := r.routerExploreEligibility(id)
	if !live || err == nil {
		t.Fatalf("eligibility = live=%v err=%v, want genuine spec error", live, err)
	}
	var notified []string
	r.SetUserRouter(f.pool, func(replyID string) { notified = append(notified, replyID) })
	before := r.RouterHistory(id)

	staged, err := wsinbox.StageMessage(routerQuestion("Where is the parser?"), time.Now(), false)
	if err != nil {
		t.Fatal(err)
	}
	if route := r.ClassifyPageInput(context.Background(), id, staged.Entry()); route != nil {
		t.Fatal("broken explore spec produced a route")
	}
	if len(f.pool.requests()) != 0 {
		t.Fatal("classifier ran without targets")
	}
	after := checkRouterFailureMarker(t, r, id, routerSkipExploreSpecFailed)
	if after.Revision != before.Revision+1 || len(notified) != 1 || notified[0] != id {
		t.Fatalf("revision %d->%d notified=%v", before.Revision, after.Revision, notified)
	}
	if got := routerFailureCount(t, r, id, routerSkipExploreSpecFailed); got != 1 {
		t.Fatalf("explore_spec_failed count = %d", got)
	}
	if got := routerFailureCount(t, r, id, routerSkipNoTargets); got != 1 {
		t.Fatalf("no_targets count = %d, want the empty-target gate preserved", got)
	}
	if got := routerFailureCount(t, r, id, routerSkipExploreUnavailable); got != 0 {
		t.Fatalf("explore_unavailable count = %d, spec failure is not unavailability", got)
	}
	checkRouterFallbackOnce(t, staged)
	f.quiet(t)
}

func TestRouterFailureExploreSpecWithExistingTarget(t *testing.T) {
	f := newBrokenExploreFixture(t)
	r, id := f.runner, f.c.id
	r.SetUserRouter(f.pool, nil)
	// A sibling target survives registration; the broken explore route must
	// still be diagnosed instead of silently vanishing from the schema.
	r.userRouter.Load().register = func(_ *conv, _ Record, _ wsinbox.Entry, targets routerTargets) error {
		targets[boardDirect] = routerTarget{description: "Read board", board: boardDirect,
			admit: func(wsinbox.Record) func() { return nil }}
		return nil
	}
	before := r.RouterHistory(id)
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if route := r.ClassifyPageInput(context.Background(), id, routerQuestion("Which items are open?")); route != nil {
		t.Fatal("lead decision produced a route")
	}
	if len(f.pool.requests()) != 1 {
		t.Fatalf("classifier calls = %d, want classification with the surviving target", len(f.pool.requests()))
	}
	checkRouterSchema(t, f.pool.requests()[0], "lead", boardDirect)
	after := checkRouterFailureMarker(t, r, id, routerSkipExploreSpecFailed)
	if after.Revision != before.Revision+1 {
		t.Fatalf("revision %d->%d", before.Revision, after.Revision)
	}
	if got := routerFailureCount(t, r, id, routerSkipExploreSpecFailed); got != 1 {
		t.Fatalf("explore_spec_failed count = %d", got)
	}
	if got := routerFailureCount(t, r, id, routerSkipNoTargets); got != 0 {
		t.Fatalf("no_targets count = %d with a surviving target", got)
	}
	f.quiet(t)
}

func TestRouterFailureExploreSpecRecheckAtAdmission(t *testing.T) {
	f := newRouterFixture(t)
	r, id := f.runner, f.c.id
	var notified []string
	r.SetUserRouter(f.pool, func(replyID string) { notified = append(notified, replyID) })
	before := r.RouterHistory(id)
	route, staged := f.classify(t, "explore_new", "Where is the entry point?")
	// The spec breaks between classification and admission recheck.
	r.SetEndpoint("")
	checkRouterFallback(t, route, staged)
	after := checkRouterFailureMarker(t, r, id, routerSkipExploreSpecFailed)
	if after.Revision != before.Revision+1 || len(notified) != 1 {
		t.Fatalf("revision %d->%d notified=%v", before.Revision, after.Revision, notified)
	}
	if got := routerFailureCount(t, r, id, routerSkipExploreSpecFailed); got != 1 {
		t.Fatalf("explore_spec_failed count = %d", got)
	}
	if len(r.RouterHistory(id).Cards) != 0 || f.backend.startCount() != 0 {
		t.Fatal("failed recheck published a card or worker")
	}
	f.quiet(t)
}

func TestRouterFailureLateContextNoMarker(t *testing.T) {
	f := newRouterFixture(t)
	gate := newGate(t, func() {})
	f.runner.SetUserRouter(supervisorFuncPool(func(context.Context, EphemeralRequest) (string, error) {
		gate.wait()
		return "", errors.New("backend secret")
	}), nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan wsdashboard.PageRoute, 1)
	go func() { result <- f.runner.ClassifyPageInput(ctx, f.c.id, routerQuestion("Where is the server?")) }()
	gate.awaitEntered(t)
	cancel()
	route, _ := wstestutil.WaitSignalOr(t, "caller fell back", nil, result)
	if route != nil {
		t.Fatal("canceled classification produced a route")
	}
	// The classifier is still computing behind the gate; releasing it with a
	// genuine error after the fallback must stay a canceled skip, no marker.
	gate.release()
	wstestutil.Wait(t, "late classifier recorded canceled", func() (bool, string) {
		n := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifyCanceled)
		return n == 1, fmt.Sprintf("classify_canceled=%d", n)
	})
	checkRouterNoFailureMarker(t, f.runner, f.c.id)
	if got := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifierExecute); got != 0 {
		t.Fatalf("classifier_execute_failed count = %d for a late error", got)
	}
	f.quiet(t)
}

type routerCancelAcquirePool struct{ cancel context.CancelFunc }

func (p routerCancelAcquirePool) SupportsHarness(string) bool { p.cancel(); return false }
func (routerCancelAcquirePool) Execute(context.Context, EphemeralRequest) (string, error) {
	return routerDecision("lead"), nil
}

func TestRouterFailureOrdinarySkipsNoMarker(t *testing.T) {
	t.Run("disabled", func(t *testing.T) {
		f := newRouterFixture(t)
		enableRouter(t, f.runner, f.c.id, false)
		if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatal("disabled router classified")
		}
		checkRouterNoFailureMarker(t, f.runner, f.c.id)
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipRouterDisabled); got != 1 {
			t.Fatalf("router_disabled count = %d", got)
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("disabled router called the classifier")
		}
		f.quiet(t)
	})
	t.Run("classifier busy", func(t *testing.T) {
		f := newRouterFixture(t)
		u := f.runner.userRouter.Load()
		for range cap(u.classifying) {
			u.classifying <- struct{}{}
		}
		defer func() {
			for range cap(u.classifying) {
				<-u.classifying
			}
		}()
		if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatal("busy classifier produced a route")
		}
		checkRouterNoFailureMarker(t, f.runner, f.c.id)
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifierBusy); got != 1 {
			t.Fatalf("classifier_busy count = %d", got)
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("busy classifier called the pool")
		}
		f.quiet(t)
	})
	t.Run("no targets no room", func(t *testing.T) {
		f := newRouterFixture(t)
		rr := &f.c.router
		rr.mu.Lock()
		for i := range routerRosterLimit {
			rr.slots = append(rr.slots, &routerSlot{routerAgent: routerAgent{
				ID: fmt.Sprintf("explore-busy-%d", i), State: "busy"}})
		}
		rr.mu.Unlock()
		defer func() {
			rr.mu.Lock()
			rr.slots = nil
			rr.mu.Unlock()
		}()
		if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatal("full roster produced a route")
		}
		checkRouterNoFailureMarker(t, f.runner, f.c.id)
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipNoTargets); got != 1 {
			t.Fatalf("no_targets count = %d", got)
		}
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipExploreSpecFailed); got != 0 {
			t.Fatalf("explore_spec_failed count = %d for a full roster", got)
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("classifier ran without targets")
		}
		f.quiet(t)
	})
	t.Run("acquire canceled", func(t *testing.T) {
		f := newRouterFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		f.runner.SetUserRouter(routerCancelAcquirePool{cancel: cancel}, nil)
		if route := f.runner.ClassifyPageInput(ctx, f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatal("canceled acquisition produced a route")
		}
		checkRouterNoFailureMarker(t, f.runner, f.c.id)
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifyCanceled); got != 1 {
			t.Fatalf("classify_canceled count = %d", got)
		}
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifierAcquire); got != 0 {
			t.Fatalf("classifier_acquire_failed count = %d for a canceled acquisition", got)
		}
		f.quiet(t)
	})
}

func TestRouterFailureBoardGates(t *testing.T) {
	t.Run("ineligible structured input", func(t *testing.T) {
		f := newBoardRunner(t)
		r, id := f.runner, f.c.id
		if _, err := r.SetWhiteboardSidecar(id, false); err != nil {
			t.Fatal(err)
		}
		if route := r.ClassifyPageInput(context.Background(), id, boardDecisionInput()); route != nil {
			t.Fatal("disabled board executor advertised")
		}
		checkRouterNoFailureMarker(t, r, id)
		if got := routerFailureCount(t, r, id, routerSkipBoardIneligible); got != 1 {
			t.Fatalf("board_ineligible count = %d", got)
		}
		if got := routerFailureCount(t, r, id, routerSkipNoTargets); got != 1 {
			t.Fatalf("no_targets count = %d", got)
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("classifier ran without targets")
		}
	})
	t.Run("spec failed structured input", func(t *testing.T) {
		f := newBoardRunner(t)
		r, id := f.runner, f.c.id
		before := r.RouterHistory(id)
		r.SetEndpoint("")
		if route := r.ClassifyPageInput(context.Background(), id, boardDecisionInput()); route != nil {
			t.Fatal("broken board spec produced a route")
		}
		after := checkRouterFailureMarker(t, r, id, routerSkipBoardSpecFailed)
		if after.Revision != before.Revision+1 {
			t.Fatalf("revision %d->%d", before.Revision, after.Revision)
		}
		if got := routerFailureCount(t, r, id, routerSkipBoardSpecFailed); got != 1 {
			t.Fatalf("board_spec_failed count = %d", got)
		}
		if got := routerFailureCount(t, r, id, routerSkipNoTargets); got != 1 {
			t.Fatalf("no_targets count = %d", got)
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("classifier ran without targets")
		}
	})
}

type routerFailingBoardRouter struct{ err error }

func (r routerFailingBoardRouter) ReserveBoardRoute(BoardRouteRequest) (BoardRouteExecution, error) {
	return nil, r.err
}
func (routerFailingBoardRouter) BoundBoardSidecar(string, string) bool { return false }

func TestRouterFailureBoardReserveWrappedDeadline(t *testing.T) {
	f := newBoardRunner(t)
	r, id := f.runner, f.c.id
	route, m := f.candidate(t, boardPre, boardDecisionInput())
	f.readyReceiver(t)
	original := r.opts.BoardRouter
	r.opts.BoardRouter = routerFailingBoardRouter{
		err: fmt.Errorf("reserve board route: %w", context.DeadlineExceeded)}
	defer func() { r.opts.BoardRouter = original }()
	commitID, routed, err := f.commit(route, m, false)
	if err != nil || routed || commitID == "" {
		t.Fatalf("reserve decline commit = %q routed=%v err=%v", commitID, routed, err)
	}
	names, err := wsinbox.Names(f.c.inbox)
	if err != nil || len(names) != 1 || !strings.Contains(names[0], commitID) {
		t.Fatalf("ordinary fallback names %v err=%v", names, err)
	}
	checkRouterNoFailureMarker(t, r, id)
	if got := routerFailureCount(t, r, id, routerSkipClassifyCanceled); got != 1 {
		t.Fatalf("classify_canceled count = %d", got)
	}
	if got := routerFailureCount(t, r, id, routerSkipBoardReserveFailed); got != 0 {
		t.Fatalf("board_reserve_failed count = %d for a wrapped deadline", got)
	}
	if len(r.RouterHistory(id).Cards) != 0 {
		t.Fatal("declined reservation published a card")
	}
}

func TestRouterFailurePostStartLaunchFailsCardOnly(t *testing.T) {
	f := newRouterFixture(t)
	route, staged := f.classify(t, "explore_new", "Where is the parser?")
	id, ok, err := staged.Commit(f.c.inbox, true, route.Admit)
	if err != nil || !ok {
		t.Fatalf("admit = %v %v", ok, err)
	}
	var card wsdashboard.RouterCard
	for _, v := range f.runner.RouterHistory(f.c.id).Cards {
		if v.ID == id {
			card = v
		}
	}
	if card.Status != "running" {
		t.Fatalf("pre-start card %+v", card)
	}
	// Break the spec only after the card started: the launch failure must
	// surface as the failed card alone, never a second runtime marker.
	f.runner.SetEndpoint("")
	route.Start()
	got := f.terminal(t, card, TurnFailed)
	if got.Status != TurnFailed {
		t.Fatalf("post-start card = %+v", got)
	}
	checkRouterNoFailureMarker(t, f.runner, f.c.id)
	if n := routerFailureCount(t, f.runner, f.c.id, routerSkipExploreSpecFailed); n != 0 {
		t.Fatalf("explore_spec_failed count = %d for a post-start failure", n)
	}
	if f.backend.startCount() != 0 {
		t.Fatal("post-start spec failure spawned a worker")
	}
	f.quiet(t)
}
