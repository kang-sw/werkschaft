package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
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

// routerRecentSkip returns the newest detached RouterSkip row for id/reason.
func routerRecentSkip(t *testing.T, r *Runner, id, reason string) wsdashboard.RouterSkip {
	t.Helper()
	sum := r.RouterPreExecute(id)
	if sum == nil {
		t.Fatal("missing pre-execute summary")
	}
	for _, skip := range sum.Recent {
		if skip.Session == id && skip.Reason == reason {
			return skip
		}
	}
	t.Fatalf("no recent skip for %s/%s in %+v", id, reason, sum.Recent)
	return wsdashboard.RouterSkip{}
}

// checkRouterFailureSub asserts one genuine failure through both detached
// projections: the runtime-failure marker on RouterHistory and the newest
// RouterSkip row on RouterPreExecute. It also pins the JSON wire shape
// (sub_reason present exactly when sub is a closed-enum code) and proves
// both projections are detached by mutating the copies it received.
func checkRouterFailureSub(t *testing.T, r *Runner, id, reason, stage, sub string) wsdashboard.RouterSnapshot {
	t.Helper()
	snap := checkRouterFailureMarker(t, r, id, reason)
	if snap.RuntimeFailure.SubReason != sub {
		t.Fatalf("runtime failure sub_reason = %q, want %q (%+v)", snap.RuntimeFailure.SubReason, sub, snap.RuntimeFailure)
	}
	skip := routerRecentSkip(t, r, id, reason)
	if skip.Stage != stage || skip.SubReason != sub {
		t.Fatalf("recent skip = %+v, want stage %q sub_reason %q", skip, stage, sub)
	}
	markerJSON, err := json.Marshal(snap.RuntimeFailure)
	if err != nil {
		t.Fatal(err)
	}
	skipJSON, err := json.Marshal(skip)
	if err != nil {
		t.Fatal(err)
	}
	wantSub := ""
	if sub != "" {
		wantSub = `"sub_reason":"` + sub + `"`
	}
	if wantSub != "" && (!strings.Contains(string(markerJSON), wantSub) || !strings.Contains(string(skipJSON), wantSub)) {
		t.Fatalf("endpoint JSON lost sub_reason: marker=%s skip=%s", markerJSON, skipJSON)
	}
	if wantSub == "" && (strings.Contains(string(markerJSON), "sub_reason") || strings.Contains(string(skipJSON), "sub_reason")) {
		t.Fatalf("endpoint JSON leaked omitted sub_reason: marker=%s skip=%s", markerJSON, skipJSON)
	}
	// Detached projections: mutating the returned marker and ring copies
	// must not rewrite the stored failure or skip.
	failureID := snap.RuntimeFailure.ID
	snap.RuntimeFailure.Reason = "mutated-secret"
	snap.RuntimeFailure.SubReason = "mutated-secret"
	fresh := r.RouterHistory(id)
	if fresh.RuntimeFailure == nil || fresh.RuntimeFailure.ID != failureID ||
		fresh.RuntimeFailure.Reason != reason || fresh.RuntimeFailure.SubReason != sub {
		t.Fatalf("runtime failure aliases the live marker: %+v", fresh.RuntimeFailure)
	}
	sum := r.RouterPreExecute(id)
	for i := range sum.Recent {
		if sum.Recent[i].Session == id && sum.Recent[i].Reason == reason {
			sum.Recent[i].Session = "mutated-secret"
			sum.Recent[i].SubReason = "mutated-secret"
		}
	}
	if again := routerRecentSkip(t, r, id, reason); again.SubReason != sub || again.Stage != stage {
		t.Fatalf("recent skip aliases the live ring: %+v", again)
	}
	return fresh
}

