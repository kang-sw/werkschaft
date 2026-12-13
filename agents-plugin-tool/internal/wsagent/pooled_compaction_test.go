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

	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestPooledSummaryCeiling(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ tier, want string }{
		{"", ""}, {"  ", ""}, {"medium", "medium"}, {"invalid", "small"}, {"large", "large"},
	} {
		if got := summaryTierCeiling(tc.tier); got != tc.want {
			t.Errorf("%q: %q want %q", tc.tier, got, tc.want)
		}
	}
	for _, tc := range []struct {
		route                wsconfig.TierResolution
		ceiling, size, model string
	}{
		{wsconfig.TierResolution{Harness: "codex", Bundle: "premium", Model: "uncapped-model"}, "small", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "large"}, "small", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "small"}, "large", "small", ""},
		{wsconfig.TierResolution{Harness: "codex", Size: "medium"}, "", "medium", ""},
	} {
		got := capSummaryRoute(tc.route, tc.ceiling)
		if got.Harness != "codex" || got.Size != tc.size {
			t.Errorf("cap %+v/%s = %+v", tc.route, tc.ceiling, got)
		}
	}
}

func TestPooledSummaryParseBoundedPaths(t *testing.T) {
	t.Parallel()
	prior := &wscompact.LeadSummary{
		Prose: []string{
			"Prefer concise diffs.",
			"Always run go test -race.",
			"Decision abc1234: keep Meta T0.",
			"Old current work",
			"Old next step",
			"Transient rapport",
			"Open question: confirm anchor pkg/foo.go",
		},
		Paths: []string{"stale.md"},
	}
	raw, _ := json.Marshal(map[string]any{
		"current_work": strings.Repeat("작업", 2000),
		"mood_rapport": "",
		"next_step":    nil,
		"reread":       []string{"known.md", "new.md", "known.md"},
	})
	got, ok := parsePooledSummary(string(raw), []string{"known.md"}, prior)
	if !ok || got == nil || !reflect.DeepEqual(got.Paths, []string{"known.md"}) || got.Prose[3] != strings.Repeat("작업", 2000) {
		t.Fatalf("summary=%+v ok=%v", got, ok)
	}
	// Sticky fields and concrete anchors preserved; null preserved next_step; "" cleared mood_rapport; stale.md NOT carried.
	if got.Prose[0] != "Prefer concise diffs." || got.Prose[1] != "Always run go test -race." || got.Prose[2] != "Decision abc1234: keep Meta T0." || got.Prose[4] != "Old next step" || got.Prose[5] != "" || got.Prose[6] != "Open question: confirm anchor pkg/foo.go" {
		t.Fatalf("incremental overlay mismatch: %+v", got.Prose)
	}
	for _, empty := range []string{"{}", `{"mood_rapport":""}`} {
		if _, ok := parsePooledSummary(empty, nil, prior); !ok {
			t.Fatal("valid prior overlay rejected")
		}
	}
	if got, ok := parsePooledSummary("{", nil, prior); ok || got != nil {
		t.Fatal("garbage accepted")
	}

}

func TestPooledSummaryFutureChain(t *testing.T) {
	t.Parallel()
	first := &pendingRotation{done: make(chan struct{}), cancel: func(error) {}}
	second := &pendingRotation{done: make(chan struct{}), cancel: func(error) {}}
	called := 0
	afterRotation(first, func(err error) error { called++; return second })
	afterRotation(first, func(err error) error { called++; return err })
	first.finish(nil, true)
	if called != 1 {
		t.Fatalf("called=%d", called)
	}
	second.finish(nil, true)
	if err := awaitRotation(first); err != nil || called != 2 {
		t.Fatalf("err=%v called=%d", err, called)
	}
	p := &pendingRotation{done: make(chan struct{}), cancel: func(error) {}, after: []func(error) error{func(error) error { t.Error("aborted delivery"); return nil }}}
	p.abortRotation()
	if err := awaitRotation(p); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestPooledSummaryFormattingReadsNoFiles(t *testing.T) {
	r := NewRunner(Options{})
	r.SetCompactionSummary(CompactionSummaryWiring{State: func(string) string { return `{"agenda":{"work":"loaded"},"todos":[]}` }})
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Model: "self"}, summaryCache: compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true}, selfSupported: map[string]bool{BackendWerk: true}}}
	in := externalRotationInput{summary: emptyWorkerSummary()}
	c.captureSummaryState(&in)
	before := wsstate.FileIOCounters()
	for range 100 {
		prompt := c.summaryPrompt(in, 100)
		if !strings.Contains(prompt, "loaded") {
			t.Fatal(prompt)
		}
		parsePooledSummary(`{"current_work":"ready"}`, nil, nil)
		self := c.summarySelfTuple(&compactRequest{}, "prompt")
		if !c.pooledSummaryEnabled(nil) || self.AccountSlotID != "" {
			t.Fatal("cached effective mode/slot")
		}
		summaryTupleKey(self)
		classifyPooledSummary(context.Background(), "{}", nil, nil, nil)
	}
	after := wsstate.FileIOCounters()
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("format/parse added operations: before=%+v after=%+v", before, after)
	}
	t.Log("100 loaded prompt/response projections: zero incremental counted file operations")
	if pooledSummaryResponseStartBudget != 30*time.Second || pooledSummaryInferenceBudget != 600*time.Second {
		t.Fatal("unexpected summary budgets")
	}
}

