package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func werkLadderFixture(pool SupervisorPool) *conv {
	r := NewRunner(Options{})
	r.SetCompactionSummary(CompactionSummaryWiring{Pool: pool,
		Stage: SupervisorStage{SystemPrompt: "historical", Schema: json.RawMessage("{}")},
		State: func(string) string { return "loaded state" },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", Model: "self", ReplyID: "fixture", WSKey: "secret"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "tier", Mode: PureOneShot}},
	})
	return c
}

func TestWerkCompactionOverflowLadderContext(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"exhaust", "large", "success", "nonoverflow"} {
		t.Run(mode, func(t *testing.T) {
			var requests []EphemeralRequest
			var shared context.Context
			var deadline time.Time
			pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
				if shared == nil {
					shared = ctx
					var ok bool
					deadline, ok = ctx.Deadline()
					if !ok {
						t.Fatal("Werk ladder has no whole-ladder deadline")
					}
				} else if ctx != shared {
					t.Fatal("Werk renewed its attempt context")
				}
				if got, _ := ctx.Deadline(); got != deadline {
					t.Fatal("Werk renewed its deadline")
				}
				if req.Timeout != 0 || req.ResponseStartTimeout != 30*time.Second || req.InferenceTimeout != 3*time.Minute {
					t.Fatal("wrong budgets")
				}
				requests = append(requests, req)
				switch {
				case mode == "success" && len(requests) == 2:
					return `{"current_work":"recovered summary"}`, nil
				case mode == "nonoverflow":
					return "", errors.New("unclassified private failure")
				default:
					return "", overflowFixtureError()
				}
			}}
			c := werkLadderFixture(pool)
			if mode == "large" {
				snap := *c.summarySnapshot.Load()
				snap.large = map[string]AcquireSpec{BackendWerk: {Harness: BackendWerk, Model: "large", Mode: PureOneShot}}
				c.summarySnapshot.Store(&snap)
			}
			req := werk.CompactionSummaryRequest{Transcript: ladderTranscript()}
			prose, handled, err := c.werkCompactionSummarizer()(context.Background(), req)
			if !handled {
				t.Fatal("unhandled")
			}
			// Primary-only fixtures run Passes 1-3; any non-accepted pass advances.
			want := 3
			if mode == "large" {
				want = 5
			}
			if mode == "success" {
				want = 2
			}
			if len(requests) != want {
				t.Fatalf("calls=%d want=%d", len(requests), want)
			}
			for i, r := range requests {
				wantModel, wantRole := "tier", summaryRolePrimary
				if i >= 3 {
					wantModel, wantRole = "large", summaryRoleLarge
				}
				if r.Acquire.Model != wantModel || r.Attribution.Role != wantRole {
					t.Fatalf("request %d used %s/%s (never the session self tuple)", i, r.Acquire.Model, r.Attribution.Role)
				}
			}
			if mode == "success" {
				if err != nil || len(prose) != len(wscompact.ProseFields()) || prose[3] != "recovered summary" {
					t.Fatalf("prose=%v err=%v", prose, err)
				}
			} else if err == nil || prose != nil {
				t.Fatal("exhaustion/rejection bypassed primary fallback")
			}
			if len(requests) > 1 && requests[0].Prompt == requests[1].Prompt {
				t.Fatal("pass 2 did not halve the retained tool bodies")
			}
		})
	}
}

func TestWerkCompactionOverflowDeadlineStopsEveryStage(t *testing.T) {
	t.Parallel()
	for stage := 1; stage <= 3; stage++ {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			parent := ladderDeadlineContext{base}
			calls := 0
			var shared context.Context
			pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
				if shared == nil {
					shared = ctx
				} else if shared != ctx {
					t.Fatal("context changed")
				}
				calls++
				if calls == stage {
					cancel()
					<-ctx.Done()
					return "", ctx.Err()
				}
				return "", overflowFixtureError()
			}}
			c := werkLadderFixture(pool)
			prose, handled, err := c.werkCompactionSummarizer()(parent, werk.CompactionSummaryRequest{Transcript: ladderTranscript()})
			if calls != stage || !handled || prose != nil || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("calls=%d handled=%v err=%v", calls, handled, err)
			}
		})
	}
}

