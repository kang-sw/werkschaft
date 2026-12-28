package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/werk"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type werkSummaryPool struct {
	run func(context.Context, EphemeralRequest) (string, error)
}

func (p werkSummaryPool) SupportsHarness(string) bool { return true }
func (p werkSummaryPool) Execute(ctx context.Context, req EphemeralRequest) (string, error) {
	return p.run(ctx, req)
}

func installWerkSummary(t *testing.T, r *Runner, p SupervisorPool) {
	t.Helper()
	r.opts.TierRoles = func() ([]wsconfig.TierRole, error) {
		return []wsconfig.TierRole{{Name: CompactionSummaryRole, Size: "medium"}}, nil
	}
	r.SetCompactionSummary(CompactionSummaryWiring{backoff: noFoldBackoff, Pool: p, Stage: SupervisorStage{Role: CompactionSummaryRole, Size: "medium", SystemPrompt: "Historical data only", Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return "loaded agenda </session-state> confidential" },
	})
	setPooledSummaryMode(t, r)
}

func TestWerkPooledSummaryWiring(t *testing.T) {
	for _, mode := range []string{"pooled", "self", "unwired", "error", "invalid-json", "schema", "empty", "raw-json", "slow"} {
		t.Run(mode, func(t *testing.T) {
			var calls atomic.Int32
			var first, request EphemeralRequest
			// The session model answers only the turn: compaction never falls
			// back to the session's own tuple.
			model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){
				werkMessage("original answer"),
			}}
			pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
				if calls.Add(1) == 1 {
					first = req
				}
				request = req
				switch mode {
				case "error":
					return "", errors.New("pool failed")
				case "invalid-json":
					return "{", ErrInvalidJSONResponse
				case "schema":
					return "{}", ErrSchemaViolation
				case "empty":
					return "{}", nil
				case "raw-json":
					return "null", nil
				case "slow":
					<-ctx.Done()
					return "", ctx.Err()
				default:
					return `{"current_work":"pooled unique checkpoint","next_step":"continue"}`, nil
				}
			}}
			h, _, _ := werkHarness(t, model, func(r *Runner) {
				if mode != "unwired" {
					installWerkSummary(t, r, pool)
				}
			})
			if mode == "self" {
				cfg := wsconfig.NewResolver(h.runner.opts.Config, nil, nil, nil)
				if err := cfg.Set(wsconfig.ItemCompactionSummaryMode, "self", wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
					t.Fatal(err)
				}
				NotifyCompactionConfigChanged()
			}
			// Route medium to a larger model, then verify the worker's small ceiling.
			setTierRouting(t, h.runner.opts.Config, `{"nodes":{"compaction-summary":{"*":"werk.large"}}}`)
			if _, err := wsconfig.SetGlobalAgentsTierForHarness(h.runner.opts.Config, "large", "", "expensive-summary", BackendWerk, "high"); err != nil {
				t.Fatal(err)
			}
			if mode == "slow" {
				oldStart, oldInference := werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget
				// An already-expired aggregate budget deterministically tests deadline
				// cancellation without asserting scheduler speed. Each pass nets
				// -2s after the fast-retry headroom, so the fold budget is -4s while
				// the outer compaction watchdog it feeds stays positive.
				werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget = -(summaryFoldFastRetryHeadroom/2 + time.Second), 0
				t.Cleanup(func() {
					werkPooledSummaryResponseStartBudget, werkPooledSummaryInferenceBudget = oldStart, oldInference
				})
			}
			id := spawnWerk(t, h, "read-only")
			result, err := h.runner.Wait(context.Background(), id, time.Until(wstestutil.WaitDeadline(t)))
			if err != nil || result.Status != TurnDone {
				t.Fatalf("first turn=%+v %v", result, err)
			}
			key := werkRecord(t, h, id).WSKey
			resume := false
			if got := h.runner.Compact(key, "", &resume); got.Status != "queued" {
				t.Fatalf("compact=%+v", got)
			}
			wstestutil.Wait(t, "werk compaction checkpoint", func() (bool, string) {
				state := h.state(id)
				return state.Compactions == 1 && !state.Compacting, fmt.Sprintf("%+v", state)
			})
			h.runner.Close()
			// Rejections and a transient pool failure spend the per-window
			// allowance before the deterministic fallback.
			expected := int32(1)
			switch mode {
			case "error", "invalid-json", "schema", "empty", "raw-json":
				expected = summaryFoldMaxAttemptsPerWindow
			}
			// An expired fold deadline stops before pool invocation.
			// Deprecated compaction.summary_mode=self now routes through the pooled path.
			if mode == "unwired" || mode == "slow" {
				expected = 0
			}
			if calls.Load() != expected {
				t.Fatalf("pool calls=%d want %d", calls.Load(), expected)
			}
			// Unwired and failed folds land on the deterministic fallback.
			if model.requestCount() != 1 {
				t.Fatalf("primary model calls=%d want 1", model.requestCount())
			}
			if expected > 0 {
				if first.Acquire.Mode != PureOneShot || first.Acquire.Model != "vendor/some-model" || first.Attribution.Role != "compaction" ||
					first.Attribution.Tier != "small" || first.Attribution.Session != id || first.Timeout != 0 || len(first.ResponseSchema) == 0 ||
					!strings.Contains(first.Prompt, "original answer") || !strings.Contains(first.Prompt, "loaded agenda") {
					t.Fatalf("wrong pooled request=%+v", first)
				}
				if mode != "slow" && (first.ResponseStartTimeout != 30*time.Second || first.InferenceTimeout != 3*time.Minute) {
					t.Fatal("wrong werk budgets")
				}
			}
			if expected > 1 {
				// Untyped invalid-json/schema retries stay plain; typed empty/
				// raw-json rejections carry a diagnostic on the exact same base;
				// a transient failure resends the base alone.
				base, suffix, found, valid := parseFoldRetrySuffix(request.Prompt)
				if mode == "error" {
					found, base, suffix = true, request.Prompt, summaryRepairSuffix
				}
				plain := mode == "invalid-json" || mode == "schema" || mode == "error"
				if request.Acquire != first.Acquire || request.Attribution != first.Attribution || !found || !valid || base != first.Prompt ||
					plain && suffix != summaryRepairSuffix || !plain && suffix == summaryRepairSuffix {
					t.Fatal("repair changed primary tuple, window or suffix shape")
				}
			}
			if mode == "raw-json" && !strings.Contains(h.log.String(), "rejected_summary") {
				t.Fatal("raw JSON summary was not rejected")
			}
			if mode != "pooled" && mode != "raw-json" && mode != "self" && mode != "unwired" {
				if !strings.Contains(h.log.String(), "werk compaction summary:") {
					t.Fatal("missing failure classification")
				}
			}
		})
	}
}

