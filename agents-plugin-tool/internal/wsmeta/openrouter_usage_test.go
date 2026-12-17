package wsmeta

import (
	"context"
	"database/sql"
	"math"
	"testing"
)

func TestWerkModelUsageEventConversionPreservesRawDetailAndReportedCost(t *testing.T) {
	base := int64(20000)*UsageDayMs + 5*hcHour + 1234
	ev := hcEvent("conv", "reply", base)
	ev.Provider = " openrouter "
	ev.AccountKey = " acct "
	ev.Model = "normalized/model"
	ev.InputTokens, ev.OutputTokens, ev.CacheReadTokens, ev.CacheWriteTokens = 10, 20, 3, 4
	ev.Cost = ReportedCost{Total: hcF(0.75), TotalFromProvider: hcB(false)}
	ev.Werk = &WerkUsageDetail{Model: " vendor/raw-slug ", ReasoningTokens: 7}
	usage, ok := ev.WerkUsage()
	if !ok {
		t.Fatal("WerkUsage() rejected a valid Werk event")
	}
	want := WerkModelUsage{
		Provider: "openrouter", AccountKey: "acct", Model: "vendor/raw-slug",
		Requests: 1, InputTokens: 13, OutputTokens: 20, CachedTokens: 3,
		CacheWriteTokens: 4, ReasoningTokens: 7, CostUSD: 0.75, UpdatedAt: base,
	}
	if usage != want {
		t.Fatalf("WerkUsage() = %+v, want %+v", usage, want)
	}

	// Components without a reported total are never estimated.
	ev.Cost = ReportedCost{Input: hcF(2), Output: hcF(3)}
	usage, ok = ev.WerkUsage()
	if !ok || usage.CostUSD != 0 {
		t.Fatalf("absent total cost = %+v ok=%v, want 0", usage, ok)
	}
	// An explicit zero total stays present as zero.
	ev.Cost = ReportedCost{Total: hcF(0), TotalFromProvider: hcB(true)}
	usage, ok = ev.WerkUsage()
	if !ok || usage.CostUSD != 0 {
		t.Fatalf("zero total cost = %+v ok=%v, want 0", usage, ok)
	}
	// Non-finite and negative values clamp like legacy Werk deltas.
	ev.Cost.Total = hcF(math.NaN())
	usage, ok = ev.WerkUsage()
	if !ok || usage.CostUSD != 0 {
		t.Fatalf("NaN total cost = %+v ok=%v", usage, ok)
	}
	ev.Werk.ReasoningTokens = -5
	ev.InputTokens = -1
	usage, ok = ev.WerkUsage()
	if !ok || usage.ReasoningTokens != 0 || usage.InputTokens != 3 {
		t.Fatalf("clamped usage = %+v ok=%v", usage, ok)
	}

	if _, ok := ev.WerkUsage(); !ok {
		t.Fatal("control event with Werk detail rejected")
	}
	missing := ev
	missing.Werk = nil
	if _, ok := missing.WerkUsage(); ok {
		t.Fatal("nil Werk detail accepted")
	}
	emptyModel := ev
	emptyModel.Werk = &WerkUsageDetail{Model: " "}
	if _, ok := emptyModel.WerkUsage(); ok {
		t.Fatal("empty Werk model accepted")
	}
	emptyProvider := ev
	emptyProvider.Provider = " "
	if _, ok := emptyProvider.WerkUsage(); ok {
		t.Fatal("empty provider accepted")
	}
}

