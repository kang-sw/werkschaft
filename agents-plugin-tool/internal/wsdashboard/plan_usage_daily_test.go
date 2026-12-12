package wsdashboard

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func openUsageDailyMeta(t *testing.T, opts wsmeta.Options) *wsmeta.Store {
	t.Helper()
	opts.CheckpointIdle = -1
	meta, err := wsmeta.Open(t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = meta.Close() })
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	return meta
}

func usageDailyMetaSnapshot(t *testing.T, meta *wsmeta.Store) *wsmeta.Snapshot {
	t.Helper()
	snap, err := meta.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return snap
}

func newUsageDailyPlan(t *testing.T, meta *wsmeta.Store, now time.Time, opts planUsageStoreOptions) *planUsageStore {
	t.Helper()
	opts.now = func() time.Time { return now }
	s, err := newPlanUsageStoreFromMeta(meta.Dir(), "", func(string) string { return "" }, meta, usageDailyMetaSnapshot(t, meta), opts)
	if err != nil {
		t.Fatal(err)
	}
	s.tokenFlushDebounce, s.werkFlushDebounce = time.Hour, time.Hour
	t.Cleanup(func() { s.close(context.Background()) })
	return s
}

func TestUsageDailyReconciliationBackfillsCoveredSourceHistory(t *testing.T) {
	ctx := context.Background()
	var commits atomic.Int64
	meta := openUsageDailyMeta(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	now := time.Date(2026, 12, 5, 10, 17, 0, 0, time.UTC)
	var harness []wsmeta.HarnessTokenUsageBucket
	var werk []wsmeta.WerkModelUsageBucket
	for at := harnessTokenRetentionCutoffMs(now.UnixMilli()); at <= now.UnixMilli(); at += wsmeta.HarnessUsageBucketMs {
		harness = append(harness, wsmeta.HarnessTokenUsageBucket{BucketStart: at, Harness: "claude", AccountKey: "account", Model: "h", InputTokens: 2, OutputTokens: 3, CacheReadTokens: 5, CacheWriteTokens: 7, Turns: 1, UpdatedAt: at})
	}
	for at := werkRetentionCutoffMs(now.UnixMilli()); at <= now.UnixMilli(); at += wsmeta.WerkUsageBucketMs {
		werk = append(werk, wsmeta.WerkModelUsageBucket{BucketStart: at, Provider: "openrouter", AccountKey: "account", Model: "w", Requests: 1, InputTokens: 2, OutputTokens: 3, CachedTokens: 5, CacheWriteTokens: 7, ReasoningTokens: 11, CostUSD: .125, UpdatedAt: at})
	}
	if err := meta.AddHarnessTokenUsageBuckets(ctx, harness, 0, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, werk, 0, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	commits.Store(0)
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if n := commits.Load(); n != 1 {
		t.Fatalf("startup commits = %d, want one shared reconciliation", n)
	}
	wantH := map[wsmeta.HarnessTokenUsageDailyKey]wsmeta.HarnessTokenUsageDaily{}
	wantW := map[wsmeta.WerkModelUsageDailyKey]wsmeta.WerkModelUsageDaily{}
	for _, b := range harness {
		d := harnessDailyFromBucket(b, "")
		if d.DayStart >= ceilUsageDay(harnessTokenRetentionCutoffMs(now.UnixMilli())) {
			addHarnessDaily(wantH, d)
		}
	}
	for _, b := range werk {
		d := werkDailyFromBucket(b, "")
		if d.DayStart >= ceilUsageDay(werkRetentionCutoffMs(now.UnixMilli())) {
			addWerkDaily(wantW, d)
		}
	}
	if len(wantH) != 35 || len(wantW) != 14 {
		t.Fatalf("fixture coverage = %d/%d days", len(wantH), len(wantW))
	}
	snap := usageDailyMetaSnapshot(t, meta)
	if !reflect.DeepEqual(snap.HarnessTokenUsageDaily, wantH) || !reflect.DeepEqual(snap.WerkModelUsageDaily, wantW) {
		t.Fatal("reconciliation differs from covered source sums")
	}
	if !reflect.DeepEqual(s.harnessDaily, wantH) || !reflect.DeepEqual(s.werkDaily, wantW) {
		t.Fatal("reconciliation not applied to RAM")
	}
	commits.Store(0)
	_ = newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if n := commits.Load(); n != 0 {
		t.Fatalf("consistent startup committed %d times", n)
	}
}

func TestUsageDailyReconciliationFrozenAttributionDowngradeAndRounding(t *testing.T) {
	ctx := context.Background()
	var commits atomic.Int64
	meta := openUsageDailyMeta(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	now := time.Date(2026, 12, 5, 10, 17, 0, 0, time.UTC)
	day := wsmeta.FloorUTCDayStart(now.UnixMilli())
	oldH := ceilUsageDay(harnessTokenRetentionCutoffMs(now.UnixMilli())) - wsmeta.UsageDayMs
	oldW := ceilUsageDay(werkRetentionCutoffMs(now.UnixMilli())) - wsmeta.UsageDayMs
	root := filepath.Clean("/attributed")
	hs := []wsmeta.HarnessTokenUsageBucket{
		{BucketStart: oldH + 12*wsmeta.HarnessUsageBucketMs, Harness: "h", Model: "m", InputTokens: 99, Turns: 99},
		{BucketStart: day, Harness: "h", Model: "m", InputTokens: 4, OutputTokens: 2, Turns: 1},
	}
	hd := []wsmeta.HarnessTokenUsageDaily{
		{DayStart: oldH, Harness: "h", Model: "m", ProjectRoot: root, InputTokens: 1, Turns: 1},
		{DayStart: day, Harness: "h", Model: "m", ProjectRoot: root, InputTokens: 9, OutputTokens: 2, Turns: 1},
	}
	ws := []wsmeta.WerkModelUsageBucket{
		{BucketStart: oldW + 12*wsmeta.HarnessUsageBucketMs, Provider: "p", Model: "m", Requests: 99, CostUSD: 99},
		{BucketStart: day, Provider: "p", Model: "m", Requests: 1, CostUSD: .1},
		{BucketStart: day + wsmeta.WerkUsageBucketMs, Provider: "p", Model: "m", Requests: 1, CostUSD: .2},
	}
	wd := []wsmeta.WerkModelUsageDaily{
		{DayStart: oldW, Provider: "p", Model: "m", ProjectRoot: root, Requests: 1, CostUSD: .01},
		{DayStart: day, Provider: "p", Model: "m", ProjectRoot: root, Requests: 2, CostUSD: .3},
	}
	if err := meta.AddHarnessTokenUsageBuckets(ctx, hs, 0, hd, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, ws, 0, wd, 0, nil); err != nil {
		t.Fatal(err)
	}
	commits.Store(0)
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if commits.Load() != 0 {
		t.Fatal("consistent/overcounted/rounded history must not commit")
	}
	if !reflect.DeepEqual(s.HarnessTokenUsageDaily(0), hd) || !reflect.DeepEqual(s.WerkModelUsageDaily(0), wd) {
		t.Fatal("attributed or frozen rows changed")
	}
	// An older binary wrote only source tables. Each column heals independently:
	// excess attributed input must not hide an output shortfall.
	if err := meta.AddHarnessTokenUsageBuckets(ctx, []wsmeta.HarnessTokenUsageBucket{{BucketStart: day, Harness: "h", Model: "m", InputTokens: 1, OutputTokens: 7, CacheReadTokens: 3, CacheWriteTokens: 4, Turns: 2}}, 0, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, []wsmeta.WerkModelUsageBucket{{BucketStart: day, Provider: "p", Model: "m", Requests: 2, InputTokens: 3, OutputTokens: 5, CachedTokens: 7, CacheWriteTokens: 11, ReasoningTokens: 13, CostUSD: .5}}, 0, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	commits.Store(0)
	healed := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if commits.Load() != 1 {
		t.Fatalf("downgrade healing commits = %d", commits.Load())
	}
	hkey := wsmeta.HarnessTokenUsageDailyKey{DayStart: day, Harness: "h", Model: "m"}
	wkey := wsmeta.WerkModelUsageDailyKey{DayStart: day, Provider: "p", Model: "m"}
	h, w := healed.harnessDaily[hkey], healed.werkDaily[wkey]
	if h.InputTokens != 0 || h.OutputTokens != 7 || h.CacheReadTokens != 3 || h.CacheWriteTokens != 4 || h.Turns != 2 {
		t.Fatalf("harness shortfall = %+v", h)
	}
	if w.Requests != 2 || w.InputTokens != 3 || w.OutputTokens != 5 || w.CachedTokens != 7 || w.CacheWriteTokens != 11 || w.ReasoningTokens != 13 || math.Abs(w.CostUSD-.5) > 1e-9 {
		t.Fatalf("werk shortfall = %+v", w)
	}
	for _, row := range hd {
		if healed.harnessDaily[row.Key()] != row {
			t.Fatal("attributed harness row lowered")
		}
	}
	for _, row := range wd {
		if healed.werkDaily[row.Key()] != row {
			t.Fatal("attributed werk row lowered")
		}
	}
	commits.Store(0)
	_ = newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if commits.Load() != 0 {
		t.Fatal("healed startup must commit nothing")
	}
}

func TestUsageDailyProjectAttributionWorkspaceRetryAndMemoryReads(t *testing.T) {
	ctx := context.Background()
	var commits atomic.Int64
	meta := openUsageDailyMeta(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" {
			commits.Add(1)
		}
	}})
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	main := filepath.Join(t.TempDir(), "missing-main")
	linked := filepath.Join(t.TempDir(), "missing-linked")
	unknown := filepath.Join(t.TempDir(), "missing-folder")
	d := &Daemon{index: &Index{sessions: map[string]*indexEntry{}}, rail: &railLister{repos: map[string]railRepo{}}}
	d.rail.read = func(string, []Registration) (RepoWorktrees, error) {
		t.Error("workspace resolution scheduled Git")
		return RepoWorktrees{}, errors.New("unexpected Git")
	}
	for id, root := range map[string]string{"main": main, "linked": linked} {
		d.index.sessions[id] = &indexEntry{session: Session{Registration: Registration{Project: root, GitCommonDir: filepath.Join(main, ".git")}}}
		d.index.publishRowsForTest()
	}
	s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{workspace: d.usageProjectWorkspace})
	commits.Store(0)
	before := wsstate.FileIOCounters()["file_io_total"]
	for _, root := range []string{main, linked, unknown} {
		// Normalization preserves project identity without probing these absent paths.
		spelling := root + string(filepath.Separator) + "child" + string(filepath.Separator) + ".."
		s.recordTokenUsage(HarnessTokenUsageDelta{ProjectRoot: spelling, AtMs: now.UnixMilli(), Harness: "claude", Model: "h", Input: 10, Output: 2, CacheRead: 3, CacheWrite: 4, Turns: 1})
		s.recordWerkUsage(WerkUsageDelta{ProjectRoot: spelling, At: now.UnixMilli(), Provider: "p", Model: "w", InputTokens: 7, OutputTokens: 2, CachedTokens: 3, CacheWriteTokens: 4, ReasoningTokens: 5, CostUSD: .125})
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("delta path touched %d files", n)
	}
	if len(s.HarnessTokenUsageDaily(0)) != 3 || len(s.WerkModelUsageDaily(0)) != 3 {
		t.Fatal("RAM daily rows must exist before flush")
	}
	if commits.Load() != 0 {
		t.Fatal("recording committed synchronously")
	}
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 1 {
		t.Fatal("harness flush must use one source/daily/map transaction")
	}
	if err := s.flushWerkUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if commits.Load() != 2 {
		t.Fatal("werk flush must use one source/daily/map transaction")
	}
	for _, mapping := range s.UsageProjectWorkspaces() {
		want := normalizeUsageProjectRoot(main)
		if mapping.ProjectRoot == normalizeUsageProjectRoot(unknown) {
			want = ""
		}
		if mapping.Workspace != want {
			t.Fatalf("mapping = %+v, want %q", mapping, want)
		}
	}
	snap := usageDailyMetaSnapshot(t, meta)
	var ht, wt int64
	for _, row := range snap.HarnessTokenUsageDaily {
		ht += row.InputTokens
	}
	for _, row := range snap.WerkModelUsageDaily {
		wt += row.InputTokens
	}
	var sourceH, sourceW int64
	for _, row := range snap.HarnessTokenUsageBuckets {
		sourceH += row.InputTokens
	}
	for _, row := range snap.WerkModelUsageBuckets {
		sourceW += row.InputTokens
	}
	if ht != 30 || ht != sourceH || wt != 21 || wt != sourceW {
		t.Fatalf("daily/source totals: %d/%d %d/%d", ht, sourceH, wt, sourceW)
	}
	// Registration arrives after an unresolved map row was persisted.
	d.index.mu.Lock()
	d.index.sessions["unknown"] = &indexEntry{session: Session{Registration: Registration{Project: unknown, GitCommonDir: filepath.Join(main, ".git")}}}
	d.index.publishRowsForTest()
	d.index.mu.Unlock()
	s.recordTokenUsage(HarnessTokenUsageDelta{ProjectRoot: unknown, AtMs: now.UnixMilli(), Harness: "claude", Model: "h", Input: 1})
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	if got := s.usageWorkspaces[normalizeUsageProjectRoot(unknown)].Workspace; got != normalizeUsageProjectRoot(main) {
		t.Fatalf("later evidence did not resolve: %q", got)
	}
	snap = usageDailyMetaSnapshot(t, meta)
	if !reflect.DeepEqual(s.usageWorkspaces, snap.UsageProjectWorkspaces) {
		t.Fatal("workspace RAM differs from SQLite")
	}
	// Copies and inclusive filters serve only RAM, even after closing SQLite.
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	before = wsstate.FileIOCounters()["file_io_total"]
	for i := 0; i < 50; i++ {
		h, w, mappings := s.HarnessTokenUsageDaily(0), s.WerkModelUsageDaily(0), s.UsageProjectWorkspaces()
		h[0].InputTokens, w[0].CostUSD, mappings[0].Workspace = -1, -1, "changed copy"
	}
	if s.HarnessTokenUsageDaily(0)[0].InputTokens < 0 || s.WerkModelUsageDaily(0)[0].CostUSD < 0 || s.UsageProjectWorkspaces()[0].Workspace == "changed copy" {
		t.Fatal("accessor leaked mutable memory")
	}
	if len(s.HarnessTokenUsageDaily(now.UnixMilli())) != 0 || len(s.WerkModelUsageDaily(now.UnixMilli())) != 0 {
		t.Fatal("since must not floor to the UTC day")
	}
	if n := wsstate.FileIOCounters()["file_io_total"] - before; n != 0 {
		t.Fatalf("steady reads touched %d files", n)
	}
	t.Log("record/read wrapper file operations: 0; source+daily+workspace: one commit per flush")
}

