package wsdashboard

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestInsightsDailyPlanUsageRetainedOverviewAndZeroIO(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	day := wsmeta.FloorUTCDayStart(now.UnixMilli())
	workspace, other, agent := t.TempDir(), t.TempDir(), filepath.Join(t.TempDir(), "agent-root")
	meta := openUsageDailyMeta(t, wsmeta.Options{})
	harness := []wsmeta.HarnessTokenUsageDaily{
		{DayStart: day - 120*wsmeta.UsageDayMs, Harness: "claude", Model: "claude-sonnet-4-6", ProjectRoot: agent, InputTokens: 100, OutputTokens: 20, CacheReadTokens: 30, CacheWriteTokens: 4},
		{DayStart: day - 179*wsmeta.UsageDayMs, Harness: "claude", Model: "claude-sonnet-4-6", ProjectRoot: other, InputTokens: 50},
		{DayStart: day - 181*wsmeta.UsageDayMs, Harness: "claude", Model: "claude-sonnet-4-6", ProjectRoot: other, InputTokens: 1000},
		{DayStart: day - 110*wsmeta.UsageDayMs, Harness: "claude", Model: "claude-sonnet-4-6", InputTokens: 70},
		// The same Werk response is also present in the provider daily stream.
		{DayStart: day - 120*wsmeta.UsageDayMs, Harness: "werk", Model: "gpt-5.4", ProjectRoot: agent, InputTokens: 70, OutputTokens: 10, CacheReadTokens: 20, CacheWriteTokens: 5},
	}
	mapping := wsmeta.UsageProjectWorkspace{ProjectRoot: agent, Workspace: workspace}
	if err := meta.AddHarnessTokenUsageBuckets(ctx, nil, 0, harness, 0, []wsmeta.UsageProjectWorkspace{mapping}); err != nil {
		t.Fatal(err)
	}
	werk := wsmeta.WerkModelUsageDaily{DayStart: day - 120*wsmeta.UsageDayMs, Provider: "openai", Model: "gpt-5.4", ProjectRoot: agent,
		InputTokens: 90, OutputTokens: 10, CachedTokens: 20, CacheWriteTokens: 5, ReasoningTokens: 3, CostUSD: 99}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []wsmeta.WerkModelUsageDaily{werk}, 0, nil); err != nil {
		t.Fatal(err)
	}
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	// An unrelated hourly row proves that installing daily usage replaces it.
	b := wsmeta.HarnessTokenUsageBucket{BucketStart: wsmeta.FloorHarnessBucketStart(now.UnixMilli()), Harness: "claude", Model: "claude-sonnet-4-6", InputTokens: 999999}
	s.tokenBuckets = map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{b.Key(): b}
	d := insightsTestDaemon(t, nil)
	d.planUsage = s
	d.SetInsightsDailyUsageSource(s)
	d.refreshInsightsProjects(ctx, now)

	// Closing recovery storage makes any accidental request-time SQLite read
	// fail as well as checking the instrumented file-operation seams below.
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	s.readFile = func(string) ([]byte, error) { t.Error("request read usage file"); return nil, os.ErrNotExist }
	s.writeFile = func(string, string, []byte) error { t.Error("request wrote usage file"); return nil }
	var operations atomic.Int64
	hook := func(string) { operations.Add(1) }
	insightsFileHook.Store(&hook)
	defer insightsFileHook.Store(nil)
	before := wsstate.FileIOCounters()["file_io_total"]

	scoped := d.insightsOverview("all", "worker", workspace, now)
	global := d.insightsOverview("all", "all", "", now)
	if global.SinceMs != day-180*wsmeta.UsageDayMs || global.Usage.Scope != "machine-wide" || global.Usage.Tokens == nil || *global.Usage.Tokens != 379 {
		t.Fatalf("180-day daily usage: since=%d usage=%+v", global.SinceMs, global.Usage)
	}
	if scoped.Usage.Scope != "workspace" || scoped.Usage.Tokens == nil || *scoped.Usage.Tokens != 259 ||
		*scoped.Usage.Input != 170 || *scoped.Usage.Output != 30 || *scoped.Usage.CacheRead != 50 || *scoped.Usage.CacheWrite != 9 {
		t.Fatalf("mapped workspace usage=%+v", scoped.Usage)
	}
	catalog := wspricing.Builtin()
	claude := catalog.Estimate("claude-sonnet-4-6", wspricing.Tokens{Input: 100, Output: 20, CacheRead: 30, CacheWrite: 4})
	werkPrice := catalog.Estimate("gpt-5.4", wspricing.Tokens{Input: 70, Output: 10, CacheRead: 20, CacheWrite: 5})
	if scoped.Usage.EstimatedUSD == nil || math.Abs(*scoped.Usage.EstimatedUSD-claude.PricedUSD-werkPrice.PricedUSD) > 1e-12 {
		t.Fatalf("normalized estimate=%+v; provider cost must not replace API-equivalent estimate", scoped.Usage)
	}
	if len(global.Usage.ByWorkspace) != 3 || global.Usage.ByWorkspace[0].Key != "" || *global.Usage.ByWorkspace[0].Usage.Tokens != 70 || len(scoped.Usage.ByWorkspace) != 0 {
		t.Fatalf("unattributed usage leaked: global=%+v scoped=%+v", global.Usage.ByWorkspace, scoped.Usage.ByWorkspace)
	}
	otherUsage := d.insightsOverview("all", "all", other, now).Usage
	if otherUsage.Tokens == nil || *otherUsage.Tokens != 50 {
		t.Fatalf("other workspace includes expired/unattributed rows: %+v", otherUsage)
	}
	if d.insightsOverview("7d", "all", "", now).Usage.Available {
		t.Fatal("old daily rows leaked into recent range")
	}
	for _, query := range []string{"range=all", "range=all&workspace=" + workspace, "range=30d&role=worker"} {
		w := httptest.NewRecorder()
		d.handleInsightsOverview(w, httptest.NewRequest(http.MethodGet, "/api/insights/overview?"+query, nil))
		if w.Code != http.StatusOK {
			t.Fatalf("overview HTTP %d: %s", w.Code, w.Body.String())
		}
		var overview InsightsOverview
		if err := json.Unmarshal(w.Body.Bytes(), &overview); err != nil {
			t.Fatal(err)
		}
	}
	copy := s.InsightsDailyUsage()
	copy.ProjectWorkspaces[agent] = "changed"
	for i := range copy.Rows {
		copy.Rows[i].Bucket.InputTokens = -1
	}
	if got := d.insightsOverview("all", "all", workspace, now).Usage; got.Tokens == nil || *got.Tokens != 259 {
		t.Fatalf("source leaked owned RAM: %+v", got)
	}
	if operations.Load() != 0 || wsstate.FileIOCounters()["file_io_total"] != before {
		t.Fatalf("overview file/process operations=%d; wrapper operations=%d", operations.Load(), wsstate.FileIOCounters()["file_io_total"]-before)
	}
	t.Log("daily overview after SQLite close: file reads/stats/writes=0; process spawns=0")
}