func TestPooledSummaryCachedRoutes(t *testing.T) {
	for _, tc := range []struct{ name, route, tier, model string }{
		{"tierless-default", "", "", "summary-medium"},
		{"invalid-ceiling", "", "invalid", "summary-small"},
		{"cross-harness", `{"nodes":{"compaction-summary":{"*":"codex.large"}}}`, "small", "summary-small"},
		{"alias-ceiling", `{"nodes":{"compaction-summary":{"*":"summary-hop:*"},"summary-hop":{"*":"codex.large"}}}`, "small", "summary-small"},
		{"bundle-ceiling", `{"nodes":{"compaction-summary":{"*":"premium"}},"bundles":{"premium":{"harness":"codex","model":"bundle-model","effort":"high"}}}`, "small", "summary-small"},
		{"tierless-bundle", `{"nodes":{"compaction-summary":{"*":"premium"}},"bundles":{"premium":{"harness":"codex","model":"bundle-model","effort":"high"}}}`, "", "bundle-model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			pool := newControlledSummaryPool()
			installPooledSummary(t, env.runner, pool)
			for _, h := range []string{BackendClaude, BackendCodex} {
				for _, size := range []string{"small", "medium", "large"} {
					if _, err := wsconfig.SetGlobalAgentsTierForHarness(env.runner.opts.Config, size, "", "summary-"+size, h, "low"); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.route != "" {
				setTierRouting(t, env.runner.opts.Config, tc.route)
			}
			st := env.createLead(BackendClaude, LeadOptions{})
			env.sendAndSettle(st.ID, "load route cache", env.claude, "route-session")
			c := env.runner.conv(st.ID)
			var spec AcquireSpec
			var found bool
			c.do(func() {
				spec, found = c.summaryCache.targets[summaryTargetKey{BackendClaude, summaryTierCeiling(tc.tier)}]
			})
			if !found || spec.Model != tc.model {
				t.Fatalf("cached spec=%+v found=%v", spec, found)
			}
			if tc.route != "" && spec.Harness != BackendCodex {
				t.Fatal(spec)
			}
		})
	}
}

// Existing ring/state loading and holder lifecycle are outside this delta.
// Hold the loop until the fake pool responds, so no replacement can add I/O.
func TestPooledSummaryActionIODelta(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%v", timeout), func(t *testing.T) {
			pool := newControlledSummaryPool()
			if timeout {
				pool.err = context.DeadlineExceeded
			}
			_, _, _, c := pooledTestRunner(t, pool)
			var before, after map[string]int64
			c.do(func() {
				in := externalRotationInput{rec: c.record(), summary: emptyWorkerSummary(), hasDelta: true}
				before = wsstate.FileIOCounters()
				err := c.startPooledRotation(&compactRequest{rotate: true}, "manual", in)
				if rotationPending(err) == nil {
					t.Errorf("did not start: %v", err)
					return
				}
				awaitSummaryRequest(t, pool)
				close(pool.release)
				after = wsstate.FileIOCounters()
				c.cancelSummaryRotation()
				c.compactCommand = false
			})
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("summary setup/pool handoff added operations: before=%+v after=%+v", before, after)
			}
			t.Log("summary action setup and pool handoff: zero additional counted file operations; existing rotation and pool lifecycle excluded")
		})
	}
}

func pooledSummaryLogs(t *testing.T, c *conv) *logBuffer {
	t.Helper()
	log := new(logBuffer)
	c.do(func() { c.r.opts.Log = log })
	return log
}

func assertSummaryLog(t *testing.T, log *logBuffer, id, step, class string) {
	t.Helper()
	want := fmt.Sprintf("agent %s: compaction summary %s: %s", id, step, class)
	wstestutil.Wait(t, want, func() (bool, string) { got := log.String(); return strings.Contains(got, want), got })
}