func TestWerkCompactionOverflowOffLoopSnapshot(t *testing.T) {
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage("settled")}}
	h, _, _ := werkHarness(t, model)
	installWerkSummary(t, h.runner, werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) { return "", overflowFixtureError() }})
	id := spawnWerk(t, h, "read-only")
	if _, err := h.runner.Wait(context.Background(), id, werkCompactionWait); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	summarize := c.werkCompactionSummarizer()
	done, entered := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		close(entered)
		for range 25 {
			_, _, _ = summarize(context.Background(), werk.CompactionSummaryRequest{Transcript: ladderTranscript()})
		}
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "off-loop summaries joined", done) })
	wstestutil.WaitSignal(t, "off-loop summaries started", entered)
	for range 25 {
		c.do(func() {
			c.update(func(rec *Record) { rec.Model = "captured" })
			// Off-loop summaries read only the published snapshot, never these maps.
			c.summaryCache.large = map[string]AcquireSpec{BackendWerk: {Harness: BackendWerk, Model: "large"}}
			c.summaryCache.targets = map[summaryTargetKey]AcquireSpec{}
			c.loadCompactionSummary(c.summaryCache.gen + 1)
		})
	}
	wstestutil.WaitSignal(t, "snapshot summaries completed", done)
}

func TestWerkCompactionOverflowReturnsToPrimary(t *testing.T) {
	var pooled []EphemeralRequest
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		werkMessage("original answer"), werkMessage(fixtureWorkerSummary),
	}}
	h, _, _ := werkHarness(t, model)
	pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		pooled = append(pooled, req)
		return "", overflowFixtureError()
	}}
	installWerkSummary(t, h.runner, pool)
	id := spawnWerk(t, h, "read-only")
	if _, err := h.runner.Wait(context.Background(), id, werkCompactionWait); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	// Publish a different tier tuple before starting the off-loop callback.
	c.do(func() {
		cache := *c.summarySnapshot.Load()
		cache.targets = map[summaryTargetKey]AcquireSpec{{BackendWerk, summaryTierCeiling(c.rec.Tier)}: {Harness: BackendWerk, Model: "summary-tier", Mode: PureOneShot}}
		c.summarySnapshot.Store(&cache)
	})
	resume := false
	if got := h.runner.Compact(c.record().WSKey, "", &resume); got.Status != "queued" {
		t.Fatal(got)
	}
	wstestutil.Wait(t, "primary fallback checkpoint", func() (bool, string) {
		state := h.state(id)
		return state.Compactions == 1 && !state.Compacting, fmt.Sprintf("%+v", state)
	})
	h.runner.Close()
	// Repeated overflow walks the primary passes (1/1, 1/2, 1/4) and, when the
	// large tier resolves, the two large passes; the session's own tuple is
	// never borrowed, so the primary model only answers the original turn and
	// the deterministic checkpoint.
	if (len(pooled) != 3 && len(pooled) != 5) || model.requestCount() != 2 {
		t.Fatalf("pool=%d primary=%d", len(pooled), model.requestCount())
	}
	for i, req := range pooled[:3] {
		if req.Acquire.Model != "summary-tier" || req.Attribution.Role != summaryRolePrimary {
			t.Fatalf("pass %d used %+v role=%q", i+1, req.Acquire, req.Attribution.Role)
		}
		if i > 0 && len(req.Prompt) > len(pooled[i-1].Prompt) {
			t.Fatalf("pass %d prompt grew: %d > %d", i+1, len(req.Prompt), len(pooled[i-1].Prompt))
		}
	}
	for i, req := range pooled[3:] {
		if req.Attribution.Role != summaryRoleLarge || req.Acquire.Model == "captured" {
			t.Fatalf("large pass %d used %+v role=%q", i+4, req.Acquire, req.Attribution.Role)
		}
	}
	if strings.Contains(h.log.String(), "secret-body") {
		t.Fatal("Werk log leaked raw error")
	}
}