// checkGenericTierErrorPreservesShape asserts the generic (non-router)
// tier resolution of tier returns exactly the text the router spec gate
// rejected with, and — when wantStatus is non-zero — that it is still a
// *requestError of that status once the router sub-reason tag is stripped.
func checkGenericTierErrorPreservesShape(t *testing.T, r *Runner, f *routerFixture, tier, wantText string, wantStatus int) {
	t.Helper()
	caller := LeadCaller(f.lead.ReplyID, f.lead.Root, f.lead.Backend, r.opts.Config)
	caller.VerifiedBackend, caller.PolicyKey = f.lead.Backend, f.lead.WSKey
	_, _, _, _, err := r.resolveTierWithBundle(caller, tier)
	if err == nil {
		t.Fatalf("generic resolveTier(%q) succeeded, want the spec-gate refusal", tier)
	}
	if err.Error() != wantText {
		t.Fatalf("generic tier error = %q, want router gate text %q", err.Error(), wantText)
	}
	if _, tagged := err.(*routerCauseError); tagged {
		t.Fatalf("generic tier error kept its router tag: %T %q", err, err.Error())
	}
	if wantStatus != 0 {
		var reqErr *requestError
		if !errors.As(err, &reqErr) || reqErr.status != wantStatus {
			t.Fatalf("generic tier error = %T %q, want *requestError status %d", err, err.Error(), wantStatus)
		}
	}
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
	if sub := routerSubReasonOf(err); sub != routerSubSilentLaunchUnsupported {
		t.Fatalf("eligibility sub_reason = %q, want %q (err=%v)", sub, routerSubSilentLaunchUnsupported, err)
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
	after := checkRouterFailureSub(t, r, id, routerSkipExploreSpecFailed, routerStageExplore, routerSubSilentLaunchUnsupported)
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
	var notified []string
	r.SetUserRouter(f.pool, func(replyID string) { notified = append(notified, replyID) })
	// A sibling target survives registration; the broken explore route must
	// still be diagnosed instead of silently vanishing from the schema.
	r.userRouter.Load().register = func(_ *conv, _ Record, _ wsinbox.Entry, targets routerTargets) error {
		targets[boardDirect] = routerTarget{description: "Read board", board: boardDirect,
			admit: func(wsinbox.Record, string) func() { return nil }}
		return nil
	}
	before := r.RouterHistory(id)
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if route := r.ClassifyPageInput(context.Background(), id, routerQuestion("Which items are open?")); routedAway(route) {
		t.Fatal("lead decision produced a route")
	}
	if len(f.pool.requests()) != 1 {
		t.Fatalf("classifier calls = %d, want classification with the surviving target", len(f.pool.requests()))
	}
	checkRouterSchema(t, f.pool.requests()[0], "lead", boardDirect)
	after := checkRouterFailureSub(t, r, id, routerSkipExploreSpecFailed, routerStageExplore, routerSubSilentLaunchUnsupported)
	if after.Revision != before.Revision+1 {
		t.Fatalf("revision %d->%d", before.Revision, after.Revision)
	}
	// The genuine spec failure is published (and its owner notified) even
	// though the surviving board target let the classifier run and succeed:
	// partial-target success must not swallow the failure toast.
	if len(notified) != 1 || notified[0] != id {
		t.Fatalf("partial-target notified=%v, want exactly the lead %q", notified, id)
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
	// Re-admission re-runs the spec gate: the disconnected endpoint is a
	// backend gap, tagged at the admission recheck (stage explore).
	after := checkRouterFailureSub(t, r, id, routerSkipExploreSpecFailed, routerStageExplore, routerSubBackendUnavailable)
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
		after := checkRouterFailureSub(t, r, id, routerSkipBoardSpecFailed, routerStageBoard, routerSubBackendUnavailable)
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

// TestRouterSubReasonSpecGates drives every closed-enum sub-reason through
// the real classify -> explore-spec gate (routerWorkerSpec), so both
// projections (RouterSkip ring and RouterRuntimeFailure marker) carry the
// code tagged at its originating gate. Classifier acquire/execute carry no
// sub-reason; see TestRouterRuntimeFailureClassifierGates.
func TestRouterSubReasonSpecGates(t *testing.T) {
	classifyExplore := func(t *testing.T, f *routerFixture) {
		t.Helper()
		if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Where is the parser?")); route != nil {
			t.Fatal("broken explore spec produced a route")
		}
		if len(f.pool.requests()) != 0 {
			t.Fatal("classifier ran without targets")
		}
	}
	checkCounts := func(t *testing.T, f *routerFixture) {
		t.Helper()
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipExploreSpecFailed); got != 1 {
			t.Fatalf("explore_spec_failed count = %d", got)
		}
		if got := routerFailureCount(t, f.runner, f.c.id, routerSkipNoTargets); got != 1 {
			t.Fatalf("no_targets count = %d, want the empty-target gate preserved", got)
		}
	}
	// codexWorker routes explore:small at a Codex worker registration over
	// the fixture backend, with the given cross-harness refusal / worker
	// capability, so the resolver (not the later router admitWorker gate)
	// is the first gate that can refuse it.
	codexWorker := func(t *testing.T, f *routerFixture, refusal string, capable bool) {
		t.Helper()
		reg := f.runner.opts.Backends[BackendCodex]
		reg.Backend = f.backend
		reg.WorkerCapable = capable
		reg.WorkerProfile = AgentWorkerProfile(BackendCodex)
		reg.crossHarnessRefusal = refusal
		f.runner.opts.Backends[BackendCodex] = reg
		if _, err := wsconfig.SetGlobalAgentsTierForHarness(f.config.Config, "small", "", "codex-small", BackendCodex, "low"); err != nil {
			t.Fatal(err)
		}
		setTierRouting(t, f.config.Config, `{"nodes":{"explore":{"*":"codex.*"}}}`)
	}

	t.Run("tier_resolution size mismatch", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		setTierRouting(t, f.config.Config, `{"nodes":{"explore":{"*":"claude.large"}}}`)
		if _, err := f.runner.routerExploreSpec(f.lead); routerSubReasonOf(err) != routerSubTierResolution {
			t.Fatalf("spec sub_reason = %q (err=%v), want tier_resolution", routerSubReasonOf(err), err)
		}
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubTierResolution)
		checkCounts(t, f)
	})

	t.Run("cross_harness_refused resolver intercept", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		const refusal = "codex workers are refused across harnesses (test)"
		codexWorker(t, f, refusal, true)
		_, specErr := f.runner.routerExploreSpec(f.lead)
		// The resolver intercepts cross-harness refusal and tags it at its
		// originating gate; the router must not re-label it tier_resolution.
		if sub := routerSubReasonOf(specErr); sub != routerSubCrossHarnessRefused {
			t.Fatalf("spec sub_reason = %q (err=%v), want cross_harness_refused, not tier_resolution", sub, specErr)
		}
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubCrossHarnessRefused)
		checkCounts(t, f)
		checkGenericTierErrorPreservesShape(t, f.runner, f, "explore:small", specErr.Error(), http.StatusBadRequest)
		if _, _, _, _, err := f.runner.resolveTierWithBundle(LeadCaller(f.lead.ReplyID, f.lead.Root, f.lead.Backend, f.runner.opts.Config), "explore:small"); err == nil || !strings.Contains(err.Error(), refusal) {
			t.Fatalf("generic cross-harness error = %v, want refusal text %q", err, refusal)
		}
	})

	t.Run("silent_launch_unsupported", func(t *testing.T) {
		f := newBrokenExploreFixture(t)
		defer f.quiet(t)
		f.runner.SetUserRouter(f.pool, nil)
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubSilentLaunchUnsupported)
		checkCounts(t, f)
	})

	t.Run("worker_unavailable", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		codexWorker(t, f, "", false)
		_, specErr := f.runner.routerExploreSpec(f.lead)
		if sub := routerSubReasonOf(specErr); sub != routerSubWorkerUnavailable {
			t.Fatalf("spec sub_reason = %q (err=%v), want worker_unavailable", sub, specErr)
		}
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubWorkerUnavailable)
		checkCounts(t, f)
		checkGenericTierErrorPreservesShape(t, f.runner, f, "explore:small", specErr.Error(), http.StatusBadRequest)
		if !strings.Contains(specErr.Error(), "not for spawned workers") {
			t.Fatalf("worker gap text = %q", specErr.Error())
		}
	})

	t.Run("backend_unavailable disabled harness", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		resolver := wsconfig.NewResolver(f.config.Config, nil, nil, nil)
		if err := resolver.Set(wsconfig.ItemAgentDisabledHarnesses, BackendClaude, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
			t.Fatal(err)
		}
		_, specErr := f.runner.routerExploreSpec(f.lead)
		if sub := routerSubReasonOf(specErr); sub != routerSubBackendUnavailable {
			t.Fatalf("spec sub_reason = %q (err=%v), want backend_unavailable", sub, specErr)
		}
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubBackendUnavailable)
		checkCounts(t, f)
		// Generic resolution keeps the disabled-harness text exactly; its
		// historical shape is a plain wrapped error, not a requestError.
		checkGenericTierErrorPreservesShape(t, f.runner, f, "explore:small", specErr.Error(), 0)
		if !strings.Contains(strings.ToLower(specErr.Error()), "disabled") || !strings.Contains(specErr.Error(), BackendClaude) {
			t.Fatalf("disabled harness text = %q", specErr.Error())
		}
	})

	t.Run("backend_unavailable provider gap", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		const gapText = "missing provider credential (test secret)"
		reg := f.runner.opts.Backends[BackendClaude]
		reg.Backend = providerGatedFakeBackend{
			fakeBackend: f.backend,
			gap:         func(string) string { return gapText },
		}
		f.runner.opts.Backends[BackendClaude] = reg
		_, specErr := f.runner.routerExploreSpec(f.lead)
		if sub := routerSubReasonOf(specErr); sub != routerSubBackendUnavailable {
			t.Fatalf("spec sub_reason = %q (err=%v), want backend_unavailable", sub, specErr)
		}
		classifyExplore(t, f)
		snap := checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubBackendUnavailable)
		checkCounts(t, f)
		// The provider gap text is backend-private: the generic caller sees
		// it verbatim, but neither diagnostic projection may carry it.
		checkGenericTierErrorPreservesShape(t, f.runner, f, "explore:small", specErr.Error(), http.StatusBadRequest)
		if !strings.Contains(specErr.Error(), gapText) {
			t.Fatalf("provider gap text = %q, want %q", specErr.Error(), gapText)
		}
		markerJSON, _ := json.Marshal(snap.RuntimeFailure)
		skipJSON, _ := json.Marshal(routerRecentSkip(t, f.runner, f.c.id, routerSkipExploreSpecFailed))
		if strings.Contains(string(markerJSON), "test secret") || strings.Contains(string(skipJSON), "test secret") {
			t.Fatalf("projections leaked provider text: marker=%s skip=%s", markerJSON, skipJSON)
		}
	})

	t.Run("parent_permission_ceiling unresolved lead", func(t *testing.T) {
		f := newRouterFixture(t)
		defer f.quiet(t)
		leadConv := f.c
		setMode := func(mode string) Record {
			leadConv.do(func() { leadConv.update(func(rec *Record) { rec.PermissionMode = mode }) })
			return leadConv.record()
		}
		// A read-only parent is sufficient for the read-only router worker:
		// plan derives read-only and the spec gate admits it.
		if ceiling, err := f.runner.agentCeiling(ParentRef{Kind: ParentLead, ReplyID: f.c.id}, false); err != nil || ceiling == "" {
			t.Fatalf("fixture lead ceiling = (%q, %v)", ceiling, err)
		}
		planLead := setMode("plan")
		if ceiling, err := f.runner.agentCeiling(ParentRef{Kind: ParentLead, ReplyID: f.c.id}, false); err != nil || ceiling != PermissionReadOnly {
			t.Fatalf("plan lead ceiling = (%q, %v), want read-only", ceiling, err)
		}
		if _, err := f.runner.routerExploreSpec(planLead); err != nil {
			t.Fatalf("read-only parent refused a read-only router worker: %v", err)
		}
		// An unmapped mode derives no level for Claude, so the lead's own
		// authority is unresolved and strict admission (no detached
		// fallback) refuses even the read-only worker at the ceiling gate.
		setMode("invented-router-mode")
		if _, specErr := f.runner.routerExploreSpec(leadConv.record()); routerSubReasonOf(specErr) != routerSubParentPermissionCeiling {
			t.Fatalf("spec sub_reason = %q (err=%v), want parent_permission_ceiling", routerSubReasonOf(specErr), specErr)
		}
		classifyExplore(t, f)
		checkRouterFailureSub(t, f.runner, f.c.id, routerSkipExploreSpecFailed, routerStageExplore, routerSubParentPermissionCeiling)
		checkCounts(t, f)
	})
}

