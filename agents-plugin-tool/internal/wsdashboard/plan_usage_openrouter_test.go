package wsdashboard

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

type fakeOpenRouterStore struct {
	mu         sync.Mutex
	configured bool
	masked     string
	rejected   bool
	gen        uint64
	calls      int
	snap       wscred.OpenRouterUsageSnapshot
	err        error
}

func (f *fakeOpenRouterStore) OpenRouterUsageMeta() (bool, string, bool, uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.configured, f.masked, f.rejected, f.gen
}

func (f *fakeOpenRouterStore) ProbeOpenRouterUsage(_ context.Context) (wscred.OpenRouterUsageSnapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	return f.snap, f.err
}

func ptrFloat(v float64) *float64 { return &v }

func TestPlanUsageOpenRouterHybridCardAndDebounce(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	s := newPlanUsageStoreBase(dir, dir, func(string) string { return "" })
	defer s.close(context.Background())
	s.now = func() time.Time { return now }

	fake := &fakeOpenRouterStore{
		configured: true,
		masked:     "sk-or-***9999",
		gen:        1,
		snap: wscred.OpenRouterUsageSnapshot{
			Credits: &wscred.OpenRouterCredits{TotalCredits: 100, TotalUsage: 22.5},
			Key: &wscred.OpenRouterKeyLimits{
				Limit:          ptrFloat(50),
				LimitRemaining: ptrFloat(37.5),
				UsageDaily:     ptrFloat(1.2),
				UsageWeekly:    ptrFloat(5.4),
				UsageMonthly:   ptrFloat(12.5),
			},
			AsOf: now.UnixMilli(),
		},
	}
	s.credentials = fake

	s.recordWerkUsage(WerkUsageDelta{
		Provider:     "openrouter",
		Model:        "anthropic/claude-sonnet-4",
		InputTokens:  1200,
		OutputTokens: 300,
		CostUSD:      0.045,
		At:           now.UnixMilli(),
	})

	// First refresh triggers background probe.
	s.refreshOpenRouter()
	s.probes.Wait()
	if fake.calls != 1 {
		t.Fatalf("expected 1 probe call, got %d", fake.calls)
	}

	// Second refresh within 10 minutes is debounced (no additional probe).
	now = now.Add(9 * time.Minute)
	s.refreshOpenRouter()
	s.probes.Wait()
	if fake.calls != 1 {
		t.Fatalf("expected debounce to hold at 1 probe call, got %d", fake.calls)
	}

	// After 10 minutes, refresh probes again.
	now = now.Add(2 * time.Minute)
	s.refreshOpenRouter()
	s.probes.Wait()
	if fake.calls != 2 {
		t.Fatalf("expected probe after 10m debounce, got %d", fake.calls)
	}

	// Serve /rail/usage and verify additive hybrid JSON shape.
	d := &Daemon{dir: dir, planUsage: s, harnesses: testHarnessTraits(), index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{}}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/rail/usage", nil)
	d.handlePlanUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
	}
	var payload struct {
		Entries []planUsageEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(payload.Entries) != 1 || payload.Entries[0].Harness != "openrouter" {
		t.Fatalf("unexpected entries: %+v", payload.Entries)
	}
	e := payload.Entries[0]
	if e.AccountLabel != "sk-or-***9999" || e.OpenRouter == nil {
		t.Fatalf("unexpected openrouter entry: %+v", e)
	}
	if e.OpenRouter.Balance == nil || *e.OpenRouter.Balance != 77.5 {
		t.Fatalf("expected balance 77.5, got %+v", e.OpenRouter.Balance)
	}
	if e.OpenRouter.UsageDaily == nil || *e.OpenRouter.UsageDaily != 1.2 || len(e.OpenRouter.Models) != 1 || e.OpenRouter.Models[0].Model != "anthropic/claude-sonnet-4" {
		t.Fatalf("unexpected hybrid view: %+v", e.OpenRouter)
	}
}

