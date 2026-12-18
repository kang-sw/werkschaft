package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wspricing"
	"github.com/kang-sw/devenv/internal/wspricingcache"
)

const (
	openRouterUsageDeepSeekModel        = "openrouter/deepseek/deepseek-v4.1-flash-1214"
	openRouterUsageDeepSeekCanonical    = "deepseek/deepseek-v4.1-flash-1214"
	openRouterUsagePartialModel         = "openrouter/openai/gpt-5.4"
	openRouterUsagePartialCanonical     = "openai/gpt-5.4"
	openRouterUsageUnmatchedModel       = "openrouter/unlisted/vendor-model"
	openRouterUsageUnmatchedCanonical   = "unlisted/vendor-model"
	openRouterUsagePriceAsOf            = "2026-12-10T12:00:00Z"
	openRouterUsageDeepSeekPricePayload = `{"data":[{"id":"deepseek/deepseek-v4.1-flash-1214","pricing":{"prompt":"0.00000027","completion":"0.0000011","input_cache_read":"0","input_cache_write":"0"}}]}`
)

func openRouterUsagePricingManager(t *testing.T, meta *wsmeta.Store) *wspricingcache.Manager {
	t.Helper()
	return wspricingcache.New(context.Background(), wspricingcache.Options{
		Store:            meta,
		EnableOpenRouter: true,
		Now:              func() time.Time { return time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC) },
	})
}

func openRouterUsageSavePrice(t *testing.T, ctx context.Context, meta *wsmeta.Store, payload, asOf string) {
	t.Helper()
	if err := meta.SaveOpenRouterPricingCatalog(ctx, wsmeta.PricingCatalogCache{
		Payload: []byte(payload), ETag: `"openrouter-fixture"`, AsOf: asOf,
	}); err != nil {
		t.Fatal(err)
	}
}

type openRouterUsagePayloadWire struct {
	Entries     []planUsageEntry    `json:"entries"`
	WerkHistory *werkHistoryPayload `json:"werkHistory"`
	TokenMatrix *tokenMatrixPayload `json:"tokenMatrix"`
}

func openRouterUsageDaemon(dir string, s *planUsageStore) *Daemon {
	return &Daemon{
		dir: dir, planUsage: s, harnesses: testHarnessTraits(),
		index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{},
	}
}

func openRouterUsageCard(t *testing.T, d *Daemon) (planUsageEntry, openRouterUsagePayloadWire, string) {
	t.Helper()
	raw, err := json.Marshal(d.buildPlanUsagePayload(true))
	if err != nil {
		t.Fatal(err)
	}
	var wire openRouterUsagePayloadWire
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	for _, entry := range wire.Entries {
		if entry.Harness == "openrouter" {
			if entry.OpenRouter == nil {
				t.Fatal("openrouter entry has no additive card payload")
			}
			return entry, wire, string(raw)
		}
	}
	return planUsageEntry{}, wire, string(raw)
}

func openRouterUsageRow(t *testing.T, rows []werkModelUsageRow, model string) werkModelUsageRow {
	t.Helper()
	for _, row := range rows {
		if row.Model == model {
			return row
		}
	}
	t.Fatalf("missing model row %q in %+v", model, rows)
	return werkModelUsageRow{}
}

func openRouterUsageBucket(t *testing.T, rows []werkModelBucketView, bucketStart int64, model string) werkModelBucketView {
	t.Helper()
	for _, row := range rows {
		if row.Provider == "openrouter" && row.BucketStart == bucketStart && row.Model == model {
			return row
		}
	}
	t.Fatalf("missing history bucket model=%q bucket=%d in %+v", model, bucketStart, rows)
	return werkModelBucketView{}
}

func openRouterUsageNear(a, b float64) bool { return math.Abs(a-b) <= 1e-12 }

func openRouterUsageTelemetry(t *testing.T, d *Daemon, query string) usageRangeWire {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, usageTelemetryPath, nil)
	r.URL.RawQuery = query
	w := httptest.NewRecorder()
	d.handlePlanUsageTelemetry(w, r)
	if w.Code != http.StatusOK {
		t.Fatalf("telemetry %q status=%d body=%s", query, w.Code, w.Body.String())
	}
	var got usageRangeWire
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	return got
}

