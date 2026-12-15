package wsagent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsaudit"
	"github.com/kang-sw/devenv/internal/wscompact"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestSummaryStageSize(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ size, want string }{
		{"", "small"},
		{"  ", "small"},
		{"invalid", "small"},
		{"small", "small"},
		{"medium", "medium"},
		{"large", "large"},
		{"xlarge", "xlarge"},
	} {
		if got := summaryStageSize(SupervisorStage{Size: tc.size}); got != tc.want {
			t.Errorf("summaryStageSize(%q) = %q, want %q", tc.size, got, tc.want)
		}
	}
}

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
	c := &conv{r: r, rec: Record{Backend: BackendWerk, Model: "self"}, summaryCache: compactionSummaryCache{wired: true, mode: map[string]bool{BackendWerk: true}, large: map[string]AcquireSpec{BackendWerk: {Harness: BackendWerk}}}}
	in := externalRotationInput{summary: emptyWorkerSummary(), span: wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
		{ID: "a", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindAssistantText, Out: strings.Repeat("old ", 100)},
		{ID: "b", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindAssistantText, Out: "newest"},
	}})}
	c.captureSummaryState(&in)
	before := wsstate.FileIOCounters()
	for range 100 {
		for _, share := range []int{1, 2, 4} {
			prompt, _ := c.summaryPrompt(in, share)
			if !strings.Contains(prompt, "loaded") || !strings.Contains(prompt, "newest") {
				t.Fatal(prompt)
			}
		}
		parsePooledSummary(`{"current_work":"ready"}`, nil, nil)
		if !c.pooledSummaryEnabled(nil) || c.summaryAccountSlot(&compactRequest{}, BackendWerk) != "" {
			t.Fatal("cached effective mode/slot")
		}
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
		// Passes 1-3 never exceed medium, even for large/xlarge sessions.
		{"large-caps-medium", "", "large", "summary-medium"},
		{"xlarge-caps-medium", "", "xlarge", "summary-medium"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env := newSwitchTestEnv(t, nil)
			pool := newControlledSummaryPool()
			installPooledSummary(t, env.runner, pool)
			for _, h := range []string{BackendClaude, BackendCodex} {
				for _, size := range []string{"small", "medium", "large", "xlarge"} {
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
			var spec, large AcquireSpec
			var found, largeFound bool
			c.do(func() {
				spec, found = c.summaryCache.targets[summaryTargetKey{BackendClaude, summaryTierCeiling(tc.tier)}]
				large, largeFound = c.summaryCache.large[BackendClaude]
			})
			if !found || spec.Model != tc.model {
				t.Fatalf("cached spec=%+v found=%v", spec, found)
			}
			// compaction-summary:large resolves uncapped by the session ceiling,
			// never to the session's own (xlarge) tuple.
			if tc.route == "" && (!largeFound || large.Model != "summary-large") {
				t.Fatalf("cached large=%+v found=%v", large, largeFound)
			}
			if tc.route != "" && spec.Harness != BackendCodex {
				t.Fatal(spec)
			}
		})
	}
}

// normalizeFileIOSiteKey strips line numbers from file_io_site:<pkg>/<file>:<line>:<op>
// keys so unrelated line edits in production files do not break site attribution.
func normalizeFileIOSiteKey(key string) string {
	rest, ok := strings.CutPrefix(key, "file_io_site:")
	if !ok {
		return key
	}
	first := strings.IndexByte(rest, ':')
	last := strings.LastIndexByte(rest, ':')
	if first <= 0 || last <= first {
		return key
	}
	return "file_io_site:" + rest[:first] + rest[last:]
}