func TestPooledSummaryAttemptChain(t *testing.T) {
	failures := []struct {
		name   string
		result summaryPoolResult
	}{
		{"phase1_timeout", summaryPoolResult{err: ErrResponseStartTimeout}},
		{"phase2_timeout", summaryPoolResult{err: ErrInferenceTimeout}},
		{"start_failed", summaryPoolResult{err: ephemeralStartError{fmt.Errorf("secret-token\ntranscript: %w", errors.New("claude_slot_unauthenticated"))}}},
		{"invalid_json", summaryPoolResult{err: ErrInvalidJSONResponse}},
		{"schema_violation", summaryPoolResult{err: ErrSchemaViolation}},
		{"turn_failed", summaryPoolResult{err: errors.New("turn failed")}},
	}
	for _, failure := range failures {
		for _, fallbackOK := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/fallback=%v", failure.name, fallbackOK), func(t *testing.T) {
				pool := newControlledSummaryPool()
				fallback := summaryPoolResult{raw: `{"current_work":"self fallback unique checkpoint"}`}
				if !fallbackOK {
					fallback = summaryPoolResult{err: errors.New("self failed")}
				}
				pool.results = []summaryPoolResult{failure.result, fallback}
				r, b, id, c := pooledTestRunner(t, pool)
				log := pooledSummaryLogs(t, c)
				// The recorded session tuple exceeds the primary's tier ceiling.
				c.do(func() {
					c.update(func(rec *Record) {
						rec.Model, rec.Effort, rec.Provider, rec.Tier = " self-premium ", " high ", " provider ", "small"
					})
				})
				if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
					t.Fatal(result)
				}
				primary := awaitSummaryRequest(t, pool)
				var pending *pendingRotation
				c.do(func() { pending = c.summaryPending })
				close(pool.release)
				fallbackReq := awaitSummaryRequest(t, pool)
				wstestutil.WaitSignal(t, "rotation complete", pending.done)
				if err := awaitRotation(pending); err != nil {
					t.Fatal(err)
				}
				c.do(func() {})
				if primary.Attribution.Role != "compaction" || fallbackReq.Attribution.Role != "compaction-self-fallback" {
					t.Fatalf("roles: %s/%s", primary.Attribution.Role, fallbackReq.Attribution.Role)
				}
				if fallbackReq.Acquire.Model != "self-premium" || fallbackReq.Acquire.Effort != "high" || fallbackReq.Acquire.Provider != "provider" || fallbackReq.Acquire.Mode != PureOneShot || fallbackReq.Acquire.SystemPrompt != primary.Acquire.SystemPrompt || string(fallbackReq.ResponseSchema) != string(primary.ResponseSchema) || fallbackReq.Prompt != primary.Prompt {
					t.Fatalf("fallback tuple/request=%+v", fallbackReq)
				}
				starts, _, _ := b.snapshot()
				if len(starts) != 2 {
					t.Fatalf("rotations=%d", len(starts)-1)
				}
				_, audits := b.latest().audits()
				if len(audits) != 1 || strings.Contains(audits[0].Out, "self fallback unique checkpoint") != fallbackOK {
					t.Fatalf("audits=%+v", audits)
				}
				pool.mu.Lock()
				count := len(pool.requests)
				pool.mu.Unlock()
				if count != 2 {
					t.Fatalf("calls=%d", count)
				}
				class := failure.name
				if class == "oversize" {
					class = "rejected_summary"
				}
				assertSummaryLog(t, log, id, "primary", class)
				if class == "start_failed" {
					assertSummaryLog(t, log, id, "primary", "start_failed reason=claude_slot_unauthenticated")
					if strings.Contains(log.String(), "secret-token") || strings.Contains(log.String(), "transcript:") {
						t.Fatal("failure log leaked raw error")
					}
				}
				assertSummaryLog(t, log, id, "fallback", "attempted")
				outcome, result := "mechanical", "turn_failed"
				if fallbackOK {
					outcome, result = "self_fallback", "succeeded"
				}
				assertSummaryLog(t, log, id, "fallback result", result)
				assertSummaryLog(t, log, id, "outcome", outcome)
			})
		}
	}
}