func TestInsightsDailyPlanUsageRefreshesLateRowsAndMatchesTelemetry(t *testing.T) {
	now := time.Now().UTC()
	meta := openUsageDailyMeta(t, wsmeta.Options{})
	root := filepath.Join(t.TempDir(), "repo")
	insightsTestRepo(t, root, now.Add(-time.Hour))
	linked := insightsTestLinkedRoot(t, root, "late-worktree")
	agent := normalizeUsageProjectRoot(filepath.Join(t.TempDir(), "agent"))
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{workspace: func(string) string { return linked }})
	d := insightsTestDaemon(t, nil)
	d.planUsage = s
	d.SetInsightsDailyUsageSource(s)
	if d.insightsOverview("all", "all", "", now).Usage.Available {
		t.Fatal("empty startup daily source should have no usage")
	}
	s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), ProjectRoot: agent, Harness: "claude", Model: "claude-sonnet-4-6", Input: 3, Output: 2})
	// Mirror the production dual emission for the same completed Werk response.
	s.recordWerkUsage(WerkUsageDelta{At: now.UnixMilli(), ProjectRoot: agent, Provider: "openai", AccountKey: "account", Model: "gpt-5.4",
		InputTokens: 90, OutputTokens: 10, CachedTokens: 20, CacheWriteTokens: 5, ReasoningTokens: 3, CostUSD: 99})
	s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), ProjectRoot: agent, Harness: "werk", AccountKey: "account", Model: "gpt-5.4",
		Input: 70, Output: 10, CacheRead: 20, CacheWrite: 5})
	// A harness-only historical row must survive when its provider row is absent.
	s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), ProjectRoot: agent, Harness: "werk", AccountKey: "legacy", Model: "gpt-5.4", Input: 7})
	if got := d.insightsOverview("all", "all", "", now).Usage; got.Tokens == nil || *got.Tokens != 117 {
		t.Fatalf("late RAM deltas not visible before flush: %+v", got)
	}
	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := s.flushWerkUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	if s.InsightsDailyUsage().ProjectWorkspaces[agent] != normalizeUsageProjectRoot(linked) {
		t.Fatal("late flush mapping missing from copied source")
	}
	// The existing background refresh discovers the newly added mapping and
	// warms its worktree alias; overview itself never probes the repository.
	d.refreshInsightsProjects(context.Background(), now)
	overview := d.insightsOverview("7d", "all", root, now)
	if overview.Usage.Tokens == nil || *overview.Usage.Tokens != 117 {
		t.Fatalf("late mapped worktree missing from overview: %+v", overview.Usage)
	}
	if len(overview.Workspaces) != 1 || overview.Workspaces[0].Key != root {
		t.Fatalf("late workspace selector=%+v", overview.Workspaces)
	}
	matrix := s.tokenMatrixView(nil, now.UnixMilli())
	var tokens int64
	var price float64
	for _, h := range matrix.Harnesses {
		totals := h.Rolling["7d"].Totals
		tokens += totals.Input + totals.Output + totals.CacheRead + totals.CacheWrite
		price += totals.PricedUSD
	}
	if tokens != *overview.Usage.Tokens || overview.Usage.EstimatedUSD == nil || math.Abs(price-*overview.Usage.EstimatedUSD) > 1e-12 {
		t.Fatalf("daily/Telemetry mismatch: daily=%+v telemetry tokens=%d price=%v", overview.Usage, tokens, price)
	}
}