// Existing ring/state loading and holder lifecycle are outside this delta.
// Hold the loop until the fake pool responds, so no replacement can add I/O.
// Retire-first adds exactly one record write (cleared holder plus retired
// handoff, batched) and the holder registry update; summary setup and the
// pool handoff add nothing beyond that.
func TestPooledSummaryActionIODelta(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprintf("timeout=%v", timeout), func(t *testing.T) {
			pool := newControlledSummaryPool()
			if timeout {
				pool.err = context.DeadlineExceeded
			}
			_, _, _, c := pooledTestRunnerWith(t, pool, func(*Options) {
				// LIFO cleanup order: runner.Close -> CloseWatchers -> fixture TempDir removal.
				t.Cleanup(wsconfig.CloseWatchers)
			}, nil)
			wsconfig.CloseWatchers()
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
			delta := map[string]int64{}
			for k, v := range after {
				if d := v - before[k]; d != 0 {
					delta[normalizeFileIOSiteKey(k)] += d
				}
			}
			want := map[string]int64{
				"file_io_total": 6, "file_io_create_temp": 2, "file_io_atomic_replace": 2, "file_io_stat": 1, "file_io_read_file": 1,
				"file_io_site:wsagent/record.go:create_temp":       1,
				"file_io_site:wsdashboard/registry.go:stat":        1,
				"file_io_site:wsdashboard/registry.go:read_file":   1,
				"file_io_site:wsdashboard/registry.go:create_temp": 1,
			}
			if runtime.GOOS == "windows" {
				want["file_io_site:wsagent/replace_file_windows.go:atomic_replace"] = 1
				want["file_io_site:wsstate/replace_file_windows.go:atomic_replace"] = 1
			} else {
				want["file_io_site:wsstate/replace_file_unix.go:atomic_replace"] = 2
			}
			if !reflect.DeepEqual(delta, want) {
				t.Fatalf("summary setup/pool handoff I/O beyond the retire-first handoff: delta=%v want=%v", delta, want)
			}
			t.Log("summary action setup and pool handoff: only the batched retire-first record write and holder registry update; existing rotation and pool lifecycle excluded")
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

// Run the captured tuples through the real pool after a registry change.
// An empty ID would follow the new active slot, and an explicit default would
// require a credential file even though the CLI has environment credentials.
func checkPinnedClaudeSummaryDefaults(t *testing.T, r *Runner, attempts []EphemeralRequest) {
	t.Helper()
	if len(attempts) != 2 || attempts[0].Attribution.Role != summaryRolePrimary || attempts[1].Attribution.Role != summaryRoleLarge {
		t.Fatal("expected a primary attempt followed by the large summary")
	}
	if err := r.opts.AccountSlots.SetActive(BackendClaude, "slot-next"); err != nil {
		t.Fatal(err)
	}
	pool, backend := claudeSlotPool(t, r)
	for _, req := range attempts {
		spec := req.Acquire
		if spec.Harness != BackendClaude || spec.AccountSlotID != wscred.DefaultAccountSlotID || !spec.implicitDefault {
			t.Fatalf("%s lost inherited default: %+v", req.Attribution.Role, spec)
		}
		if _, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "summary"}); err != nil {
			t.Fatalf("%s launch: %v", req.Attribution.Role, err)
		}
	}
	for _, start := range backend.specs {
		if start.AccountSlotID != wscred.DefaultAccountSlotID || start.AccountConfigDir != "" {
			t.Fatalf("summary launched on %q in %q", start.AccountSlotID, start.AccountConfigDir)
		}
	}
}

func TestPooledSummaryClaudeSlotLadder(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "environment-only")
	reg, _ := compactionSlotRegistry(t, BackendClaude)
	pool := newControlledSummaryPool()
	pool.results = []summaryPoolResult{{err: ErrEphemeralStartFailed}}
	r, _, _, c := pooledTestRunnerWith(t, pool, func(o *Options) {
		o.ExplicitHome, o.AccountSlots = t.TempDir(), reg
		useStrictClaudeBackend(o)
	}, nil)
	if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
		t.Fatal(result)
	}
	first := awaitSummaryRequest(t, pool)
	var pending *pendingRotation
	c.do(func() { pending = c.summaryPending })
	close(pool.release)
	second := awaitSummaryRequest(t, pool)
	wstestutil.WaitSignal(t, "summary rotation", pending.done)
	if err := awaitRotation(pending); err != nil {
		t.Fatal(err)
	}
	checkPinnedClaudeSummaryDefaults(t, r, []EphemeralRequest{first, second})
}