func TestPooledSummaryFallbackEligibility(t *testing.T) {
	for _, kind := range []string{"same_tuple", "unsupported_harness", "unavailable", "success"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			if kind != "success" && kind != "unavailable" {
				pool.err = errors.New("primary failed")
			}
			r, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			c.do(func() {
				key := summaryTargetKey{c.rec.Backend, summaryTierCeiling(c.rec.Tier)}
				switch kind {
				case "same_tuple":
					c.summaryCache.targets[key] = c.summarySelfTuple(&compactRequest{}, "Historical data only")
				case "unsupported_harness":
					c.summaryCache.selfSupported[c.rec.Backend] = false
				case "unavailable":
					delete(c.summaryCache.targets, key)
				}
			})
			if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
				t.Fatal(res)
			}
			req := awaitSummaryRequest(t, pool)
			var p *pendingRotation
			c.do(func() { p = c.summaryPending })
			close(pool.release)
			wstestutil.WaitSignal(t, "single attempt rotation", p.done)
			c.do(func() {})
			starts, _, _ := b.snapshot()
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if calls != 1 || len(starts) != 2 {
				t.Fatalf("calls=%d starts=%d", calls, len(starts))
			}
			switch kind {
			case "same_tuple", "unsupported_harness":
				assertSummaryLog(t, log, id, "fallback", "skipped:"+kind)
				assertSummaryLog(t, log, id, "outcome", "mechanical")
			case "unavailable":
				if req.Attribution.Role != "compaction-self-fallback" {
					t.Fatal(req.Attribution)
				}
				assertSummaryLog(t, log, id, "primary", "unavailable")
				assertSummaryLog(t, log, id, "outcome", "self_fallback")
			case "success":
				assertSummaryLog(t, log, id, "primary", "succeeded")
				assertSummaryLog(t, log, id, "outcome", "pooled")
				if strings.Contains(log.String(), "compaction summary fallback:") {
					t.Fatal(log.String())
				}
			}
		})
	}
}

func TestPooledSummaryEffectiveModeAndTuples(t *testing.T) {
	pool := newControlledSummaryPool()
	_, _, _, c := pooledTestRunner(t, pool)
	c.do(func() {
		original := c.summaryCache
		for _, kind := range []string{"no_pool", "empty_prompt", "empty_schema", "unsupported"} {
			w := c.r.compactionSummaryWiring()
			saved := w
			switch kind {
			case "no_pool":
				w.Pool = nil
			case "empty_prompt":
				w.Stage.SystemPrompt = " "
			case "empty_schema":
				w.Stage.Schema = nil
			case "unsupported":
				pool.unsupported = true
			}
			c.r.SetCompactionSummary(w)
			c.loadCompactionSummary(c.summaryCache.gen + 1)
			if !c.summaryCache.mode[c.rec.Backend] || c.pooledSummaryEnabled(nil) || !c.gatesAutoNativeFallback() {
				t.Errorf("%s did not retain self semantics: %+v", kind, c.summaryCache)
			}
			pool.unsupported = false
			c.r.SetCompactionSummary(saved)
		}
		c.summaryCache = original
		req := &compactRequest{target: &harnessTarget{backend: BackendWerk, model: " destination ", effort: " high ", provider: " provider "}}
		c.summaryCache.selfSupported[BackendWerk] = true
		delete(c.summaryCache.targets, summaryTargetKey{BackendWerk, summaryTierCeiling(c.rec.Tier)})
		c.summaryCache.mode[BackendWerk] = false
		if !c.pooledSummaryEnabled(req) {
			t.Error("source configured mode/destination self support ignored")
		}
		c.summaryCache.mode[c.rec.Backend] = false
		c.summaryCache.mode[BackendWerk] = true
		if c.pooledSummaryEnabled(req) {
			t.Error("destination configured mode used")
		}
		c.summaryCache.mode[c.rec.Backend] = true
		c.summaryCache.selfSupported[BackendWerk] = false
		if c.pooledSummaryEnabled(req) {
			t.Error("source support used for unsupported destination")
		}
		c.summaryCache.targets[summaryTargetKey{BackendWerk, summaryTierCeiling(c.rec.Tier)}] = AcquireSpec{Harness: BackendClaude}
		if !c.pooledSummaryEnabled(req) {
			t.Error("destination primary not usable")
		}
		self := c.summarySelfTuple(req, "prompt")
		if self.Harness != BackendWerk || self.Model != "destination" || self.Effort != "high" || self.Provider != "provider" || self.AccountSlotID != "" {
			t.Errorf("destination self=%+v", self)
		}
		savedRecord := c.record()
		c.update(func(rec *Record) { rec.Backend, rec.Model, rec.Effort = BackendWerk, "", "" })
		defer c.update(func(rec *Record) { *rec = savedRecord })
		self = c.summarySelfTuple(&compactRequest{targetSlotID: "default"}, "prompt")
		if self.AccountSlotID != "" || self.Model != "" || self.Effort != "" || c.summaryAccountSlot(&compactRequest{}, BackendWerk) != "" {
			t.Errorf("Werk self=%+v", self)
		}
		// Canonical tuple comparison excludes acquisition-only prompt/mode.
		a := AcquireSpec{Harness: " claude ", Model: " model ", Effort: " high ", Provider: " provider ", AccountSlotID: " default ", SystemPrompt: "a", Mode: PureOneShot}
		b := AcquireSpec{Harness: "claude", Model: "model", Effort: "high", Provider: "provider", AccountSlotID: "default", SystemPrompt: "b"}
		if summaryTupleKey(a) != summaryTupleKey(b) {
			t.Error("tuple canonicalization differs")
		}
	})
}

