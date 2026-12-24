package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// Leave the native command timeout for fallback and checkpoint commit.
func TestWerkCompactWatchdogCoversSummaryFold(t *testing.T) {
	t.Parallel()
	fold := werkSummaryFoldBudget()
	// Each pass buys two full inference attempts plus fast-retry headroom.
	want := summaryProbeTimeout + 8*(2*(werkPooledSummaryResponseStartBudget+werkPooledSummaryInferenceBudget)+summaryFoldFastRetryHeadroom)
	if fold != want || fold != summaryProbeTimeout+72*time.Minute || summaryFoldMaxPasses != 8 || summaryFoldInferenceMaxAttempts != 2 {
		t.Fatalf("fold budget=%v want %v", fold, want)
	}
	span := werkSummarySpanBudget()
	if span != compactionCaptureDrainBudget+compactionAuditReadTimeout || compactionAuditReadTimeout <= compactionCaptureDrainBudget {
		t.Fatalf("span budget=%v drain=%v read=%v", span, compactionCaptureDrainBudget, compactionAuditReadTimeout)
	}
	if got := werkCompactWatchdogTimeout(); got != span+fold+compactCommandTimeout || got <= span+fold || compactCommandTimeout <= 0 {
		t.Fatalf("watchdog=%v span=%v fold=%v command=%v", got, span, fold, compactCommandTimeout)
	}
	for _, tc := range []struct {
		backend string
		want    time.Duration
	}{{BackendWerk, werkCompactWatchdogTimeout()}, {BackendClaude, compactCommandTimeout}} {
		var mu sync.Mutex
		var armed []time.Duration
		stops := 0
		timer := func(d time.Duration) (<-chan time.Time, func()) {
			mu.Lock()
			defer mu.Unlock()
			armed = append(armed, d)
			return make(chan time.Time), func() { mu.Lock(); stops++; mu.Unlock() }
		}
		c := &conv{r: &Runner{opts: Options{Timer: timer}}, rec: Record{Backend: tc.backend}}
		c.armCompactWatchdog()
		c.stopCompactWatchdog()
		mu.Lock()
		if len(armed) != 1 || armed[0] != tc.want || stops != 1 {
			t.Fatalf("%s watchdog armed=%v stops=%d want %v", tc.backend, armed, stops, tc.want)
		}
		mu.Unlock()
	}
}

// werkFoldAuditFixture is a Werk conversation whose runner reads a fixed
// audit window (prior cut + post-cut events) and routes only the primary tier.
func werkFoldAuditFixture(t *testing.T, tier string, pool SupervisorPool, window wsauditstore.CompactionWindow) *conv {
	t.Helper()
	r := NewRunner(Options{AuditWindow: &evidenceWindowFixture{window: window}})
	r.SetCompactionSummary(CompactionSummaryWiring{backoff: noFoldBackoff, Pool: pool,
		Stage: SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return "loaded state" },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: tier, Model: "self-session-model", ReplyID: "fixture", WSKey: "secret"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, summaryTierCeiling(tier)}: {Harness: BackendWerk, Model: "primary-tier", Mode: PureOneShot}},
		tiers:   map[summaryTargetKey]string{{BackendWerk, summaryTierCeiling(tier)}: primarySummaryCeiling(tier)},
	})
	return c
}

// Force one repair per window and overflow every repair.
func TestWerkSummaryFoldAttemptBudgetsAndNoSelfTuple(t *testing.T) {
	t.Parallel()
	type attempt struct {
		ctx      context.Context
		deadline time.Time
		req      EphemeralRequest
	}
	var attempts []attempt
	pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
		deadline, ok := ctx.Deadline()
		if !ok {
			t.Error("attempt has no deadline")
		}
		attempts = append(attempts, attempt{ctx, deadline, req})
		if len(attempts)%2 == 0 {
			return "", overflowFixtureError()
		}
		return "{}", ErrSchemaViolation
	}}
	c := werkFoldAuditFixture(t, "xlarge", pool, foldAuditFixture(96))
	start := time.Now()
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Transcript: foldTranscript()}, nil)
	if err == nil || res.Prose != nil {
		t.Fatalf("exhausted fold = %+v %v", res, err)
	}
	// Each window spends one rejection and one overflowing repair; the
	// nonfinal last pass purchases neither inference nor repair.
	wantAttempts := (summaryFoldMaxPasses - 1) * 2
	if len(attempts) != wantAttempts {
		t.Fatalf("attempts=%d want %d", len(attempts), wantAttempts)
	}
	foldEnd := start.Add(werkSummaryFoldBudget())
	if !foldEnd.Before(start.Add(werkCompactWatchdogTimeout())) {
		t.Fatal("watchdog does not outlast the fold")
	}
	perAttempt := werkPooledSummaryResponseStartBudget + werkPooledSummaryInferenceBudget
	for i, a := range attempts {
		if i > 0 && a.ctx == attempts[i-1].ctx {
			t.Fatalf("attempt %d reused the previous attempt context", i+1)
		}
		// Attempts return at once, so each deadline sits one per-attempt budget
		// (plus scheduling slack) after start, far inside the fold budget.
		if a.deadline.After(foldEnd) || a.deadline.Sub(start) > perAttempt+time.Minute {
			t.Fatalf("attempt %d deadline %v escapes its per-attempt or fold budget", i+1, a.deadline.Sub(start))
		}
		wantModel, wantRole, wantTier := "primary-tier", summaryRolePrimary, "medium"
		if a.ctx.Err() == nil || i%2 == 1 && a.req.Prompt != attempts[i-1].req.Prompt+summaryRepairSuffix {
			t.Fatalf("attempt %d did not release its context or repair the same window", i+1)
		}
		if a.req.Acquire.Model != wantModel || a.req.Attribution.Role != wantRole || a.req.Attribution.Tier != wantTier ||
			a.req.Acquire.Model == "self-session-model" {
			t.Fatalf("attempt %d used %s/%s/%s", i+1, a.req.Acquire.Model, a.req.Attribution.Role, a.req.Attribution.Tier)
		}
	}
}