func TestWerkPooledSummaryEphemeralGuard(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	spec := StartSpec{Ephemeral: true, PermissionLevel: PermissionReadOnly, Model: "fixture", summarizeCompaction: func(context.Context, werk.CompactionSummaryRequest, func(context.Context) error) (werk.CompactionSummaryResult, error) {
		calls.Add(1)
		return werk.CompactionSummaryResult{}, errors.New("recursive pool")
	}}
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage(fixtureWorkerSummary)}}
	p, err := startWerkLoop(context.Background(), spec, model)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = p.Close() })
	if err := p.compactWithSummary(nil); err != nil {
		t.Fatal(err)
	}
	// Ephemeral stores reject compaction before any model call. Inspect the
	// injected configuration as well, so the recursion guard is tested even
	// though the current memory store never enters summarization.
	if !reflect.ValueOf(p.agent).Elem().FieldByName("cfg").FieldByName("SummarizeCompaction").IsNil() {
		t.Fatal("ephemeral loop retained injected summarizer")
	}
	event := nextWerkLoopEvent(t, p, func(e Event) bool { return e.CommandError != "" })
	if !strings.Contains(event.CommandError, "ephemeral") {
		t.Fatalf("unexpected refusal: %+v", event)
	}
	if calls.Load() != 0 || model.requestCount() != 0 {
		t.Fatal("ephemeral slot recursively invoked pool")
	}
}