// TestRouterSubReasonUnclassifiedOmitted drives a board-register failure
// whose error carries no originating-gate tag (and private text) through
// classify: both projections publish the broad board_spec_failed code with
// sub_reason omitted entirely, never the raw error text.
func TestRouterSubReasonUnclassifiedOmitted(t *testing.T) {
	f := newRouterFixture(t)
	defer f.quiet(t)
	var notified []string
	f.runner.SetUserRouter(f.pool, func(replyID string) { notified = append(notified, replyID) })
	const secret = "private board register secret /tmp/private/path"
	f.runner.userRouter.Load().register = func(_ *conv, _ Record, _ wsinbox.Entry, _ routerTargets) error {
		return errors.New(secret)
	}
	f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
	if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Which items are open?")); routedAway(route) {
		t.Fatal("lead decision produced a route")
	}
	if len(f.pool.requests()) != 1 {
		t.Fatalf("classifier calls = %d, want classification with the surviving explore target", len(f.pool.requests()))
	}
	snap := checkRouterFailureSub(t, f.runner, f.c.id, routerSkipBoardSpecFailed, routerStageBoard, "")
	if len(notified) != 1 || notified[0] != f.c.id {
		t.Fatalf("notified=%v, want exactly the lead", notified)
	}
	markerJSON, _ := json.Marshal(snap.RuntimeFailure)
	skipJSON, _ := json.Marshal(routerRecentSkip(t, f.runner, f.c.id, routerSkipBoardSpecFailed))
	if strings.Contains(string(markerJSON), secret) || strings.Contains(string(skipJSON), secret) {
		t.Fatalf("projections leaked private error text: marker=%s skip=%s", markerJSON, skipJSON)
	}
}