func TestWerkSummaryPerAttemptTimeout(t *testing.T) {
	t.Parallel()
	calls := 0
	pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
		calls++
		<-ctx.Done()
		return "", ctx.Err()
	}}
	// An immediately expiring production attempt exercises timeout mapping.
	f := summaryFold{Pool: pool, AttemptTimeout: time.Nanosecond}
	if _, err := f.attempt(context.Background(), "timeout", ""); !errors.Is(err, ErrInferenceTimeout) {
		t.Fatalf("attempt timeout = %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.attempt(ctx, "canceled", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("parent cancellation = %v", err)
	}
	calls = 0
	pool.run = func(context.Context, EphemeralRequest) (string, error) { calls++; return "", ErrInferenceTimeout }
	c := werkFoldAuditFixture(t, "small", pool, wsauditstore.CompactionWindow{})
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Transcript: foldTranscript()}, nil)
	// An inference timeout retries once, then lands on the fallback.
	if !errors.Is(err, ErrInferenceTimeout) || calls != summaryFoldInferenceMaxAttempts || res.Link.Pass != 0 || res.Prose != nil {
		t.Fatalf("calls=%d result=%+v err=%v", calls, res, err)
	}
}

func TestWerkSummaryFlattenedSpanAndCutLink(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"accepted", "failed"} {
		t.Run(mode, func(t *testing.T) {
			var prompts []string
			pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
				prompts = append(prompts, req.Prompt)
				if mode == "failed" || len(prompts) == 1 {
					return "", overflowFixtureError()
				}
				return fmt.Sprintf(`{"current_work":"merged window %d"}`, len(prompts)-1), nil
			}}
			c := werkFoldAuditFixture(t, "small", pool, foldAuditFixture(96))
			flushes := 0
			flush := func(context.Context) error { flushes++; return nil }
			req := werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("JOURNAL-ONLY")}
			res, err := c.werkCompactionSummarizer()(context.Background(), req, flush)
			if flushes != 1 || res.Link.PrevCutID != "cut-prev" || res.Link.Omitted != nil {
				t.Fatalf("flushes=%d link=%+v", flushes, res.Link)
			}
			var accepted strings.Builder
			for i, prompt := range prompts {
				wantSeed := mode == "failed" || i < 2
				if strings.Contains(prompt, `<prior-compaction-output id="cut-prev">`+"\nPRIOR-CUT-OUTPUT\n") != wantSeed || strings.Contains(prompt, "<omitted-range>") || strings.Contains(prompt, "JOURNAL-ONLY") {
					t.Fatalf("incorrect seed, omission or journal in request %d", i+1)
				}
				if i > 0 && mode == "accepted" {
					_, stream := summaryPromptParts(t, prompt)
					accepted.WriteString(stream)
				}
			}
			if mode == "failed" {
				if len(prompts) != 7 || err == nil || res.Prose != nil || res.Link.Pass != 0 {
					t.Fatalf("failed fold=%+v err=%v calls=%d", res, err, len(prompts))
				}
			} else {
				if err != nil || len(prompts) < 3 || res.Link.Pass != len(prompts)-1 || res.Prose[3] != fmt.Sprintf("merged window %d", res.Link.Pass) {
					t.Fatalf("accepted=%+v err=%v calls=%d", res, err, len(prompts))
				}
				verifyFoldRecords(t, accepted.String(), 96)
			}
			ev := newWerkAudit("s").checkpoint(werk.Line{T: werk.LineCheckpoint, ID: "cp", At: 1000, Text: "checkpoint", CutLink: &res.Link})
			pass, ok := ev.Meta["summary_pass"]
			if ev.Meta["prev_cut_id"] != "cut-prev" || ok != (mode == "accepted") || ok && pass != res.Link.Pass || ev.Meta["omitted_count"] != nil {
				t.Fatalf("cut metadata=%v", ev.Meta)
			}
		})
	}
}

// The Werk audit mapper writes the same additive cut linkage meta as the
// external rotation writer.
func TestWerkAuditCheckpointCutLinkMeta(t *testing.T) {
	t.Parallel()
	omitted := &wscompact.OmittedRange{FirstID: "a", LastID: "b", FirstSource: "audit", LastSource: "ring", Count: 2}
	ev := newWerkAudit("s").checkpoint(werk.Line{T: werk.LineCheckpoint, ID: "cp", At: 1000, Text: "checkpoint",
		CutLink: &werk.CompactionCutLink{PrevCutID: "cut-prev", Pass: 2, Omitted: omitted}})
	want := map[string]any{}
	addCutLinkMeta(want, "cut-prev", 2, omitted)
	for k, v := range want {
		if ev.Meta[k] != v {
			t.Fatalf("meta[%s]=%v want %v (meta=%v)", k, ev.Meta[k], v, ev.Meta)
		}
	}
	if ev.Meta["prev_cut_id"] != "cut-prev" || ev.Meta["summary_pass"] != 2 || ev.Meta["checkpoint_id"] != "cp" {
		t.Fatalf("meta=%v", ev.Meta)
	}
	plain := newWerkAudit("s").checkpoint(werk.Line{T: werk.LineCheckpoint, ID: "cp", At: 1000, Text: "checkpoint"})
	if _, ok := plain.Meta["prev_cut_id"]; ok {
		t.Fatal("first cut carried a prev_cut_id")
	}
}
