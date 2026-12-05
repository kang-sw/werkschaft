package wsmeta

import (
	"context"
	"errors"
	"math"
	"reflect"
	"sync/atomic"
	"testing"
	"time"
)

func openDailyUsageTestStore(t *testing.T, opts Options) *Store {
	t.Helper()
	opts.CheckpointIdle = -1
	s, err := Open(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Cutover(context.Background(), CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return s
}

func usageDailySnapshot(t *testing.T, s *Store) *Snapshot {
	t.Helper()
	snap, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func TestFloorUTCDayStart(t *testing.T) {
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC).UnixMilli()
	for _, tc := range []struct{ ms, want int64 }{
		{math.MinInt64, 0}, {-1, 0}, {0, 0}, {1, 0}, {UsageDayMs - 1, 0},
		{UsageDayMs, UsageDayMs}, {day - 1, day - UsageDayMs}, {day, day},
		{day + UsageDayMs - 1, day}, {day + UsageDayMs, day + UsageDayMs},
		{math.MaxInt64, math.MaxInt64 - math.MaxInt64%UsageDayMs},
		{time.Date(2026, 12, 5, 9, 17, 0, 0, time.FixedZone("KST", 9*60*60)).UnixMilli(), day},
	} {
		if got := FloorUTCDayStart(tc.ms); got != tc.want {
			t.Errorf("FloorUTCDayStart(%d) = %d, want %d", tc.ms, got, tc.want)
		}
	}
}

func TestUsageDailyRoundTripSnapshotAndSchema(t *testing.T) {
	ctx := context.Background()
	var commits atomic.Int64
	dir := t.TempDir()
	s, err := Open(dir, Options{CheckpointIdle: -1, Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.Cutover(ctx, CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	commits.Store(0)
	if SchemaVersion != 1 {
		t.Fatalf("SchemaVersion = %d, want 1", SchemaVersion)
	}
	for _, table := range keyedTables {
		if table == "harness_token_usage_daily" || table == "werk_model_usage_daily" || table == "usage_project_workspaces" {
			t.Fatalf("live daily history must survive reimport: %s in keyedTables", table)
		}
	}
	var version string
	if err := s.db.QueryRow("SELECT value FROM meta WHERE key = 'schema_version'").Scan(&version); err != nil {
		t.Fatal(err)
	}
	if version != "1" {
		t.Fatalf("stored schema version = %q", version)
	}
	day := 20000 * UsageDayMs
	// This path is intentionally not cleaned: attribution normalization belongs to the caller.
	root := "/repo/../worktree"
	h := HarnessTokenUsageDaily{
		DayStart: day, Harness: "claude", AccountKey: "acct", Model: "model", ProjectRoot: root,
		InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheWriteTokens: 40, Turns: 2, UpdatedAt: day + 100,
	}
	rawH := h
	rawH.DayStart += HarnessUsageBucketMs
	rawH.Harness, rawH.AccountKey, rawH.Model, rawH.ProjectRoot = " claude ", " acct ", " model ", " "+root+" "
	w := WerkModelUsageDaily{
		DayStart: day, Provider: "provider", AccountKey: "acct", Model: "model", ProjectRoot: root,
		Requests: 2, InputTokens: 10, OutputTokens: 20, CachedTokens: 30, CacheWriteTokens: 40, ReasoningTokens: 50, CostUSD: 0.125, UpdatedAt: day + 100,
	}
	rawW := w
	rawW.DayStart += WerkUsageBucketMs
	rawW.Provider, rawW.AccountKey, rawW.Model, rawW.ProjectRoot = " provider ", " acct ", " model ", " "+root+" "
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{
		rawH,
		{DayStart: day, Harness: "claude", AccountKey: "acct", Model: "model", ProjectRoot: root, InputTokens: -1, OutputTokens: -2, CacheReadTokens: -3, CacheWriteTokens: -4, Turns: -5, UpdatedAt: -1},
		{DayStart: day, Model: "model"}, {DayStart: day, Harness: "claude"},
		{DayStart: 0, Harness: "claude", Model: "model", UpdatedAt: day},
		{DayStart: -1, Harness: "claude", Model: "model"},
	}, 0, []UsageProjectWorkspace{{ProjectRoot: root, Workspace: "/repo", UpdatedAt: day}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{
		rawW,
		{DayStart: day, Provider: "provider", AccountKey: "acct", Model: "model", ProjectRoot: root, Requests: -1, InputTokens: -2, OutputTokens: -3, CachedTokens: -4, CacheWriteTokens: -5, ReasoningTokens: -6, CostUSD: math.NaN(), UpdatedAt: -1},
		{DayStart: day, Provider: "provider", AccountKey: "acct", Model: "model", ProjectRoot: root, CostUSD: -1},
		{DayStart: day, Provider: "provider", AccountKey: "acct", Model: "model", ProjectRoot: root, CostUSD: math.Inf(1)},
		{DayStart: day, Model: "model"}, {DayStart: day, Provider: "provider"},
		{DayStart: 0, Provider: "provider", Model: "model", UpdatedAt: day},
	}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 2 {
		t.Fatalf("source/daily/workspace batches used %d commits, want 2", commits.Load())
	}
	// A second valid delta folds additively and never regresses updated_at.
	olderH, olderW := h, w
	olderH.UpdatedAt, olderW.UpdatedAt = day, day
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{olderH}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{olderW}, 0, nil); err != nil {
		t.Fatal(err)
	}
	h.InputTokens *= 2
	h.OutputTokens *= 2
	h.CacheReadTokens *= 2
	h.CacheWriteTokens *= 2
	h.Turns *= 2
	w.Requests *= 2
	w.InputTokens *= 2
	w.OutputTokens *= 2
	w.CachedTokens *= 2
	w.CacheWriteTokens *= 2
	w.ReasoningTokens *= 2
	w.CostUSD *= 2
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(dir, Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	hs, err := reopened.LoadHarnessTokenUsageDaily(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(hs, []HarnessTokenUsageDaily{h}) {
		t.Fatalf("harness round trip = %+v, want %+v", hs, h)
	}
	ws, err := reopened.LoadWerkModelUsageDaily(ctx, -1)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ws, []WerkModelUsageDaily{w}) {
		t.Fatalf("werk round trip = %+v, want %+v", ws, w)
	}
	mappings, err := reopened.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expectedMap := UsageProjectWorkspace{ProjectRoot: root, Workspace: "/repo", UpdatedAt: day}
	if !reflect.DeepEqual(mappings, []UsageProjectWorkspace{expectedMap}) {
		t.Fatalf("mappings = %+v", mappings)
	}
	snap := usageDailySnapshot(t, reopened)
	if len(snap.HarnessTokenUsageDaily) != 1 || snap.HarnessTokenUsageDaily[h.Key()] != h ||
		len(snap.WerkModelUsageDaily) != 1 || snap.WerkModelUsageDaily[w.Key()] != w ||
		len(snap.UsageProjectWorkspaces) != 1 || snap.UsageProjectWorkspaces[root] != expectedMap {
		t.Fatalf("snapshot missing daily history: %+v", snap)
	}
	if len(snap.HarnessTokenUsageBuckets) != 0 || len(snap.WerkModelUsageBuckets) != 0 || len(snap.WerkModelUsage) != 0 {
		t.Fatal("daily-only writes changed source tables")
	}
}

func TestUsageDailyUTCMidnightAndSourceRetentionIndependence(t *testing.T) {
	ctx := context.Background()
	s := openDailyUsageTestStore(t, Options{})
	day := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC).UnixMilli()
	// Bucket starts immediately before and after midnight, plus each bucket's
	// last millisecond: neither 1-hour nor 3-hour buckets straddle a UTC day.
	for _, at := range []int64{day - HarnessUsageBucketMs, day - 1, day, day + HarnessUsageBucketMs - 1} {
		if err := s.RecordHarnessTokenUsage(ctx, at, "harness", "acct", "model", 1, 2, 3, 4, 1, 0); err != nil {
			t.Fatal(err)
		}
	}
	for _, at := range []int64{day - WerkUsageBucketMs, day - 1, day, day + WerkUsageBucketMs - 1} {
		b := WerkModelUsageBucket{BucketStart: FloorWerkBucketStart(at), Provider: "provider", AccountKey: "acct", Model: "model", Requests: 1, InputTokens: 1, CostUSD: 0.125, UpdatedAt: at}
		d := WerkModelUsageDaily{DayStart: b.BucketStart, Provider: b.Provider, AccountKey: b.AccountKey, Model: b.Model, Requests: b.Requests, InputTokens: b.InputTokens, CostUSD: b.CostUSD, UpdatedAt: at}
		if err := s.AddWerkModelUsageAndBucketDeltas(ctx, []WerkModelUsage{{Provider: b.Provider, AccountKey: b.AccountKey, Model: b.Model, Requests: b.Requests, InputTokens: b.InputTokens, CostUSD: b.CostUSD, UpdatedAt: at}}, []WerkModelUsageBucket{b}, 0, []WerkModelUsageDaily{d}, 0, nil); err != nil {
			t.Fatal(err)
		}
	}
	hs, err := s.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.LoadWerkModelUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hs) != 2 || len(ws) != 2 {
		t.Fatalf("daily row counts = %d, %d, want 2 each", len(hs), len(ws))
	}
	for i, wantDay := range []int64{day - UsageDayMs, day} {
		if hs[i].DayStart != wantDay || hs[i].InputTokens != 2 || hs[i].Turns != 2 || hs[i].ProjectRoot != "" {
			t.Fatalf("harness midnight fold = %+v", hs)
		}
		if ws[i].DayStart != wantDay || ws[i].Requests != 2 || ws[i].InputTokens != 2 || ws[i].CostUSD != 0.25 {
			t.Fatalf("werk midnight fold = %+v", ws)
		}
	}
	// since is inclusive and uses the supplied timestamp, without flooring it.
	for _, since := range []int64{day, day + 1} {
		h, err := s.LoadHarnessTokenUsageDaily(ctx, since)
		if err != nil {
			t.Fatal(err)
		}
		w, err := s.LoadWerkModelUsageDaily(ctx, since)
		if err != nil {
			t.Fatal(err)
		}
		want := 1
		if since > day {
			want = 0
		}
		if len(h) != want || len(w) != want {
			t.Fatalf("since %d returned %d, %d rows", since, len(h), len(w))
		}
	}
	before := usageDailySnapshot(t, s)
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, hs, day, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, ws, day, nil); err != nil {
		t.Fatal(err)
	}
	afterDaily := usageDailySnapshot(t, s)
	if len(afterDaily.HarnessTokenUsageDaily) != 1 || len(afterDaily.WerkModelUsageDaily) != 1 {
		t.Fatal("daily prune failed")
	}
	if !reflect.DeepEqual(before.HarnessTokenUsageBuckets, afterDaily.HarnessTokenUsageBuckets) ||
		!reflect.DeepEqual(before.WerkModelUsageBuckets, afterDaily.WerkModelUsageBuckets) ||
		!reflect.DeepEqual(before.WerkModelUsage, afterDaily.WerkModelUsage) {
		t.Fatal("daily prune changed source tables")
	}
	// Pure source prune must work for both paths and leave the retained daily
	// day untouched; lifetime Werk totals are not source buckets.
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, day+1, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, day+1, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	afterSource := usageDailySnapshot(t, s)
	if len(afterSource.HarnessTokenUsageBuckets) != 0 || len(afterSource.WerkModelUsageBuckets) != 0 {
		t.Fatal("source-only prune failed")
	}
	if !reflect.DeepEqual(afterDaily.HarnessTokenUsageDaily, afterSource.HarnessTokenUsageDaily) ||
		!reflect.DeepEqual(afterDaily.WerkModelUsageDaily, afterSource.WerkModelUsageDaily) ||
		!reflect.DeepEqual(before.WerkModelUsage, afterSource.WerkModelUsage) {
		t.Fatal("source prune changed daily or lifetime totals")
	}
}

func TestUsageProjectWorkspacesResolveOnceAndPruneAcrossBothTables(t *testing.T) {
	ctx := context.Background()
	s := openDailyUsageTestStore(t, Options{})
	day := 20000 * UsageDayMs
	h := HarnessTokenUsageDaily{DayStart: day, Harness: "harness", Model: "model", ProjectRoot: "/linked", InputTokens: 1}
	w := WerkModelUsageDaily{DayStart: day + UsageDayMs, Provider: "provider", Model: "model", ProjectRoot: "/linked", Requests: 1}
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{h}, 0, []UsageProjectWorkspace{
		{ProjectRoot: " /linked ", Workspace: " ", UpdatedAt: -1},
		{ProjectRoot: " ", Workspace: "/skip"},
		{ProjectRoot: "/orphan", Workspace: "/repo", UpdatedAt: day},
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0] != (UsageProjectWorkspace{ProjectRoot: "/linked"}) {
		t.Fatalf("empty mapping = %+v", rows)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{w}, 0, []UsageProjectWorkspace{{ProjectRoot: "/linked", Workspace: " /repo ", UpdatedAt: day}}); err != nil {
		t.Fatal(err)
	}
	// Resolved workspace and its update time survive later contradictory or
	// unresolved evidence from either flush.
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, nil, 0, []UsageProjectWorkspace{{ProjectRoot: "/linked", Workspace: "/wrong", UpdatedAt: day + 10}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, 0, []UsageProjectWorkspace{{ProjectRoot: "/linked", Workspace: "", UpdatedAt: day + 20}}); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rows[0] != (UsageProjectWorkspace{ProjectRoot: "/linked", Workspace: "/repo", UpdatedAt: day}) {
		t.Fatalf("resolved mapping overwritten: %+v", rows)
	}
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, nil, day+UsageDayMs, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ProjectRoot != "/linked" {
		t.Fatalf("Werk reference not retained / orphan not removed: %+v", rows)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, day+UsageDayMs, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("inclusive cutoff removed mapped day: %+v", rows)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, day+2*UsageDayMs, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 0 {
		t.Fatalf("unreferenced mapping survived: %+v", rows)
	}
	// Reverse direction: a Werk prune keeps a harness-only project mapping.
	h.ProjectRoot = "/harness-only"
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{h}, 0, []UsageProjectWorkspace{{ProjectRoot: h.ProjectRoot}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, day+2*UsageDayMs, nil); err != nil {
		t.Fatal(err)
	}
	rows, err = s.LoadUsageProjectWorkspaces(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].ProjectRoot != h.ProjectRoot {
		t.Fatalf("harness reference not retained: %+v", rows)
	}
}

func TestReconcileUsageDailyUnattributedOnlyAndEmptyCommitsNothing(t *testing.T) {
	ctx := context.Background()
	var commits atomic.Int64
	s := openDailyUsageTestStore(t, Options{Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	day := 20000 * UsageDayMs
	h := HarnessTokenUsageDaily{DayStart: day, Harness: "harness", Model: "model", ProjectRoot: "/project", InputTokens: 10, Turns: 1, UpdatedAt: day + 1}
	w := WerkModelUsageDaily{DayStart: day, Provider: "provider", Model: "model", ProjectRoot: "/project", Requests: 1, InputTokens: 10, CostUSD: 0.125, UpdatedAt: day + 1}
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{h}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{w}, 0, nil); err != nil {
		t.Fatal(err)
	}
	commits.Store(0)
	before := usageDailySnapshot(t, s)
	for i := 0; i < 2; i++ {
		if err := s.ReconcileUsageDaily(ctx, []HarnessTokenUsageDaily{h}, []WerkModelUsageDaily{w}); err != nil {
			t.Fatal(err)
		}
	}
	if commits.Load() != 2 {
		t.Fatalf("reconciliations used %d commits, want 2", commits.Load())
	}
	after := usageDailySnapshot(t, s)
	if after.HarnessTokenUsageDaily[h.Key()] != h || after.WerkModelUsageDaily[w.Key()] != w {
		t.Fatal("reconciliation modified attributed rows")
	}
	h.ProjectRoot = ""
	w.ProjectRoot = ""
	h.InputTokens *= 2
	h.Turns *= 2
	w.Requests *= 2
	w.InputTokens *= 2
	w.CostUSD *= 2
	if len(after.HarnessTokenUsageDaily) != 2 || after.HarnessTokenUsageDaily[h.Key()] != h ||
		len(after.WerkModelUsageDaily) != 2 || after.WerkModelUsageDaily[w.Key()] != w {
		t.Fatal("shortfalls were not added to unattributed rows")
	}
	if !reflect.DeepEqual(before.HarnessTokenUsageBuckets, after.HarnessTokenUsageBuckets) ||
		!reflect.DeepEqual(before.WerkModelUsageBuckets, after.WerkModelUsageBuckets) {
		t.Fatal("reconciliation changed source buckets")
	}
	commits.Store(0)
	if err := s.ReconcileUsageDaily(ctx, nil, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.ReconcileUsageDaily(ctx, []HarnessTokenUsageDaily{{DayStart: day, Model: "invalid"}, {DayStart: 0, Harness: "h", Model: "m", UpdatedAt: day}}, []WerkModelUsageDaily{{DayStart: day, Model: "invalid"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, []HarnessTokenUsageDaily{{DayStart: day, Harness: ""}}, 0, []UsageProjectWorkspace{{ProjectRoot: " "}}); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{{DayStart: day, Provider: ""}}, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageDeltas(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 0 {
		t.Fatalf("empty/invalid batches committed %d times", commits.Load())
	}
	if final := usageDailySnapshot(t, s); !reflect.DeepEqual(after, final) {
		t.Fatal("empty batches changed state")
	}
}

func TestUsageDailyBatchAndReconciliationRollbackTogether(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("reject transaction")
	var reject atomic.Bool
	var commits atomic.Int64
	s := openDailyUsageTestStore(t, Options{
		Observe: func(stage string) {
			if stage == "before-commit" {
				commits.Add(1)
			}
		},
		Fault: func(stage string) error {
			if stage == "before-commit" && reject.Load() {
				return boom
			}
			return nil
		},
	})
	day := 20000 * UsageDayMs
	h := HarnessTokenUsageDaily{DayStart: day, Harness: "harness", Model: "model", ProjectRoot: "/project", InputTokens: 1}
	w := WerkModelUsageDaily{DayStart: day, Provider: "provider", Model: "model", ProjectRoot: "/project", Requests: 1, CostUSD: 0.125}
	mapping := []UsageProjectWorkspace{{ProjectRoot: "/project", Workspace: "/repo", UpdatedAt: day}}
	before := usageDailySnapshot(t, s)
	harnessWrite := func() error {
		return s.AddHarnessTokenUsageBuckets(ctx, []HarnessTokenUsageBucket{{BucketStart: day, Harness: h.Harness, Model: h.Model, InputTokens: 1}}, 0, []HarnessTokenUsageDaily{h}, 0, mapping)
	}
	werkWrite := func() error {
		return s.AddWerkModelUsageAndBucketDeltas(ctx, []WerkModelUsage{{Provider: w.Provider, Model: w.Model, Requests: 1}}, []WerkModelUsageBucket{{BucketStart: day, Provider: w.Provider, Model: w.Model, Requests: 1}}, 0, []WerkModelUsageDaily{w}, 0, mapping)
	}
	reject.Store(true)
	for _, write := range []func() error{harnessWrite, werkWrite, func() error { return s.ReconcileUsageDaily(ctx, []HarnessTokenUsageDaily{h}, []WerkModelUsageDaily{w}) }} {
		if err := write(); !errors.Is(err, boom) {
			t.Fatalf("injected failure = %v", err)
		}
		if got := usageDailySnapshot(t, s); !reflect.DeepEqual(before, got) {
			t.Fatal("failed transaction partially persisted")
		}
	}
	reject.Store(false)
	commits.Store(0)
	if err := harnessWrite(); err != nil {
		t.Fatal(err)
	}
	if err := werkWrite(); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 2 {
		t.Fatalf("two source/daily/mapping writes used %d commits", commits.Load())
	}
	got := usageDailySnapshot(t, s)
	if got.HarnessTokenUsageDaily[h.Key()] != h || got.WerkModelUsageDaily[w.Key()] != w ||
		len(got.HarnessTokenUsageBuckets) != 1 || len(got.WerkModelUsageBuckets) != 1 || len(got.WerkModelUsage) != 1 || len(got.UsageProjectWorkspaces) != 1 {
		t.Fatal("retry lost or doubled a delta")
	}
}

func TestWerkUsageDailyAndPruneRequireImport(t *testing.T) {
	ctx := context.Background()
	s, err := Open(t.TempDir(), Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	w := WerkModelUsageDaily{DayStart: 20000 * UsageDayMs, Provider: "provider", Model: "model", Requests: 1}
	for _, write := range []func() error{
		func() error {
			return s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, []WerkModelUsageDaily{w}, 0, nil)
		},
		func() error { return s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 1, nil, 0, nil) },
		func() error { return s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, 1, nil) },
		func() error {
			return s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, nil, 0, []UsageProjectWorkspace{{ProjectRoot: "/project"}})
		},
		func() error { return s.ReconcileUsageDaily(ctx, nil, []WerkModelUsageDaily{w}) },
	} {
		if err := write(); !errors.Is(err, ErrNotImported) {
			t.Fatalf("Werk daily write before import = %v, want ErrNotImported", err)
		}
	}
}

func TestUsageDailyKeysStaySeparateAndLoadInOrder(t *testing.T) {
	ctx := context.Background()
	s := openDailyUsageTestStore(t, Options{})
	empty := usageDailySnapshot(t, s)
	if empty.HarnessTokenUsageDaily == nil || empty.WerkModelUsageDaily == nil || empty.UsageProjectWorkspaces == nil {
		t.Fatal("empty snapshot daily maps must be initialized")
	}
	day := 20000 * UsageDayMs
	// Descending input changes one dimension at a time. Every dimension must
	// remain part of both the SQLite primary key and the in-memory map key.
	harness := []HarnessTokenUsageDaily{
		{DayStart: day + UsageDayMs, Harness: "a", AccountKey: "a", Model: "a", ProjectRoot: "/a", InputTokens: 6},
		{DayStart: day, Harness: "b", AccountKey: "a", Model: "a", ProjectRoot: "/a", InputTokens: 5},
		{DayStart: day, Harness: "a", AccountKey: "b", Model: "a", ProjectRoot: "/a", InputTokens: 4},
		{DayStart: day, Harness: "a", AccountKey: "a", Model: "b", ProjectRoot: "/a", InputTokens: 3},
		{DayStart: day, Harness: "a", AccountKey: "a", Model: "a", ProjectRoot: "/b", InputTokens: 2},
		{DayStart: day, Harness: "a", AccountKey: "a", Model: "a", ProjectRoot: "/a", InputTokens: 1},
	}
	werk := []WerkModelUsageDaily{
		{DayStart: day + UsageDayMs, Provider: "a", AccountKey: "a", Model: "a", ProjectRoot: "/a", Requests: 6},
		{DayStart: day, Provider: "b", AccountKey: "a", Model: "a", ProjectRoot: "/a", Requests: 5},
		{DayStart: day, Provider: "a", AccountKey: "b", Model: "a", ProjectRoot: "/a", Requests: 4},
		{DayStart: day, Provider: "a", AccountKey: "a", Model: "b", ProjectRoot: "/a", Requests: 3},
		{DayStart: day, Provider: "a", AccountKey: "a", Model: "a", ProjectRoot: "/b", Requests: 2},
		{DayStart: day, Provider: "a", AccountKey: "a", Model: "a", ProjectRoot: "/a", Requests: 1},
	}
	if err := s.AddHarnessTokenUsageBuckets(ctx, nil, 0, harness, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, werk, 0, nil); err != nil {
		t.Fatal(err)
	}
	hs, err := s.LoadHarnessTokenUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := s.LoadWerkModelUsageDaily(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	snap := usageDailySnapshot(t, s)
	if len(hs) != 6 || len(ws) != 6 || len(snap.HarnessTokenUsageDaily) != 6 || len(snap.WerkModelUsageDaily) != 6 {
		t.Fatal("key dimensions collapsed")
	}
	for i := 0; i < 6; i++ {
		wantH, wantW := harness[5-i], werk[5-i]
		if hs[i] != wantH || ws[i] != wantW || snap.HarnessTokenUsageDaily[wantH.Key()] != wantH || snap.WerkModelUsageDaily[wantW.Key()] != wantW {
			t.Fatalf("row %d out of order or map key lost a dimension: %+v / %+v", i, hs[i], ws[i])
		}
	}
}