func TestOpenRouterUsageSQLitePipelineMixedLegacyProvenanceReplayAndRestart(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	now, at := clock.Load(), clock.Load()-1000
	bucket := wsmeta.FloorWerkBucketStart(at)
	openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
	s.pricing = openRouterUsagePricingManager(t, meta)
	s.werkOpenAIClientID = "client-a"

	// Legacy Werk rows share the DeepSeek model/window with new events and
	// preserve unknown-provenance historical dollars without token coverage.
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
		InputTokens: 1000, OutputTokens: 100, CachedTokens: 200, CacheWriteTokens: 50,
		ReasoningTokens: 10, CostUSD: 0.75, At: at,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-a", Model: "gpt-5.4-openai-active",
		InputTokens: 77, OutputTokens: 7, CostUSD: 0.2, At: at,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-b", Model: "gpt-5.4-openai-secret",
		InputTokens: 9000, OutputTokens: 900, CostUSD: 9, At: at,
	})

	actual := usageCostPiDelta("evt-pi-actual", "reply-pi", "message", at, 100, 20, 0.25, true)
	actual.ProjectRoot, actual.AccountKey, actual.Model = "/proj/a", "acct-a", openRouterUsageDeepSeekModel
	actual.CacheRead, actual.CacheWrite = 30, 40

	explicitZero := usageCostPiDelta("evt-pi-zero", "reply-pi", "message", at, 10, 5, 0, true)
	explicitZero.ProjectRoot, explicitZero.AccountKey, explicitZero.Model = "/proj/b", "acct-b", openRouterUsageDeepSeekModel
	explicitZero.CacheRead, explicitZero.CacheWrite = 2, 3

	piEstimate := usageCostPiDelta("evt-pi-estimate", "reply-pi", "message", at, 20, 10, 0.05, false)
	piEstimate.ProjectRoot, piEstimate.AccountKey, piEstimate.Model = "/proj/a", "acct-a", openRouterUsageDeepSeekModel
	piEstimate.CacheRead, piEstimate.CacheWrite = 4, 6

	piKnown := usageCostPiDelta("evt-pi-known", "reply-pi", "message", at, 100, 50, 0, false)
	piKnown.Model = openRouterUsageDeepSeekModel
	piKnown.CacheRead, piKnown.CacheWrite = 20, 10
	piKnown.Cost = wsmeta.ReportedCost{}

	piPartial := usageCostPiDelta("evt-pi-partial", "reply-pi", "message", at, 1000, 500, 0, false)
	piPartial.Model, piPartial.AccountKey, piPartial.ProjectRoot = openRouterUsagePartialModel, "acct-a", "/proj/a"
	piPartial.CacheRead, piPartial.CacheWrite = 100, 300
	piPartial.Cost = wsmeta.ReportedCost{}

	piUnmatched := usageCostPiDelta("evt-pi-unmatched", "", "message", at, 40, 10, 0, false)
	piUnmatched.Model, piUnmatched.AccountKey, piUnmatched.ProjectRoot = openRouterUsageUnmatchedModel, "acct-b", "/proj/b"
	piUnmatched.CacheRead, piUnmatched.CacheWrite = 5, 5
	piUnmatched.RootReplyID, piUnmatched.AgentID = "", ""
	piUnmatched.Cost = wsmeta.ReportedCost{}

	werkActual := HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical, ReasoningTokens: 7},
		Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
		AccountKey: "acct-c", ProjectRoot: "/proj/c", Model: openRouterUsageDeepSeekModel,
		Input: 30, Output: 20, CacheRead: 10, CacheWrite: 5, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-werk-actual",
		Cost: wsmeta.ReportedCost{Total: usageCostF(0.125), TotalFromProvider: usageCostB(true)},
	}
	werkZero := HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical},
		Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
		Model: openRouterUsageDeepSeekModel, Input: 12, Output: 8, CacheRead: 3, CacheWrite: 2, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-werk-zero",
		Cost: wsmeta.ReportedCost{Total: usageCostF(0), TotalFromProvider: usageCostB(true)},
	}
	werkMissing := HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical},
		Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
		Model: openRouterUsageDeepSeekModel, Input: 7, Output: 3, CacheRead: 1, CacheWrite: 1, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-werk-missing",
	}

	events := []HarnessTokenUsageDelta{
		actual, actual, explicitZero, explicitZero, piEstimate, piKnown, piPartial, piUnmatched,
		werkActual, werkActual, werkZero, werkZero, werkMissing, werkMissing,
	}
	for _, ev := range events {
		s.recordTokenUsage(ev)
	}

	// Explicit identity precondition: the vendorless explicit OpenRouter slug
	// is not a valid priced identity in the shared catalog.
	if e := wspricing.Builtin().Estimate("openrouter/gpt-5", wspricing.Tokens{Input: 1000}); e.Matched || e.PricedTokens != 0 || e.UnpricedTokens != 1000 {
		t.Fatalf("exact identity precondition drifted: %+v", e)
	}

	const (
		deepKnownUSD = (107*0.27 + 53*1.1) / 1_000_000
		partialUSD   = (1000*2.5 + 500*15 + 100*0.25) / 1_000_000
		piDeepUSD    = (100*0.27 + 50*1.1) / 1_000_000
		werkDeepUSD  = (7*0.27 + 3*1.1) / 1_000_000
	)
	wantProvider := usageCostSource{USD: 0.375, Tokens: 300, Events: 4}
	wantPi := usageCostSource{USD: 0.05, Tokens: 40, Events: 1}
	wantCatalog := usageCostSource{USD: deepKnownUSD, Tokens: 192}

	check := func(label string, store *planUsageStore, metaDir string) {
		t.Helper()
		rows, totalIn, totalOut, totalCost, _ := store.openRouterUnifiedModelsLocked(store.pricingCatalog())
		if len(rows) != 3 || totalIn != 2494 || totalOut != 726 ||
			!openRouterUsageNear(totalCost, 0.375+0.05+deepKnownUSD+0.010025+0.75) {
			t.Fatalf("%s: unified totals rows=%+v in=%d out=%d cost=%v", label, rows, totalIn, totalOut, totalCost)
		}
		ds := openRouterUsageRow(t, rows, openRouterUsageDeepSeekCanonical)
		if ds.InputTokens != 1349 || ds.OutputTokens != 216 || ds.CachedTokens != 270 ||
			ds.CacheWriteTokens != 117 || ds.ReasoningTokens != 17 || ds.Tokens != 1682 ||
			ds.Requests != 8 || ds.LegacyTokens != 1150 || !openRouterUsageNear(ds.LegacyCostUSD, 0.75) ||
			!openRouterUsageNear(ds.CostUSD, 0.375+0.05+deepKnownUSD+0.75) ||
			ds.UnpricedTokens != 0 || ds.InputSource != wspricing.SourceOpenRouter ||
			ds.OutputSource != wspricing.SourceOpenRouter || ds.CacheReadSource != wspricing.SourceOpenRouter ||
			ds.CacheWriteSource != wspricing.SourceOpenRouter {
			t.Fatalf("%s: deepseek row = %+v", label, ds)
		}
		if len(ds.Harnesses) != 2 || ds.Harnesses[0].Harness != "pi" || ds.Harnesses[1].Harness != "werk" {
			t.Fatalf("%s: deepseek harness breakdowns = %+v", label, ds.Harnesses)
		}
		piB, werkB := ds.Harnesses[0], ds.Harnesses[1]
		if piB.Tokens != 430 || piB.Requests != 4 || piB.CostSources.ProviderActual != (usageCostSource{USD: 0.25, Tokens: 210, Events: 2}) ||
			!usageCostShareEqual(piB.CostSources.PiEstimate, wantPi) ||
			!usageCostShareEqual(piB.CostSources.PricingCatalogEstimate, usageCostSource{USD: piDeepUSD, Tokens: 180}) {
			t.Fatalf("%s: pi breakdown = %+v", label, piB)
		}
		if werkB.InputTokens != 1063 || werkB.OutputTokens != 131 || werkB.CachedTokens != 214 ||
			werkB.CacheWriteTokens != 58 || werkB.ReasoningTokens != 17 || werkB.Tokens != 1252 ||
			werkB.Requests != 4 || werkB.LegacyTokens != 1150 || !openRouterUsageNear(werkB.LegacyCostUSD, 0.75) ||
			werkB.CostSources.ProviderActual != (usageCostSource{USD: 0.125, Tokens: 90, Events: 2}) ||
			!usageCostShareEqual(werkB.CostSources.PricingCatalogEstimate, usageCostSource{USD: werkDeepUSD, Tokens: 12}) ||
			!openRouterUsageNear(werkB.CostUSD, 0.125+werkDeepUSD+0.75) {
			t.Fatalf("%s: werk breakdown = %+v", label, werkB)
		}
		if !usageCostShareEqual(ds.CostSources.ProviderActual, wantProvider) ||
			!usageCostShareEqual(ds.CostSources.PiEstimate, wantPi) ||
			!usageCostShareEqual(ds.CostSources.PricingCatalogEstimate, wantCatalog) {
			t.Fatalf("%s: deepseek sources = %+v", label, ds.CostSources)
		}

		partial := openRouterUsageRow(t, rows, openRouterUsagePartialCanonical)
		if partial.InputTokens != 1100 || partial.OutputTokens != 500 || partial.CachedTokens != 100 ||
			partial.CacheWriteTokens != 300 || partial.Tokens != 1900 || partial.Requests != 1 ||
			partial.UnpricedTokens != 300 || !openRouterUsageNear(partial.CostUSD, partialUSD) ||
			!usageCostShareEqual(partial.CostSources.PricingCatalogEstimate, usageCostSource{USD: partialUSD, Tokens: 1600}) ||
			partial.InputSource != wspricing.SourceBuiltin || partial.CacheWriteSource != "" {
			t.Fatalf("%s: partial catalog row = %+v", label, partial)
		}
		unmatched := openRouterUsageRow(t, rows, openRouterUsageUnmatchedCanonical)
		if unmatched.InputTokens != 45 || unmatched.OutputTokens != 10 || unmatched.CachedTokens != 5 ||
			unmatched.CacheWriteTokens != 5 || unmatched.Tokens != 60 || unmatched.Requests != 1 ||
			unmatched.UnpricedTokens != 60 || unmatched.CostUSD != 0 || unmatched.CostSources.any() {
			t.Fatalf("%s: unmatched row = %+v", label, unmatched)
		}

		// Card JSON carries additive harness/CostSources/provenance fields.
		entry, wire, rawJSON := openRouterUsageCard(t, openRouterUsageDaemon(metaDir, store))
		if entry.OpenRouter == nil || entry.OpenRouter.TotalInputTokens != 2494 ||
			entry.OpenRouter.TotalOutputTokens != 726 ||
			!openRouterUsageNear(entry.OpenRouter.TotalCostUSD, 0.375+0.05+deepKnownUSD+0.010025+0.75) ||
			len(entry.OpenRouter.Models) != 3 || entry.OpenRouter.Models[0].Model != openRouterUsageDeepSeekCanonical {
			t.Fatalf("%s: card openrouter view = %+v", label, entry.OpenRouter)
		}
		if strings.Contains(rawJSON, "client-b") || strings.Contains(rawJSON, "gpt-5.4-openai-secret") {
			t.Fatalf("%s: OpenAI account leaked into OpenRouter payload: %s", label, rawJSON)
		}
		for _, field := range []string{`"costSources"`, `"legacyCostUsd"`, `"legacyTokens"`, `"harnesses"`, `"pricing_catalog_estimate"`} {
			if !strings.Contains(rawJSON, field) {
				t.Fatalf("%s: additive card field %s missing: %s", label, field, rawJSON)
			}
		}

		// History JSON: three 3h buckets for the same model/window, parity with
		// lifetime rows, plus untouched OpenAI active-account history only.
		if wire.WerkHistory == nil {
			t.Fatalf("%s: missing werkHistory", label)
		}
		histOR := make([]werkModelBucketView, 0, 3)
		var openAIHistory bool
		for _, b := range wire.WerkHistory.ModelBuckets {
			switch b.Provider {
			case "openrouter":
				histOR = append(histOR, b)
			case "openai":
				if b.Model == "gpt-5.4-openai-secret" {
					t.Fatalf("%s: inactive OpenAI account leaked into history: %+v", label, b)
				}
				if b.Model == "gpt-5.4-openai-active" && b.InputTokens == 77 && b.OutputTokens == 7 &&
					openRouterUsageNear(b.CostUSD, 0.2) && !b.CostSources.any() && b.Requests == 1 {
					openAIHistory = true
				}
			}
		}
		if len(histOR) != 3 || !openAIHistory {
			t.Fatalf("%s: history openrouter=%+v openAI=%v", label, histOR, openAIHistory)
		}
		histDS := openRouterUsageBucket(t, histOR, bucket, openRouterUsageDeepSeekCanonical)
		if histDS.Tokens != ds.Tokens || histDS.InputTokens != ds.InputTokens || histDS.OutputTokens != ds.OutputTokens ||
			histDS.CachedTokens != ds.CachedTokens || histDS.CacheWriteTokens != ds.CacheWriteTokens ||
			histDS.Requests != ds.Requests || histDS.LegacyTokens != ds.LegacyTokens ||
			!openRouterUsageNear(histDS.CostUSD, ds.CostUSD) ||
			!usageCostShareEqual(histDS.CostSources.ProviderActual, ds.CostSources.ProviderActual) ||
			!usageCostShareEqual(histDS.CostSources.PricingCatalogEstimate, ds.CostSources.PricingCatalogEstimate) {
			t.Fatalf("%s: history deepseek parity = %+v vs %+v", label, histDS, ds)
		}
		histPartial := openRouterUsageBucket(t, histOR, bucket, openRouterUsagePartialCanonical)
		if histPartial.Tokens != 1900 || histPartial.UnpricedTokens != 300 ||
			!openRouterUsageNear(histPartial.CostUSD, partialUSD) {
			t.Fatalf("%s: history partial = %+v", label, histPartial)
		}
		histUnmatched := openRouterUsageBucket(t, histOR, bucket, openRouterUsageUnmatchedCanonical)
		if histUnmatched.Tokens != 60 || histUnmatched.UnpricedTokens != 60 ||
			!openRouterUsageNear(histUnmatched.CostUSD, 0) {
			t.Fatalf("%s: history unmatched = %+v", label, histUnmatched)
		}

		// Token matrix: admitted events count once, legacy rows stay out of
		// provider-verified token coverage, and each token contributes once.
		view := store.tokenMatrixView(nil, now)
		if view == nil {
			t.Fatalf("%s: missing token matrix", label)
		}
		piWant := tokenMatrixTotals{
			CostSources: usageCostSources{
				ProviderActual:         usageCostSource{USD: 0.25, Tokens: 210, Events: 2},
				PiEstimate:             usageCostSource{USD: 0.05, Tokens: 40, Events: 1},
				PricingCatalogEstimate: usageCostSource{USD: piDeepUSD + partialUSD, Tokens: 1780},
			},
			PricedUSD: 0.25 + 0.05 + piDeepUSD + partialUSD, PricedTokens: 2030,
			UnpricedTokens: 360, UnmatchedModelRows: 1,
			Input: 1270, Output: 595, CacheRead: 161, CacheWrite: 364, Turns: 6,
		}
		assertUsageCostTotals(t, label+" pi-rpc token matrix", view.Harnesses["pi-rpc"].Totals35d, piWant)
		werkWant := tokenMatrixTotals{
			CostSources: usageCostSources{
				ProviderActual:         usageCostSource{USD: 0.125, Tokens: 90, Events: 2},
				PricingCatalogEstimate: usageCostSource{USD: werkDeepUSD, Tokens: 12},
			},
			PricedUSD: 0.125 + werkDeepUSD, PricedTokens: 102,
			Input: 49, Output: 31, CacheRead: 14, CacheWrite: 8, Turns: 3,
		}
		assertUsageCostTotals(t, label+" werk token matrix", view.Harnesses["werk"].Totals35d, werkWant)

		// Direct telemetry sees only session-bound events; no-session Werk and
		// unmatched Pi events still count in the ledger/card/history above.
		tel := openRouterUsageTelemetry(t, openRouterUsageDaemon(metaDir, store), telemetryCustom(now-60000, now))
		telWant := tokenMatrixTotals{
			CostSources: usageCostSources{
				ProviderActual:         usageCostSource{USD: 0.25, Tokens: 210, Events: 2},
				PiEstimate:             usageCostSource{USD: 0.05, Tokens: 40, Events: 1},
				PricingCatalogEstimate: usageCostSource{USD: piDeepUSD + partialUSD, Tokens: 1780},
			},
			PricedUSD: 0.25 + 0.05 + piDeepUSD + partialUSD, PricedTokens: 2030, UnpricedTokens: 300,
			Input: 1230, Output: 585, CacheRead: 156, CacheWrite: 359, Turns: 5,
		}
		if len(tel.Harnesses) != 1 {
			t.Fatalf("%s: telemetry harnesses = %+v", label, tel.Harnesses)
		}
		assertUsageCostTotals(t, label+" direct telemetry", tel.Harnesses["pi-rpc"].Totals, telWant)

		// OpenAI compatibility rows remain isolated and unchanged.
		oaRows, oaIn, oaOut, oaCost, _ := store.werkModelRowsLocked("openai", true, "client-a", true)
		if len(oaRows) != 1 || oaRows[0].Model != "gpt-5.4-openai-active" ||
			oaIn != 77 || oaOut != 7 || !openRouterUsageNear(oaCost, 0.2) {
			t.Fatalf("%s: OpenAI rows changed = %+v (%d/%d/%v)", label, oaRows, oaIn, oaOut, oaCost)
		}
	}

	check("pending-ram", s, meta.Dir())

	// Flush both pipelines and reopen real SQLite. The reopened projection must
	// match RAM, replay must remain idempotent, and credentials remain untouched.
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.flushWerkUsage(ctx); err != nil {
		t.Fatal(err)
	}
	dir := meta.Dir()
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, dir, wsmeta.Options{})
	snap, err := meta2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta2, snap,
		planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce = time.Hour
	s2.werkFlushDebounce = time.Hour
	s2.werkOpenAIClientID = "client-a"
	s2.pricing = openRouterUsagePricingManager(t, meta2)
	t.Cleanup(func() { s2.close(context.Background()) })
	check("flushed-reopened", s2, dir)

	// Replay every identity after restart: no double count.
	for _, ev := range events {
		s2.recordTokenUsage(ev)
	}
	check("replayed-after-restart", s2, dir)
}