func TestPooledSummaryInterruptRestoresIdle(t *testing.T) {
	pool := newControlledSummaryPool()
	r, b, id, c := pooledTestRunner(t, pool)
	log := pooledSummaryLogs(t, c)
	old := b.latest()
	if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
		t.Fatal(result)
	}
	awaitSummaryRequest(t, pool)
	var p *pendingRotation
	callback := false
	c.do(func() {
		p = c.summaryPending
		afterRotation(p, func(err error) error { callback = errors.Is(err, context.Canceled); return err })
		p.abort = append(p.abort, func() { t.Error("Interrupt ran callback-less abort hooks") })
		c.compactResume, c.compactResumeInternal, c.compactOrigin = true, true, "manual"
	})
	// Hold a real inbox entry while the summary owns the compaction hold.
	if _, err := r.Send(id, "held during summary"); err != nil {
		t.Fatal(err)
	}
	if _, returned, err := r.Interrupt(id); err != nil {
		t.Fatal(err)
	} else if len(returned) != 1 || !strings.Contains(returned[0], "held during summary") {
		t.Fatalf("held input not returned: %q", returned)
	}
	wstestutil.WaitSignal(t, "interrupted rotation complete", p.done)
	wstestutil.WaitSignal(t, "pool canceled", pool.canceled)
	c.do(func() {
		if !callback || c.summaryPending != nil || c.compactCommand || c.compactResume || c.compactResumeInternal || c.compactOrigin != "" {
			t.Errorf("incomplete Interrupt cleanup: callback=%v pending=%v command=%v resume=%v internal=%v origin=%s", callback, c.summaryPending, c.compactCommand, c.compactResume, c.compactResumeInternal, c.compactOrigin)
		}
	})
	if _, err := r.Send(id, "new after interrupt"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "new inbox delivered on original holder", func() bool {
		sends, _ := old.sent()
		return strings.Contains(strings.Join(sends, " "), "new after interrupt")
	})
	old.events <- Event{TurnEnd: true}
	waitWSCompact(t, "lead idle after interrupted summary", func() bool { st, err := r.Get(id); return err == nil && st.Status == StatusIdle })
	starts, _, _ := b.snapshot()
	pool.mu.Lock()
	calls := len(pool.requests)
	pool.mu.Unlock()
	if len(starts) != 1 || calls != 1 || !errors.Is(awaitRotation(p), context.Canceled) {
		t.Fatalf("starts=%d calls=%d err=%v", len(starts), calls, p.err)
	}
	assertSummaryLog(t, log, id, "fallback", "skipped:canceled")
	assertSummaryLog(t, log, id, "outcome", "aborted")
	if strings.Contains(log.String(), "outcome: mechanical") {
		t.Fatal(log.String())
	}
}

func TestPooledSummaryForcedReleaseCancelTurnUnchanged(t *testing.T) {
	pool := newControlledSummaryPool()
	r, _, _, c := pooledTestRunner(t, pool)
	if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
		t.Fatal(res)
	}
	awaitSummaryRequest(t, pool)
	c.do(func() {
		p := c.summaryPending
		canceled, err := c.cancelTurn()
		if canceled || err != nil || c.summaryPending != p {
			t.Errorf("forced-release turn cancellation touched summary: canceled=%v err=%v", canceled, err)
		}
		c.cancelSummaryRotation()
	})
}