func TestInsightsDailyPlanUsageAbsentKeepsHourlyFallback(t *testing.T) {
	now := time.Now().UTC()
	d := insightsTestDaemon(t, nil)
	s := &planUsageStore{tokenBuckets: map[wsmeta.HarnessTokenUsageKey]wsmeta.HarnessTokenUsageBucket{}}
	for _, age := range []int{1, 34, 36} {
		b := wsmeta.HarnessTokenUsageBucket{BucketStart: wsmeta.FloorHarnessBucketStart(now.AddDate(0, 0, -age).UnixMilli()), Harness: "claude", Model: "claude-sonnet-4-6", InputTokens: int64(age)}
		s.tokenBuckets[b.Key()] = b
	}
	d.planUsage = s
	global := d.insightsOverview("all", "all", "", now).Usage
	filtered := d.insightsOverview("all", "worker", "/unrelated", now).Usage
	recent := d.insightsOverview("7d", "all", "", now).Usage
	if global.Scope != "account-wide" || global.Tokens == nil || *global.Tokens != 35 || *filtered.Tokens != 35 ||
		*filtered.EstimatedUSD != *global.EstimatedUSD || len(global.ByWorkspace) != 0 || *recent.Tokens != 1 {
		t.Fatalf("hourly fallback changed: all=%+v workspace=%+v recent=%+v", global, filtered, recent)
	}
}

func TestInsightsDailyPlanUsageStartupWiring(t *testing.T) {
	d := startTestDaemon(t, t.TempDir(), "1.0.0")
	if d.planUsage == nil || d.insights == nil {
		t.Fatal("daemon must start both usage and Insights owners")
	}
	d.insights.projects.mu.RLock()
	source := d.insights.projects.daily
	d.insights.projects.mu.RUnlock()
	if source != d.planUsage {
		t.Fatalf("production source=%T, want daemon plan usage store", source)
	}
}

