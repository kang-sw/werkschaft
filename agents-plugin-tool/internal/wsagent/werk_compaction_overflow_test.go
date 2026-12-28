package wsagent

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWerkCompactionOverflowFoldContext(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"exhaust", "success", "nonoverflow"} {
		t.Run(mode, func(t *testing.T) {
			var requests []EphemeralRequest
			var previous context.Context
			start := time.Now()
			pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
				// Each attempt gets its own response-start + inference budget,
				// nested inside the fold-wide deadline.
				deadline, ok := ctx.Deadline()
				if !ok || ctx == previous || time.Until(deadline) > 30*time.Second+3*time.Minute ||
					deadline.After(start.Add(werkSummaryFoldBudget())) {
					t.Fatalf("attempt %d context lacks its own nested budget", len(requests)+1)
				}
				previous = ctx
				if req.Timeout != 0 || req.ResponseStartTimeout != 30*time.Second || req.InferenceTimeout != 3*time.Minute {
					t.Fatal("wrong budgets")
				}
				requests = append(requests, req)
				switch {
				case mode == "success" && len(requests) > 1:
					return fmt.Sprintf(`{"current_work":"recovered window %d"}`, len(requests)-1), nil
				case mode == "nonoverflow":
					return "", errors.New("unclassified private failure")
				default:
					return "", overflowFixtureError()
				}
			}}
			// A journal is bounded at selection. Use a larger audit window
			// for exhaustion and the journal alone for overflow recovery.
			var window wsauditstore.CompactionWindow
			if mode == "exhaust" {
				window = foldAuditFixture(96)
			}
			c := werkFoldAuditFixture(t, "small", pool, window)
			req := werk.CompactionSummaryRequest{Transcript: foldTranscript()}
			res, err := c.werkCompactionSummarizer()(context.Background(), req, nil)
			prose := res.Prose
			// The last nonfinal pass is rejected before inference.
			want := summaryFoldMaxPasses - 1
			if mode == "nonoverflow" {
				// An unclassified failure is a transient turn_failed: it
				// retries the same window up to the per-window ceiling.
				want = summaryFoldMaxAttemptsPerWindow
			}
			if mode == "success" {
				want = res.Link.Pass + 1
				if res.Link.Pass < 2 {
					t.Fatalf("completed windows=%d", res.Link.Pass)
				}
			}
			if len(requests) != want {
				t.Fatalf("calls=%d want=%d", len(requests), want)
			}
			for i, r := range requests {
				wantModel, wantRole := "primary-tier", summaryRolePrimary
				if r.Acquire.Model != wantModel || r.Attribution.Role != wantRole {
					t.Fatalf("request %d used %s/%s (never the session self tuple)", i, r.Acquire.Model, r.Attribution.Role)
				}
			}
			if mode == "success" {
				if err != nil || len(prose) != len(wscompact.ProseFields()) || prose[3] != fmt.Sprintf("recovered window %d", res.Link.Pass) {
					t.Fatalf("prose=%v err=%v", prose, err)
				}
			} else if err == nil || prose != nil {
				t.Fatal("exhaustion/rejection returned prose instead of the deterministic fallback")
			}
			if len(requests) > 1 && mode != "nonoverflow" {
				_, full := summaryPromptParts(t, requests[0].Prompt)
				_, retry := summaryPromptParts(t, requests[1].Prompt)
				if len(retry) > len(full)/2 {
					t.Fatal("retry exceeded half the failed delta")
				}
				if mode == "success" {
					var all strings.Builder
					for _, req := range requests[1:] {
						_, stream := summaryPromptParts(t, req.Prompt)
						all.WriteString(stream)
					}
					verifyFoldRecords(t, all.String(), 32)
				}
			}
		})
	}
}