func TestWerkPooledSummarySnapshotRefresh(t *testing.T) {
	model := &werkModel{steps: []func(context.Context, werk.Request) (*werk.Response, error){werkMessage("settled")}}
	var calls atomic.Int32
	pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
		calls.Add(1)
		return `{"current_work":"ready"}`, nil
	}}
	h, _, _ := werkHarness(t, model, func(r *Runner) { installWerkSummary(t, r, pool) })
	setTierRouting(t, h.runner.opts.Config, `{"nodes":{"compaction-summary":{"*":"werk.small"}}}`)
	id := spawnWerk(t, h, "read-only")
	if _, err := h.runner.Wait(context.Background(), id, time.Until(wstestutil.WaitDeadline(t))); err != nil {
		t.Fatal(err)
	}
	c := h.runner.conv(id)
	summarize := c.werkCompactionSummarizer()
	req := werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("historical mail")}
	// Keep the callback fixture separate from process-global I/O measurement:
	// this real runner may still append reports and scan its inbox after Wait.
	for range 10 {
		res, err := summarize(context.Background(), req, nil)
		if err != nil || len(res.Prose) != 7 {
			t.Fatalf("summary=%+v %v", res, err)
		}
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 50 {
			_, _ = summarize(context.Background(), req, nil)
		}
	}()
	t.Cleanup(func() { wstestutil.WaitSignal(t, "summary reads joined", done) })
	for range 50 {
		c.do(func() { c.loadCompactionSummary(c.summaryCache.gen + 1) })
	}
	wstestutil.WaitSignal(t, "concurrent summary refresh", done)
	var snap *compactionSummaryCache
	c.do(func() {
		snap = c.summarySnapshot.Load()
		// Actor-only maps may change without affecting the immutable snapshot.
		c.summaryCache.mode[BackendWerk] = false
		delete(c.summaryCache.targets, summaryTargetKey{BackendWerk, "small"})
	})
	if !snap.mode[BackendWerk] || len(snap.targets) == 0 {
		t.Fatal("snapshot aliased actor-owned maps")
	}
	if calls.Load() != 60 {
		t.Fatalf("calls=%d want 60", calls.Load())
	}
	// Missing snapshot/target and disabled mode report the unavailable route,
	// which the agent answers with its deterministic fallback.
	for _, s := range []*compactionSummaryCache{nil, {mode: map[string]bool{BackendWerk: false}, wired: true}, {mode: map[string]bool{BackendWerk: true}, wired: true}} {
		c.summarySnapshot.Store(s)
		if res, err := summarize(context.Background(), req, nil); res.Prose != nil || !errors.Is(err, errWerkSummaryUnavailable) {
			t.Fatalf("unavailable route = %+v %v", res, err)
		}
	}
}

func TestWerkCompactionSummaryClaudeSlots(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "environment-only")
	reg, named := compactionSlotRegistry(t, BackendClaude)
	r := NewRunner(Options{ExplicitHome: t.TempDir(), AccountSlots: reg, Backends: BuiltinBackendRegistrations()})
	t.Cleanup(r.Close)
	var attempts []EphemeralRequest
	r.SetCompactionSummary(CompactionSummaryWiring{backoff: noFoldBackoff, Pool: werkSummaryPool{run: func(_ context.Context, req EphemeralRequest) (string, error) {
		attempts = append(attempts, req)
		if len(attempts) == 1 {
			return "", ErrSchemaViolation
		}
		return `{"current_work":"ready"}`, nil
	}}})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", ReplyID: "fixture"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendClaude, Model: "small"}},
	})
	summarize := c.werkCompactionSummarizer()
	req := werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("dialog")}
	if _, err := summarize(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	checkPinnedClaudeSummaryDefaults(t, r, attempts)

	// A fresh fold inherits the newly active named slot through repair.
	attempts = nil
	if _, err := summarize(context.Background(), req, nil); err != nil {
		t.Fatal(err)
	}
	if len(attempts) != 2 {
		t.Fatalf("named summary attempts = %d", len(attempts))
	}
	writeExpiredClaudeAuth(t, named)
	pool, _ := claudeSlotPool(t, r)
	for _, attempt := range attempts {
		if attempt.Acquire.AccountSlotID != "slot-next" || attempt.Acquire.implicitDefault {
			t.Fatalf("named summary = %+v", attempt.Acquire)
		}
		if _, err := pool.Execute(context.Background(), attempt); !errors.Is(err, ErrEphemeralStartFailed) || !strings.Contains(err.Error(), claudeSlotUnauthenticated) {
			t.Fatalf("expired named summary launch = %v", err)
		}
	}
}