func TestUsageDailyWorkspaceRepositoryEvidenceOnly(t *testing.T) {
	main, linked := filepath.Clean("/repo"), filepath.Clean("/linked")
	d := &Daemon{index: &Index{sessions: map[string]*indexEntry{}}, rail: &railLister{repos: map[string]railRepo{main: {Read: true, Entries: []railWorktreeEntry{{Path: linked}}}}}}
	child := filepath.Join(linked, "subdir")
	if got := d.usageProjectWorkspace(child); got != normalizeUsageProjectRoot(main) {
		t.Fatalf("rail inference = %q", got)
	}
	cached := filepath.Clean("/cached")
	railFallbacks.Store(cached, main)
	t.Cleanup(func() { railFallbacks.Delete(cached) })
	if got := d.usageProjectWorkspace(cached); got != normalizeUsageProjectRoot(main) {
		t.Fatalf("cached evidence = %q", got)
	}
	plain := filepath.Clean("/unknown-folder")
	railFallbacks.Store(plain, "")
	t.Cleanup(func() { railFallbacks.Delete(plain) })
	if got := d.usageProjectWorkspace(plain); got != "" {
		t.Fatalf("plain-folder guess = %q", got)
	}
	// GitCommonDir wins over cached evidence and rail inference.
	d.index.sessions["r"] = &indexEntry{session: Session{Registration: Registration{Project: cached, GitCommonDir: filepath.Join(linked, ".git")}}}
	d.index.publishRowsForTest()
	if got := d.usageProjectWorkspace(cached); got != normalizeUsageProjectRoot(linked) {
		t.Fatalf("registration priority = %q", got)
	}
	if got := normalizeUsageProjectRoot(""); got != "" {
		t.Fatalf("empty root normalized to %q", got)
	}
}