func TestWerkModelUsageCostAdmissionDerivesCompatibilityAtomically(t *testing.T) {
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	base := int64(20000)*UsageDayMs + 18*hcHour
	mk := func(id string, ts int64, usd *float64, providerActual *bool) HarnessCostEvent {
		ev := hcEvent(id, "r-"+id, ts)
		ev.Model = "openrouter/normalized-model"
		ev.Harness = HarnessWerk
		ev.Provider = ProviderOpenRouter
		ev.ProjectRoot = "/proj-a"
		ev.Cost = ReportedCost{Total: usd, TotalFromProvider: providerActual}
		ev.Werk = &WerkUsageDetail{Model: "vendor/raw-" + id, ReasoningTokens: 5}
		return ev
	}
	ev1 := mk("w1", base+10*60*1000, hcF(0.5), hcB(true))
	ev2 := mk("w2", base+80*60*1000, nil, nil)
	ev2.Werk.Model = "vendor/raw-w1"
	ev2.ProjectRoot = "/proj-b"
	pi := hcEvent("pi-1", "r-pi", base+2*hcHour)
	pi.Model = "openrouter/other"
	pi.Cost = ReportedCost{Total: hcF(1.0), TotalFromProvider: hcB(true)}

	accepted := map[string]bool{}
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:      []HarnessCostEvent{ev1, ev2, ev1, pi},
		AcceptedCostIDs: accepted,
	}, nil)
	if len(accepted) != 3 || !accepted["w1"] || !accepted["w2"] || !accepted["pi-1"] {
		t.Fatalf("accepted = %v", accepted)
	}
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	key := WerkModelUsageKey{Provider: ProviderOpenRouter, AccountKey: "acct", Model: "vendor/raw-w1"}
	life := snap.WerkModelUsage[key]
	if life.Requests != 2 || life.InputTokens != 2*(10+3) || life.OutputTokens != 4 ||
		life.CachedTokens != 6 || life.CacheWriteTokens != 8 || life.ReasoningTokens != 10 ||
		math.Abs(life.CostUSD-0.5) > 1e-9 || life.UpdatedAt != ev2.TsMs {
		t.Fatalf("lifetime werk aggregate = %+v", life)
	}
	if len(snap.WerkModelUsage) != 1 {
		t.Fatalf("unexpected lifetime rows: %+v", snap.WerkModelUsage)
	}
	bk := WerkModelUsageBucketKey{BucketStart: FloorWerkBucketStart(ev1.TsMs), Provider: ProviderOpenRouter, AccountKey: "acct", Model: "vendor/raw-w1"}
	bucket := snap.WerkModelUsageBuckets[bk]
	if bucket.Requests != 2 || bucket.InputTokens != 26 || bucket.OutputTokens != 4 || bucket.CachedTokens != 6 ||
		bucket.CacheWriteTokens != 8 || bucket.ReasoningTokens != 10 || math.Abs(bucket.CostUSD-0.5) > 1e-9 || bucket.UpdatedAt != ev2.TsMs {
		t.Fatalf("bucket werk aggregate = %+v", bucket)
	}
	if len(snap.WerkModelUsageBuckets) != 1 {
		t.Fatalf("unexpected bucket rows: %+v", snap.WerkModelUsageBuckets)
	}
	dayKeyA := WerkModelUsageDailyKey{DayStart: FloorUTCDayStart(ev1.TsMs), Provider: ProviderOpenRouter, AccountKey: "acct", Model: "vendor/raw-w1", ProjectRoot: "/proj-a"}
	dayKeyB := dayKeyA
	dayKeyB.ProjectRoot = "/proj-b"
	if d := snap.WerkModelUsageDaily[dayKeyA]; d.Requests != 1 || d.InputTokens != 13 || d.ReasoningTokens != 5 || math.Abs(d.CostUSD-0.5) > 1e-9 {
		t.Fatalf("daily A = %+v", d)
	}
	if d := snap.WerkModelUsageDaily[dayKeyB]; d.Requests != 1 || d.InputTokens != 13 || d.ReasoningTokens != 5 || d.CostUSD != 0 {
		t.Fatalf("daily B = %+v", d)
	}
	if len(snap.WerkModelUsageDaily) != 2 {
		t.Fatalf("unexpected daily rows: %+v", snap.WerkModelUsageDaily)
	}

	// Replay must not double any compatibility aggregate.
	hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev1, ev2}}, nil)
	snap, err = s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := snap.WerkModelUsage[key]; got.Requests != 2 || got.InputTokens != 26 || math.Abs(got.CostUSD-0.5) > 1e-9 {
		t.Fatalf("replay changed lifetime aggregate: %+v", got)
	}
	if got := snap.WerkModelUsageBuckets[bk]; got.Requests != 2 || got.InputTokens != 26 {
		t.Fatalf("replay changed bucket aggregate: %+v", got)
	}
	if got := len(snap.WerkModelUsageDaily); got != 2 {
		t.Fatalf("replay changed daily rows = %d", got)
	}
}