func TestOpenRouterUsageExplicitPrefixVendorlessSlugRemainsUnmatched(t *testing.T) {
	s, _, clock := usageCostStoreFixture(t, wsmeta.Options{})
	at := clock.Load() - 1000
	event := usageCostPiDelta("evt-red-slug", "reply-red", "message", at, 1000, 0, 0, false)
	event.Model = "openrouter/gpt-5"
	event.Cost = wsmeta.ReportedCost{}
	s.recordTokenUsage(event)

	// Shared catalog treats the explicit OpenRouter prefix as a vendor/slug
	// identity and refuses a vendorless slug; the missing-cost event must stay
	// unmatched with all tokens unpriced.
	if e := wspricing.Builtin().Estimate("openrouter/gpt-5", wspricing.Tokens{Input: 1000}); e.Matched || e.PricedTokens != 0 || e.UnpricedTokens != 1000 {
		t.Fatalf("catalog exact identity precondition = %+v", e)
	}
	rows, _, _, _, _ := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
	var row werkModelUsageRow
	found := false
	for _, r := range rows {
		if r.Model == "gpt-5" || r.Model == "openrouter/gpt-5" {
			row, found = r, true
		}
	}
	if !found {
		t.Fatalf("missing explicit prefix row: %+v", rows)
	}
	if row.Tokens != 1000 || row.UnpricedTokens != 1000 || row.InputTokens != 1000 ||
		row.CostSources.PricingCatalogEstimate.present() {
		t.Fatalf("vendorless OpenRouter slug was priced: %+v", row)
	}
	if row.CostUSD != 0 || row.CostSources.PricingCatalogEstimate.present() || !usageCostShareEqual(row.CostSources.PricingCatalogEstimate, usageCostSource{}) {
		t.Fatalf("vendorless OpenRouter slug gained catalog dollars: %+v sources=%+v", row, row.CostSources)
	}
	hist := s.openRouterUnifiedHistoryLocked(s.pricingCatalog(), 0)
	var histRow werkModelBucketView
	histFound := false
	for _, b := range hist {
		if b.Model == "gpt-5" || b.Model == "openrouter/gpt-5" {
			histRow, histFound = b, true
		}
	}
	if !histFound || histRow.Tokens != 1000 || histRow.UnpricedTokens != 1000 ||
		histRow.CostUSD != 0 || histRow.CostSources.PricingCatalogEstimate.present() {
		t.Fatalf("vendorless history bucket was priced: %+v", histRow)
	}
}

