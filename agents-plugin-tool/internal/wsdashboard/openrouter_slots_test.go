package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func openRouterSlotsFixtureFingerprint(seed string) string {
	sum := sha256.Sum256([]byte("wsdashboard-openrouter-slots:" + seed))
	return hex.EncodeToString(sum[:])
}

func openRouterSlotsCosts(t *testing.T, s *planUsageStore, nowMs int64, includeHistory bool) map[string]openRouterUnattributed {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.openRouterCostsLocked(nowMs, includeHistory)
}

func openRouterSlotsHistoryRow(t *testing.T, entry openRouterUnattributed, bucketStart int64, model string) werkModelBucketView {
	t.Helper()
	if entry.History == nil {
		t.Fatal("missing key-scoped history")
	}
	return openRouterUsageBucket(t, entry.History.ModelBuckets, bucketStart, model)
}

func TestOpenRouterCostsRotationSourcesLegacyOverlapAndZero(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	now, at := clock.Load(), clock.Load()-1000
	bucket := wsmeta.FloorWerkBucketStart(at)
	openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
	s.pricing = openRouterUsagePricingManager(t, meta)

	fpOld := openRouterSlotsFixtureFingerprint("old")
	fpNew := openRouterSlotsFixtureFingerprint("new")
	if !wsmeta.ValidOpenRouterFingerprint(fpOld) || !wsmeta.ValidOpenRouterFingerprint(fpNew) || fpOld == fpNew {
		t.Fatalf("fixture fingerprints invalid: %q %q", fpOld, fpNew)
	}

	// Pre-ledger Werk usage and a balance snapshot: the key-scoped cost
	// projection subtracts admitted Werk overlap and excludes balances.
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
		InputTokens: 1000, OutputTokens: 100, CachedTokens: 200, CacheWriteTokens: 50,
		ReasoningTokens: 10, CostUSD: 0.75, At: at,
	})
	s.mu.Lock()
	s.openRouterBuckets = map[int64]wsmeta.OpenRouterBalanceBucket{
		bucket: {BucketStart: bucket, BalanceUSD: 12.5, TotalCredits: 20, TotalUsage: 7.5, UpdatedAt: at},
	}
	s.mu.Unlock()

	oldActual := usageCostPiDelta("evt-old-actual", "reply-old", "message", at, 100, 20, 0.25, true)
	oldActual.Model, oldActual.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpOld
	oldActual.CacheRead, oldActual.CacheWrite = 30, 40

	oldZero := usageCostPiDelta("evt-old-zero", "reply-old", "message", at, 10, 5, 0, true)
	oldZero.Model, oldZero.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpOld
	oldZero.CacheRead, oldZero.CacheWrite = 2, 3

	newEstimate := usageCostPiDelta("evt-new-estimate", "reply-new", "message", at, 20, 10, 0.05, false)
	newEstimate.Model, newEstimate.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpNew
	newEstimate.CacheRead, newEstimate.CacheWrite = 4, 6

	newCatalog := usageCostPiDelta("evt-new-catalog", "reply-new", "message", at, 100, 50, 0, false)
	newCatalog.Model, newCatalog.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpNew
	newCatalog.CacheRead, newCatalog.CacheWrite = 20, 10
	newCatalog.Cost = wsmeta.ReportedCost{}

	legacyPi := usageCostPiDelta("evt-legacy-pi", "reply-legacy", "message", at, 7, 3, 0.07, true)
	legacyPi.Model = openRouterUsageDeepSeekModel

	werkOld := HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical, ReasoningTokens: 7},
		Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
		Model: openRouterUsageDeepSeekModel, Input: 30, Output: 20, CacheRead: 10, CacheWrite: 5, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-werk-old", OpenRouterFingerprint: fpOld,
		Cost: wsmeta.ReportedCost{Total: usageCostF(0.125), TotalFromProvider: usageCostB(true)},
	}
	werkNew := HarnessTokenUsageDelta{
		Werk:     &wsmeta.WerkUsageDetail{Model: openRouterUsageDeepSeekCanonical},
		Provider: "openrouter", EventKind: "werk_message", AtMs: at, Harness: "werk",
		Model: openRouterUsageDeepSeekModel, Input: 12, Output: 8, CacheRead: 3, CacheWrite: 2, Turns: 1,
		SourceEventTokenUsage: true, EventID: "evt-werk-new", OpenRouterFingerprint: fpNew,
		Cost: wsmeta.ReportedCost{Total: usageCostF(0.25), TotalFromProvider: usageCostB(true)},
	}

	for _, ev := range []HarnessTokenUsageDelta{oldActual, oldZero, newEstimate, newCatalog, legacyPi, werkOld, werkNew} {
		s.recordTokenUsage(ev)
	}

	got := openRouterSlotsCosts(t, s, now, true)
	if len(got) != 3 {
		t.Fatalf("projection keys = %+v, want old/new/unattributed", got)
	}
	for _, fp := range []string{fpOld, fpNew, ""} {
		if _, ok := got[fp]; !ok {
			t.Fatalf("missing key projection %q in %+v", fp, got)
		}
	}

	// Rotated old key: provider actual (including explicit zero) and admitted
	// Werk overlap stay isolated on the original identity.
	oldEntry := got[fpOld]
	if len(oldEntry.Usage.Models) != 1 ||
		oldEntry.Usage.TotalInputTokens != 182 || oldEntry.Usage.TotalOutputTokens != 45 ||
		!openRouterUsageNear(oldEntry.Usage.TotalCostUSD, 0.375) {
		t.Fatalf("old key usage = %+v", oldEntry.Usage)
	}
	oldRow := openRouterUsageRow(t, oldEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
	if oldRow.InputTokens != 182 || oldRow.OutputTokens != 45 || oldRow.CachedTokens != 42 ||
		oldRow.CacheWriteTokens != 48 || oldRow.ReasoningTokens != 0 || oldRow.Tokens != 275 ||
		oldRow.Requests != 3 || oldRow.LegacyTokens != 0 || oldRow.LegacyCostUSD != 0 ||
		!openRouterUsageNear(oldRow.CostUSD, 0.375) || oldRow.UnpricedTokens != 0 ||
		!usageCostShareEqual(oldRow.CostSources.ProviderActual, usageCostSource{USD: 0.375, Tokens: 275, Events: 3}) ||
		oldRow.CostSources.PiEstimate.present() || oldRow.CostSources.PricingCatalogEstimate.present() {
		t.Fatalf("old key row = %+v", oldRow)
	}

	// Rotated new key: Pi estimate and catalog estimate remain distinct and
	// never absorb the old key's rows.
	wantNewCatalogUSD := (100*0.27 + 50*1.1) / 1_000_000
	newEntry := got[fpNew]
	if len(newEntry.Usage.Models) != 1 ||
		newEntry.Usage.TotalInputTokens != 159 || newEntry.Usage.TotalOutputTokens != 68 ||
		!openRouterUsageNear(newEntry.Usage.TotalCostUSD, 0.05+0.25+wantNewCatalogUSD) {
		t.Fatalf("new key usage = %+v", newEntry.Usage)
	}
	newRow := openRouterUsageRow(t, newEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
	if newRow.InputTokens != 159 || newRow.OutputTokens != 68 || newRow.CachedTokens != 27 ||
		newRow.CacheWriteTokens != 18 || newRow.ReasoningTokens != 0 || newRow.Tokens != 245 ||
		newRow.Requests != 3 || newRow.LegacyTokens != 0 || newRow.LegacyCostUSD != 0 ||
		!openRouterUsageNear(newRow.CostUSD, 0.05+0.25+wantNewCatalogUSD) || newRow.UnpricedTokens != 0 ||
		!usageCostShareEqual(newRow.CostSources.ProviderActual, usageCostSource{USD: 0.25, Tokens: 25, Events: 1}) ||
		!usageCostShareEqual(newRow.CostSources.PiEstimate, usageCostSource{USD: 0.05, Tokens: 40, Events: 1}) ||
		!usageCostShareEqual(newRow.CostSources.PricingCatalogEstimate, usageCostSource{USD: wantNewCatalogUSD, Tokens: 180}) {
		t.Fatalf("new key row = %+v", newRow)
	}

	// Unattributed key: unfingerprinted admitted usage plus only the residual
	// legacy Werk row after subtracting ALL admitted Werk keys (old + new).
	legacyEntry := got[""]
	if len(legacyEntry.Usage.Models) != 1 ||
		legacyEntry.Usage.TotalInputTokens != 1007 || legacyEntry.Usage.TotalOutputTokens != 103 ||
		!openRouterUsageNear(legacyEntry.Usage.TotalCostUSD, 0.82) {
		t.Fatalf("unattributed usage = %+v", legacyEntry.Usage)
	}
	legacyRow := openRouterUsageRow(t, legacyEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
	if legacyRow.InputTokens != 1007 || legacyRow.OutputTokens != 103 || legacyRow.CachedTokens != 200 ||
		legacyRow.CacheWriteTokens != 50 || legacyRow.ReasoningTokens != 17 || legacyRow.Tokens != 1160 ||
		legacyRow.Requests != 2 || legacyRow.LegacyTokens != 1150 ||
		!openRouterUsageNear(legacyRow.LegacyCostUSD, 0.75) ||
		!openRouterUsageNear(legacyRow.CostUSD, 0.82) ||
		!usageCostShareEqual(legacyRow.CostSources.ProviderActual, usageCostSource{USD: 0.07, Tokens: 10, Events: 1}) ||
		legacyRow.CostSources.PiEstimate.present() || legacyRow.CostSources.PricingCatalogEstimate.present() {
		t.Fatalf("unattributed row = %+v", legacyRow)
	}

	// History keeps the werkHistoryView window shape, excludes balances, and
	// matches each key's lifetime row at the shared 3-hour bucket.
	bucketNow := wsmeta.FloorWerkBucketStart(now)
	windowEnd := bucketNow + wsmeta.WerkUsageBucketMs
	for fp, entry := range got {
		hist := entry.History
		if hist == nil {
			t.Fatalf("%q: missing history", fp)
		}
		if hist.SchemaVersion != 1 || hist.BucketMs != wsmeta.WerkUsageBucketMs ||
			hist.WindowEnd != windowEnd || hist.RetentionDays != wsmeta.WerkUsageRetentionDays ||
			len(hist.BalanceBuckets) != 0 {
			t.Fatalf("%q: history shape = %+v", fp, hist)
		}
		lifetimeRow := openRouterUsageRow(t, entry.Usage.Models, openRouterUsageDeepSeekCanonical)
		histRow := openRouterSlotsHistoryRow(t, entry, bucket, openRouterUsageDeepSeekCanonical)
		if histRow.Tokens != lifetimeRow.Tokens || histRow.InputTokens != lifetimeRow.InputTokens ||
			histRow.OutputTokens != lifetimeRow.OutputTokens || histRow.CachedTokens != lifetimeRow.CachedTokens ||
			histRow.CacheWriteTokens != lifetimeRow.CacheWriteTokens ||
			histRow.ReasoningTokens != lifetimeRow.ReasoningTokens ||
			histRow.Requests != lifetimeRow.Requests || histRow.LegacyTokens != lifetimeRow.LegacyTokens ||
			!openRouterUsageNear(histRow.CostUSD, lifetimeRow.CostUSD) ||
			!openRouterUsageNear(histRow.LegacyCostUSD, lifetimeRow.LegacyCostUSD) ||
			!usageCostShareEqual(histRow.CostSources.ProviderActual, lifetimeRow.CostSources.ProviderActual) ||
			!usageCostShareEqual(histRow.CostSources.PiEstimate, lifetimeRow.CostSources.PiEstimate) ||
			!usageCostShareEqual(histRow.CostSources.PricingCatalogEstimate, lifetimeRow.CostSources.PricingCatalogEstimate) {
			t.Fatalf("%q: history row %+v differs from lifetime %+v", fp, histRow, lifetimeRow)
		}
	}
}

func TestOpenRouterCostsSlotRollbackAndRestart(t *testing.T) {
	ctx := context.Background()

	t.Run("rollback removes only rejected fingerprint", func(t *testing.T) {
		s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
		now, at := clock.Load(), clock.Load()-1000
		openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
		s.pricing = openRouterUsagePricingManager(t, meta)
		fpRollback := openRouterSlotsFixtureFingerprint("rollback")
		fpKeep := openRouterSlotsFixtureFingerprint("keep")

		rollback := usageCostPiDelta("evt-rollback-a", "reply-rb", "message", at, 40, 10, 0.4, true)
		rollback.Model, rollback.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpRollback
		keep := usageCostPiDelta("evt-keep-b", "reply-keep", "message", at, 30, 10, 0.2, true)
		keep.Model, keep.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpKeep
		s.recordTokenUsage(rollback)
		s.recordTokenUsage(keep)
		s.recordWerkUsage(WerkUsageDelta{
			Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
			InputTokens: 100, OutputTokens: 10, CostUSD: 0.5, At: at,
		})

		s.mu.Lock()
		raw, ok := s.costPending["evt-rollback-a"]
		s.mu.Unlock()
		if !ok {
			t.Fatal("rollback event did not enter pending")
		}
		// Another writer admits the same identity first; the dashboard flush
		// rejects its duplicate and rolls back only the optimistic RAM projection.
		if err := meta.FlushHarnessTokenUsage(ctx, wsmeta.HarnessTokenUsageFlush{
			CostEvents: []wsmeta.HarnessCostEvent{raw.event},
		}); err != nil {
			t.Fatal(err)
		}
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}

		got := openRouterSlotsCosts(t, s, now, true)
		if _, ok := got[fpRollback]; ok {
			t.Fatalf("rollback left rejected fingerprint projection: %+v", got[fpRollback])
		}
		if len(got) != 2 {
			t.Fatalf("projection keys after rollback = %+v, want keep + unattributed", got)
		}
		keepEntry, ok := got[fpKeep]
		if !ok || len(keepEntry.Usage.Models) != 1 {
			t.Fatalf("kept fingerprint missing after rollback: %+v", got)
		}
		keepRow := openRouterUsageRow(t, keepEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
		if keepRow.Tokens != 40 || !openRouterUsageNear(keepRow.CostUSD, 0.2) ||
			!usageCostShareEqual(keepRow.CostSources.ProviderActual, usageCostSource{USD: 0.2, Tokens: 40, Events: 1}) {
			t.Fatalf("kept fingerprint row = %+v", keepRow)
		}
		legacyEntry, ok := got[""]
		if !ok || len(legacyEntry.Usage.Models) != 1 {
			t.Fatalf("legacy unattributed missing after rollback: %+v", got)
		}
		legacyRow := openRouterUsageRow(t, legacyEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
		if legacyRow.LegacyTokens != 110 || !openRouterUsageNear(legacyRow.LegacyCostUSD, 0.5) {
			t.Fatalf("legacy row after rollback = %+v", legacyRow)
		}
		s.mu.Lock()
		for k := range s.openRouterUsage {
			if k.Fingerprint == fpRollback {
				s.mu.Unlock()
				t.Fatalf("rollback left RAM row for rejected fingerprint: %+v", k)
			}
		}
		s.mu.Unlock()
	})

	t.Run("RAM and restart preserve key projections", func(t *testing.T) {
		s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
		now, at := clock.Load(), clock.Load()-1000
		openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
		s.pricing = openRouterUsagePricingManager(t, meta)
		fpA := openRouterSlotsFixtureFingerprint("restart-a")
		fpB := openRouterSlotsFixtureFingerprint("restart-b")

		eventA := usageCostPiDelta("evt-keep-a", "reply-a", "message", at, 30, 10, 0.2, true)
		eventA.Model, eventA.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpA
		eventB := usageCostPiDelta("evt-keep-b2", "reply-b", "message", at, 15, 5, 0.1, false)
		eventB.Model, eventB.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpB
		legacy := usageCostPiDelta("evt-keep-legacy", "reply-legacy", "message", at, 5, 1, 0.03, true)
		legacy.Model = openRouterUsageDeepSeekModel
		for _, ev := range []HarnessTokenUsageDelta{eventA, eventB, legacy} {
			s.recordTokenUsage(ev)
		}
		s.recordWerkUsage(WerkUsageDelta{
			Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
			InputTokens: 100, OutputTokens: 10, CostUSD: 0.5, At: at,
		})

		wantRAM := openRouterSlotsCosts(t, s, now, true)
		for _, fp := range []string{fpA, fpB, ""} {
			if _, ok := wantRAM[fp]; !ok {
				t.Fatalf("RAM projection missing %q: %+v", fp, wantRAM)
			}
		}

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
		s2.pricing = openRouterUsagePricingManager(t, meta2)
		t.Cleanup(func() { s2.close(context.Background()) })

		gotReopen := openRouterSlotsCosts(t, s2, now, true)
		if !reflect.DeepEqual(wantRAM, gotReopen) {
			t.Fatalf("reopened projection drifted:\nRAM=%+v\nreopen=%+v", wantRAM, gotReopen)
		}

		// Replay after restart must be idempotent for every fingerprint.
		for _, ev := range []HarnessTokenUsageDelta{eventA, eventB, legacy} {
			s2.recordTokenUsage(ev)
		}
		gotReplay := openRouterSlotsCosts(t, s2, now, true)
		if !reflect.DeepEqual(gotReopen, gotReplay) {
			t.Fatalf("replayed projection drifted:\nbefore=%+v\nafter=%+v", gotReopen, gotReplay)
		}
	})
}

func TestOpenRouterCostsHistoryCutoffWindowAndNoBalances(t *testing.T) {
	ctx := context.Background()
	s, meta, clock := usageCostStoreFixture(t, wsmeta.Options{})
	now, at := clock.Load(), clock.Load()-1000
	openRouterUsageSavePrice(t, ctx, meta, openRouterUsageDeepSeekPricePayload, openRouterUsagePriceAsOf)
	s.pricing = openRouterUsagePricingManager(t, meta)
	fp := openRouterSlotsFixtureFingerprint("cutoff")

	s.mu.Lock()
	s.openRouterBuckets = map[int64]wsmeta.OpenRouterBalanceBucket{
		wsmeta.FloorWerkBucketStart(now): {
			BucketStart: wsmeta.FloorWerkBucketStart(now), BalanceUSD: 99, TotalCredits: 100, TotalUsage: 1, UpdatedAt: now,
		},
	}
	s.mu.Unlock()

	event := usageCostPiDelta("evt-in-window", "reply-in", "message", at, 10, 2, 0.1, true)
	event.Model, event.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fp
	s.recordTokenUsage(event)

	oldAt := now - werkHistoryWindowMs - wsmeta.WerkUsageBucketMs
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
		InputTokens: 100, OutputTokens: 10, CostUSD: 0.5, At: oldAt,
	})

	got := openRouterSlotsCosts(t, s, now, true)
	bucketNow := wsmeta.FloorWerkBucketStart(now)
	windowEnd := bucketNow + wsmeta.WerkUsageBucketMs
	cutoff := windowEnd - werkHistoryWindowMs
	if oldBucket := wsmeta.FloorWerkBucketStart(oldAt); oldBucket <= 0 || oldBucket >= cutoff {
		t.Fatalf("fixture old bucket %d is not before cutoff %d", oldBucket, cutoff)
	}

	fpEntry, ok := got[fp]
	if !ok || fpEntry.History == nil {
		t.Fatalf("in-window key history missing: %+v", got)
	}
	if fpEntry.History.SchemaVersion != 1 || fpEntry.History.BucketMs != wsmeta.WerkUsageBucketMs ||
		fpEntry.History.WindowEnd != windowEnd || fpEntry.History.RetentionDays != wsmeta.WerkUsageRetentionDays ||
		len(fpEntry.History.BalanceBuckets) != 0 {
		t.Fatalf("history shape = %+v", fpEntry.History)
	}
	if len(fpEntry.History.ModelBuckets) != 1 ||
		openRouterSlotsHistoryRow(t, fpEntry, wsmeta.FloorWerkBucketStart(at), openRouterUsageDeepSeekCanonical).Tokens != 12 {
		t.Fatalf("in-window history buckets = %+v", fpEntry.History.ModelBuckets)
	}

	legacyEntry, ok := got[""]
	if !ok || len(legacyEntry.Usage.Models) != 1 {
		t.Fatalf("outside-window legacy lifetime missing: %+v", got)
	}
	if legacyEntry.History != nil {
		t.Fatalf("outside-window legacy leaked into history: %+v", legacyEntry.History)
	}
	legacyRow := openRouterUsageRow(t, legacyEntry.Usage.Models, openRouterUsageDeepSeekCanonical)
	if legacyRow.InputTokens != 100 || legacyRow.OutputTokens != 10 || legacyRow.Tokens != 110 ||
		!openRouterUsageNear(legacyRow.CostUSD, 0.5) || !openRouterUsageNear(legacyRow.LegacyCostUSD, 0.5) {
		t.Fatalf("legacy lifetime row = %+v", legacyRow)
	}

	// Match the canonical werkHistoryView window shape while still excluding
	// its balance buckets from key-scoped cost projections.
	wh := s.werkHistoryView(now)
	if wh == nil || len(wh.BalanceBuckets) == 0 {
		t.Fatalf("werkHistoryView fixture missing balance/window: %+v", wh)
	}
	if fpEntry.History.SchemaVersion != wh.SchemaVersion || fpEntry.History.BucketMs != wh.BucketMs ||
		fpEntry.History.WindowEnd != wh.WindowEnd || fpEntry.History.RetentionDays != wh.RetentionDays {
		t.Fatalf("history window shape %+v differs from werkHistoryView %+v", fpEntry.History, wh)
	}

	noHistory := openRouterSlotsCosts(t, s, now, false)
	if noHistory[fp].History != nil || noHistory[""].History != nil {
		t.Fatalf("includeHistory=false returned history: %+v", noHistory)
	}
}