func TestWerkModelUsageCostAdmissionRetryRollbackAndOriginalTimePrune(t *testing.T) {
	ctx := context.Background()
	t.Run("fault retry leaves no partial Werk rows", func(t *testing.T) {
		s := hcOpen(t, t.TempDir(), Options{})
		base := int64(20000)*UsageDayMs + 20*hcHour
		ev := hcEvent("retry-werk", "r-retry", base)
		ev.Harness = HarnessWerk
		ev.Provider = ProviderOpenRouter
		ev.Model = "openrouter/x"
		ev.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(true)}
		ev.Werk = &WerkUsageDetail{Model: "vendor/x", ReasoningTokens: 2}
		if err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
			_, err := tx.Exec(`CREATE TRIGGER hc_fail_werk BEFORE INSERT ON werk_model_usage BEGIN SELECT RAISE(ABORT, 'boom'); END`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		accepted := map[string]bool{}
		if err := s.FlushHarnessTokenUsage(ctx, HarnessTokenUsageFlush{
			CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted,
		}); err == nil {
			t.Fatal("expected transaction failure")
		}
		for _, table := range []string{"harness_cost_seen", "harness_cost_events", "harness_cost_daily",
			"harness_token_usage_buckets", "harness_token_usage_daily", "session_token_usage_turns",
			"werk_model_usage", "werk_model_usage_buckets", "werk_model_usage_daily"} {
			if got := hcCount(t, s, table, ""); got != 0 {
				t.Fatalf("rolled-back flush left %d %s rows", got, table)
			}
		}
		if len(accepted) != 0 {
			t.Fatalf("failed flush accepted = %v", accepted)
		}
		if err := s.write(ctx, relaxed, func(tx *sql.Tx) error {
			_, err := tx.Exec(`DROP TRIGGER hc_fail_werk`)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}, AcceptedCostIDs: accepted}, nil)
		if !accepted["retry-werk"] {
			t.Fatalf("retry accepted = %v", accepted)
		}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{ev}}, nil)
		snap, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		key := WerkModelUsageKey{Provider: ProviderOpenRouter, AccountKey: "acct", Model: "vendor/x"}
		if got := snap.WerkModelUsage[key]; got.Requests != 1 || got.InputTokens != 13 || math.Abs(got.CostUSD-0.25) > 1e-9 {
			t.Fatalf("retry lifetime = %+v", got)
		}
		if len(snap.WerkModelUsageBuckets) != 1 || len(snap.WerkModelUsageDaily) != 1 {
			t.Fatalf("retry counts buckets=%d daily=%d", len(snap.WerkModelUsageBuckets), len(snap.WerkModelUsageDaily))
		}
	})

	t.Run("14 day bucket prune uses original event time", func(t *testing.T) {
		s := hcOpen(t, t.TempDir(), Options{})
		base := int64(20000)*UsageDayMs + 21*hcHour
		oldTs := base - 20*24*hcHour
		mk := func(id string, ts int64) HarnessCostEvent {
			ev := hcEvent(id, "", ts)
			ev.Harness = HarnessWerk
			ev.Provider = ProviderOpenRouter
			ev.Model = "openrouter/x"
			ev.AccountKey = ""
			ev.Werk = &WerkUsageDetail{Model: "vendor/x"}
			return ev
		}
		hcFlush(t, s, HarnessTokenUsageFlush{CostEvents: []HarnessCostEvent{mk("old", oldTs), mk("new", base)}}, nil)
		snap, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		key := WerkModelUsageKey{Provider: ProviderOpenRouter, Model: "vendor/x"}
		if got := snap.WerkModelUsage[key]; got.Requests != 2 || got.InputTokens != 26 || got.UpdatedAt != base {
			t.Fatalf("lifetime with old event = %+v", got)
		}
		if len(snap.WerkModelUsageBuckets) != 1 {
			t.Fatalf("retained buckets = %+v, want only recent original-time bucket", snap.WerkModelUsageBuckets)
		}
		bk := WerkModelUsageBucketKey{BucketStart: FloorWerkBucketStart(base), Provider: ProviderOpenRouter, Model: "vendor/x"}
		if got := snap.WerkModelUsageBuckets[bk]; got.Requests != 1 || got.UpdatedAt != base {
			t.Fatalf("recent bucket = %+v", got)
		}
		if len(snap.WerkModelUsageDaily) != 2 {
			t.Fatalf("daily rows = %+v, want both days", snap.WerkModelUsageDaily)
		}

		// Explicit cutoff filters derived buckets and prunes existing ones in the same transaction.
		later := base + 20*24*hcHour
		hcFlush(t, s, HarnessTokenUsageFlush{
			CostEvents:        []HarnessCostEvent{mk("later", later)},
			WerkPruneBeforeMs: FloorWerkBucketStart(later - WerkUsageRetentionMs),
		}, nil)
		snap, err = s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(snap.WerkModelUsageBuckets) != 1 {
			t.Fatalf("explicit prune buckets = %+v, want only later bucket", snap.WerkModelUsageBuckets)
		}
		bkLater := WerkModelUsageBucketKey{BucketStart: FloorWerkBucketStart(later), Provider: ProviderOpenRouter, Model: "vendor/x"}
		if _, ok := snap.WerkModelUsageBuckets[bkLater]; !ok {
			t.Fatalf("later bucket missing: %+v", snap.WerkModelUsageBuckets)
		}
	})
}