// TestRouterSubReasonWrappedCancelSuppresses ensures a tagged spec error
// that wraps cancellation/deadline stays an ordinary canceled skip: no
// marker, no sub_reason, even though a surviving target lets the
// classifier succeed afterwards.
func TestRouterSubReasonWrappedCancelSuppresses(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
	}{
		{"wrapped canceled", fmt.Errorf("register board: %w", routerCause(routerSubTierResolution, context.Canceled))},
		{"wrapped deadline", fmt.Errorf("register board: %w", routerCause(routerSubTierResolution, context.DeadlineExceeded))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterFixture(t)
			defer f.quiet(t)
			var notified []string
			f.runner.SetUserRouter(f.pool, func(replyID string) { notified = append(notified, replyID) })
			f.runner.userRouter.Load().register = func(_ *conv, _ Record, _ wsinbox.Entry, _ routerTargets) error {
				return tc.err
			}
			f.pool.script("haiku", supervisorPoolReply{text: routerDecision("lead")})
			if route := f.runner.ClassifyPageInput(context.Background(), f.c.id, routerQuestion("Which items are open?")); routedAway(route) {
				t.Fatal("lead decision produced a route")
			}
			checkRouterNoFailureMarker(t, f.runner, f.c.id)
			if len(notified) != 0 {
				t.Fatalf("notified=%v for a canceled skip", notified)
			}
			if got := routerFailureCount(t, f.runner, f.c.id, routerSkipClassifyCanceled); got != 1 {
				t.Fatalf("classify_canceled count = %d", got)
			}
			if got := routerFailureCount(t, f.runner, f.c.id, routerSkipBoardSpecFailed); got != 0 {
				t.Fatalf("board_spec_failed count = %d for a wrapped cancellation", got)
			}
			if skip := routerRecentSkip(t, f.runner, f.c.id, routerSkipClassifyCanceled); skip.SubReason != "" {
				t.Fatalf("canceled skip sub_reason = %q, want omitted", skip.SubReason)
			}
		})
	}
}
