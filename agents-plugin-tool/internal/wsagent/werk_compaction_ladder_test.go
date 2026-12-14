package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wsauditstore"
	"github.com/kang-sw/devenv/internal/wscompact"
)

// The Werk compact watchdog spans the span capture (drain + full-window read
// cap), the whole ladder-wide budget and the native command timeout, so it can
// never fire while the read or the ladder is legitimately inside its budget,
// and the deterministic fallback keeps its own headroom. Other backends keep
// the plain command timeout.
func TestWerkCompactWatchdogCoversSummaryLadder(t *testing.T) {
	t.Parallel()
	ladder := werkSummaryLadderBudget()
	if want := summaryLadderBudget(werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget); ladder != want ||
		ladder < 5*summaryLadderAttemptsPerPass*(werkPooledSummaryResponseStartBudget+werkPooledSummaryInferenceBudget) {
		t.Fatalf("ladder budget=%v want %v", ladder, want)
	}
	span := werkSummarySpanBudget()
	if span != compactionCaptureDrainBudget+compactionAuditReadTimeout || compactionAuditReadTimeout <= compactionCaptureDrainBudget {
		t.Fatalf("span budget=%v drain=%v read=%v", span, compactionCaptureDrainBudget, compactionAuditReadTimeout)
	}
	if got := werkCompactWatchdogTimeout(); got != span+ladder+compactCommandTimeout || got <= span+ladder || compactCommandTimeout <= 0 {
		t.Fatalf("watchdog=%v span=%v ladder=%v command=%v", got, span, ladder, compactCommandTimeout)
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

// werkLadderAuditFixture is a Werk conversation whose runner reads a fixed
// audit window (prior cut + post-cut events) and routes primary and large.
func werkLadderAuditFixture(t *testing.T, tier string, pool SupervisorPool, window wsauditstore.CompactionWindow) *conv {
	t.Helper()
	r := NewRunner(Options{AuditWindow: &evidenceWindowFixture{window: window}})
	r.SetCompactionSummary(CompactionSummaryWiring{Pool: pool,
		Stage: SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return "loaded state" },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: tier, Model: "self-session-model", ReplyID: "fixture", WSKey: "secret"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets:    map[summaryTargetKey]AcquireSpec{{BackendWerk, summaryTierCeiling(tier)}: {Harness: BackendWerk, Model: "primary-tier", Mode: PureOneShot}},
		tiers:      map[summaryTargetKey]string{{BackendWerk, summaryTierCeiling(tier)}: "medium"},
		large:      map[string]AcquireSpec{BackendWerk: {Harness: BackendWerk, Model: "large-tier", Mode: PureOneShot}},
		largeTiers: map[string]string{BackendWerk: "large"},
	})
	return c
}

// All ten attempts of an exhausted xlarge-session ladder run on per-attempt
// contexts nested in the ladder-wide budget, which the watchdog covers; no
// attempt borrows the session's own (xlarge) tuple: primary passes use the
// capped compaction tier, Passes 4-5 the large tier only.
func TestWerkSummaryLadderAttemptBudgetsAndNoSelfTuple(t *testing.T) {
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
		return "{}", ErrSchemaViolation
	}}
	c := werkLadderAuditFixture(t, "xlarge", pool, wsauditstore.CompactionWindow{})
	start := time.Now()
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Transcript: ladderTranscript()}, nil)
	if err == nil || res.Prose != nil {
		t.Fatalf("exhausted ladder = %+v %v", res, err)
	}
	if len(attempts) != 5*summaryLadderAttemptsPerPass {
		t.Fatalf("attempts=%d want %d", len(attempts), 5*summaryLadderAttemptsPerPass)
	}
	ladderEnd := start.Add(werkSummaryLadderBudget())
	if !ladderEnd.Before(start.Add(werkCompactWatchdogTimeout())) {
		t.Fatal("watchdog does not outlast the ladder")
	}
	perAttempt := werkPooledSummaryResponseStartBudget + werkPooledSummaryInferenceBudget
	for i, a := range attempts {
		if i > 0 && a.ctx == attempts[i-1].ctx {
			t.Fatalf("attempt %d reused the previous attempt context", i+1)
		}
		// Attempts return at once, so each deadline sits one per-attempt budget
		// (plus scheduling slack) after start, far inside the ladder budget.
		if a.deadline.After(ladderEnd) || a.deadline.Sub(start) > perAttempt+time.Minute {
			t.Fatalf("attempt %d deadline %v escapes its per-attempt or ladder budget", i+1, a.deadline.Sub(start))
		}
		wantModel, wantRole, wantTier := "primary-tier", summaryRolePrimary, "medium"
		if i >= 3*summaryLadderAttemptsPerPass {
			wantModel, wantRole, wantTier = "large-tier", summaryRoleLarge, "large"
		}
		if a.req.Acquire.Model != wantModel || a.req.Attribution.Role != wantRole || a.req.Attribution.Tier != wantTier ||
			a.req.Acquire.Model == "self-session-model" {
			t.Fatalf("attempt %d used %s/%s/%s", i+1, a.req.Acquire.Model, a.req.Attribution.Role, a.req.Attribution.Tier)
		}
	}
}