func TestWerkCompactionOverflowDeadlineStopsEveryStage(t *testing.T) {
	t.Parallel()
	// Each window answers one schema rejection, then its repair's outcome.
	const attemptsPerWindow = 2
	for stage := 1; stage <= (summaryFoldMaxPasses-1)*attemptsPerWindow; stage++ {
		t.Run(fmt.Sprint(stage), func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			parent := foldDeadlineContext{base}
			calls := 0
			pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
				calls++
				if calls == stage {
					cancel()
					<-ctx.Done()
					return "", ctx.Err()
				}
				if calls%attemptsPerWindow == 1 {
					return "{}", ErrSchemaViolation
				}
				return "", overflowFixtureError()
			}}
			c := werkFoldAuditFixture(t, "small", pool, foldAuditFixture(96))
			res, err := c.werkCompactionSummarizer()(parent, werk.CompactionSummaryRequest{Transcript: foldTranscript()}, nil)
			// Fold cancellation surfaces as an error (the agent then lands on
			// its deterministic fallback) and stops before any later pass.
			if calls != stage || res.Prose != nil || !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("calls=%d prose=%v err=%v", calls, res.Prose, err)
			}
		})
	}
	for attempt := 1; attempt <= attemptsPerWindow; attempt++ {
		t.Run(fmt.Sprintf("final-at-cap/%d", attempt), func(t *testing.T) {
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			// Two records fit per window, so the eighth pass is final.
			span := foldDriverSpan(t, slices.Repeat([]int{6000}, 16)...)
			input := werkFoldInput(werk.CompactionSummaryRequest{Transcript: foldTranscript()}, span, "loaded state", "secret")
			calls := 0
			want := (summaryFoldMaxPasses-1)*attemptsPerWindow + attempt
			f := newFoldDriver(foldDriverRequest(BackendWerk), input, 22_000, func(ctx context.Context, req EphemeralRequest) (string, error) {
				calls++
				if calls == want {
					if !strings.HasPrefix(req.Prompt, foldWindowOpen(summaryFoldMaxPasses, summaryFoldMaxPasses, true)) {
						t.Fatalf("last pass is not final: %.100s", req.Prompt)
					}
					cancel()
					<-ctx.Done()
					return "", ctx.Err()
				}
				if calls%attemptsPerWindow == 1 {
					return "{}", ErrSchemaViolation
				}
				return fmt.Sprintf(`{"current_work":"merged window %d"}`, calls/2), nil
			})
			f.MaxPasses = summaryFoldMaxPasses
			res := runSummaryFold(foldDeadlineContext{base}, f)
			if calls != want || res.Summary != nil || res.Accepted || !errors.Is(res.Err, context.Canceled) && !errors.Is(res.Err, context.DeadlineExceeded) {
				t.Fatalf("calls=%d want=%d result=%+v", calls, want, res)
			}
		})
	}
}

func TestWerkCompactionOverflowOffLoopSnapshot(t *testing.T) {
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage("settled")}}
	pool := werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) { return "", overflowFixtureError() }}
	h, _, _ := werkHarness(t, model, func(r *Runner) { installWerkSummary(t, r, pool) })
	id := spawnWerk(t, h, "read-only")
	if _, err := h.runner.Wait(context.Background(), id, time.Until(wstestutil.WaitDeadline(t))); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	summarize := c.werkCompactionSummarizer()
	done, entered := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		close(entered)
		for range 25 {
			_, _ = summarize(context.Background(), werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("offloop")}, nil)
		}
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "off-loop summaries joined", done) })
	wstestutil.WaitSignal(t, "off-loop summaries started", entered)
	for range 25 {
		c.do(func() {
			c.update(func(rec *Record) { rec.Model = "captured" })
			// Off-loop summaries read only the published snapshot, never these maps.
			c.summaryCache.tiers = map[summaryTargetKey]string{}
			c.summaryCache.targets = map[summaryTargetKey]AcquireSpec{}
			c.loadCompactionSummary(c.summaryCache.gen + 1)
		})
	}
	wstestutil.WaitSignal(t, "snapshot summaries completed", done)
}

func TestWerkCompactionOverflowLandsOnDeterministicFallback(t *testing.T) {
	var pooled []EphemeralRequest
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
		werkMessage("original answer"),
	}}
	pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		pooled = append(pooled, req)
		return "", overflowFixtureError()
	}}
	h, _, _ := werkHarness(t, model, func(r *Runner) { installWerkSummary(t, r, pool) })
	id := spawnWerk(t, h, "read-only")
	if _, err := h.runner.Wait(context.Background(), id, time.Until(wstestutil.WaitDeadline(t))); err != nil {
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
	wstestutil.Wait(t, "deterministic fallback checkpoint", func() (bool, string) {
		state := h.state(id)
		return state.Compactions == 1 && !state.Compacting, fmt.Sprintf("%+v", state)
	})
	h.runner.Close()
	// A tiny journal can become unrepresentable before the pass cap.
	if len(pooled) == 0 || len(pooled) > 8 || model.requestCount() != 1 {
		t.Fatalf("pool=%d primary=%d", len(pooled), model.requestCount())
	}
	for i, req := range pooled {
		if req.Acquire.Model != "summary-tier" || req.Attribution.Role != summaryRolePrimary || strings.Contains(req.Prompt, "<omitted-range>") {
			t.Fatalf("pass %d used %+v role=%q", i+1, req.Acquire, req.Attribution.Role)
		}
	}
	if strings.Contains(h.log.String(), "secret-body") {
		t.Fatal("Werk log leaked raw error")
	}
}
