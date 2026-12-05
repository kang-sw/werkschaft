package wsmeta_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestHarnessTokenUsageBucketsUpsertPruneReloadAndSchemaVersion(t *testing.T) {
	if wsmeta.SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1 for T0 compatibility", wsmeta.SchemaVersion)
	}
	ctx := context.Background()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "dashboard")

	st, err := wsmeta.Open(dbPath, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	if _, err := st.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatalf("cutover: %v", err)
	}

	now := time.Date(2026, 11, 30, 14, 35, 0, 0, time.UTC).UnixMilli()
	bucket1 := wsmeta.FloorHarnessBucketStart(now)
	old36d := now - int64(36*24)*wsmeta.HarnessUsageBucketMs
	oldBucket := wsmeta.FloorHarnessBucketStart(old36d)
	edge34d := now - int64(34*24)*wsmeta.HarnessUsageBucketMs
	edgeBucket := wsmeta.FloorHarnessBucketStart(edge34d)

	// Record an old bucket (>35d) first with explicit pruneBeforeMs=0 so it is
	// stored cleanly before later pruning removes it.
	if err := st.AddHarnessTokenUsageBuckets(ctx, []wsmeta.HarnessTokenUsageBucket{
		{
			BucketStart:      oldBucket,
			Harness:          "claude",
			AccountKey:       "default",
			Model:            "claude-sonnet-4-6",
			InputTokens:      50,
			OutputTokens:     20,
			CacheReadTokens:  100,
			CacheWriteTokens: 10,
			Turns:            1,
			UpdatedAt:        old36d,
		},
		{
			BucketStart:      edgeBucket,
			Harness:          "codex",
			AccountKey:       "",
			Model:            "gpt-6-sol",
			InputTokens:      300,
			OutputTokens:     40,
			CacheReadTokens:  200,
			CacheWriteTokens: 0,
			Turns:            2,
			UpdatedAt:        edge34d,
		},
	}, 0, nil, 0, nil); err != nil {
		t.Fatalf("seed old/edge buckets: %v", err)
	}

	// Accumulate two deltas into the same 1H UTC bucket, plus a negative clamp check.
	if err := st.RecordHarnessTokenUsage(ctx, now, "claude", "default", "claude-sonnet-4-6", 120, 45, 500, 80, 1, 0); err != nil {
		t.Fatalf("record 1: %v", err)
	}
	if err := st.RecordHarnessTokenUsage(ctx, now+10*60*1000, "claude", "default", "claude-sonnet-4-6", -15, 55, 700, 20, 1, 0); err != nil {
		t.Fatalf("record 2: %v", err)
	}

	// LoadHarnessTokenUsage should see edgeBucket and bucket1, while oldBucket was pruned by >35d auto-prune.
	rows, err := st.LoadHarnessTokenUsage(ctx, 0)
	if err != nil {
		t.Fatalf("LoadHarnessTokenUsage(0): %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("got %d rows, want 2 (old 36d pruned): %+v", len(rows), rows)
	}
	if rows[0].BucketStart != edgeBucket || rows[1].BucketStart != bucket1 {
		t.Fatalf("unexpected bucket order: %+v", rows)
	}
	got := rows[1]
	if got.InputTokens != 120 || got.OutputTokens != 100 || got.CacheReadTokens != 1200 || got.CacheWriteTokens != 100 || got.Turns != 2 || got.UpdatedAt != now+10*60*1000 {
		t.Fatalf("accumulated bucket mismatch: %+v", got)
	}

	// Since filter returns only buckets at or after sinceMs.
	recent, err := st.LoadHarnessTokenUsage(ctx, bucket1)
	if err != nil {
		t.Fatalf("LoadHarnessTokenUsage(bucket1): %v", err)
	}
	if len(recent) != 1 || recent[0].Harness != "claude" {
		t.Fatalf("recent filter mismatch: %+v", recent)
	}

	if err := st.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	// Reopen and verify Snapshot.HarnessTokenUsageBuckets preserves accumulated state.
	st2, err := wsmeta.Open(dbPath, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer st2.Close()
	snap, err := st2.Load(ctx)
	if err != nil {
		t.Fatalf("snapshot load: %v", err)
	}
	key := wsmeta.HarnessTokenUsageKey{BucketStart: bucket1, Harness: "claude", AccountKey: "default", Model: "claude-sonnet-4-6"}
	reloaded, ok := snap.HarnessTokenUsageBuckets[key]
	if !ok {
		t.Fatalf("missing bucket %+v after reload: %+v", key, snap.HarnessTokenUsageBuckets)
	}
	if reloaded.InputTokens != 120 || reloaded.OutputTokens != 100 || reloaded.CacheReadTokens != 1200 || reloaded.CacheWriteTokens != 100 || reloaded.Turns != 2 {
		t.Fatalf("reloaded bucket mismatch: %+v", reloaded)
	}
}
