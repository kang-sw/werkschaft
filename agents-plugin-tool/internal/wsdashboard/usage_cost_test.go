package wsdashboard

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
)

func usageCostFixture(t *testing.T, opts wsmeta.Options) (*planUsageStore, *wsmeta.Store, *atomic.Int64, *Daemon) {
	t.Helper()
	d, now := newUsageTelemetryFixture(t, opts)
	s := d.planUsage
	clock := &atomic.Int64{}
	clock.Store(now)
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	return s, s.meta, clock, d
}

func usageCostF(v float64) *float64 { return &v }
func usageCostB(v bool) *bool       { return &v }

func usageCostShareEqual(a, b usageCostSource) bool {
	return math.Abs(a.USD-b.USD) < 1e-12 && a.Tokens == b.Tokens && a.Events == b.Events
}

func assertUsageCostTotals(t *testing.T, label string, got, want tokenMatrixTotals) {
	t.Helper()
	if got.Input != want.Input || got.Output != want.Output || got.CacheRead != want.CacheRead ||
		got.CacheWrite != want.CacheWrite || got.Turns != want.Turns {
		t.Fatalf("%s tokens = %+v, want %+v", label, got, want)
	}
	if got.PricedTokens != want.PricedTokens || got.UnpricedTokens != want.UnpricedTokens || got.UnmatchedModelRows != want.UnmatchedModelRows ||
		math.Abs(got.PricedUSD-want.PricedUSD) > 1e-12 {
		t.Fatalf("%s legacy fields = priced %v/%d unpriced %d unmatched %d, want %+v",
			label, got.PricedUSD, got.PricedTokens, got.UnpricedTokens, got.UnmatchedModelRows, want)
	}
	if !usageCostShareEqual(got.CostSources.ProviderActual, want.CostSources.ProviderActual) ||
		!usageCostShareEqual(got.CostSources.PiEstimate, want.CostSources.PiEstimate) ||
		!usageCostShareEqual(got.CostSources.PricingCatalogEstimate, want.CostSources.PricingCatalogEstimate) {
		t.Fatalf("%s sources = %+v, want %+v", label, got.CostSources, want.CostSources)
	}
}

func usageCostMixedWant() tokenMatrixTotals {
	price := wspricing.EstimateBuiltin("gpt-5.4", wspricing.Tokens{Input: 1000, Output: 500, CacheRead: 100, CacheWrite: 300})
	return tokenMatrixTotals{
		CostSources: usageCostSources{
			ProviderActual:         usageCostSource{USD: 0.25, Tokens: 190, Events: 3},
			PiEstimate:             usageCostSource{USD: 0.5, Tokens: 390, Events: 1},
			PricingCatalogEstimate: usageCostSource{USD: price.PricedUSD, Tokens: price.PricedTokens},
		},
		PricedUSD:          0.25 + 0.5 + price.PricedUSD,
		PricedTokens:       190 + 390 + price.PricedTokens,
		UnpricedTokens:     360,
		UnmatchedModelRows: 1,
		Input:              1347, Output: 663, CacheRead: 175, CacheWrite: 355, Turns: 6,
	}
}