func TestOpenRouterUsageCachedRateSnapshotsDoNotMutateLedger(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	now, at := clock.Load(), clock.Load()-1000
	openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
	s.pricing = openRouterUsagePricingManager(t, meta)

	event := usageCostPiDelta("evt-rate", "reply-rate", "message", at, 1_000_000, 1_000_000, 0, false)
	event.Model = openRouterUsageDeepSeekModel
	event.Cost = wsmeta.ReportedCost{}
	s.recordTokenUsage(event)

	rows, _, _, _, _ := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
	row := openRouterUsageRow(t, rows, openRouterUsageDeepSeekCanonical)
	if !openRouterUsageNear(row.CostUSD, 1.37) || row.UnpricedTokens != 0 || row.Tokens != 2_000_000 ||
		!usageCostShareEqual(row.CostSources.PricingCatalogEstimate, usageCostSource{USD: 1.37, Tokens: 2_000_000}) ||
		row.InputSource != wspricing.SourceOpenRouter || row.OutputSource != wspricing.SourceOpenRouter ||
		row.CacheReadSource != wspricing.SourceOpenRouter || row.CacheWriteSource != wspricing.SourceOpenRouter {
		t.Fatalf("DeepSeek cached rate A row = %+v", row)
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	before, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var beforeLife *wsmeta.HarnessTokenUsageBucket
	for i := range before.OpenRouterUsage {
		if b := before.OpenRouterUsage[i]; b.BucketStart == 0 && b.Harness == wsmeta.HarnessPiRPC && b.Model == openRouterUsageDeepSeekCanonical {
			cp := b
			beforeLife = &cp
		}
	}
	if beforeLife == nil || beforeLife.InputTokens != 1_000_000 || beforeLife.OutputTokens != 1_000_000 ||
		beforeLife.Turns != 1 || beforeLife.Attribution != (wsmeta.CostAttribution{}) {
		t.Fatalf("ledger lifetime before rate change = %+v", before.OpenRouterUsage)
	}

	// A newer cached OpenRouter snapshot changes only pricing; ledger snapshots
	// and stored event fields stay byte-for-byte in the usage domain.
	rateB := `{"data":[{"id":"deepseek/deepseek-v4.1-flash-1214","pricing":{"prompt":"0.000001","completion":"0.000002","input_cache_read":"0","input_cache_write":"0"}}]}`
	openRouterUsageSavePrice(t, ctx, meta, rateB, "2026-12-10T13:00:00Z")
	after, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.OpenRouterUsage) != len(before.OpenRouterUsage) {
		t.Fatalf("pricing cache write changed ledger rows: %d -> %d", len(before.OpenRouterUsage), len(after.OpenRouterUsage))
	}
	for i := range before.OpenRouterUsage {
		if before.OpenRouterUsage[i] != after.OpenRouterUsage[i] {
			t.Fatalf("pricing cache write mutated ledger snapshot row %d: %+v -> %+v", i, before.OpenRouterUsage[i], after.OpenRouterUsage[i])
		}
	}

	dir := meta.Dir()
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	meta2 := usageCostReopenMeta(t, dir, wsmeta.Options{})
	snap, err := meta2.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta2, snap,
		planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(now) }})
	if err != nil {
		t.Fatal(err)
	}
	s2.tokenFlushDebounce = time.Hour
	s2.pricing = openRouterUsagePricingManager(t, meta2)
	t.Cleanup(func() { s2.close(context.Background()) })
	rows2, _, _, _, _ := s2.openRouterUnifiedModelsLocked(s2.pricingCatalog())
	row2 := openRouterUsageRow(t, rows2, openRouterUsageDeepSeekCanonical)
	if !openRouterUsageNear(row2.CostUSD, 3.0) ||
		row2.UnpricedTokens != 0 || row2.Tokens != 2_000_000 ||
		!usageCostShareEqual(row2.CostSources.PricingCatalogEstimate, usageCostSource{USD: 3.0, Tokens: 2_000_000}) ||
		row2.CostSources.ProviderActual.present() || row2.CostSources.PiEstimate.present() {
		t.Fatalf("DeepSeek cached rate B projection = %+v", row2)
	}
	if s2.pricingCatalog().Metadata().OpenRouterAsOf != "2026-12-10T13:00:00Z" {
		t.Fatalf("catalog metadata = %+v", s2.pricingCatalog().Metadata())
	}
}