func TestPlanUsageOpenRouterCreditsRestrictedKeepsKeyMetrics(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 11, 28, 10, 0, 0, 0, time.UTC)
	s := newPlanUsageStoreBase(dir, dir, func(string) string { return "" })
	defer s.close(context.Background())
	s.now = func() time.Time { return now }

	s.credentials = &fakeOpenRouterStore{
		configured: true,
		masked:     "sk-or-***1111",
		gen:        1,
		snap: wscred.OpenRouterUsageSnapshot{
			CreditsRestricted: true,
			CreditsStatus:     http.StatusForbidden,
			KeyStatus:         http.StatusOK,
			Key: &wscred.OpenRouterKeyLimits{
				UsageDaily:   ptrFloat(0.75),
				UsageMonthly: ptrFloat(9.25),
			},
			AsOf: now.UnixMilli(),
		},
	}
	s.refreshOpenRouter()
	s.probes.Wait()

	entries := s.entries()
	if len(entries) != 1 || entries[0].Harness != "openrouter" {
		t.Fatalf("unexpected entries: %+v", entries)
	}
	e := entries[0]
	if e.Status != "" {
		t.Fatalf("credits 403 must not mark card errored/rejected: %q", e.Status)
	}
	if !e.OpenRouter.CreditsRestricted || e.OpenRouter.Balance != nil || e.OpenRouter.TotalCredits != nil {
		t.Fatalf("expected restricted credits without balance: %+v", e.OpenRouter)
	}
	if e.OpenRouter.UsageDaily == nil || *e.OpenRouter.UsageDaily != 0.75 {
		t.Fatalf("expected key daily spend: %+v", e.OpenRouter)
	}
	raw, _ := json.Marshal(e)
	if strings.Contains(string(raw), "totalCredits") || strings.Contains(string(raw), "balance") {
		t.Fatalf("unavailable credit fields must be omitted: %s", raw)
	}
}