// A pass whose own budget expires while the ladder is live is a per-pass
// timeout: the ladder advances to the next pass instead of stopping.
func TestWerkSummaryPerPassTimeoutAdvances(t *testing.T) {
	t.Parallel()
	live := context.Background()
	expired, cancel := context.WithDeadline(live, time.Unix(0, 0))
	defer cancel()
	if err := werkAttemptError(live, expired, context.DeadlineExceeded); !errors.Is(err, ErrInferenceTimeout) {
		t.Fatalf("expired attempt in a live ladder = %v", err)
	}
	if err := werkAttemptError(expired, expired, context.DeadlineExceeded); errors.Is(err, ErrInferenceTimeout) {
		t.Fatal("ladder expiry was reported as a per-pass timeout")
	}
	if err := werkAttemptError(live, live, nil); err != nil {
		t.Fatal(err)
	}
	calls := 0
	pool := werkSummaryPool{run: func(context.Context, EphemeralRequest) (string, error) {
		calls++
		if calls == 1 {
			return "", ErrInferenceTimeout
		}
		return `{"current_work":"after timeout"}`, nil
	}}
	c := werkLadderAuditFixture(t, "small", pool, wsauditstore.CompactionWindow{})
	res, err := c.werkCompactionSummarizer()(context.Background(), werk.CompactionSummaryRequest{Transcript: ladderTranscript()}, nil)
	if err != nil || calls != 2 || res.Link.Pass != 2 || len(res.Prose) != len(wscompact.ProseFields()) || res.Prose[3] != "after timeout" {
		t.Fatalf("calls=%d res=%+v err=%v", calls, res, err)
	}
}

// Werk passes render the same flattened audit delta as the external rotation:
// the prior cut's output and id lead every pass, a trimmed pass names its
// omitted range, and the accepted pass's linkage (prev cut, pass, omitted)
// returns to the agent; a failed ladder still returns the prior cut id.
func TestWerkSummaryFlattenedSpanAndCutLink(t *testing.T) {
	t.Parallel()
	at := time.Unix(100, 0)
	prior := wsaudit.Envelope{ID: "cut-prev", Kind: wsaudit.KindCompaction, At: at, Out: "PRIOR-CUT-OUTPUT"}
	window := wsauditstore.CompactionWindow{Available: true, Compaction: &prior, Events: []wsaudit.Envelope{
		{ID: "old", Seq: 1, At: at.Add(time.Second), Kind: wsaudit.KindToolResult, Subkind: "read", Out: strings.Repeat("A", 4000)},
		{ID: "new", Seq: 2, At: at.Add(2 * time.Second), Kind: wsaudit.KindAssistantText, Out: "NEWEST-REPLY"},
	}}
	for _, mode := range []string{"accepted", "failed"} {
		t.Run(mode, func(t *testing.T) {
			var prompts []string
			pool := werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
				prompts = append(prompts, req.Prompt)
				if mode == "failed" || len(prompts) == 1 {
					return "", overflowFixtureError()
				}
				return `{"current_work":"pass two"}`, nil
			}}
			c := werkLadderAuditFixture(t, "small", pool, window)
			flushes := 0
			flush := func(context.Context) error { flushes++; return nil }
			// The journal transcript is ignored once the audit span has a delta.
			req := werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("JOURNAL-ONLY")}
			res, err := c.werkCompactionSummarizer()(context.Background(), req, flush)
			if flushes != 1 || res.Link.PrevCutID != "cut-prev" {
				t.Fatalf("flushes=%d link=%+v", flushes, res.Link)
			}
			for i, prompt := range prompts {
				if !strings.Contains(prompt, `<prior-compaction-output id="cut-prev">`+"\nPRIOR-CUT-OUTPUT\n") ||
					!strings.Contains(prompt, "NEWEST-REPLY") || strings.Contains(prompt, "JOURNAL-ONLY") {
					t.Fatalf("pass prompt %d is not the flattened delta: %s", i+1, prompt)
				}
				// Shares 1/2/4 (primary) then 1/2 (large): only shares > 1 trim.
				wantTrimmed := summaryPasses[i].Share > 1
				notice := strings.Contains(prompt, "<omitted-range>")
				oldKept := strings.Contains(prompt, strings.Repeat("A", 4000))
				if notice != wantTrimmed || oldKept == wantTrimmed {
					t.Fatalf("pass prompt %d notice=%v oldKept=%v want trimmed=%v", i+1, notice, oldKept, wantTrimmed)
				}
			}
			if mode == "failed" && len(prompts) != len(summaryPasses) {
				t.Fatalf("failed ladder ran %d passes", len(prompts))
			}
			if mode == "failed" {
				if err == nil || res.Prose != nil || res.Link.Pass != 0 || res.Link.Omitted != nil {
					t.Fatalf("failed ladder = %+v %v", res, err)
				}
				return
			}
			if err != nil || len(prompts) != 2 || res.Link.Pass != 2 || res.Link.Omitted == nil || res.Link.Omitted.FirstID != "old" ||
				!strings.Contains(prompts[1], "<omitted-range>\n"+wscompact.OmittedNotice(res.Link.Omitted)) || res.Prose[3] != "pass two" {
				t.Fatalf("accepted = %+v err=%v prompts=%d", res, err, len(prompts))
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