func TestUsageDailyRetentionOverrideAndWorkspacePrune(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 17, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		retention func() time.Duration
		days      int
	}{
		{"default", nil, 180}, {"invalid", func() time.Duration { return -1 }, 180},
		{"short", func() time.Duration { return 45 * 24 * time.Hour }, 180},
		{"override", func() time.Duration { return 200 * 24 * time.Hour }, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			meta := openUsageDailyMeta(t, wsmeta.Options{})
			ctx := context.Background()
			day := wsmeta.FloorUTCDayStart(now.UnixMilli())
			var h []wsmeta.HarnessTokenUsageDaily
			var w []wsmeta.WerkModelUsageDaily
			var mappings []wsmeta.UsageProjectWorkspace
			for _, age := range []int{201, 200, 181, 180, 179} {
				at := day - int64(age)*wsmeta.UsageDayMs
				root := filepath.Join("/history", time.UnixMilli(at).UTC().Format("2006-01-02"))
				h = append(h, wsmeta.HarnessTokenUsageDaily{DayStart: at, Harness: "h", Model: "m", ProjectRoot: root, InputTokens: 1})
				w = append(w, wsmeta.WerkModelUsageDaily{DayStart: at, Provider: "p", Model: "m", ProjectRoot: root, Requests: 1})
				mappings = append(mappings, wsmeta.UsageProjectWorkspace{ProjectRoot: root, Workspace: filepath.Clean("/repo")})
			}
			if err := meta.AddHarnessTokenUsageBuckets(ctx, nil, 0, h, 0, mappings); err != nil {
				t.Fatal(err)
			}
			if err := meta.AddWerkModelUsageAndBucketDeltas(ctx, nil, nil, 0, w, 0, nil); err != nil {
				t.Fatal(err)
			}
			s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{retention: tc.retention})
			s.recordTokenUsage(HarnessTokenUsageDelta{AtMs: now.UnixMilli(), Harness: "h", Model: "m", Input: 1})
			s.recordWerkUsage(WerkUsageDelta{At: now.UnixMilli(), Provider: "p", Model: "m", InputTokens: 1})
			if err := s.flushTokenUsage(ctx); err != nil {
				t.Fatal(err)
			}
			// Werk still references all old roots until its own daily prune.
			if len(s.UsageProjectWorkspaces()) != 5 {
				t.Fatal("harness prune removed werk-referenced mappings")
			}
			if err := s.flushWerkUsage(ctx); err != nil {
				t.Fatal(err)
			}
			wantRows := 3 // age 180 and 179, plus today
			if tc.days == 200 {
				wantRows = 5
			}
			if len(s.HarnessTokenUsageDaily(0)) != wantRows || len(s.WerkModelUsageDaily(0)) != wantRows || len(s.UsageProjectWorkspaces()) != wantRows-1 {
				t.Fatalf("retained rows = %d/%d/maps %d", len(s.HarnessTokenUsageDaily(0)), len(s.WerkModelUsageDaily(0)), len(s.UsageProjectWorkspaces()))
			}
			snap := usageDailyMetaSnapshot(t, meta)
			if !reflect.DeepEqual(s.harnessDaily, snap.HarnessTokenUsageDaily) || !reflect.DeepEqual(s.werkDaily, snap.WerkModelUsageDaily) || !reflect.DeepEqual(s.usageWorkspaces, snap.UsageProjectWorkspaces) {
				t.Fatal("pruned RAM differs from SQLite")
			}
			cutoff := day - int64(tc.days)*wsmeta.UsageDayMs
			for _, row := range s.HarnessTokenUsageDaily(0) {
				if row.DayStart < cutoff {
					t.Fatal("kept expired daily row")
				}
			}
		})
	}
}

