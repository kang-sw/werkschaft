package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestRouterPreExecuteRingWrapCountsAndFilter(t *testing.T) {
	r := &Runner{}
	r.SetUserRouter(newFakeSupervisorPool(), nil)
	u := r.userRouter.Load()
	reasons := []string{"http_page_unavailable", "http_stage_failed"}
	for i := range 100 {
		session := "session-a"
		if i%2 == 1 {
			session = "session-b"
		}
		u.recordSkip(int64(i+1), session, routerStageHTTP, reasons[i%2])
	}
	u.recordSkip(999, "session-a", routerStageHTTP, "raw backend secret")
	u.recordSkip(999, "session-a", "bogus-stage", reasons[0])

	all := r.RouterPreExecute("")
	if all == nil || len(all.Recent) != routerSkipRingCap {
		t.Fatalf("all = %+v", all)
	}
	var total uint64
	for _, n := range all.Counts {
		total += n
	}
	if total != 100 || all.Counts["http_page_unavailable"] != 50 || all.Counts["http_stage_failed"] != 50 {
		t.Fatalf("counts = %v total %d", all.Counts, total)
	}
	if all.Recent[0].At != 100 || all.Recent[len(all.Recent)-1].At != 37 {
		t.Fatalf("wrap order = %d..%d", all.Recent[0].At, all.Recent[len(all.Recent)-1].At)
	}
	for i := 1; i < len(all.Recent); i++ {
		if all.Recent[i].At >= all.Recent[i-1].At {
			t.Fatalf("recent not newest first at %d", i)
		}
	}
	filtered := r.RouterPreExecute("session-a")
	if len(filtered.Recent) == 0 || filtered.Recent[0].At != 99 {
		t.Fatalf("filtered = %+v", filtered.Recent)
	}
	for _, skip := range filtered.Recent {
		if skip.Session != "session-a" {
			t.Fatalf("filtered leaked %q", skip.Session)
		}
	}
	if none := r.RouterPreExecute("session-unknown"); none == nil || len(none.Recent) != 0 || len(none.Counts) != len(all.Counts) {
		t.Fatalf("unknown session = %+v", none)
	}

	// Sub-reason projection whitelist: a closed-enum code survives the ring
	// and its detached copy, while free-form/private text is omitted.
	u.recordSkipSub(1000, "session-a", routerStageExplore, routerSkipExploreSpecFailed, "raw backend secret")
	u.recordSkipSub(1001, "session-a", routerStageExplore, routerSkipExploreSpecFailed, routerSubTierResolution)
	subbed := r.RouterPreExecute("session-a")
	if len(subbed.Recent) < 2 || subbed.Recent[0].SubReason != routerSubTierResolution || subbed.Recent[1].SubReason != "" {
		t.Fatalf("sub-reason rows = %+v, want newest tier_resolution then an omitted bogus", subbed.Recent[:2])
	}
	if got := subbed.Counts[routerSkipExploreSpecFailed]; got != 2 {
		t.Fatalf("explore_spec_failed count = %d, want both sub-reason rows counted", got)
	}
	subbed.Recent[0].SubReason = "mutated-secret"
	if again := r.RouterPreExecute("session-a"); again.Recent[0].SubReason != routerSubTierResolution {
		t.Fatalf("ring aliases its detached copy: %+v", again.Recent[0])
	}
	if raw, err := json.Marshal(subbed.Recent[1]); err != nil || strings.Contains(string(raw), "sub_reason") || strings.Contains(string(raw), "secret") {
		t.Fatalf("bogus sub-reason JSON = %s err=%v", raw, err)
	}
}

func TestRouterPreExecuteHTTPSkipWhitelist(t *testing.T) {
	var nilRunner *Runner
	nilRunner.RecordRouterHTTPSkip("session-a", "http_page_unavailable")
	if nilRunner.RouterPreExecute("session-a") != nil {
		t.Fatal("nil runner produced a summary")
	}
	if (&Runner{}).RouterPreExecute("") != nil {
		t.Fatal("routerless runner produced a summary")
	}

	r := &Runner{}
	r.SetUserRouter(newFakeSupervisorPool(), nil)
	r.RecordRouterHTTPSkip(strings.Repeat("x", 1000), "http_router_unavailable")
	for _, reason := range []string{"", "bogus", "classifier_execute_failed", "http_page_unavailable "} {
		r.RecordRouterHTTPSkip("session-a", reason)
	}
	sum := r.RouterPreExecute("")
	if sum == nil || len(sum.Counts) != 1 || sum.Counts["http_router_unavailable"] != 1 || len(sum.Recent) != 1 {
		t.Fatalf("summary = %+v", sum)
	}
	if got := len(sum.Recent[0].Session); got != routerSkipIDMaxByte {
		t.Fatalf("session bound = %d, want %d", got, routerSkipIDMaxByte)
	}
	if sum.Recent[0].Stage != routerStageHTTP || sum.Recent[0].Reason != "http_router_unavailable" {
		t.Fatalf("row = %+v", sum.Recent[0])
	}

	// A runner that never wired a pool still records HTTP skips.
	r2 := &Runner{}
	r2.RecordRouterHTTPSkip("session-a", "http_page_unavailable")
	if sum2 := r2.RouterPreExecute("session-a"); sum2 == nil || sum2.Counts["http_page_unavailable"] != 1 {
		t.Fatalf("diag-only summary = %+v", sum2)
	}
}