func TestInsightsDailyPlanUsageOpenRouterWerkIdentityReconciliation(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	day := wsmeta.FloorUTCDayStart(now.UnixMilli())
	at := now.UnixMilli()
	root, otherRoot := normalizeUsageProjectRoot(t.TempDir()), normalizeUsageProjectRoot(t.TempDir())
	const (
		qualified = "openrouter/deepseek/deepseek-v4.1-flash-1214"
		raw       = "deepseek/deepseek-v4.1-flash-1214"
		account   = "acct"
	)
	meta := openUsageDailyMeta(t, wsmeta.Options{})
	openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
	harness := []wsmeta.HarnessTokenUsageDaily{
		// Legacy raw harness row paired with the legacy raw provider row below.
		{DayStart: day, Harness: "werk", AccountKey: account, Model: raw, ProjectRoot: root, InputTokens: 111, OutputTokens: 22, CacheReadTokens: 11, CacheWriteTokens: 3},
		// Pi control shares identity/day/account/project with the Werk model.
		{DayStart: day, Harness: "pi-rpc", AccountKey: account, Model: qualified, ProjectRoot: root, InputTokens: 100, OutputTokens: 50, CacheReadTokens: 30, CacheWriteTokens: 20},
		// Scope controls: account, project, and day must remain distinct.
		{DayStart: day, Harness: "werk", AccountKey: "other-account", Model: raw, ProjectRoot: root, InputTokens: 40},
		{DayStart: day, Harness: "werk", AccountKey: account, Model: raw, ProjectRoot: otherRoot, InputTokens: 30},
		{DayStart: day - wsmeta.UsageDayMs, Harness: "werk", AccountKey: account, Model: raw, ProjectRoot: root, InputTokens: 18},
		// Harness-only OpenRouter row with no provider row must survive.
		{DayStart: day, Harness: "werk", AccountKey: account, Model: "openrouter/vendor/harness-only", ProjectRoot: root, InputTokens: 60},
		// Other providers keep exact matching and are never alias-normalized.
		{DayStart: day, Harness: "werk", AccountKey: "acct-openai", Model: "gpt-5.4", ProjectRoot: root, InputTokens: 100},
		{DayStart: day, Harness: "werk", AccountKey: "acct-other", Model: "vendor/other", ProjectRoot: root, InputTokens: 45},
	}
	werkDaily := []wsmeta.WerkModelUsageDaily{
		// Legacy provider rows still use raw vendor/slug identities.
		{DayStart: day, Provider: wsmeta.ProviderOpenRouter, AccountKey: account, Model: raw, ProjectRoot: root,
			Requests: 1, InputTokens: 122, OutputTokens: 22, CachedTokens: 11, CacheWriteTokens: 3, UpdatedAt: at},
		{DayStart: day, Provider: "openai", AccountKey: "acct-openai", Model: "gpt-5.4", ProjectRoot: root,
			Requests: 1, InputTokens: 100, UpdatedAt: at},
		{DayStart: day, Provider: "openai", AccountKey: "acct-other", Model: "openrouter/vendor/other", ProjectRoot: root,
			Requests: 1, InputTokens: 45, UpdatedAt: at},
	}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, werkDaily, 0, nil); err != nil {
		t.Fatal(err)
	}
	workspaces := []wsmeta.UsageProjectWorkspace{
		{ProjectRoot: root, Workspace: root, UpdatedAt: at},
		{ProjectRoot: otherRoot, Workspace: otherRoot, UpdatedAt: at},
	}
	if err := meta.AddHarnessTokenUsageBuckets(ctx, nil, 0, harness, 0, workspaces); err != nil {
		t.Fatal(err)
	}
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	s.pricing = openRouterUsagePricingManager(t, meta)
	// Real joint admission for one Werk response: normalized telemetry writes a
	// provider-qualified harness daily row while compatibility writes raw vendor/slug.
	s.recordTokenUsage(HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: raw, ReasoningTokens: 7},
		Provider: wsmeta.ProviderOpenRouter, EventKind: "werk_message", AtMs: at, Harness: "werk",
		AccountKey: account, ProjectRoot: root, Model: qualified,
		Input: 300, Output: 200, CacheRead: 100, CacheWrite: 50, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-insights-openrouter-werk-joint",
		Cost: wsmeta.ReportedCost{Total: usageCostF(0.125), TotalFromProvider: usageCostB(true)},
	})
	rawHarnessKey := wsmeta.HarnessTokenUsageDailyKey{DayStart: day, Harness: "werk", AccountKey: account, Model: raw, ProjectRoot: root}
	qualifiedHarnessKey := wsmeta.HarnessTokenUsageDailyKey{DayStart: day, Harness: "werk", AccountKey: account, Model: qualified, ProjectRoot: root}
	rawWerkKey := wsmeta.WerkModelUsageDailyKey{DayStart: day, Provider: wsmeta.ProviderOpenRouter, AccountKey: account, Model: raw, ProjectRoot: root}
	s.mu.Lock()
	_, legacyHarnessOK := s.harnessDaily[rawHarnessKey]
	_, qualifiedHarnessOK := s.harnessDaily[qualifiedHarnessKey]
	joinedWerk, joinedWerkOK := s.werkDaily[rawWerkKey]
	s.mu.Unlock()
	if !legacyHarnessOK || !qualifiedHarnessOK || !joinedWerkOK ||
		joinedWerk.InputTokens != 522 || joinedWerk.CachedTokens != 111 ||
		joinedWerk.OutputTokens != 222 || joinedWerk.CacheWriteTokens != 53 {
		t.Fatalf("joint admission precondition missing: harness raw=%v qualified=%v werk=%+v/%v",
			legacyHarnessOK, qualifiedHarnessOK, joinedWerk, joinedWerkOK)
	}

	const (
		wantTokens   = int64(1335)
		wantInput    = int64(849)
		wantOutput   = int64(272)
		wantCacheR   = int64(141)
		wantCacheW   = int64(73)
		wantPriced   = int64(1185)
		wantUnpriced = int64(150)
		wantUnmatch  = int64(3)
	)
	wantUSD := (599*0.27 + 272*1.1 + 100*2.5) / 1_000_000
	findHarnessTokens := func(overview InsightsOverview, name string) int64 {
		t.Helper()
		for _, h := range overview.Harnesses {
			if h.Harness == name {
				if h.Usage.Tokens == nil {
					t.Fatalf("%s harness usage has no tokens: %+v", name, h.Usage)
				}
				return *h.Usage.Tokens
			}
		}
		t.Fatalf("missing %s harness usage in %+v", name, overview.Harnesses)
		return 0
	}
	check := func(label string, store *planUsageStore) {
		t.Helper()
		d := insightsTestDaemon(t, nil)
		d.planUsage = store
		d.SetInsightsDailyUsageSource(store)
		d.refreshInsightsProjects(ctx, now)
		overview := d.insightsOverview("all", "all", "", now)
		usage := overview.Usage
		if usage.Tokens == nil || *usage.Tokens != wantTokens || usage.Scope != "machine-wide" {
			t.Fatalf("%s tokens/scope = %+v, want %d machine-wide", label, usage, wantTokens)
		}
		if usage.Input == nil || *usage.Input != wantInput || usage.Output == nil || *usage.Output != wantOutput ||
			usage.CacheRead == nil || *usage.CacheRead != wantCacheR || usage.CacheWrite == nil || *usage.CacheWrite != wantCacheW {
			t.Fatalf("%s dimensions = %+v", label, usage)
		}
		if usage.EstimatedUSD == nil || math.Abs(*usage.EstimatedUSD-wantUSD) > 1e-12 ||
			usage.PricedTokens != wantPriced || usage.UnpricedTokens != wantUnpriced || usage.UnmatchedModelRows != wantUnmatch {
			t.Fatalf("%s estimate = %+v, want USD %v priced %d unpriced %d unmatched %d",
				label, usage, wantUSD, wantPriced, wantUnpriced, wantUnmatch)
		}
		if got := findHarnessTokens(overview, "pi-rpc"); got != 200 {
			t.Fatalf("%s pi-rpc control tokens = %d, want 200", label, got)
		}
		if got := findHarnessTokens(overview, "werk"); got != wantTokens-200 {
			t.Fatalf("%s werk tokens = %d, want %d", label, got, wantTokens-200)
		}
		if scoped := d.insightsOverview("all", "all", root, now).Usage; scoped.Scope != "workspace" || scoped.Tokens == nil || *scoped.Tokens != wantTokens-30 {
			t.Fatalf("%s root workspace = %+v, want %d", label, scoped, wantTokens-30)
		}
		if other := d.insightsOverview("all", "all", otherRoot, now).Usage; other.Tokens == nil || *other.Tokens != 30 {
			t.Fatalf("%s other workspace = %+v, want 30", label, other)
		}
	}
	check("RAM", s)
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.flushWerkUsage(ctx); err != nil {
		t.Fatal(err)
	}
	snap := usageDailyMetaSnapshot(t, meta)
	if _, ok := snap.HarnessTokenUsageDaily[rawHarnessKey]; !ok {
		t.Fatalf("flushed SQLite lost legacy raw harness row: %+v", snap.HarnessTokenUsageDaily)
	}
	if _, ok := snap.HarnessTokenUsageDaily[qualifiedHarnessKey]; !ok {
		t.Fatalf("flushed SQLite lost qualified harness row: %+v", snap.HarnessTokenUsageDaily)
	}
	if persisted, ok := snap.WerkModelUsageDaily[rawWerkKey]; !ok || persisted.InputTokens != 522 || persisted.CachedTokens != 111 ||
		persisted.OutputTokens != 222 || persisted.CacheWriteTokens != 53 {
		t.Fatalf("flushed SQLite Werk row = %+v/%v", persisted, ok)
	}
	dir := meta.Dir()
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, dir, wsmeta.Options{})
	snap2, err := meta2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta2, snap2,
		planUsageStoreOptions{now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce, s2.werkFlushDebounce = time.Hour, time.Hour
	t.Cleanup(func() { s2.close(context.Background()) })
	s2.pricing = openRouterUsagePricingManager(t, meta2)
	check("flush/reopen", s2)
}