func TestPooledSummarySwitchUsesDestinationFallback(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	pool := newControlledSummaryPool()
	pool.results = []summaryPoolResult{{err: ErrSchemaViolation}, {raw: `{"current_work":"destination self checkpoint"}`}}
	installPooledSummary(t, env.runner, pool)
	cfg := wsconfig.NewResolver(env.runner.opts.Config, nil, nil, nil)
	if err := cfg.Set(wsconfig.ItemCompactionSummaryMode+"."+BackendCodex, wsconfig.CompactionSummarySelf, wsconfig.SetOptions{ExplicitScope: wsconfig.ScopeGlobal}); err != nil {
		t.Fatal(err)
	}
	NotifyCompactionConfigChanged()
	st := env.createLead(BackendClaude, LeadOptions{Model: "source-model"})
	env.sendAndSettle(st.ID, "before switch", env.claude, "source-session")
	c := env.runner.conv(st.ID)
	log := pooledSummaryLogs(t, c)
	// The source primary is unavailable; destination routing still makes the switch usable.
	c.do(func() {
		delete(c.summaryCache.targets, summaryTargetKey{BackendClaude, summaryTierCeiling(c.rec.Tier)})
	})
	done := make(chan error, 1)
	go func() {
		done <- env.runner.SwitchHarness(context.Background(), st.ID, HarnessSwitchSpec{Backend: BackendCodex, Model: "destination-model", Effort: "high"})
	}()
	primary := awaitSummaryRequest(t, pool)
	close(pool.release)
	fallback := awaitSummaryRequest(t, pool)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("switch did not finish")
	}
	if primary.Acquire.Harness != BackendCodex || fallback.Acquire.Harness != BackendCodex || fallback.Acquire.Model != "destination-model" || fallback.Acquire.Effort != "high" || fallback.Attribution.Role != "compaction-self-fallback" {
		t.Fatalf("primary=%+v fallback=%+v", primary, fallback)
	}
	if c.record().Backend != BackendCodex {
		t.Fatal(c.record().Backend)
	}
	_, audits := env.codex.latest().audits()
	if len(audits) != 1 || !strings.Contains(audits[0].Out, "destination self checkpoint") {
		t.Fatalf("audits=%+v", audits)
	}
	assertSummaryLog(t, log, st.ID, "outcome", "self_fallback")
}

func TestPooledSummaryIncrementalMergeNoFallbackOnEmptyOrClearAll(t *testing.T) {
	cases := []struct {
		name      string
		prior     *wscompact.LeadSummary
		reply     string
		wantIn    []string
		wantNotIn []string
	}{
		{
			name: "partial_update_preserves_sticky_and_drops_stale_reread",
			prior: &wscompact.LeadSummary{
				Prose: []string{
					"Keep responses concise",
					"Run go test -race",
					"Commit d2da12c29: T0 metadata",
					"Old work item",
					"Old next step",
					"Transient sprint rapport",
					"Anchor path internal/wsagent/pooled_compaction.go",
				},
				Paths: []string{"stale-reread.md"},
			},
			reply: `{"current_work":"Updated Phase 2 work","mood_rapport":"","next_step":null}`,
			wantIn: []string{
				"Keep responses concise",
				"Run go test -race",
				"Commit d2da12c29: T0 metadata",
				"Updated Phase 2 work",
				"Old next step",
				"Anchor path internal/wsagent/pooled_compaction.go",
			},
			wantNotIn: []string{"Transient sprint rapport", "stale-reread.md"},
		},
		{
			name: "empty_json_object_preserves_prior_without_fallback",
			prior: &wscompact.LeadSummary{
				Prose: []string{"Sticky preference", "", "Decision 77aa11", "Active task", "", "", ""},
			},
			reply:  `{}`,
			wantIn: []string{"Sticky preference", "Decision 77aa11", "Active task"},
		},
		{
			name: "clear_last_field_succeeds_without_fallback",
			prior: &wscompact.LeadSummary{
				Prose: []string{"", "", "", "", "", "Transient rapport only", ""},
			},
			reply:     `{"mood_rapport":""}`,
			wantNotIn: []string{"Transient rapport only", "<lead-summary>"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pool := newControlledSummaryPool()
			pool.results = []summaryPoolResult{
				{raw: tc.reply},
				{raw: `{"current_work":"UNEXPECTED SELF FALLBACK"}`},
			}
			_, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			var pending *pendingRotation
			c.do(func() {
				c.update(func(rec *Record) {
					rec.Model, rec.Effort, rec.Provider, rec.Tier = "self-premium", "high", "provider", "small"
				})
				in := externalRotationInput{
					rec:          c.record(),
					summary:      emptyWorkerSummary(),
					priorSummary: tc.prior,
					hasDelta:     true,
				}
				err := c.startPooledRotation(&compactRequest{rotate: true}, "manual", in)
				if rotationPending(err) == nil {
					t.Errorf("startPooledRotation did not start: %v", err)
					return
				}
				pending = c.summaryPending
			})
			req := awaitSummaryRequest(t, pool)
			if !strings.Contains(req.Prompt, `"prior_summary"`) || !strings.Contains(req.Prompt, `"reread_paths":[]`) {
				t.Fatalf("pooled prompt missing prior_summary or empty reread_paths:\n%s", req.Prompt)
			}
			if strings.Contains(req.Prompt, "stale-reread.md") {
				t.Fatalf("pooled prompt leaked stale prior reread path:\n%s", req.Prompt)
			}
			close(pool.release)
			wstestutil.WaitSignal(t, "rotation complete", pending.done)
			if err := awaitRotation(pending); err != nil {
				t.Fatal(err)
			}
			c.do(func() {})
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if calls != 1 {
				t.Fatalf("expected 1 pool call (no self-fallback), got %d", calls)
			}
			assertSummaryLog(t, log, id, "outcome", "pooled")
			if strings.Contains(log.String(), "fallback") {
				t.Fatalf("unexpected fallback log:\n%s", log.String())
			}
			_, audits := b.latest().audits()
			if len(audits) != 1 {
				t.Fatalf("audits=%+v", audits)
			}
			for _, want := range tc.wantIn {
				if !strings.Contains(audits[0].Out, want) {
					t.Fatalf("checkpoint missing %q:\n%s", want, audits[0].Out)
				}
			}
			for _, unwanted := range tc.wantNotIn {
				if strings.Contains(audits[0].Out, unwanted) {
					t.Fatalf("checkpoint unexpectedly contained %q:\n%s", unwanted, audits[0].Out)
				}
			}
		})
	}
}