func TestRouterPreExecuteConcurrentDetached(t *testing.T) {
	r := &Runner{}
	r.SetUserRouter(newFakeSupervisorPool(), nil)
	done := make(chan struct{})
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 50 {
				reason := "http_page_unavailable"
				if i%2 == 1 {
					reason = "http_stage_failed"
				}
				r.RecordRouterHTTPSkip(fmt.Sprintf("session-%d", g), reason)
			}
		}()
	}
	go func() {
		wg.Wait()
		close(done)
	}()
	wstestutil.WaitSignal(t, "skip writers", done)

	sum := r.RouterPreExecute("")
	var total uint64
	for _, n := range sum.Counts {
		total += n
	}
	if total != 400 || len(sum.Recent) != routerSkipRingCap {
		t.Fatalf("counts total %d recent %d", total, len(sum.Recent))
	}
	sum.Counts["http_page_unavailable"] = 9999
	sum.Recent[0].Session = "mutated"
	again := r.RouterPreExecute("")
	if again.Counts["http_page_unavailable"] == 9999 || again.Recent[0].Session == "mutated" {
		t.Fatal("summary aliases the live ring")
	}
}

func TestRouterHistoryRuntimeFailureMarker(t *testing.T) {
	c, _ := newBoardSidecarLead(t)
	// Real convs carry their immutable ReplyID in c.id (startConvWith); the
	// hand-built fixture leaves it unset, and recordRuntimeFailure must not
	// read c.rec unlocked to rediscover it.
	c.id = c.rec.ReplyID
	r := c.r
	var notified []string
	r.SetUserRouter(newFakeSupervisorPool(), func(id string) {
		notified = append(notified, id)
	})
	u := r.userRouter.Load()
	gen := c.openGen()
	before := r.RouterHistory(c.rec.ReplyID)
	if before.RuntimeFailure != nil || before.Generation == "" {
		t.Fatalf("before = %+v", before)
	}
	if u.recordRuntimeFailure(c, gen, routerSkipBoardBusy) {
		t.Fatal("ordinary decline published a marker")
	}
	if !u.recordRuntimeFailure(c, gen, routerSkipClassifierExecute) {
		t.Fatal("genuine failure refused")
	}
	after := r.RouterHistory(c.rec.ReplyID)
	if after.RuntimeFailure == nil || after.RuntimeFailure.Reason != routerSkipClassifierExecute ||
		after.RuntimeFailure.ID == "" || after.Revision != before.Revision+1 || len(notified) != 1 {
		t.Fatalf("after = %+v notified=%v", after, notified)
	}
	firstID := after.RuntimeFailure.ID
	after.RuntimeFailure.Reason = "mutated"
	if !u.recordRuntimeFailure(c, gen, routerSkipBoardSpecFailed) {
		t.Fatal("latest failure refused")
	}
	latest := r.RouterHistory(c.rec.ReplyID)
	if latest.RuntimeFailure == nil || latest.RuntimeFailure.ID == firstID ||
		latest.RuntimeFailure.Reason != routerSkipBoardSpecFailed ||
		latest.Revision != before.Revision+2 || len(notified) != 2 {
		t.Fatalf("latest = %+v notified=%v", latest, notified)
	}
	if u.recordRuntimeFailure(c, gen+9, routerSkipClassifierExecute) {
		t.Fatal("future generation published a marker")
	}
	if got := r.RouterHistory(c.rec.ReplyID); got.Revision != latest.Revision || got.RuntimeFailure.ID != latest.RuntimeFailure.ID {
		t.Fatalf("stale generation changed marker: %+v", got)
	}
	// The marker projection is detached and whitelist-sanitized: mutating a
	// returned copy never rewrites the stored marker, a bogus sub-reason is
	// omitted, and a closed-enum sub-reason survives recording.
	latest.RuntimeFailure.SubReason = "mutated-secret"
	if got := r.RouterHistory(c.rec.ReplyID); got.RuntimeFailure.SubReason != "" {
		t.Fatalf("marker aliases its detached copy: %+v", got.RuntimeFailure)
	}
	rev := r.RouterHistory(c.rec.ReplyID).Revision
	if !u.recordRuntimeFailureSub(c, gen, routerSkipClassifierExecute, "raw backend secret") {
		t.Fatal("bogus sub-reason failure refused")
	}
	if got := r.RouterHistory(c.rec.ReplyID); got.RuntimeFailure.SubReason != "" || got.Revision != rev+1 {
		t.Fatalf("bogus sub-reason marker = %+v rev %d, want omitted at rev %d", got.RuntimeFailure, got.Revision, rev+1)
	}
	if !u.recordRuntimeFailureSub(c, gen, routerSkipBoardSpecFailed, routerSubTierResolution) {
		t.Fatal("closed-enum sub-reason failure refused")
	}
	valid := r.RouterHistory(c.rec.ReplyID)
	if valid.RuntimeFailure.Reason != routerSkipBoardSpecFailed || valid.RuntimeFailure.SubReason != routerSubTierResolution ||
		valid.Revision != rev+2 || len(notified) != 4 {
		t.Fatalf("closed-enum marker = %+v rev=%d notified=%v", valid.RuntimeFailure, valid.Revision, notified)
	}
	if raw, err := json.Marshal(valid.RuntimeFailure); err != nil || !strings.Contains(string(raw), `"sub_reason":"tier_resolution"`) || strings.Contains(string(raw), "secret") {
		t.Fatalf("closed-enum marker JSON = %s err=%v", raw, err)
	}
	c.rec.OpenGen++
	fresh := r.RouterHistory(c.rec.ReplyID)
	if fresh.RuntimeFailure != nil || fresh.Generation == latest.Generation {
		t.Fatalf("marker crossed generation: %+v", fresh)
	}
	if u.recordRuntimeFailure(c, gen, routerSkipClassifierExecute) {
		t.Fatal("old generation published after reopen")
	}
}

