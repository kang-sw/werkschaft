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