func TestUsageCostProjectionMixedSourcesPartialCatalogAndJSON(t *testing.T) {
	s, meta, clock, d := usageCostFixture(t, wsmeta.Options{})
	now := clock.Load()
	at := now - 1000
	root := normalizeUsageProjectRoot("/proj/root")
	costOnlyRoot := normalizeUsageProjectRoot("/proj/cost-only")
	rootWorkspace := normalizeUsageProjectRoot("/workspace/root")
	costOnlyWorkspace := normalizeUsageProjectRoot("/workspace/cost-only")
	s.resolveUsageWorkspace = func(projectRoot string) string {
		if projectRoot == costOnlyRoot {
			return costOnlyWorkspace
		}
		return rootWorkspace
	}
	delta := func(event, model string, in, out, cr, cw int64) HarnessTokenUsageDelta {
		return HarnessTokenUsageDelta{
			Provider: "openrouter", EventKind: "message", ProjectRoot: root,
			AtMs: at, Harness: "pi-rpc", AccountKey: "default", Model: model,
			Input: in, Output: out, CacheRead: cr, CacheWrite: cw, Turns: 1, SourceEventTokenUsage: true,
			EventID: event, ReplyID: "root", RootReplyID: "root", AgentID: "root",
		}
	}
	actual := delta("e-actual", "openrouter/deepseek/deepseek-v4.1-flash-1214", 100, 50, 20, 10)
	actual.Cost = wsmeta.ReportedCost{Total: usageCostF(0.25), Input: usageCostF(9), Output: usageCostF(8),
		TotalFromProvider: usageCostB(true)}
	pi := delta("e-pi", "claude-sonnet-4-6", 200, 100, 50, 40)
	pi.Cost = wsmeta.ReportedCost{Total: usageCostF(0.5), TotalFromProvider: usageCostB(false)}
	catalog := delta("e-catalog", "gpt-5.4", 1000, 500, 100, 300)
	unmatched := delta("e-unmatched", "unlisted-model-xyz", 40, 10, 5, 5)
	overrideZero := delta("e-zero", "claude-sonnet-4-6", 7, 3, 0, 0)
	overrideZero.Cost = wsmeta.ReportedCost{Total: usageCostF(0), TotalFromProvider: usageCostB(true)}
	costOnly := delta("e-costonly", "unlisted-cost-only", 0, 0, 0, 0)
	costOnly.ProjectRoot = costOnlyRoot
	costOnly.Cost = wsmeta.ReportedCost{Total: usageCostF(0), TotalFromProvider: usageCostB(true)}
	for _, ev := range []HarnessTokenUsageDelta{actual, pi, catalog, unmatched, overrideZero, costOnly} {
		s.recordTokenUsage(ev)
	}
	want := usageCostMixedWant()
	if price := wspricing.EstimateBuiltin("gpt-5.4", wspricing.Tokens{Input: 1000, Output: 500, CacheRead: 100, CacheWrite: 300}); !price.Matched ||
		price.PricedTokens != 1600 || price.UnpricedTokens != 300 {
		t.Fatalf("fixture pricing assumption changed: %+v", price)
	}

	checkViews := func(phase string) {
		t.Helper()
		view := s.tokenMatrixView(nil, now)
		if view == nil {
			t.Fatalf("%s: missing token matrix", phase)
		}
		piView := view.Harnesses["pi-rpc"]
		assertUsageCostTotals(t, phase+" tokenMatrix 35d", piView.Totals35d, want)
		assertUsageCostTotals(t, phase+" tokenMatrix 7d", piView.Totals7d, want)
		assertUsageCostTotals(t, phase+" rolling 3h", piView.Rolling["3h"].Totals, want)
		if len(piView.Models35d) != 5 {
			t.Fatalf("%s: models = %+v", phase, piView.Models35d)
		}
		for _, row := range piView.Models35d {
			switch row.Model {
			case "openrouter/deepseek/deepseek-v4.1-flash-1214":
				if row.UnmatchedModelRows != 0 || row.UnpricedTokens != 0 || row.CostSources.PricingCatalogEstimate.Tokens != 0 ||
					row.CostSources.ProviderActual.Tokens != 180 || row.CostSources.ProviderActual.USD != 0.25 {
					t.Fatalf("%s: fully reported unknown model counted as unmatched: %+v", phase, row)
				}
			case "gpt-5.4":
				if row.UnmatchedModelRows != 0 || row.UnpricedTokens != 300 || row.CostSources.PricingCatalogEstimate.Tokens != 1600 ||
					row.CostSources.PricingCatalogEstimate.USD != want.CostSources.PricingCatalogEstimate.USD {
					t.Fatalf("%s: partial catalog row = %+v", phase, row)
				}
			case "unlisted-model-xyz":
				if row.UnmatchedModelRows != 1 || row.UnpricedTokens != 60 || row.PricedTokens != 0 {
					t.Fatalf("%s: unmatched row = %+v", phase, row)
				}
			case "unlisted-cost-only":
				if row.UnmatchedModelRows != 0 || row.UnpricedTokens != 0 || row.Turns != 1 ||
					row.CostSources.ProviderActual.Events != 1 || row.CostSources.ProviderActual.Tokens != 0 ||
					row.PricedTokens != 0 {
					t.Fatalf("%s: cost-only zero row = %+v", phase, row)
				}
			}
		}

		dailyRows := s.HarnessTokenUsageDaily(0)
		var dailyAttr wsmeta.CostAttribution
		var dailyIn, dailyOut, dailyCR, dailyCW, dailyTurns int64
		var projectCostOnly, projectRoot bool
		for _, row := range dailyRows {
			dailyAttr.Add(row.Attribution)
			dailyIn += row.InputTokens
			dailyOut += row.OutputTokens
			dailyCR += row.CacheReadTokens
			dailyCW += row.CacheWriteTokens
			dailyTurns += row.Turns
			if row.ProjectRoot == costOnlyRoot && row.Model == "unlisted-cost-only" &&
				row.Attribution.ProviderActual.Events == 1 && row.Attribution.ProviderActual.USD == 0 &&
				row.InputTokens+row.OutputTokens+row.CacheReadTokens+row.CacheWriteTokens == 0 {
				projectCostOnly = true
			}
			if row.ProjectRoot == root {
				projectRoot = true
			}
		}
		if len(dailyRows) == 0 || dailyIn != want.Input || dailyOut != want.Output || dailyCR != want.CacheRead ||
			dailyCW != want.CacheWrite || dailyTurns != want.Turns || !projectCostOnly || !projectRoot {
			t.Fatalf("%s: daily rows = %+v (sum %d/%d/%d/%d turns %d)", phase, dailyRows, dailyIn, dailyOut, dailyCR, dailyCW, dailyTurns)
		}
		dailySource := usageCostSources{}
		dailySource.addAttribution(dailyAttr)
		if !usageCostShareEqual(dailySource.ProviderActual, want.CostSources.ProviderActual) ||
			!usageCostShareEqual(dailySource.PiEstimate, want.CostSources.PiEstimate) || dailySource.PricingCatalogEstimate.present() {
			t.Fatalf("%s: daily sources = %+v, want reported %+v", phase, dailySource, want.CostSources)
		}

		warm := warmSessionUsageForTest(t, s, "root")
		assertUsageCostTotals(t, phase+" warm cumulative", warm.Cumulative, want)
		assertUsageCostTotals(t, phase+" warm rolling5h", warm.Rolling5h, want)

		rr, session := sessionUsageRequest(t, d, "root", http.MethodGet)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s: session usage status %d: %s", phase, rr.Code, rr.Body)
		}
		assertUsageCostTotals(t, phase+" session self", session.Self.Cumulative, want)
		assertUsageCostTotals(t, phase+" session tree", session.TreeMatrix.Harnesses["pi-rpc"].TotalsAll, want)

		rangeResp := fetchTelemetry(t, d, telemetryCustom(now-60000, now), http.StatusOK)
		assertUsageCostTotals(t, phase+" telemetry range", rangeResp.Harnesses["pi-rpc"].Totals, want)
		slots := telemetrySlotSet{choices: map[slotKey]*telemetrySlot{}}
		slot := slots.add(telemetryKey("pi-rpc", "default"), false)
		scoped := fetchTelemetry(t, d, "slot="+slot.ID+"&"+telemetryCustom(now-60000, now), http.StatusOK)
		assertUsageCostTotals(t, phase+" telemetry scoped", scoped.Harnesses["pi-rpc"].Totals, want)

		w := httptest.NewRecorder()
		d.handlePlanUsage(w, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("%s: history status %d: %s", phase, w.Code, w.Body)
		}
		var history struct {
			TokenMatrix *tokenMatrixPayload `json:"tokenMatrix"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil || history.TokenMatrix == nil {
			t.Fatalf("%s: history tokenMatrix decode: %v %s", phase, err, w.Body)
		}
		assertUsageCostTotals(t, phase+" history JSON", history.TokenMatrix.Harnesses["pi-rpc"].Totals35d, want)
		for _, field := range []string{`"provider_actual"`, `"pi_estimate"`, `"pricing_catalog_estimate"`, `"pricedUSD"`, `"pricedTokens"`} {
			if !strings.Contains(w.Body.String(), field) {
				t.Fatalf("%s: history wire field %s missing: %s", phase, field, w.Body)
			}
		}
	}
	checkViews("pending")

	zeroOnly := tokenMatrixTotals{CostSources: usageCostSources{ProviderActual: usageCostSource{Events: 1}}}
	strip := ctxStripHalf(&zeroOnly)
	if !strip.Known || !strip.Priced || strip.USD != "$0.00" || strip.Coverage != "" || strip.Unpriced || strip.Total != "0" {
		t.Fatalf("cost-only zero strip = %+v", strip)
	}
	emptyStrip := ctxStripHalf(&tokenMatrixTotals{})
	if !emptyStrip.Known || emptyStrip.Priced || emptyStrip.Unpriced || emptyStrip.USD != ctxStripAbsent ||
		emptyStrip.Coverage != "" || emptyStrip.Total != "0" || emptyStrip.Hit != ctxStripAbsent || emptyStrip.Turns != "0" {
		t.Fatalf("empty denominator strip = %+v", emptyStrip)
	}
	emptyRange := fetchTelemetry(t, d, telemetryCustom(now-50000, now-40000), http.StatusOK)
	if len(emptyRange.Harnesses) != 0 {
		t.Fatalf("empty window fabricated usage: %+v", emptyRange)
	}

	if err := s.flushTokenUsage(context.Background()); err != nil {
		t.Fatal(err)
	}
	wantMappings := map[string]string{costOnlyRoot: costOnlyWorkspace, root: rootWorkspace}
	for _, row := range s.UsageProjectWorkspaces() {
		if wantMappings[row.ProjectRoot] != row.Workspace {
			t.Fatalf("RAM workspace mapping = %+v, want %v", row, wantMappings)
		}
	}
	if len(s.UsageProjectWorkspaces()) != 2 {
		t.Fatalf("RAM workspace mappings = %+v", s.UsageProjectWorkspaces())
	}
	stored, err := meta.LoadUsageProjectWorkspaces(context.Background())
	if err != nil || len(stored) != 2 {
		t.Fatalf("stored workspace mappings = %+v, %v", stored, err)
	}
	for _, row := range stored {
		if wantMappings[row.ProjectRoot] != row.Workspace {
			t.Fatalf("stored workspace mapping = %+v, want %v", row, wantMappings)
		}
	}
	checkViews("flushed")
	storedDaily, err := meta.LoadHarnessTokenUsageDaily(context.Background(), 0)
	if err != nil || len(storedDaily) == 0 {
		t.Fatalf("stored daily = %+v, %v", storedDaily, err)
	}
	var storedCostOnly bool
	for _, row := range storedDaily {
		if row.ProjectRoot == costOnlyRoot && row.Model == "unlisted-cost-only" &&
			row.Attribution.ProviderActual.Events == 1 && row.Attribution.ProviderActual.Input == 0 && row.Attribution.ProviderActual.Output == 0 &&
			row.InputTokens+row.OutputTokens+row.CacheReadTokens+row.CacheWriteTokens == 0 {
			storedCostOnly = true
		}
	}
	if !storedCostOnly {
		t.Fatalf("stored cost-only daily row missing or lost attribution: %+v", storedDaily)
	}
}

func TestUsageCostProjectionAggregateDeterminism(t *testing.T) {
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli()
	at := wsmeta.FloorHarnessBucketStart(now)
	mk := func(model string, in, out int64, attr wsmeta.CostAttribution) wsmeta.HarnessTokenUsageBucket {
		return wsmeta.HarnessTokenUsageBucket{BucketStart: at, Harness: "pi-rpc", Model: model,
			InputTokens: in, OutputTokens: out, Turns: 1, Attribution: attr}
	}
	attr := wsmeta.CostAttribution{ProviderActual: wsmeta.CostShare{USD: 0.1, Events: 1, Input: 20, Output: 10}}
	b1 := mk("gpt-5.4", 1000, 500, wsmeta.CostAttribution{})
	b2 := mk("gpt-5.4", 20, 10, attr)
	b3 := mk("unknown-b", 30, 0, wsmeta.CostAttribution{})
	a, c := newTokenMatrixModelAgg(wspricing.Builtin()), newTokenMatrixModelAgg(wspricing.Builtin())
	for _, b := range []wsmeta.HarnessTokenUsageBucket{b1, b2, b3} {
		a.add(b)
	}
	for _, b := range []wsmeta.HarnessTokenUsageBucket{b3, b2, b1} {
		c.add(b)
	}
	ta, tc := a.totals(), c.totals()
	if ta != tc {
		t.Fatalf("aggregate order changed totals: %+v vs %+v", ta, tc)
	}
	if ta.UnpricedTokens != 30 || ta.UnmatchedModelRows != 1 || ta.PricedTokens != 30+1500 ||
		ta.CostSources.ProviderActual.Tokens != 30 || ta.CostSources.PricingCatalogEstimate.Tokens != 1500 {
		t.Fatalf("aggregate residual split = %+v", ta)
	}
}