func TestPooledSummaryFailureDetailSanitized(t *testing.T) {
	t.Parallel()
	for _, class := range []string{"start_failed", "turn_failed"} {
		for _, tc := range []struct {
			err    error
			reason string
		}{
			{errors.New(strings.Repeat("secret\n", 1000)), "unclassified_error"},
			{fmt.Errorf("token: %w", errors.New("claude_slot_auth_corrupt")), "claude_slot_auth_corrupt"},
			{context.DeadlineExceeded, "deadline_exceeded"},
			{context.Canceled, "canceled"},
		} {
			got := pooledSummaryFailureDetail(class, tc.err)
			if got != class+" reason="+tc.reason || len(got) > 100 || strings.ContainsAny(got, "\r\n") {
				t.Fatalf("unsafe diagnostic: %q", got)
			}
		}
	}
}

func TestPooledWorkerExplicitSummaryKeepsPostCutHistory(t *testing.T) {
	pool := newControlledSummaryPool()
	pool.results = []summaryPoolResult{{raw: `{"current_work":"model rewrite","residual_details":"tool result: regression confirmed","next_step":"model next"}`}}
	_, b, _, c := pooledTestRunner(t, pool)
	explicit, _, err := wscompact.ParseLeadSummaryDraft(json.RawMessage(`{"current_work":"explicit partial work","next_step":"","reread":["chosen.md"]}`))
	if err != nil {
		t.Fatal(err)
	}
	var pending *pendingRotation
	c.do(func() {
		in := externalRotationInput{rec: c.record(), hasDelta: true, summary: explicit.Summary(), rereadBudget: wscompact.RereadBytes}
		in.rec.Lead = false
		// Failed results retain body evidence; passing results intentionally carry metadata only.
		in.summaryTranscript = wscompact.BuildTranscript(wscompact.TranscriptInput{
			Dialog: []wscompact.DialogItem{{Kind: wscompact.DialogUser, Text: strings.Repeat("post-cut progress ", 200)}},
			Tools:  wscompact.ToolEvidenceSet{Status: wscompact.EvidenceAvailable, Records: []wscompact.ToolEvidence{{Kind: wscompact.ToolEvidenceResult, Tool: "check", Failed: true, Body: "regression confirmed"}}},
		})
		pending = rotationPending(c.startPooledRotation(&compactRequest{rotate: true, lead: explicit}, "manual", in))
	})
	if pending == nil {
		t.Fatal("explicit worker summary bypassed pool")
	}
	req := awaitSummaryRequest(t, pool)
	for _, want := range []string{"explicit partial work", "post-cut progress", "regression confirmed"} {
		if !strings.Contains(req.Prompt, want) {
			t.Fatalf("prompt missing %q: %s", want, req.Prompt)
		}
	}
	close(pool.release)
	wstestutil.WaitSignal(t, "explicit worker rotation", pending.done)
	if err := awaitRotation(pending); err != nil {
		t.Fatal(err)
	}
	c.do(func() {})
	_, audits := b.latest().audits()
	if len(audits) != 1 {
		t.Fatal(audits)
	}
	for _, want := range []string{"explicit partial work", "tool result: regression confirmed"} {
		if !strings.Contains(audits[0].Out, want) {
			t.Fatalf("checkpoint missing %q: %s", want, audits[0].Out)
		}
	}
	if strings.Contains(audits[0].Out, "model rewrite") || strings.Contains(audits[0].Out, "model next") {
		t.Fatal(audits[0].Out)
	}
}