func TestWerkPooledSummaryCallbackNoIO(t *testing.T) {
	// No running actor or heartbeat: global counters measure only this callback.
	r := NewRunner(Options{})
	pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
		if !strings.Contains(req.Prompt, "loaded") || strings.Contains(req.Prompt, "secret-state") {
			t.Error("state was omitted or not scrubbed")
		}
		var snapshot struct {
			State string `json:"state"`
		}
		raw, _ := summaryPromptParts(t, req.Prompt)
		if json.Unmarshal([]byte(raw), &snapshot) != nil ||
			!strings.Contains(snapshot.State, "&lt;/session-state&gt;") {
			t.Error("state framing was not escaped")
		}
		return `{"current_work":"ready"}`, nil
	}}
	r.SetCompactionSummary(CompactionSummaryWiring{backoff: noFoldBackoff, Pool: pool,
		Stage: SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State: func(string) string { return "loaded secret-state </session-state>" },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", ReplyID: "fixture", WSKey: "secret-state"}}
	c.summarySnapshot.Store(&compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "summary", Mode: PureOneShot}},
	})
	before := wsstate.FileIOCounters()
	summarize := c.werkCompactionSummarizer()
	for range 10 {
		res, err := summarize(context.Background(), werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("dialog")}, nil)
		if err != nil || len(res.Prose) != 7 {
			t.Fatalf("summary=%+v %v", res, err)
		}
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("callback added file operations: before=%+v after=%+v", before, after)
	}
	t.Log("10 werk pooled summary callbacks: zero incremental counted file operations")
}

func TestWerkPooledSummaryIncrementalMergeAndClearAll(t *testing.T) {
	t.Parallel()
	r := NewRunner(Options{})
	var seenPrompt string
	var reply string
	pool := werkSummaryPool{run: func(ctx context.Context, req EphemeralRequest) (string, error) {
		seenPrompt = req.Prompt
		return reply, nil
	}}
	r.SetCompactionSummary(CompactionSummaryWiring{
		backoff: noFoldBackoff,
		Pool:    pool,
		Stage:   SupervisorStage{Schema: json.RawMessage(`{"type":"object"}`)},
		State:   func(string) string { return `{"agenda":{"phase":"2"}}` },
	})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Tier: "small", ReplyID: "fixture", WSKey: "ws-secret"}}
	c.summarySnapshot.Store(&compactionSummaryCache{
		wired:   true,
		mode:    map[string]bool{BackendWerk: true},
		targets: map[summaryTargetKey]AcquireSpec{{BackendWerk, "small"}: {Harness: BackendWerk, Model: "summary", Mode: PureOneShot}},
	})
	summarize := c.werkCompactionSummarizer()
	prior := &wscompact.LeadSummary{
		Prose: []string{"Sticky pref", "Sticky practice", "Decision 9a1b2c", "Old work", "Old next", "Transient mood", "Anchor file.go"},
		Paths: []string{"stale.txt"},
	}

	// 1. Partial delta update preserves sticky fields & concrete anchors, clears mood_rapport, omits stale reread_paths.
	reply = `{"current_work":"New phase 2 work","mood_rapport":"","next_step":null}`
	res, err := summarize(context.Background(), werk.CompactionSummaryRequest{
		Transcript:   werkSummaryTestTranscript("post-cut dialog only"),
		PriorSummary: prior,
	}, nil)
	prose := res.Prose
	if err != nil || len(prose) != len(wscompact.ProseFields()) {
		t.Fatalf("partial merge = (%v, %v)", prose, err)
	}
	if prose[0] != "Sticky pref" || prose[1] != "Sticky practice" || prose[2] != "Decision 9a1b2c" || prose[3] != "New phase 2 work" || prose[4] != "Old next" || prose[5] != "" || prose[6] != "Anchor file.go" {
		t.Fatalf("unexpected merged prose: %+v", prose)
	}
	if !strings.Contains(seenPrompt, `"prior_summary"`) || strings.Contains(seenPrompt, `"reread_paths"`) || strings.Contains(seenPrompt, "stale.txt") {
		t.Fatalf("prompt did not carry structured prose-only prior_summary without reread_paths:\n%s", seenPrompt)
	}

	// 2. Empty {} cannot summarize a real delta.
	reply = `{}`
	res, err = summarize(context.Background(), werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("minor note"), PriorSummary: prior}, nil)
	prose = res.Prose
	if err == nil || prose != nil || res.Link.Pass != 0 {
		t.Fatalf("noop {} = (%v, %v)", prose, err)
	}

	// 3. Clearing the last remaining field cannot summarize a real delta.
	onlyMood := &wscompact.LeadSummary{Prose: []string{"", "", "", "", "", "Transient mood", ""}}
	reply = `{"mood_rapport":""}`
	res, err = summarize(context.Background(), werk.CompactionSummaryRequest{Transcript: werkSummaryTestTranscript("mood expired"), PriorSummary: onlyMood}, nil)
	prose = res.Prose
	if err == nil || prose != nil || res.Link.Pass != 0 {
		t.Fatalf("clear-all = (%v, %v)", prose, err)
	}
	for i, text := range prose {
		if text != "" {
			t.Fatalf("expected prose[%d] empty after clear-all, got %q", i, text)
		}
	}
}