func TestPooledSummaryClaudeSlotChoices(t *testing.T) {
	t.Cleanup(wscred.SetClaudeKeychainForTest(nil))
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "environment-only")
	reg, named := compactionSlotRegistry(t, BackendClaude)
	r := &Runner{opts: Options{ExplicitHome: t.TempDir(), AccountSlots: reg, Backends: BuiltinBackendRegistrations()}}
	pool, backend := claudeSlotPool(t, r)
	writeExpiredClaudeAuth(t, named)
	for _, tc := range []struct{ name, current, pending, explicit, want string }{
		{"inherited named", "slot-next", "", "", "slot-next"},
		{"pending default", "slot-next", "default", "", "default"},
		{"explicit default overrides pending", "", "slot-next", "default", "default"},
		{"pending named", "", "slot-next", "", "slot-next"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &conv{r: r, rec: Record{Backend: BackendClaude, AccountSlotID: tc.current, PendingAccountSlotID: tc.pending}}
			spec := AcquireSpec{Harness: BackendClaude}
			c.bindSummaryAccountSlot(&compactRequest{targetSlotID: tc.explicit}, &spec)
			if spec.AccountSlotID != tc.want || spec.implicitDefault {
				t.Fatalf("summary slot = %+v", spec)
			}
			_, err := pool.Execute(context.Background(), EphemeralRequest{Acquire: spec, Prompt: "summary"})
			if !errors.Is(err, ErrEphemeralStartFailed) || !strings.Contains(err.Error(), claudeSlotUnauthenticated) || backend.startCount() != 0 {
				t.Fatalf("summary bypassed preflight: starts=%d err=%v", backend.startCount(), err)
			}
		})
	}
}

// A failed first attempt advances per the ladder rules; the session's own
// (self) tuple is never used.
func TestPooledSummaryAttemptChain(t *testing.T) {
	failures := []struct {
		name   string
		result summaryPoolResult
		// second attempt: role, share prompt relation, repair diagnostic
		role   string
		repair bool
		pass   string
	}{
		{"phase1_timeout", summaryPoolResult{err: ErrResponseStartTimeout}, summaryRolePrimary, false, "pass2"},
		{"phase2_timeout", summaryPoolResult{err: ErrInferenceTimeout}, summaryRolePrimary, false, "pass2"},
		{"context overflow", summaryPoolResult{err: overflowFixtureError()}, summaryRolePrimary, false, "pass2"},
		{"turn_failed", summaryPoolResult{err: errors.New("turn failed")}, summaryRolePrimary, false, "pass2"},
		{"start_failed", summaryPoolResult{err: ephemeralStartError{fmt.Errorf("secret-token\ntranscript: %w", errors.New("claude_slot_unauthenticated"))}}, summaryRoleLarge, false, "pass4"},
		{"invalid_json", summaryPoolResult{err: ErrInvalidJSONResponse}, summaryRolePrimary, true, "pass1"},
		{"schema_violation", summaryPoolResult{err: ErrSchemaViolation}, summaryRolePrimary, true, "pass1"},
	}
	for _, failure := range failures {
		t.Run(failure.name, func(t *testing.T) {
			pool := newControlledSummaryPool()
			pool.results = []summaryPoolResult{failure.result, {raw: `{"current_work":"second attempt unique checkpoint"}`}}
			r, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			c.do(func() {
				c.update(func(rec *Record) {
					rec.Model, rec.Effort, rec.Provider, rec.Tier = " self-premium ", " high ", " provider ", "small"
				})
			})
			if result := r.Compact(c.record().WSKey, "", nil); result.Status != "queued" {
				t.Fatal(result)
			}
			first := awaitSummaryRequest(t, pool)
			var pending *pendingRotation
			c.do(func() { pending = c.summaryPending })
			close(pool.release)
			second := awaitSummaryRequest(t, pool)
			wstestutil.WaitSignal(t, "rotation complete", pending.done)
			if err := awaitRotation(pending); err != nil {
				t.Fatal(err)
			}
			c.do(func() {})
			if first.Attribution.Role != summaryRolePrimary || second.Attribution.Role != failure.role {
				t.Fatalf("roles: %s/%s", first.Attribution.Role, second.Attribution.Role)
			}
			for _, req := range []EphemeralRequest{first, second} {
				if strings.TrimSpace(req.Acquire.Model) == "self-premium" || req.Acquire.Mode != PureOneShot || req.Acquire.SystemPrompt != first.Acquire.SystemPrompt || string(req.ResponseSchema) != string(first.ResponseSchema) {
					t.Fatalf("request tuple=%+v", req.Acquire)
				}
			}
			if failure.repair != strings.Contains(second.Prompt, "field=summary rule=nonempty_usable") {
				t.Fatalf("repair diagnostic mismatch: %s", second.Prompt)
			}
			starts, _, _ := b.snapshot()
			if len(starts) != 2 {
				t.Fatalf("rotations=%d", len(starts)-1)
			}
			_, audits := b.latest().audits()
			if len(audits) != 1 || !strings.Contains(audits[0].Out, "second attempt unique checkpoint") {
				t.Fatalf("audits=%+v", audits)
			}
			pool.mu.Lock()
			count := len(pool.requests)
			pool.mu.Unlock()
			if count != 2 {
				t.Fatalf("calls=%d", count)
			}
			if failure.name == "start_failed" {
				assertSummaryLog(t, log, id, "pass1", "start_failed reason=claude_slot_unauthenticated")
				assertSummaryLog(t, log, id, "pass2", "skipped:unavailable")
				if strings.Contains(log.String(), "secret-token") || strings.Contains(log.String(), "transcript:") {
					t.Fatal("failure log leaked raw error")
				}
			}
			assertSummaryLog(t, log, id, failure.pass, "succeeded")
			outcome := "pooled"
			if failure.role == summaryRoleLarge {
				outcome = "pooled_large"
			}
			assertSummaryLog(t, log, id, "outcome", outcome)
		})
	}
}