func TestMergePooledWorkerExplicitFields(t *testing.T) {
	explicit, _, err := wscompact.ParseLeadSummaryDraft(json.RawMessage(`{"current_work":"explicit","next_step":"","reread":["chosen.md"]}`))
	if err != nil {
		t.Fatal(err)
	}
	generated := &wscompact.LeadSummary{Prose: []string{"preference", "practice", "decision", "rewrite", "next", "mood", "post-cut evidence"}, Paths: []string{"invented.md"}}
	got := mergePooledWorkerSummary(generated, explicit, explicit.Summary())
	if got.Prose[3] != "explicit" || got.Prose[4] != "" || got.Prose[6] != "post-cut evidence" || !reflect.DeepEqual(got.Paths, []string{"chosen.md"}) {
		t.Fatalf("merged=%+v", got)
	}
}

func TestSummarySalvageConsumer(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"current_work":"` + strings.Repeat("x", 5000) + `"}`,
		`{"summary":{"current_work":{"task":"keep"},"future":"anchor"}}`,
		`["keep raw"]`,
		"null",
		strings.Repeat("x", (32<<10)+1), // above the former 32 KiB reply cut
		"keep raw </compaction-checkpoint>",
	} {
		summary, ok, class := classifyPooledSummary(context.Background(), raw, nil, nil, nil)
		if !ok {
			t.Fatalf("rejected %s", class)
		}
		if strings.HasPrefix(raw, `{"current_work":`) && summary.Prose[3] != strings.Repeat("x", 5000) {
			t.Fatal("valid field truncated")
		}
		if raw == strings.Repeat("x", (32<<10)+1) && summary.Prose[6] != raw {
			t.Fatalf("raw residual truncated: %d bytes, want %d", len(summary.Prose[6]), len(raw))
		}
		if strings.Contains(strings.Join(summary.Prose, " "), "</compaction-checkpoint>") {
			t.Fatal("closure unescaped")
		}
	}
	spec := AcquireSpec{Harness: BackendClaude}
	for _, repair := range []string{"keep raw", "", "{}"} {
		calls := 0
		result := runSummaryLadder(context.Background(), summaryLadder{Primary: &spec, Self: &spec, RetrySelfOnFailure: true,
			Render: func(int) string { return "original" },
			Attempt: func(_ context.Context, s AcquireSpec, prompt, _ string) (string, error) {
				calls++
				if !s.summaryConsumer {
					t.Fatal("raw boundary missing")
				}
				if calls == 1 {
					return "", nil
				}
				if !strings.Contains(prompt, "field=summary rule=nonempty_usable") {
					t.Fatal("diagnostic missing")
				}
				return repair, nil
			},
		})
		if calls != 2 || result.Accepted != (repair == "keep raw") {
			t.Fatalf("calls=%d result=%+v", calls, result)
		}
	}
}

func TestSummaryRereadLimitAndResidual(t *testing.T) {
	t.Parallel()
	paths := []string{}
	for i := 0; i < 15; i++ {
		paths = append(paths, fmt.Sprintf("file%d.md", i))
	}
	raw, _ := json.Marshal(map[string]any{"current_work": "ready", "reread": append([]any{42}, func() []any {
		v := []any{}
		for _, p := range paths {
			v = append(v, p)
		}
		return v
	}()...), "future": "retained anchor"})
	summary, ok := parsePooledSummary(string(raw), paths, nil)
	if !ok || len(summary.Paths) != 12 || !strings.Contains(summary.Prose[6], "retained anchor") {
		t.Fatalf("summary=%+v ok=%v", summary, ok)
	}
}

func TestSummarySalvageExplicitClearWithoutPrior(t *testing.T) {
	summary, accepted, class := classifyPooledSummary(context.Background(), `{"current_work":""}`, nil, nil, nil)
	if !accepted || class != "succeeded" || summary == nil || summary.Prose[3] != "" {
		t.Fatalf("explicit clear must succeed without repair: summary=%+v accepted=%v class=%s", summary, accepted, class)
	}
}
