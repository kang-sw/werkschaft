package wsmeta_test

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	_ "modernc.org/sqlite"
)

func TestWerkModelUsageRefusesBeforeImport(t *testing.T) {
	ctx := context.Background()
	s, err := wsmeta.Open(filepath.Join(t.TempDir(), "dashboard"), wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	err = s.AddWerkModelUsageDeltas(ctx, []wsmeta.WerkModelUsage{{
		Provider: "openrouter", Model: "anthropic/claude-sonnet-4", Requests: 1, InputTokens: 100,
	}})
	if !errors.Is(err, wsmeta.ErrNotImported) {
		t.Fatalf("AddWerkModelUsageDeltas before import = %v, want ErrNotImported", err)
	}
}

func TestWerkModelUsageDeltasPersistReloadAndKeepAccountSeparation(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	if wsmeta.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 (T0 additive table)", wsmeta.SchemaVersion)
	}

	// First batch: OpenRouter + OpenAI account A + malformed rows that must be skipped/clamped.
	if err := s.AddWerkModelUsageDeltas(ctx, []wsmeta.WerkModelUsage{
		{
			Provider: "openrouter", AccountKey: "", Model: "anthropic/claude-sonnet-4",
			Requests: 2, InputTokens: 1000, OutputTokens: 250, CachedTokens: 400, CacheWriteTokens: 100, ReasoningTokens: 30,
			CostUSD: 0.0125, UpdatedAt: 1000,
		},
		{
			Provider: "openai", AccountKey: "acct-a", Model: "gpt-5.4",
			Requests: 1, InputTokens: 500, OutputTokens: 100, CostUSD: 0, UpdatedAt: 1100,
		},
		{
			Provider: "openai", AccountKey: "acct-b", Model: "gpt-5.4",
			Requests: 1, InputTokens: 800, OutputTokens: 200, CostUSD: math.NaN(), UpdatedAt: 1200,
		},
		{Provider: "", Model: "ignored"},
		{Provider: "openrouter", Model: ""},
	}); err != nil {
		t.Fatal(err)
	}

	// Second batch: accumulate into OpenRouter and OpenAI account A, keeping account B untouched.
	if err := s.AddWerkModelUsageDeltas(ctx, []wsmeta.WerkModelUsage{
		{
			Provider: "openrouter", AccountKey: "", Model: "anthropic/claude-sonnet-4",
			Requests: 1, InputTokens: 500, OutputTokens: 50, CachedTokens: 100,
			CostUSD: 0.0075, UpdatedAt: 2000,
		},
		{
			Provider: "openai", AccountKey: "acct-a", Model: "gpt-5.4",
			Requests: 2, InputTokens: -50, OutputTokens: 40, CostUSD: -1.0, UpdatedAt: 900, // older UpdatedAt must not regress
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify persisted snapshot.
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.WerkModelUsage) != 3 {
		t.Fatalf("len(WerkModelUsage) = %d, want 3: %+v", len(snap.WerkModelUsage), snap.WerkModelUsage)
	}

	or := snap.WerkModelUsage[wsmeta.WerkModelUsageKey{Provider: "openrouter", Model: "anthropic/claude-sonnet-4"}]
	if or.Requests != 3 || or.InputTokens != 1500 || or.OutputTokens != 300 || or.CachedTokens != 500 || or.CacheWriteTokens != 100 || or.ReasoningTokens != 30 || math.Abs(or.CostUSD-0.02) > 1e-9 || or.UpdatedAt != 2000 {
		t.Fatalf("unexpected openrouter row: %+v", or)
	}
	oa := snap.WerkModelUsage[wsmeta.WerkModelUsageKey{Provider: "openai", AccountKey: "acct-a", Model: "gpt-5.4"}]
	if oa.Requests != 3 || oa.InputTokens != 500 || oa.OutputTokens != 140 || oa.CostUSD != 0 || oa.UpdatedAt != 1100 {
		t.Fatalf("unexpected openai acct-a row: %+v", oa)
	}
	ob := snap.WerkModelUsage[wsmeta.WerkModelUsageKey{Provider: "openai", AccountKey: "acct-b", Model: "gpt-5.4"}]
	if ob.Requests != 1 || ob.InputTokens != 800 || ob.OutputTokens != 200 || ob.CostUSD != 0 || ob.UpdatedAt != 1200 {
		t.Fatalf("unexpected openai acct-b row: %+v", ob)
	}
}

func TestWerkUsageBucketsAccumulatePruneAndKeepT0Compatibility(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}

	base := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC).UnixMilli()
	oldBucket := base - 16*24*int64(time.Hour/time.Millisecond)
	keepBucket := base - 2*wsmeta.WerkUsageBucketMs
	pruneBefore := base - 14*24*int64(time.Hour/time.Millisecond)

	// Flush 1: insert both an old bucket (to be pruned later) and a recent bucket.
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx,
		[]wsmeta.WerkModelUsage{{
			Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
			Requests: 2, InputTokens: 1000, OutputTokens: 300, CostUSD: 0.05, UpdatedAt: keepBucket + 5000,
		}},
		[]wsmeta.WerkModelUsageBucket{
			{
				BucketStart: oldBucket, Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
				Requests: 1, InputTokens: 200, OutputTokens: 50, CostUSD: 0.01, UpdatedAt: oldBucket + 1000,
			},
			{
				BucketStart: keepBucket + 1234, // unaligned: FloorWerkBucketStart must normalize
				Provider:    "openrouter", Model: "anthropic/claude-sonnet-4.5",
				Requests: 2, InputTokens: 1000, OutputTokens: 300, CachedTokens: 150, CostUSD: 0.05, UpdatedAt: keepBucket + 5000,
			},
		},
		0, nil, 0, nil,
	); err != nil {
		t.Fatal(err)
	}

	// Flush 2: accumulate into keepBucket and prune rows older than 14 days in the same tx.
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx,
		[]wsmeta.WerkModelUsage{{
			Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
			Requests: 1, InputTokens: 500, OutputTokens: 100, CostUSD: 0.025, UpdatedAt: keepBucket + 9000,
		}},
		[]wsmeta.WerkModelUsageBucket{{
			BucketStart: keepBucket, Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
			Requests: 1, InputTokens: 500, OutputTokens: 100, CachedTokens: 50, CostUSD: 0.025, UpdatedAt: keepBucket + 9000,
		}},
		pruneBefore, nil, 0, nil,
	); err != nil {
		t.Fatal(err)
	}

	// OpenRouter balance buckets: write an old bucket, then write a current bucket with pruning.
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: oldBucket, BalanceUSD: 50, TotalCredits: 100, TotalUsage: 50, TopupUSD: 0, UpdatedAt: oldBucket + 100,
	}, 0); err != nil {
		t.Fatal(err)
	}
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: keepBucket + 555, BalanceUSD: 42.5, TotalCredits: 120, TotalUsage: 77.5, TopupUSD: 20, UpdatedAt: keepBucket + 2000,
	}, pruneBefore); err != nil {
		t.Fatal(err)
	}
	// NaN balance must be ignored cleanly without error.
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: keepBucket, BalanceUSD: math.NaN(), TotalCredits: 120, TotalUsage: 77.5,
	}, pruneBefore); err != nil {
		t.Fatal(err)
	}

	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// T0 old-reader-shaped check: schema_version stays 1 and reading werk_model_usage works untouched.
	db, err := sql.Open("sqlite", filepath.Join(dir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	var schemaVer string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'schema_version'`).Scan(&schemaVer); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if schemaVer != "1" {
		_ = db.Close()
		t.Fatalf("schema_version = %q, want \"1\"", schemaVer)
	}
	var lifetimeReq int64
	if err := db.QueryRow(`SELECT requests FROM werk_model_usage WHERE provider='openrouter' AND model='anthropic/claude-sonnet-4.5'`).Scan(&lifetimeReq); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	if lifetimeReq != 3 {
		_ = db.Close()
		t.Fatalf("lifetime requests = %d, want 3", lifetimeReq)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen via wsmeta and verify snapshot loaded accumulated & pruned buckets.
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	snap, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.WerkModelUsageBuckets) != 1 {
		t.Fatalf("len(WerkModelUsageBuckets) = %d, want 1 (old bucket pruned): %+v", len(snap.WerkModelUsageBuckets), snap.WerkModelUsageBuckets)
	}
	bk := wsmeta.WerkModelUsageBucketKey{BucketStart: keepBucket, Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5"}
	b, ok := snap.WerkModelUsageBuckets[bk]
	if !ok || b.Requests != 3 || b.InputTokens != 1500 || b.OutputTokens != 400 || b.CachedTokens != 200 || math.Abs(b.CostUSD-0.075) > 1e-9 || b.UpdatedAt != keepBucket+9000 {
		t.Fatalf("unexpected model bucket: %+v (ok=%v)", b, ok)
	}
	if len(snap.OpenRouterBalanceBuckets) != 1 {
		t.Fatalf("len(OpenRouterBalanceBuckets) = %d, want 1 (old balance pruned): %+v", len(snap.OpenRouterBalanceBuckets), snap.OpenRouterBalanceBuckets)
	}
	bal, ok := snap.OpenRouterBalanceBuckets[keepBucket]
	if !ok || math.Abs(bal.BalanceUSD-42.5) > 1e-9 || math.Abs(bal.TotalCredits-120) > 1e-9 || math.Abs(bal.TotalUsage-77.5) > 1e-9 || math.Abs(bal.TopupUSD-20) > 1e-9 || bal.UpdatedAt != keepBucket+2000 {
		t.Fatalf("unexpected balance bucket: %+v (ok=%v)", bal, ok)
	}
}

func TestUpsertOpenRouterBalanceBucketMonotonicGuard(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	s, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}

	bucket := wsmeta.FloorWerkBucketStart(time.Date(2026, 11, 29, 3, 0, 0, 0, time.UTC).UnixMilli())

	// Newer probe commits first (includes +$50 top-up).
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: bucket, BalanceUSD: 88, TotalCredits: 150, TotalUsage: 62, TopupUSD: 50, UpdatedAt: bucket + 5000,
	}, 0); err != nil {
		t.Fatal(err)
	}

	// Late/stale probe with older UpdatedAt must NOT overwrite newer balance or top-up.
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: bucket, BalanceUSD: 40, TotalCredits: 100, TotalUsage: 60, TopupUSD: 0, UpdatedAt: bucket + 2000,
	}, 0); err != nil {
		t.Fatal(err)
	}

	snap, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := snap.OpenRouterBalanceBuckets[bucket]
	if math.Abs(got.BalanceUSD-88) > 1e-9 || math.Abs(got.TotalCredits-150) > 1e-9 || math.Abs(got.TotalUsage-62) > 1e-9 || math.Abs(got.TopupUSD-50) > 1e-9 || got.UpdatedAt != bucket+5000 {
		t.Fatalf("stale upsert overwrote newer bucket: got %+v", got)
	}

	// Equal or newer UpdatedAt is allowed to advance the row.
	if err := s.UpsertOpenRouterBalanceBucket(ctx, wsmeta.OpenRouterBalanceBucket{
		BucketStart: bucket, BalanceUSD: 85, TotalCredits: 150, TotalUsage: 65, TopupUSD: 50, UpdatedAt: bucket + 8000,
	}, 0); err != nil {
		t.Fatal(err)
	}
	snap2, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got2 := snap2.OpenRouterBalanceBuckets[bucket]
	if math.Abs(got2.BalanceUSD-85) > 1e-9 || math.Abs(got2.TotalUsage-65) > 1e-9 || got2.UpdatedAt != bucket+8000 {
		t.Fatalf("newer upsert did not apply: got %+v", got2)
	}
}