func TestPooledSummaryTierAvailability(t *testing.T) {
	for _, kind := range []string{"primary_unavailable", "large_unavailable", "none_available", "success"} {
		t.Run(kind, func(t *testing.T) {
			pool := newControlledSummaryPool()
			if kind == "large_unavailable" {
				pool.err = errors.New("primary failed")
			}
			r, b, id, c := pooledTestRunner(t, pool)
			log := pooledSummaryLogs(t, c)
			c.do(func() {
				key := summaryTargetKey{c.rec.Backend, summaryTierCeiling(c.rec.Tier)}
				switch kind {
				case "primary_unavailable":
					delete(c.summaryCache.targets, key)
				case "large_unavailable":
					delete(c.summaryCache.large, c.rec.Backend)
				case "none_available":
					delete(c.summaryCache.targets, key)
					delete(c.summaryCache.large, c.rec.Backend)
				}
			})
			if res := r.Compact(c.record().WSKey, "", nil); res.Status != "queued" {
				t.Fatal(res)
			}
			if kind == "none_available" {
				// No summary tuple: the synchronous deterministic rotation runs.
				wstestutil.Wait(t, "deterministic rotation", func() (bool, string) {
					starts, _, _ := b.snapshot()
					return len(starts) == 2, fmt.Sprint(len(starts))
				})
				pool.mu.Lock()
				calls := len(pool.requests)
				pool.mu.Unlock()
				if calls != 0 {
					t.Fatalf("calls=%d", calls)
				}
				return
			}
			req := awaitSummaryRequest(t, pool)
			var p *pendingRotation
			c.do(func() { p = c.summaryPending })
			close(pool.release)
			wstestutil.WaitSignal(t, "ladder rotation", p.done)
			c.do(func() {})
			starts, _, _ := b.snapshot()
			pool.mu.Lock()
			calls := len(pool.requests)
			pool.mu.Unlock()
			if len(starts) != 2 {
				t.Fatalf("starts=%d", len(starts))
			}
			switch kind {
			case "primary_unavailable":
				if calls != 1 || req.Attribution.Role != summaryRoleLarge {
					t.Fatalf("calls=%d role=%s", calls, req.Attribution.Role)
				}
				assertSummaryLog(t, log, id, "pass1", "skipped:unavailable")
				assertSummaryLog(t, log, id, "outcome", "pooled_large")
			case "large_unavailable":
				if calls != 3 {
					t.Fatalf("calls=%d", calls)
				}
				assertSummaryLog(t, log, id, "pass4", "skipped:unavailable")
				assertSummaryLog(t, log, id, "outcome", "mechanical")
			case "success":
				if calls != 1 || req.Attribution.Role != summaryRolePrimary {
					t.Fatalf("calls=%d role=%s", calls, req.Attribution.Role)
				}
				assertSummaryLog(t, log, id, "pass1", "succeeded")
				assertSummaryLog(t, log, id, "outcome", "pooled")
				if strings.Contains(log.String(), "summary pass2") {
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
			if !c.summaryCache.mode[c.rec.Backend] || c.pooledSummaryEnabled(nil) {
				t.Errorf("%s did not retain self semantics: %+v", kind, c.summaryCache)
			}
			pool.unsupported = false
			c.r.SetCompactionSummary(saved)
		}
		c.summaryCache = original
		req := &compactRequest{target: &harnessTarget{backend: BackendWerk, model: " destination ", effort: " high ", provider: " provider "}}
		// Gating follows the source's configured mode and the destination's tuples.
		delete(c.summaryCache.targets, summaryTargetKey{BackendWerk, summaryTierCeiling(c.rec.Tier)})
		delete(c.summaryCache.large, BackendWerk)
		c.summaryCache.mode[BackendWerk] = false
		if c.pooledSummaryEnabled(req) {
			t.Error("destination without summary tuples enabled")
		}
		c.summaryCache.large[BackendWerk] = AcquireSpec{Harness: BackendWerk}
		if !c.pooledSummaryEnabled(req) {
			t.Error("source configured mode/destination large tuple ignored")
		}
		c.summaryCache.mode[c.rec.Backend] = false
		c.summaryCache.mode[BackendWerk] = true
		if c.pooledSummaryEnabled(req) {
			t.Error("destination configured mode used")
		}
		c.summaryCache.mode[c.rec.Backend] = true
		delete(c.summaryCache.large, BackendWerk)
		c.summaryCache.targets[summaryTargetKey{BackendWerk, summaryTierCeiling(c.rec.Tier)}] = AcquireSpec{Harness: BackendClaude}
		if !c.pooledSummaryEnabled(req) {
			t.Error("destination primary not usable")
		}
		if c.summaryAccountSlot(&compactRequest{}, BackendWerk) != "" {
			t.Error("Werk summary tuple carried an account slot")
		}
	})
}

// Retire-first successor of the interrupt-restores-idle case: the holder is
// already retired, so an interrupt cuts the summarizer short and respawns on
// the deterministic fallback without continuation, never back onto the old
// holder.
func TestPooledSummaryInterruptRespawnsWithoutContinuation(t *testing.T) {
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
		afterRotation(p, func(err error) error { callback = err == nil; return err })
		p.abort = append(p.abort, func() { t.Error("Interrupt ran callback-less abort hooks") })
		c.compactResume, c.compactResumeInternal, c.compactOrigin = true, true, "manual"
	})
	// Hold a real inbox entry while the summary owns the compaction hold.
	if _, err := r.Send(id, "held during summary"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Interrupt(id); err != nil {
		t.Fatal(err)
	}
	wstestutil.WaitSignal(t, "interrupted rotation complete", p.done)
	wstestutil.WaitSignal(t, "pool canceled", pool.canceled)
	if err := awaitRotation(p); err != nil {
		t.Fatalf("interrupt aborted the retired rotation: %v", err)
	}
	waitWSCompact(t, "deterministic respawn", func() bool { starts, _, _ := b.snapshot(); return len(starts) == 2 })
	c.do(func() {
		if !callback || c.summaryPending != nil || c.compactResume || c.compactResumeInternal {
			t.Errorf("incomplete Interrupt cleanup: callback=%v pending=%v resume=%v internal=%v", callback, c.summaryPending, c.compactResume, c.compactResumeInternal)
		}
	})
	replacement := b.latest()
	if _, err := r.Send(id, "new after interrupt"); err != nil {
		t.Fatal(err)
	}
	waitWSCompact(t, "new inbox delivered on the replacement", func() bool {
		return strings.Contains(joinedSends(replacement), "new after interrupt")
	})
	if got := joinedSends(old); strings.Contains(got, "new after interrupt") || strings.Contains(got, "held during summary") {
		t.Fatalf("retired holder received input: %q", got)
	}
	if strings.Contains(joinedSends(replacement), "Continue the work that was pending.") {
		t.Fatal("interrupted rotation continued the work")
	}
	assertSummaryLog(t, log, id, "pass1", "canceled")
	assertSummaryLog(t, log, id, "outcome", "deterministic_after_retire")
	if got := log.String(); strings.Contains(got, "outcome: aborted") || strings.Contains(got, "pass3: ") {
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

func TestPooledSummarySwitchUsesDestinationTuples(t *testing.T) {
	env := newSwitchTestEnv(t, nil)
	pool := newControlledSummaryPool()
	pool.results = []summaryPoolResult{{err: ErrSchemaViolation}, {raw: `{"current_work":"destination repaired checkpoint"}`}}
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
	repair := awaitSummaryRequest(t, pool)
	timer := time.NewTimer(time.Until(wstestutil.WaitDeadline(t)))
	defer timer.Stop()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-timer.C:
		t.Fatal("switch did not finish")
	}
	// The rejected pass earns one repair on the destination's summary tuple,
	// never the destination session's own model.
	if primary.Acquire.Harness != BackendCodex || repair.Acquire != primary.Acquire || repair.Acquire.Model == "destination-model" || repair.Attribution.Role != summaryRolePrimary || !strings.Contains(repair.Prompt, "field=summary rule=nonempty_usable") {
		t.Fatalf("primary=%+v repair=%+v", primary, repair)
	}
	if c.record().Backend != BackendCodex {
		t.Fatal(c.record().Backend)
	}
	_, audits := env.codex.latest().audits()
	if len(audits) != 1 || !strings.Contains(audits[0].Out, "destination repaired checkpoint") {
		t.Fatalf("audits=%+v", audits)
	}
	assertSummaryLog(t, log, st.ID, "outcome", "pooled")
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
			if !strings.Contains(req.Prompt, `"prior_summary"`) || strings.Contains(req.Prompt, `"reread_paths"`) {
				t.Fatalf("pooled prompt missing prior_summary or still carries reread_paths:\n%s", req.Prompt)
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
		in := externalRotationInput{rec: c.record(), hasDelta: true, summary: explicit.Summary()}
		in.rec.Lead = false
		// The pooled prompt reads the flattened post-cut span: every audit kind, whole.
		in.span = wscompact.FlattenSpan(wscompact.FlattenInput{AuditOK: true, Audit: []wsaudit.Envelope{
			{ID: "u", Seq: 1, At: time.Unix(1, 0), Kind: wsaudit.KindUser, In: strings.Repeat("post-cut progress ", 200)},
			{ID: "r", Seq: 2, At: time.Unix(2, 0), Kind: wsaudit.KindToolResult, CallID: "check", Out: "regression confirmed"},
		}})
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
		result := runSummaryLadder(context.Background(), summaryLadder{Primary: &spec,
			Render: func(int) (string, *wscompact.OmittedRange) { return "original", nil },
			Attempt: func(_ context.Context, s AcquireSpec, prompt, _ string) (string, error) {
				calls++
				if !s.summaryConsumer {
					t.Fatal("raw boundary missing")
				}
				switch calls {
				case 1:
					return "", nil
				case 2:
					if !strings.Contains(prompt, "field=summary rule=nonempty_usable") {
						t.Fatal("diagnostic missing")
					}
					return repair, nil
				}
				// Later passes overflow so only Pass 1's single repair is observed.
				return "", overflowFixtureError()
			},
		})
		wantCalls := 4 // Pass 1 + repair, then Passes 2-3 (no large tuple)
		if repair == "keep raw" {
			wantCalls = 2
		}
		if calls != wantCalls || result.Accepted != (repair == "keep raw") || result.Accepted && result.Pass != 1 {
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