func TestOpenRouterUsageFlushRetryAndRollbackStayConsistent(t *testing.T) {
	ctx := context.Background()

	t.Run("transient fault restores pending and retry commits once", func(t *testing.T) {
		var reject atomic.Bool
		s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{Fault: func(stage string) error {
			if stage == "before-commit" && reject.Load() {
				return errors.New("injected openrouter flush fault")
			}
			return nil
		}})
		now, at := clock.Load(), clock.Load()-1000
		openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
		s.pricing = openRouterUsagePricingManager(t, meta)

		pi := usageCostPiDelta("evt-retry-pi", "reply-retry", "message", at, 100, 20, 0.5, true)
		pi.Model = openRouterUsageDeepSeekModel
		werk := HarnessTokenUsageDelta{
			Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical, ReasoningTokens: 3},
			Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
			Model: openRouterUsageDeepSeekModel, Input: 30, Output: 20, Turns: 1,
			SourceEventTokenUsage: true, EventID: "evt-retry-werk",
			Cost: wsmeta.ReportedCost{Total: usageCostF(0.25), TotalFromProvider: usageCostB(true)},
		}
		s.recordTokenUsage(pi)
		s.recordTokenUsage(werk)
		wantBefore := openRouterUsageRow(t, func() []werkModelUsageRow {
			rows, _, _, _, _ := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
			return rows
		}(), openRouterUsageDeepSeekCanonical)
		if !openRouterUsageNear(wantBefore.CostUSD, 0.75) || wantBefore.Tokens != 170 ||
			!usageCostShareEqual(wantBefore.CostSources.ProviderActual, usageCostSource{USD: 0.75, Tokens: 170, Events: 2}) {
			t.Fatalf("optimistic retry row = %+v", wantBefore)
		}
		reject.Store(true)
		if err := s.flushTokenUsage(ctx); err == nil {
			t.Fatal("expected injected flush error")
		}
		s.mu.Lock()
		pending := len(s.costPending)
		inFlight := len(s.costInFlight)
		s.mu.Unlock()
		if pending != 2 || inFlight != 0 {
			t.Fatalf("pending/in-flight after fault = %d/%d, want 2/0", pending, inFlight)
		}
		// Replay during pending fault must not duplicate pending or RAM.
		s.recordTokenUsage(pi)
		s.recordTokenUsage(werk)
		rows, _, _, _, _ := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
		row := openRouterUsageRow(t, rows, openRouterUsageDeepSeekCanonical)
		if row.Tokens != wantBefore.Tokens || !openRouterUsageNear(row.CostUSD, wantBefore.CostUSD) ||
			!usageCostShareEqual(row.CostSources.ProviderActual, wantBefore.CostSources.ProviderActual) {
			t.Fatalf("fault replay changed row = %+v", row)
		}
		reject.Store(false)
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		snap, err := meta.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var storedTurns, storedIn, storedOut int64
		var storedProvider usageCostSource
		for _, b := range snap.OpenRouterUsage {
			if b.BucketStart != 0 || b.Model != openRouterUsageDeepSeekCanonical {
				continue
			}
			storedTurns += b.Turns
			storedIn += b.InputTokens
			storedOut += b.OutputTokens
			s := usageCostAttributionSources(b.Attribution)
			storedProvider.add(s.ProviderActual)
		}
		if storedTurns != 2 || storedIn != 130 || storedOut != 40 ||
			!usageCostShareEqual(storedProvider, usageCostSource{USD: 0.75, Tokens: 170, Events: 2}) {
			t.Fatalf("stored retried OpenRouter rows = %+v", snap.OpenRouterUsage)
		}
		// Replay after commit must remain idempotent.
		s.recordTokenUsage(pi)
		s.recordTokenUsage(werk)
		rows, _, _, _, _ = s.openRouterUnifiedModelsLocked(s.pricingCatalog())
		row = openRouterUsageRow(t, rows, openRouterUsageDeepSeekCanonical)
		if row.Tokens != wantBefore.Tokens || !openRouterUsageNear(row.CostUSD, wantBefore.CostUSD) {
			t.Fatalf("post-commit replay changed row = %+v", row)
		}
		_ = now
	})

	t.Run("unaccepted ledger duplicate rolls back optimistic projection", func(t *testing.T) {
		s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
		at := clock.Load() - 1000
		openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
		s.pricing = openRouterUsagePricingManager(t, meta)
		event := usageCostPiDelta("evt-rollback", "reply-rollback", "message", at, 100, 20, 0.4, true)
		event.Model = openRouterUsageDeepSeekModel
		s.recordTokenUsage(event)
		s.mu.Lock()
		raw, ok := s.costPending["evt-rollback"]
		s.mu.Unlock()
		if !ok {
			t.Fatal("event did not enter pending before rollback test")
		}
		// Another writer admits the same identity first; the dashboard flush must
		// reject its duplicate and roll back the optimistic RAM projection.
		if err := meta.FlushHarnessTokenUsage(ctx, wsmeta.HarnessTokenUsageFlush{
			CostEvents: []wsmeta.HarnessCostEvent{raw.event},
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		rows, _, _, _, _ := s.openRouterUnifiedModelsLocked(s.pricingCatalog())
		if len(rows) != 0 {
			t.Fatalf("rollback left optimistic OpenRouter rows: %+v", rows)
		}
		s.mu.Lock()
		if len(s.costPending) != 0 || len(s.costInFlight) != 0 || len(s.openRouterUsage) != 0 {
			t.Fatalf("rollback state pending=%d inFlight=%d openrouter=%d", len(s.costPending), len(s.costInFlight), len(s.openRouterUsage))
		}
		s.mu.Unlock()
		dir := meta.Dir()
		s.close(ctx)
		if err := meta.Close(); err != nil {
			t.Fatal(err)
		}
		meta2 := usageCostReopenMeta(t, dir, wsmeta.Options{})
		snap, err := meta2.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta2, snap,
			planUsageStoreOptions{now: func() time.Time { return time.UnixMilli(clock.Load()) }})
		if err != nil {
			t.Fatal(err)
		}
		s2.tokenFlushDebounce = time.Hour
		s2.pricing = openRouterUsagePricingManager(t, meta2)
		t.Cleanup(func() { s2.close(context.Background()) })
		rows2, _, _, _, _ := s2.openRouterUnifiedModelsLocked(s2.pricingCatalog())
		row := openRouterUsageRow(t, rows2, openRouterUsageDeepSeekCanonical)
		if row.Tokens != 120 || !openRouterUsageNear(row.CostUSD, 0.4) || row.Requests != 1 ||
			!usageCostShareEqual(row.CostSources.ProviderActual, usageCostSource{USD: 0.4, Tokens: 120, Events: 1}) {
			t.Fatalf("reopened externally admitted row = %+v", row)
		}
	})
}