func TestUsageDailyFailedFlushRestoresConcurrentDeltas(t *testing.T) {
	for _, source := range []string{"harness", "werk"} {
		t.Run(source, func(t *testing.T) {
			var reject atomic.Bool
			entered, release, finished := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var commits atomic.Int64
			meta := openUsageDailyMeta(t, wsmeta.Options{
				Observe: func(stage string) {
					if stage == "before-commit" {
						commits.Add(1)
					}
				},
				Fault: func(stage string) error {
					if stage == "before-commit" && reject.Swap(false) {
						close(entered)
						<-release
						return errors.New("injected rollback")
					}
					return nil
				},
			})
			now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
			s := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{workspace: func(string) string { return filepath.Clean("/repo") }})
			record := func(n int64) {
				if source == "harness" {
					s.recordTokenUsage(HarnessTokenUsageDelta{ProjectRoot: filepath.Clean("/linked"), AtMs: now.UnixMilli(), Harness: "h", Model: "m", Input: n})
				} else {
					s.recordWerkUsage(WerkUsageDelta{ProjectRoot: filepath.Clean("/linked"), At: now.UnixMilli(), Provider: "p", Model: "m", InputTokens: n, CostUSD: float64(n) / 8})
				}
			}
			flush := s.flushTokenUsage
			if source == "werk" {
				flush = s.flushWerkUsage
			}
			record(5)
			reject.Store(true)
			var flushErr error
			go func() { flushErr = flush(context.Background()); close(finished) }()
			// Cleanup releases the blocked writer before joining it even on failure.
			var released atomic.Bool
			unblock := func() {
				if !released.Swap(true) {
					close(release)
				}
			}
			t.Cleanup(func() { unblock(); wstestutil.WaitSignal(t, "failed flush joined", finished) })
			wstestutil.WaitSignal(t, "flush entered transaction", entered)
			record(7)
			unblock()
			wstestutil.WaitSignal(t, "failed flush returned", finished)
			if flushErr == nil {
				t.Fatal("expected rollback")
			}
			if len(s.UsageProjectWorkspaces()) != 0 {
				t.Fatal("failed flush published workspace mapping")
			}
			commits.Store(0)
			if err := flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if commits.Load() != 1 {
				t.Fatal("retry must use one transaction")
			}
			snap := usageDailyMetaSnapshot(t, meta)
			if source == "harness" {
				if len(snap.HarnessTokenUsageBuckets) != 1 || len(snap.HarnessTokenUsageDaily) != 1 {
					t.Fatal("retry lost harness rows")
				}
				for _, row := range snap.HarnessTokenUsageBuckets {
					if row.InputTokens != 12 || row.Turns != 2 {
						t.Fatalf("source = %+v", row)
					}
				}
				for _, row := range snap.HarnessTokenUsageDaily {
					if row.InputTokens != 12 || row.Turns != 2 {
						t.Fatalf("daily = %+v", row)
					}
				}
				if !reflect.DeepEqual(s.harnessDaily, snap.HarnessTokenUsageDaily) {
					t.Fatal("RAM double-counted harness retry")
				}
			} else {
				for _, row := range snap.WerkModelUsage {
					if row.InputTokens != 12 || row.Requests != 2 || row.CostUSD != 1.5 {
						t.Fatalf("lifetime = %+v", row)
					}
				}
				for _, row := range snap.WerkModelUsageBuckets {
					if row.InputTokens != 12 || row.Requests != 2 || row.CostUSD != 1.5 {
						t.Fatalf("source = %+v", row)
					}
				}
				for _, row := range snap.WerkModelUsageDaily {
					if row.InputTokens != 12 || row.Requests != 2 || row.CostUSD != 1.5 {
						t.Fatalf("daily = %+v", row)
					}
				}
				if !reflect.DeepEqual(s.werkDaily, snap.WerkModelUsageDaily) {
					t.Fatal("RAM double-counted werk retry")
				}
			}
			if len(s.UsageProjectWorkspaces()) != 1 {
				t.Fatal("retry lost workspace mapping")
			}
			commits.Store(0)
			if err := flush(context.Background()); err != nil {
				t.Fatal(err)
			}
			if commits.Load() != 0 {
				t.Fatal("unchanged flush committed")
			}
		})
	}
}