func openRouterBucketFor(t *testing.T, rows []HarnessTokenUsageBucket, bucketStart int64, harness, model string) HarnessTokenUsageBucket {
	t.Helper()
	for _, r := range rows {
		if r.BucketStart == bucketStart && r.Harness == harness && r.Model == model && r.AccountKey == "" {
			return r
		}
	}
	t.Fatalf("missing OpenRouter row bucket=%d harness=%s model=%s in %+v", bucketStart, harness, model, rows)
	return HarnessTokenUsageBucket{}
}

func TestWerkModelUsageOpenRouterSnapshotAggregatesAdmittedLedger(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	s := hcOpen(t, dir, Options{})
	base := int64(20000)*UsageDayMs + 12*hcHour
	mk := func(id, reply, harness, provider, model string, ts int64) HarnessCostEvent {
		ev := hcEvent(id, reply, ts)
		ev.Harness, ev.Provider, ev.Model = harness, provider, model
		return ev
	}

	pi1 := mk("pi-1", "r1", HarnessPiRPC, ProviderOpenRouter, "openrouter/deepseek/deepseek-v4.1-flash-1214", base)
	pi1.AccountKey, pi1.ProjectRoot = "acctA", "/p1"
	pi1.InputTokens, pi1.OutputTokens, pi1.CacheReadTokens, pi1.CacheWriteTokens = 10, 2, 3, 4
	pi1.Cost = ReportedCost{Total: hcF(0.125), TotalFromProvider: hcB(true)}

	pi2 := mk("pi-2", "r2", HarnessPiRPC, ProviderOpenRouter, "openrouter/deepseek/deepseek-v4.1-flash-1214", base+hcHour)
	pi2.AccountKey, pi2.ProjectRoot = "acctB", "/p2"
	pi2.InputTokens, pi2.OutputTokens, pi2.CacheReadTokens, pi2.CacheWriteTokens = 5, 1, 1, 2
	pi2.Cost = ReportedCost{Total: hcF(0), TotalFromProvider: hcB(true)}

	werk1 := mk("werk-1", "", HarnessWerk, ProviderOpenRouter, "openrouter/anthropic/claude-sonnet-4", base+3*hcHour)
	werk1.AccountKey, werk1.ProjectRoot = "acctA", "/p-proj"
	werk1.InputTokens, werk1.OutputTokens, werk1.CacheReadTokens, werk1.CacheWriteTokens = 7, 3, 2, 1
	// No cost fields at all: the row still contributes tokens and turns.

	oldDetail := mk("pi-old-detail", "", HarnessPiRPC, ProviderOpenRouter, "openrouter/deepseek/deepseek-v4.1-flash-1214", base-20*24*hcHour)
	oldDetail.InputTokens, oldDetail.OutputTokens, oldDetail.CacheReadTokens, oldDetail.CacheWriteTokens = 100, 0, 0, 0
	oldDetail.AccountKey, oldDetail.ProjectRoot = "acctA", "/p1"

	oldCarry := mk("werk-old", "", HarnessWerk, ProviderOpenRouter, "openrouter/openrouter/nested/model", base-40*24*hcHour)
	oldCarry.InputTokens, oldCarry.OutputTokens, oldCarry.CacheReadTokens, oldCarry.CacheWriteTokens = 1, 1, 1, 1
	oldCarry.Cost = ReportedCost{Total: hcF(0.25), TotalFromProvider: hcB(false)}
	oldCarry.AccountKey = ""

	otherProvider := mk("other-provider", "r3", HarnessWerk, "openai", "openrouter/ignored", base)
	otherHarness := mk("other-harness", "r4", "claude", ProviderOpenRouter, "openrouter/ignored", base)

	cutoff35 := FloorHarnessBucketStart(base - 35*24*hcHour)
	hcFlush(t, s, HarnessTokenUsageFlush{
		CostEvents:           []HarnessCostEvent{pi1, pi2, werk1, oldDetail, oldCarry, otherProvider, otherHarness},
		SessionPruneBeforeMs: cutoff35,
	}, nil)

	// Verify the ledger has the expected carry and still-stored old detail.
	if got := hcCount(t, s, "harness_cost_events", "substr(event_id,1,6) = 'carry:'"); got != 1 {
		t.Fatalf("carry rows = %d", got)
	}

	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	const piModel = "deepseek/deepseek-v4.1-flash-1214"
	lifetime := openRouterBucketFor(t, snap.OpenRouterUsage, 0, HarnessPiRPC, piModel)
	if lifetime.InputTokens != 115 || lifetime.OutputTokens != 3 || lifetime.CacheReadTokens != 4 ||
		lifetime.CacheWriteTokens != 6 || lifetime.Turns != 3 {
		t.Fatalf("pi lifetime tokens = %+v", lifetime)
	}
	wantAttr := hcAttr(hcShare(0.125, 2, 15, 3, 4, 6), CostShare{})
	if lifetime.Attribution != wantAttr {
		t.Fatalf("pi lifetime attribution = %+v, want %+v", lifetime.Attribution, wantAttr)
	}

	werkLife := openRouterBucketFor(t, snap.OpenRouterUsage, 0, HarnessWerk, "anthropic/claude-sonnet-4")
	if werkLife.InputTokens != 7 || werkLife.OutputTokens != 3 || werkLife.CacheReadTokens != 2 ||
		werkLife.CacheWriteTokens != 1 || werkLife.Turns != 1 || werkLife.Attribution != (CostAttribution{}) {
		t.Fatalf("werk lifetime = %+v", werkLife)
	}
	nestedLife := openRouterBucketFor(t, snap.OpenRouterUsage, 0, HarnessWerk, "openrouter/nested/model")
	if nestedLife.InputTokens != 1 || nestedLife.OutputTokens != 1 || nestedLife.CacheReadTokens != 1 ||
		nestedLife.CacheWriteTokens != 1 || nestedLife.Turns != 1 {
		t.Fatalf("nested lifetime = %+v", nestedLife)
	}
	wantNested := hcAttr(CostShare{}, hcShare(0.25, 1, 1, 1, 1, 1))
	if nestedLife.Attribution != wantNested {
		t.Fatalf("nested attribution = %+v, want %+v", nestedLife.Attribution, wantNested)
	}

	detail := openRouterBucketFor(t, snap.OpenRouterUsage, FloorWerkBucketStart(base), HarnessPiRPC, piModel)
	if detail.InputTokens != 15 || detail.OutputTokens != 3 || detail.CacheReadTokens != 4 ||
		detail.CacheWriteTokens != 6 || detail.Turns != 2 || detail.Attribution != wantAttr {
		t.Fatalf("pi detail bucket = %+v", detail)
	}
	detailWerk := openRouterBucketFor(t, snap.OpenRouterUsage, FloorWerkBucketStart(base+3*hcHour), HarnessWerk, "anthropic/claude-sonnet-4")
	if detailWerk.InputTokens != 7 || detailWerk.OutputTokens != 3 || detailWerk.CacheReadTokens != 2 ||
		detailWerk.CacheWriteTokens != 1 || detailWerk.Turns != 1 {
		t.Fatalf("werk detail bucket = %+v", detailWerk)
	}

	for _, row := range snap.OpenRouterUsage {
		if row.AccountKey != "" {
			t.Fatalf("account not collapsed: %+v", row)
		}
		if row.Model == "openrouter/ignored" || row.Model == "ignored" {
			t.Fatalf("excluded provider/harness leaked: %+v", row)
		}
		if row.BucketStart > 0 && row.BucketStart < FloorWerkBucketStart(base)-WerkUsageRetentionMs {
			t.Fatalf("detail outside retained Werk window: %+v", row)
		}
		if row.BucketStart > 0 && row.Model == "openrouter/nested/model" {
			t.Fatalf("carry row leaked into detail: %+v", row)
		}
		if row.BucketStart > 0 && row.Model == piModel && row.InputTokens == 100 {
			t.Fatalf("old detail outside retained window leaked: %+v", row)
		}
	}

	// Reload after close must return the same snapshot without wall-clock dependence.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap2.OpenRouterUsage) != len(snap.OpenRouterUsage) {
		t.Fatalf("reload OpenRouterUsage rows = %d, want %d", len(snap2.OpenRouterUsage), len(snap.OpenRouterUsage))
	}
}