func TestOpenRouterUsageWerkCompatibilityPruneGuards(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC)
	nowMs := now.UnixMilli()
	day := wsmeta.FloorUTCDayStart(nowMs)
	oldDay := day - 181*wsmeta.UsageDayMs
	oldRoot := filepath.Clean("/history/werk-old")
	recentRoot := filepath.Clean("/history/werk-recent")
	oldBucketStart := wsmeta.FloorWerkBucketStart(nowMs - 20*24*time.Hour.Milliseconds())
	recentBucketStart := wsmeta.FloorWerkBucketStart(nowMs - 2*time.Hour.Milliseconds())
	hasWorkspace := func(rows []wsmeta.UsageProjectWorkspace, root string) bool {
		for _, row := range rows {
			if row.ProjectRoot == root {
				return true
			}
		}
		return false
	}
	snapshotWorkspaces := func(snap *wsmeta.Snapshot) []wsmeta.UsageProjectWorkspace {
		out := make([]wsmeta.UsageProjectWorkspace, 0, len(snap.UsageProjectWorkspaces))
		for _, row := range snap.UsageProjectWorkspaces {
			out = append(out, row)
		}
		return out
	}
	hasWerkDailyKey := func(rows []wsmeta.WerkModelUsageDaily, key wsmeta.WerkModelUsageDailyKey) bool {
		for _, row := range rows {
			if row.Key() == key {
				return true
			}
		}
		return false
	}

	t.Run("pi-only flush preserves werk retention while pruning openrouter detail", func(t *testing.T) {
		meta := openUsageDailyMeta(t, wsmeta.Options{})
		oldPiTs := nowMs - 20*24*time.Hour.Milliseconds()
		oldPiBucket := wsmeta.FloorWerkBucketStart(oldPiTs)
		if oldPiBucket <= 0 {
			t.Fatalf("invalid old openrouter bucket %d", oldPiBucket)
		}
		oldPi := wsmeta.HarnessCostEvent{
			SessionTokenUsageTurn: wsmeta.SessionTokenUsageTurn{
				EventID: "seed-old-pi", TsMs: oldPiTs, Harness: wsmeta.HarnessPiRPC,
				Model: "openrouter/old-model", InputTokens: 10, OutputTokens: 5, Turns: 1,
			},
			Provider: wsmeta.ProviderOpenRouter, EventKind: "message",
			Cost: wsmeta.ReportedCost{Total: usageCostF(0.1), TotalFromProvider: usageCostB(true)},
		}
		if err := meta.FlushHarnessTokenUsage(ctx, wsmeta.HarnessTokenUsageFlush{CostEvents: []wsmeta.HarnessCostEvent{oldPi}}); err != nil {
			t.Fatal(err)
		}
		oldDaily := wsmeta.WerkModelUsageDaily{DayStart: oldDay, Provider: "openrouter", Model: "legacy-old", ProjectRoot: oldRoot, Requests: 1, InputTokens: 5, UpdatedAt: oldDay}
		recentDaily := wsmeta.WerkModelUsageDaily{DayStart: day, Provider: "openrouter", Model: "legacy-new", ProjectRoot: recentRoot, Requests: 1, InputTokens: 5, UpdatedAt: nowMs}
		oldBucket := wsmeta.WerkModelUsageBucket{BucketStart: oldBucketStart, Provider: "openrouter", Model: "legacy-old", Requests: 1, InputTokens: 5, UpdatedAt: oldBucketStart}
		recentBucket := wsmeta.WerkModelUsageBucket{BucketStart: recentBucketStart, Provider: "openrouter", Model: "legacy-new", Requests: 1, InputTokens: 5, UpdatedAt: recentBucketStart}
		if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil,
			[]wsmeta.WerkModelUsageBucket{oldBucket, recentBucket}, 0,
			[]wsmeta.WerkModelUsageDaily{oldDaily, recentDaily}, 0,
			[]wsmeta.UsageProjectWorkspace{
				{ProjectRoot: oldRoot, Workspace: "/repo/old", UpdatedAt: nowMs},
				{ProjectRoot: recentRoot, Workspace: "/repo/recent", UpdatedAt: nowMs},
			}); err != nil {
			t.Fatal(err)
		}
		s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
		s.mu.Lock()
		_, oldDetailPresent := s.openRouterUsage[openRouterUsageKey{BucketStart: oldPiBucket, Harness: wsmeta.HarnessPiRPC, Model: "old-model"}]
		_, oldLifePresent := s.openRouterUsage[openRouterUsageKey{Harness: wsmeta.HarnessPiRPC, Model: "old-model"}]
		s.mu.Unlock()
		if !oldDetailPresent || !oldLifePresent {
			t.Fatalf("seeded openrouter RAM detail/lifetime missing detail=%v life=%v", oldDetailPresent, oldLifePresent)
		}

		pi := usageCostPiDelta("evt-pi-now", "reply-pi-now", "message", nowMs, 10, 5, 0.2, true)
		pi.ProjectRoot, pi.Model = "/proj/pi-now", "openrouter/new-model"
		s.recordTokenUsage(pi)
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		snap := usageDailyMetaSnapshot(t, meta)
		if !hasWerkDailyKey(s.WerkModelUsageDaily(0), oldDaily.Key()) || !hasWerkDailyKey(s.WerkModelUsageDaily(0), recentDaily.Key()) {
			t.Fatalf("pi-only flush pruned werk daily RAM: %+v", s.WerkModelUsageDaily(0))
		}
		if _, ok := snap.WerkModelUsageDaily[oldDaily.Key()]; !ok {
			t.Fatalf("pi-only flush pruned werk daily SQLite: %+v", snap.WerkModelUsageDaily)
		}
		if _, ok := snap.WerkModelUsageDaily[recentDaily.Key()]; !ok {
			t.Fatalf("pi-only flush lost recent werk daily SQLite: %+v", snap.WerkModelUsageDaily)
		}
		if !hasWorkspace(s.UsageProjectWorkspaces(), oldRoot) || !hasWorkspace(s.UsageProjectWorkspaces(), recentRoot) ||
			!hasWorkspace(snapshotWorkspaces(snap), oldRoot) {
			t.Fatalf("pi-only flush pruned werk workspace roots RAM=%+v SQLite=%+v", s.UsageProjectWorkspaces(), snap.UsageProjectWorkspaces)
		}
		if _, ok := snap.WerkModelUsageBuckets[oldBucket.Key()]; !ok {
			t.Fatalf("pi-only flush pruned legacy werk bucket SQLite: %+v", snap.WerkModelUsageBuckets)
		}
		if _, ok := snap.WerkModelUsageBuckets[recentBucket.Key()]; !ok {
			t.Fatalf("pi-only flush lost recent werk bucket SQLite: %+v", snap.WerkModelUsageBuckets)
		}
		s.mu.Lock()
		_, oldBucketRAM := s.werkBuckets[oldBucket.Key()]
		_, recentBucketRAM := s.werkBuckets[recentBucket.Key()]
		_, oldDetailAfter := s.openRouterUsage[openRouterUsageKey{BucketStart: oldPiBucket, Harness: wsmeta.HarnessPiRPC, Model: "old-model"}]
		_, oldLifeAfter := s.openRouterUsage[openRouterUsageKey{Harness: wsmeta.HarnessPiRPC, Model: "old-model"}]
		_, newDetailAfter := s.openRouterUsage[openRouterUsageKey{BucketStart: wsmeta.FloorWerkBucketStart(nowMs), Harness: wsmeta.HarnessPiRPC, Model: "new-model"}]
		s.mu.Unlock()
		if !oldBucketRAM || !recentBucketRAM {
			t.Fatalf("pi-only flush pruned legacy werk buckets RAM old=%v recent=%v", oldBucketRAM, recentBucketRAM)
		}
		if oldDetailAfter || !oldLifeAfter || !newDetailAfter {
			t.Fatalf("openrouter RAM cutoff detailOld=%v lifeOld=%v detailNew=%v", oldDetailAfter, oldLifeAfter, newDetailAfter)
		}

		werk := HarnessTokenUsageDelta{
			Werk:     &wsmeta.WerkUsageDetail{Model: "vendor/werk-model"},
			Provider: wsmeta.ProviderOpenRouter, EventKind: "werk_message", AtMs: nowMs, Harness: wsmeta.HarnessWerk,
			Model: "openrouter/vendor/werk-model", Input: 10, Output: 5, Turns: 1,
			SourceEventTokenUsage: true, EventID: "evt-werk-now",
			Cost: wsmeta.ReportedCost{Total: usageCostF(0.25), TotalFromProvider: usageCostB(true)},
		}
		s.recordTokenUsage(werk)
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		snap = usageDailyMetaSnapshot(t, meta)
		if hasWerkDailyKey(s.WerkModelUsageDaily(0), oldDaily.Key()) || !hasWerkDailyKey(s.WerkModelUsageDaily(0), recentDaily.Key()) {
			t.Fatalf("admitted werk flush daily RAM old kept or recent lost: %+v", s.WerkModelUsageDaily(0))
		}
		if _, ok := snap.WerkModelUsageDaily[oldDaily.Key()]; ok {
			t.Fatalf("admitted werk flush kept expired daily SQLite: %+v", snap.WerkModelUsageDaily)
		}
		if _, ok := snap.WerkModelUsageBuckets[oldBucket.Key()]; ok {
			t.Fatalf("admitted werk flush kept expired bucket SQLite: %+v", snap.WerkModelUsageBuckets)
		}
		s.mu.Lock()
		_, oldBucketAfter := s.werkBuckets[oldBucket.Key()]
		_, recentBucketAfter := s.werkBuckets[recentBucket.Key()]
		s.mu.Unlock()
		if oldBucketAfter || !recentBucketAfter {
			t.Fatalf("admitted werk flush RAM buckets old=%v recent=%v", oldBucketAfter, recentBucketAfter)
		}
		if hasWorkspace(s.UsageProjectWorkspaces(), oldRoot) {
			t.Fatalf("admitted werk flush kept expired workspace root RAM: %+v", s.UsageProjectWorkspaces())
		}
		if _, ok := snap.UsageProjectWorkspaces[oldRoot]; ok {
			t.Fatalf("admitted werk flush kept expired workspace root SQLite: %+v", snap.UsageProjectWorkspaces)
		}
	})

	t.Run("duplicate werk replay is a no-op and next admitted werk flush prunes both stores", func(t *testing.T) {
		meta := openUsageDailyMeta(t, wsmeta.Options{})
		oldDaily := wsmeta.WerkModelUsageDaily{DayStart: oldDay, Provider: "openrouter", Model: "legacy-old", ProjectRoot: oldRoot, Requests: 1, InputTokens: 5, UpdatedAt: oldDay}
		if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0,
			[]wsmeta.WerkModelUsageDaily{oldDaily}, 0,
			[]wsmeta.UsageProjectWorkspace{{ProjectRoot: oldRoot, Workspace: "/repo/old", UpdatedAt: nowMs}}); err != nil {
			t.Fatal(err)
		}
		s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
		werk := HarnessTokenUsageDelta{
			Werk:     &wsmeta.WerkUsageDetail{Model: "vendor/dup-model"},
			Provider: wsmeta.ProviderOpenRouter, EventKind: "werk_message", AtMs: nowMs, Harness: wsmeta.HarnessWerk,
			Model: "openrouter/vendor/dup-model", ProjectRoot: "/proj/werk-dup", Input: 10, Output: 5, Turns: 1,
			SourceEventTokenUsage: true, EventID: "evt-werk-dup",
			Cost: wsmeta.ReportedCost{Total: usageCostF(0.25), TotalFromProvider: usageCostB(true)},
		}
		s.recordTokenUsage(werk)
		s.mu.Lock()
		pending, ok := s.costPending["evt-werk-dup"]
		s.mu.Unlock()
		if !ok {
			t.Fatal("werk event did not enter pending before duplicate test")
		}
		if err := meta.FlushHarnessTokenUsage(ctx, wsmeta.HarnessTokenUsageFlush{CostEvents: []wsmeta.HarnessCostEvent{pending.event}}); err != nil {
			t.Fatal(err)
		}
		oldBucket := wsmeta.WerkModelUsageBucket{BucketStart: oldBucketStart, Provider: "openrouter", Model: "legacy-old", Requests: 1, InputTokens: 5, UpdatedAt: oldBucketStart}
		if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, []wsmeta.WerkModelUsageBucket{oldBucket}, 0, nil, 0, nil); err != nil {
			t.Fatal(err)
		}
		s.mu.Lock()
		if s.werkBuckets == nil {
			s.werkBuckets = map[wsmeta.WerkModelUsageBucketKey]wsmeta.WerkModelUsageBucket{}
		}
		s.werkBuckets[oldBucket.Key()] = oldBucket
		s.mu.Unlock()

		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		snap := usageDailyMetaSnapshot(t, meta)
		if !hasWerkDailyKey(s.WerkModelUsageDaily(0), oldDaily.Key()) {
			t.Fatalf("duplicate werk replay pruned daily RAM: %+v", s.WerkModelUsageDaily(0))
		}
		if _, ok := snap.WerkModelUsageDaily[oldDaily.Key()]; !ok {
			t.Fatalf("duplicate werk replay pruned daily SQLite: %+v", snap.WerkModelUsageDaily)
		}
		if _, ok := snap.WerkModelUsageBuckets[oldBucket.Key()]; !ok {
			t.Fatalf("duplicate werk replay pruned bucket SQLite: %+v", snap.WerkModelUsageBuckets)
		}
		s.mu.Lock()
		_, oldBucketRAM := s.werkBuckets[oldBucket.Key()]
		werkBucketsRAM := len(s.werkBuckets)
		s.mu.Unlock()
		if !oldBucketRAM {
			t.Fatalf("duplicate werk replay pruned bucket RAM: %d buckets", werkBucketsRAM)
		}
		if !hasWorkspace(s.UsageProjectWorkspaces(), oldRoot) || !hasWorkspace(snapshotWorkspaces(snap), oldRoot) {
			t.Fatalf("duplicate werk replay pruned workspace RAM=%+v SQLite=%+v", s.UsageProjectWorkspaces(), snap.UsageProjectWorkspaces)
		}

		next := HarnessTokenUsageDelta{
			Werk:     &wsmeta.WerkUsageDetail{Model: "vendor/next-model"},
			Provider: wsmeta.ProviderOpenRouter, EventKind: "werk_message", AtMs: nowMs, Harness: wsmeta.HarnessWerk,
			Model: "openrouter/vendor/next-model", ProjectRoot: recentRoot, Input: 10, Output: 5, Turns: 1,
			SourceEventTokenUsage: true, EventID: "evt-werk-next",
			Cost: wsmeta.ReportedCost{Total: usageCostF(0.25), TotalFromProvider: usageCostB(true)},
		}
		s.recordTokenUsage(next)
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
		snap = usageDailyMetaSnapshot(t, meta)
		if hasWerkDailyKey(s.WerkModelUsageDaily(0), oldDaily.Key()) {
			t.Fatalf("admitted werk flush kept expired daily RAM: %+v", s.WerkModelUsageDaily(0))
		}
		if _, ok := snap.WerkModelUsageDaily[oldDaily.Key()]; ok {
			t.Fatalf("admitted werk flush kept expired daily SQLite: %+v", snap.WerkModelUsageDaily)
		}
		if _, ok := snap.WerkModelUsageBuckets[oldBucket.Key()]; ok {
			t.Fatalf("admitted werk flush kept expired bucket SQLite: %+v", snap.WerkModelUsageBuckets)
		}
		s.mu.Lock()
		_, oldBucketAfter := s.werkBuckets[oldBucket.Key()]
		s.mu.Unlock()
		if oldBucketAfter {
			t.Fatalf("admitted werk flush kept expired bucket RAM: %d buckets", len(s.werkBuckets))
		}
		if hasWorkspace(s.UsageProjectWorkspaces(), oldRoot) {
			t.Fatalf("admitted werk flush kept expired workspace RAM: %+v", s.UsageProjectWorkspaces())
		}
		if _, ok := snap.UsageProjectWorkspaces[oldRoot]; ok {
			t.Fatalf("admitted werk flush kept expired workspace SQLite: %+v", snap.UsageProjectWorkspaces)
		}
	})
}