type routerDiagPool struct {
	text     string
	err      error
	supports bool
}

func (p routerDiagPool) Execute(context.Context, EphemeralRequest) (string, error) {
	return p.text, p.err
}

func (p routerDiagPool) SupportsHarness(string) bool { return p.supports }

func TestRouterRuntimeFailureClassifierGates(t *testing.T) {
	for _, tc := range []struct {
		name       string
		pool       routerDiagPool
		canceled   bool
		wantReason string
		wantCount  string
	}{
		{"execute error", routerDiagPool{err: errors.New("backend secret"), supports: true}, false, routerSkipClassifierExecute, routerSkipClassifierExecute},
		{"acquire error", routerDiagPool{supports: false}, false, routerSkipClassifierAcquire, routerSkipClassifierAcquire},
		{"invalid reply", routerDiagPool{text: "not json", supports: true}, false, "", routerSkipClassifierInvalid},
		{"wrapped canceled", routerDiagPool{err: fmt.Errorf("dial: %w", context.Canceled), supports: true}, false, "", routerSkipClassifyCanceled},
		{"wrapped deadline", routerDiagPool{err: fmt.Errorf("dial: %w", context.DeadlineExceeded), supports: true}, false, "", routerSkipClassifyCanceled},
		{"low confidence", routerDiagPool{text: `{"route":"explore_new","confidence":"low","mixed":false,"lead_delivery":"follow_up"}`, supports: true}, false, "", routerSkipClassifierDeclined},
		{"caller canceled", routerDiagPool{text: routerDecision("explore_new"), supports: true}, true, "", routerSkipClassifyCanceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRouterFixture(t)
			f.runner.SetUserRouter(tc.pool, nil)
			ctx := context.Background()
			if tc.canceled {
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			if route := f.runner.ClassifyPageInput(ctx, f.c.id, routerQuestion("Where is the parser?")); routedAway(route) {
				t.Fatal("failed classifier produced a route")
			}
			snap := f.runner.RouterHistory(f.c.id)
			if tc.wantReason == "" && snap.RuntimeFailure != nil {
				t.Fatalf("marker = %+v", snap.RuntimeFailure)
			}
			if tc.wantReason != "" && (snap.RuntimeFailure == nil || snap.RuntimeFailure.Reason != tc.wantReason || snap.RuntimeFailure.ID == "") {
				t.Fatalf("marker = %+v, want %q", snap.RuntimeFailure, tc.wantReason)
			}
			sum := f.runner.RouterPreExecute(f.c.id)
			if sum == nil || sum.Counts[tc.wantCount] != 1 {
				t.Fatalf("counts = %+v, want %s once", sum, tc.wantCount)
			}
			// Classifier acquire/execute failures and every ordinary skip
			// carry no sub-reason: neither projection may invent one or
			// leak the pool's private error text.
			if tc.wantReason != "" && snap.RuntimeFailure.SubReason != "" {
				t.Fatalf("classifier marker sub_reason = %q, want omitted", snap.RuntimeFailure.SubReason)
			}
			for _, skip := range sum.Recent {
				if skip.Reason == tc.wantCount && skip.SubReason != "" {
					t.Fatalf("skip sub_reason = %q for %s, want omitted", skip.SubReason, tc.wantCount)
				}
			}
			if tc.wantReason != "" {
				markerJSON, err := json.Marshal(snap.RuntimeFailure)
				if err != nil || strings.Contains(string(markerJSON), "sub_reason") || strings.Contains(string(markerJSON), "backend secret") {
					t.Fatalf("classifier marker JSON = %s err=%v", markerJSON, err)
				}
				// Detached ring copy: mutating a returned row (and its
				// absence of a sub-reason) must not rewrite the ring.
				sum.Recent[0].SubReason = routerSubTierResolution
				if again := f.runner.RouterPreExecute(f.c.id); again.Recent[0].SubReason != "" && again.Recent[0].Reason == tc.wantCount {
					t.Fatalf("ring aliases its detached copy: %+v", again.Recent[0])
				}
			}
			f.quiet(t)
		})
	}
}