func TestInsightsDailyPlanUsageOpenRouterWerkVendorlessUnpriced(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	day := wsmeta.FloorUTCDayStart(now.UnixMilli())
	at := now.UnixMilli()
	openRouterRoot := normalizeUsageProjectRoot(t.TempDir())
	openAIRoot := normalizeUsageProjectRoot(t.TempDir())
	const accountOpenRouter, accountOpenAI = "acct-openrouter", "acct-openai"
	meta := openUsageDailyMeta(t, wsmeta.Options{})
	harness := []wsmeta.HarnessTokenUsageDaily{
		// Both admitted OpenRouter Werk spellings reconcile to the provider row.
		{DayStart: day, Harness: "werk", AccountKey: accountOpenRouter, Model: "openrouter/gpt-5", ProjectRoot: openRouterRoot, InputTokens: 70},
		{DayStart: day, Harness: "werk", AccountKey: accountOpenRouter, Model: "gpt-5", ProjectRoot: openRouterRoot, InputTokens: 70},
		// OpenAI keeps exact matching and builtin pricing.
		{DayStart: day, Harness: "werk", AccountKey: accountOpenAI, Model: "gpt-5", ProjectRoot: openAIRoot, InputTokens: 40},
	}
	werkDaily := []wsmeta.WerkModelUsageDaily{
		{DayStart: day, Provider: wsmeta.ProviderOpenRouter, AccountKey: accountOpenRouter, Model: "gpt-5", ProjectRoot: openRouterRoot,
			Requests: 1, InputTokens: 70, UpdatedAt: at},
		{DayStart: day, Provider: "openai", AccountKey: accountOpenAI, Model: "gpt-5", ProjectRoot: openAIRoot,
			Requests: 1, InputTokens: 40, UpdatedAt: at},
	}
	workspaces := []wsmeta.UsageProjectWorkspace{
		{ProjectRoot: openRouterRoot, Workspace: openRouterRoot, UpdatedAt: at},
		{ProjectRoot: openAIRoot, Workspace: openAIRoot, UpdatedAt: at},
	}
	if err := meta.AddHarnessTokenUsageBuckets(ctx, nil, 0, harness, 0, workspaces); err != nil {
		t.Fatal(err)
	}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, werkDaily, 0, nil); err != nil {
		t.Fatal(err)
	}
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	d := insightsTestDaemon(t, nil)
	d.planUsage = s
	d.SetInsightsDailyUsageSource(s)
	d.refreshInsightsProjects(ctx, now)

	openRouter := d.insightsOverview("all", "all", openRouterRoot, now).Usage
	if openRouter.Tokens == nil || *openRouter.Tokens != 70 || openRouter.PricedTokens != 0 ||
		openRouter.UnpricedTokens != 70 || openRouter.UnmatchedModelRows != 1 || openRouter.EstimatedUSD != nil {
		t.Fatalf("OpenRouter vendorless gpt-5 usage = %+v, want 70 once and unpriced", openRouter)
	}
	openAI := d.insightsOverview("all", "all", openAIRoot, now).Usage
	openAIUSD := wspricing.Builtin().Estimate("gpt-5", wspricing.Tokens{Input: 40}).PricedUSD
	if openAI.Tokens == nil || *openAI.Tokens != 40 || openAI.PricedTokens != 40 ||
		openAI.UnpricedTokens != 0 || openAI.UnmatchedModelRows != 0 ||
		openAI.EstimatedUSD == nil || math.Abs(*openAI.EstimatedUSD-openAIUSD) > 1e-12 {
		t.Fatalf("OpenAI gpt-5 usage = %+v, want builtin priced %v", openAI, openAIUSD)
	}
	total := d.insightsOverview("all", "all", "", now).Usage
	if total.Tokens == nil || *total.Tokens != 110 || total.PricedTokens != 40 ||
		total.UnpricedTokens != 70 || total.UnmatchedModelRows != 1 ||
		total.EstimatedUSD == nil || math.Abs(*total.EstimatedUSD-openAIUSD) > 1e-12 {
		t.Fatalf("combined usage = %+v, want 110 tokens/40 priced/70 unpriced", total)
	}
}
