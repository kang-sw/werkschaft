package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
		selfSupported: map[string]bool{BackendWerk: true},
		targets:       map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "tier", Mode: PureOneShot}},
	})
	return c
}

func TestWerkCompactionOverflowLadderContext(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"exhaust", "identical", "success", "nonoverflow"} {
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
				case mode == "success" && len(requests) == 4:
					return `{"current_work":"recovered summary"}`, nil
				case mode == "nonoverflow":
					return "", errors.New("unclassified private failure")
				default:
					return "", overflowFixtureError()
				}
			}}
			c := werkLadderFixture(pool)
			if mode == "identical" {
				c.rec.Model = "tier"
			}
			req := werk.CompactionSummaryRequest{Transcript: ladderTranscript()}
			prose, handled, err := c.werkCompactionSummarizer()(context.Background(), req)
			if !handled {
				t.Fatal("unhandled")
			}
			want := 7
			if mode == "identical" {
				want = 6
			}
			if mode == "success" {
				want = 4
			}
			if mode == "nonoverflow" {
				want = 1
			}
			if len(requests) != want {
				t.Fatalf("calls=%d want=%d", len(requests), want)
			}
			if mode == "success" {
				if err != nil || len(prose) != len(wscompact.ProseFields()) || prose[3] != "recovered summary" {
					t.Fatalf("prose=%v err=%v", prose, err)
				}
			} else if err == nil || prose != nil {
				t.Fatal("exhaustion/rejection bypassed primary fallback")
			}
			if len(requests) > 1 && mode != "identical" && requests[0].Prompt != requests[1].Prompt {
				t.Fatal("step 2 changed payload")
			}
		})
	}
}

func TestWerkCompactionOverflowDeadlineStopsEveryStage(t *testing.T) {
	t.Parallel()
	for stage := 1; stage <= 7; stage++ {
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
			// A call to summarySelfTuple here would read these maps off-loop.
			c.summaryCache.selfSupported = map[string]bool{BackendWerk: true}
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
	if len(pooled) != 7 || model.requestCount() != 2 {
		t.Fatalf("pool=%d primary=%d", len(pooled), model.requestCount())
	}
	if !reflect.DeepEqual(pooled[0].Prompt, pooled[1].Prompt) {
		t.Fatal("full payload changed")
	}
	if strings.Contains(h.log.String(), "secret-body") {
		t.Fatal("Werk log leaked raw error")
	}
}