func TestPlanUsageOpenRouterBalanceBucketsTopUpDetectionAndKeyRotation(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	var commitCalls atomic.Int32
	meta, err := wsmeta.Open(dir, wsmeta.Options{
		CheckpointIdle: -1,
		Observe: func(stage string) {
			if stage == "before-commit" {
				commitCalls.Add(1)
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		_ = meta.Close()
		t.Fatal(err)
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		_ = meta.Close()
		t.Fatal(err)
	}
	commitCalls.Store(0)

	now := time.Date(2026, 11, 29, 1, 0, 0, 0, time.UTC)
	s, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	s.openRouterDebounce = time.Minute

	fake := &fakeOpenRouterStore{
		configured: true,
		masked:     "sk-or-***1234",
		gen:        1,
		snap: wscred.OpenRouterUsageSnapshot{
			Credits: &wscred.OpenRouterCredits{TotalCredits: 100, TotalUsage: 60},
			AsOf:    now.UnixMilli(),
		},
	}
	s.credentials = fake

	// Probe 1: first observation establishes baseline without fabricating a top-up.
	s.refreshOpenRouter()
	s.probes.Wait()
	if got := commitCalls.Load(); got != 1 {
		t.Fatalf("expected 1 SQLite commit on initial balance bucket, got %d", got)
	}

	// Probe 2: identical values in the same 3h bucket must NOT trigger a redundant SQLite write.
	now = now.Add(2 * time.Minute)
	fake.mu.Lock()
	fake.snap.AsOf = now.UnixMilli()
	fake.mu.Unlock()
	s.refreshOpenRouter()
	s.probes.Wait()
	if got := commitCalls.Load(); got != 1 {
		t.Fatalf("expected 0 extra SQLite commits on unchanged balance bucket, got %d total", got)
	}

	// Probe 3: user tops up +$50 and spends $2 in the next 3h bucket -> topupUsd = 50.
	now = now.Add(3 * time.Hour)
	fake.mu.Lock()
	fake.snap = wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 150, TotalUsage: 62},
		AsOf:    now.UnixMilli(),
	}
	fake.mu.Unlock()
	s.refreshOpenRouter()
	s.probes.Wait()
	if got := commitCalls.Load(); got != 2 {
		t.Fatalf("expected 2nd SQLite commit on top-up bucket, got %d", got)
	}

	// Probe 4: key rotation (gen 1 -> 2) with higher TotalCredits must NOT fabricate a top-up.
	now = now.Add(3 * time.Hour)
	fake.mu.Lock()
	fake.gen = 2
	fake.masked = "sk-or-***9999"
	fake.snap = wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 500, TotalUsage: 10},
		AsOf:    now.UnixMilli(),
	}
	fake.mu.Unlock()
	s.refreshOpenRouter()
	s.probes.Wait()

	// Verify /rail/usage?history=1 balanceBuckets strictly from RAM.
	d := &Daemon{dir: dir, planUsage: s, harnesses: testHarnessTraits(), index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{}}
	rec := httptest.NewRecorder()
	d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	var resp struct {
		WerkHistory *werkHistoryPayload `json:"werkHistory"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.WerkHistory == nil || len(resp.WerkHistory.BalanceBuckets) != 3 {
		t.Fatalf("expected 3 balanceBuckets, got %+v", resp.WerkHistory)
	}
	bb := resp.WerkHistory.BalanceBuckets
	if math.Abs(bb[0].Balance-40) > 1e-9 || bb[0].TopupUSD != 0 {
		t.Fatalf("bucket 0 mismatch: %+v", bb[0])
	}
	if math.Abs(bb[1].Balance-88) > 1e-9 || math.Abs(bb[1].TopupUSD-50) > 1e-9 {
		t.Fatalf("bucket 1 top-up mismatch: %+v", bb[1])
	}
	if math.Abs(bb[2].Balance-490) > 1e-9 || bb[2].TopupUSD != 0 {
		t.Fatalf("bucket 2 after key rotation must not fabricate top-up: %+v", bb[2])
	}

	// Restart reload parity: reload from wsmeta and verify balanceBuckets persist,
	// and a post-restart probe with higher credits does not fabricate a top-up.
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, reopened, snap2)
	if err != nil {
		t.Fatal(err)
	}
	s2.now = func() time.Time { return now }
	s2.openRouterDebounce = time.Minute
	s2.credentials = &fakeOpenRouterStore{
		configured: true,
		masked:     "sk-or-***9999",
		gen:        2,
		snap: wscred.OpenRouterUsageSnapshot{
			Credits: &wscred.OpenRouterCredits{TotalCredits: 600, TotalUsage: 10},
			AsOf:    now.Add(3 * time.Hour).UnixMilli(),
		},
	}
	defer s2.close(ctx)

	whBefore := s2.werkHistoryView(now.UnixMilli())
	if whBefore == nil || len(whBefore.BalanceBuckets) != 3 || math.Abs(whBefore.BalanceBuckets[1].TopupUSD-50) > 1e-9 {
		t.Fatalf("reloaded balanceBuckets mismatch: %+v", whBefore)
	}
	now = now.Add(3 * time.Hour)
	s2.refreshOpenRouter()
	s2.probes.Wait()
	whAfter := s2.werkHistoryView(now.UnixMilli())
	if whAfter == nil || len(whAfter.BalanceBuckets) != 4 || whAfter.BalanceBuckets[3].TopupUSD != 0 {
		t.Fatalf("first probe after restart must not fabricate top-up: %+v", whAfter)
	}
}

func TestPlanUsageOpenRouterProbeSerializationAndStaleTimestampGuard(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	commitEntered := make(chan struct{})
	releaseCommit := make(chan struct{})
	var blockOnce sync.Once
	var blocking atomic.Bool

	meta, err := wsmeta.Open(dir, wsmeta.Options{
		CheckpointIdle: -1,
		Observe: func(stage string) {
			if stage == "before-commit" && blocking.Load() {
				blockOnce.Do(func() {
					close(commitEntered)
					<-releaseCommit
				})
			}
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		_ = meta.Close()
		t.Fatal(err)
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		_ = meta.Close()
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 29, 4, 0, 0, 0, time.UTC)
	var nowMu sync.Mutex
	s, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time {
		nowMu.Lock()
		defer nowMu.Unlock()
		return now
	}
	s.openRouterDebounce = time.Minute

	fake := &fakeOpenRouterStore{
		configured: true,
		masked:     "sk-or-***5555",
		gen:        1,
		snap: wscred.OpenRouterUsageSnapshot{
			Credits: &wscred.OpenRouterCredits{TotalCredits: 150, TotalUsage: 60},
			AsOf:    now.UnixMilli(),
		},
	}
	s.credentials = fake

	// Pause Probe 1 inside SQLite persistence (after s.mu.Unlock()).
	blocking.Store(true)
	s.refreshOpenRouter()
	<-commitEntered

	// While Probe 1 is still persisting, invalidateSlots() + concurrent refreshOpenRouter()
	// must NOT launch overlapping probes because openRouterProbing stays true until persistence completes.
	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.invalidateSlots()
			s.refreshOpenRouter()
		}()
	}
	wg.Wait()

	fake.mu.Lock()
	callsDuringPersist := fake.calls
	fake.mu.Unlock()
	if callsDuringPersist != 1 {
		close(releaseCommit)
		s.close(ctx)
		_ = meta.Close()
		t.Fatalf("expected openRouterProbing to serialize persistence (1 call), got %d", callsDuringPersist)
	}

	// Interactive RAM reads must still succeed without blocking on SQLite persistence.
	if entries := s.entries(); len(entries) != 1 || entries[0].OpenRouter == nil || entries[0].OpenRouter.Balance == nil || *entries[0].OpenRouter.Balance != 90 {
		close(releaseCommit)
		s.close(ctx)
		_ = meta.Close()
		t.Fatalf("expected non-blocking RAM read with balance 90 during SQLite persist, got %+v", entries)
	}

	// Unblock Probe 1 and wait for completion.
	close(releaseCommit)
	s.probes.Wait()

	// Probe 2 returns an out-of-order stale AsOf timestamp for the same 3h bucket:
	// neither RAM nor SQLite may regress to stale balance/credits.
	s.invalidateSlots()
	fake.mu.Lock()
	fake.snap = wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 100, TotalUsage: 70},
		AsOf:    now.Add(-30 * time.Second).UnixMilli(),
	}
	fake.mu.Unlock()
	s.refreshOpenRouter()
	s.probes.Wait()

	wh := s.werkHistoryView(now.UnixMilli())
	if wh == nil || len(wh.BalanceBuckets) != 1 || math.Abs(wh.BalanceBuckets[0].Balance-90) > 1e-9 || math.Abs(wh.BalanceBuckets[0].TotalCredits-150) > 1e-9 {
		s.close(ctx)
		_ = meta.Close()
		t.Fatalf("stale probe regressed RAM balance bucket: %+v", wh)
	}
	if entries := s.entries(); len(entries) != 1 || entries[0].OpenRouter == nil || entries[0].OpenRouter.Balance == nil || math.Abs(*entries[0].OpenRouter.Balance-90) > 1e-9 || entries[0].AsOf != now.UnixMilli() {
		s.close(ctx)
		_ = meta.Close()
		t.Fatalf("stale probe regressed openRouterSnap / entries() hero KPI: %+v", entries)
	}

	// Probe 3 with newer AsOf advances both RAM and SQLite cleanly.
	nowMu.Lock()
	now = now.Add(2 * time.Minute)
	now3 := now
	nowMu.Unlock()
	fake.mu.Lock()
	fake.snap = wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 150, TotalUsage: 65},
		AsOf:    now3.UnixMilli(),
	}
	fake.mu.Unlock()
	s.refreshOpenRouter()
	s.probes.Wait()

	if entries := s.entries(); len(entries) != 1 || entries[0].OpenRouter == nil || entries[0].OpenRouter.Balance == nil || math.Abs(*entries[0].OpenRouter.Balance-85) > 1e-9 || entries[0].AsOf != now3.UnixMilli() {
		s.close(ctx)
		_ = meta.Close()
		t.Fatalf("newer probe did not advance openRouterSnap / entries(): %+v", entries)
	}

	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reloaded, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bucketStart := wsmeta.FloorWerkBucketStart(now3.UnixMilli())
	got := reloaded.OpenRouterBalanceBuckets[bucketStart]
	if math.Abs(got.BalanceUSD-85) > 1e-9 || math.Abs(got.TotalUsage-65) > 1e-9 || got.UpdatedAt != now3.UnixMilli() {
		t.Fatalf("reloaded balance bucket mismatch after newer probe: %+v", got)
	}
}