func TestUsageDailyStartupReconciliationFailureIsNonFatal(t *testing.T) {
	var reject atomic.Bool
	meta := openUsageDailyMeta(t, wsmeta.Options{Fault: func(stage string) error {
		if stage == "before-commit" && reject.Load() {
			return errors.New("reconciliation fault")
		}
		return nil
	}})
	now := time.Now()
	if err := meta.AddHarnessTokenUsageBuckets(context.Background(), []wsmeta.HarnessTokenUsageBucket{{BucketStart: wsmeta.FloorHarnessBucketStart(now.UnixMilli()), Harness: "h", Model: "m", InputTokens: 1}}, 0, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	reject.Store(true)
	s, err := newPlanUsageStoreFromMeta(meta.Dir(), "", nil, meta, usageDailyMetaSnapshot(t, meta))
	if err == nil || s == nil {
		t.Fatalf("startup = %v, %v; want a usable store and the reconciliation error", s, err)
	}
	t.Cleanup(func() { s.close(context.Background()) })
	if len(s.HarnessTokenUsageDaily(0)) != 0 {
		t.Fatal("failed reconciliation applied daily rows in memory")
	}
	if len(usageDailyMetaSnapshot(t, meta).HarnessTokenUsageDaily) != 0 {
		t.Fatal("failed reconciliation committed daily rows")
	}
	reject.Store(false)
	healed := newUsageDailyPlan(t, meta, now, planUsageStoreOptions{})
	if len(healed.HarnessTokenUsageDaily(0)) != 1 {
		t.Fatal("recovery did not backfill")
	}
}
