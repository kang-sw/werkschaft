package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func openTestMetaForUsage(t *testing.T) (*wsmeta.Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "dashboard")
	meta, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := meta.Cutover(context.Background(), wsmeta.CutoverOptions{}); err != nil {
		_ = meta.Close()
		t.Fatal(err)
	}
	return meta, dir
}

func TestPlanUsageWerkBatchesDebouncedFlushAndReload(t *testing.T) {
	ctx := context.Background()
	meta, dir := openTestMetaForUsage(t)
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	s, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	// Long debounce verifies writes do not hit SQLite per LineUsage event.
	s.werkFlushDebounce = time.Hour

	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "anthropic/claude-sonnet-4",
		InputTokens: 1000, OutputTokens: 200, CachedTokens: 300, CostUSD: 0.01, At: 1000,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "anthropic/claude-sonnet-4",
		InputTokens: 500, OutputTokens: 100, CostUSD: 0.005, At: 2000,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-a", Model: "gpt-5.4",
		InputTokens: 2000, OutputTokens: 400, At: 2100,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-b", Model: "gpt-5.4",
		InputTokens: 700, OutputTokens: 150, At: 2200,
	})

	// RAM view reflects deltas immediately, before any SQLite flush.
	s.mu.Lock()
	orRows, orIn, orOut, orCost, _ := s.werkModelRowsLocked("openrouter", false, "", false)
	oaRows, oaIn, oaOut, _, _ := s.werkModelRowsLocked("openai", true, "client-a", true)
	obRows, obIn, obOut, _, _ := s.werkModelRowsLocked("openai", true, "client-b", true)
	s.mu.Unlock()
	if len(orRows) != 1 || orIn != 1500 || orOut != 300 || math.Abs(orCost-0.015) > 1e-9 {
		t.Fatalf("unexpected openrouter RAM rows: %+v (%d/%d/$%v)", orRows, orIn, orOut, orCost)
	}
	if len(oaRows) != 1 || oaIn != 2000 || oaOut != 400 {
		t.Fatalf("unexpected openai client-a RAM rows: %+v (%d/%d)", oaRows, oaIn, oaOut)
	}
	if len(obRows) != 1 || obIn != 700 || obOut != 150 {
		t.Fatalf("unexpected openai client-b RAM rows: %+v (%d/%d)", obRows, obIn, obOut)
	}

	// SQLite must still have zero rows before debounce or close flushes.
	preFlush, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(preFlush.WerkModelUsage) != 0 {
		t.Fatalf("expected 0 SQLite rows before debounce flush, got %+v", preFlush.WerkModelUsage)
	}

	// Closing flushes accumulated pending deltas in a single batch.
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify persisted deltas reload cleanly into a fresh planUsageStore.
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
	defer s2.close(ctx)

	s2.mu.Lock()
	orRows2, orIn2, orOut2, orCost2, _ := s2.werkModelRowsLocked("openrouter", false, "", false)
	oaRows2, oaIn2, oaOut2, _, _ := s2.werkModelRowsLocked("openai", true, "client-a", true)
	obRows2, obIn2, obOut2, _, _ := s2.werkModelRowsLocked("openai", true, "client-b", true)
	s2.mu.Unlock()
	if len(orRows2) != 1 || orIn2 != 1500 || orOut2 != 300 || math.Abs(orCost2-0.015) > 1e-9 {
		t.Fatalf("reloaded openrouter rows mismatch: %+v", orRows2)
	}
	if len(oaRows2) != 1 || oaIn2 != 2000 || oaOut2 != 400 {
		t.Fatalf("reloaded openai client-a rows mismatch: %+v", oaRows2)
	}
	if len(obRows2) != 1 || obIn2 != 700 || obOut2 != 150 {
		t.Fatalf("reloaded openai client-b rows mismatch: %+v", obRows2)
	}
}

func TestPlanUsageWerkDebounceTimerFlushesAutomatically(t *testing.T) {
	ctx := context.Background()
	var watch atomic.Bool
	committing := make(chan struct{}, 1)
	meta := openUsageDailyMeta(t, wsmeta.Options{Observe: func(stage string) {
		if stage == "before-commit" && watch.Load() {
			select {
			case committing <- struct{}{}:
			default:
			}
		}
	}})
	dir := meta.Dir()
	defer meta.Close()
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	s, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	s.werkFlushDebounce = 25 * time.Millisecond
	defer s.close(ctx)

	watch.Store(true)
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "openai/gpt-5",
		InputTokens: 400, OutputTokens: 80, CostUSD: 0.002, At: 5000,
	})

	wstestutil.WaitSignal(t, "debounced werk transaction entered", committing)
	loaded := usageDailyMetaSnapshot(t, meta)
	row := loaded.WerkModelUsage[wsmeta.WerkModelUsageKey{Provider: "openrouter", Model: "openai/gpt-5"}]
	if row.InputTokens != 400 || row.OutputTokens != 80 {
		t.Fatalf("debounced row = %+v", row)
	}
}

func TestPlanUsageWerkHistoryBucketsSingleTxFlushRetryAndAccountIsolation(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	var failCommit atomic.Bool
	var commitCalls atomic.Int32
	meta, err := wsmeta.Open(dir, wsmeta.Options{
		CheckpointIdle: -1,
		Fault: func(stage string) error {
			if stage == "before-commit" {
				commitCalls.Add(1)
				if failCommit.Load() {
					return errors.New("injected transient sqlite fault")
				}
			}
			return nil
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

	now := time.Date(2026, 11, 29, 4, 30, 0, 0, time.UTC)
	s, err := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	s.now = func() time.Time { return now }
	s.werkFlushDebounce = time.Hour
	s.werkOpenAIClientID = "client-a"

	// Empty state: /rail/usage?history=1 must omit werkHistory.
	d := &Daemon{dir: dir, planUsage: s, harnesses: testHarnessTraits(), index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{}}
	recEmpty := httptest.NewRecorder()
	d.handlePlanUsage(recEmpty, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	var emptyBody map[string]any
	if err := json.Unmarshal(recEmpty.Body.Bytes(), &emptyBody); err != nil {
		t.Fatal(err)
	}
	if _, exists := emptyBody["werkHistory"]; exists {
		t.Fatalf("empty store must omit werkHistory, got %v", emptyBody["werkHistory"])
	}

	b1 := now.Add(-3 * time.Hour).UnixMilli()
	b2 := now.UnixMilli()
	oldAt := now.Add(-15 * 24 * time.Hour).UnixMilli()

	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
		InputTokens: 1000, OutputTokens: 250, CachedTokens: 100, CostUSD: 0.12, At: b1,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "anthropic/claude-sonnet-4.5",
		InputTokens: 500, OutputTokens: 150, CostUSD: 0.06, At: b2,
	})
	// Expired (>14d) bucket: folded in RAM initially, pruned on flush.
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "old/model",
		InputTokens: 100, OutputTokens: 10, CostUSD: 0.01, At: oldAt,
	})
	// OpenAI buckets for two workspaces: only active client-a must appear in werkHistory.
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-a", Model: "gpt-5.4",
		InputTokens: 2000, OutputTokens: 500, At: b2,
	})
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openai", AccountKey: "client-b", Model: "gpt-5.4-secret",
		InputTokens: 9000, OutputTokens: 1000, At: b2,
	})

	// /rail/usage without history=1 must NOT include werkHistory.
	recNoHist := httptest.NewRecorder()
	d.handlePlanUsage(recNoHist, httptest.NewRequest(http.MethodGet, "/rail/usage", nil))
	var noHistBody map[string]any
	if err := json.Unmarshal(recNoHist.Body.Bytes(), &noHistBody); err != nil {
		t.Fatal(err)
	}
	if _, exists := noHistBody["werkHistory"]; exists {
		t.Fatalf("non-history request must omit werkHistory")
	}

	// /rail/usage?history=1 reads strictly from RAM (zero SQLite commits so far).
	if got := commitCalls.Load(); got != 0 {
		t.Fatalf("expected 0 SQLite commits before flush, got %d", got)
	}
	recHist := httptest.NewRecorder()
	d.handlePlanUsage(recHist, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	var histResp struct {
		WerkHistory *werkHistoryPayload `json:"werkHistory"`
	}
	if err := json.Unmarshal(recHist.Body.Bytes(), &histResp); err != nil {
		t.Fatal(err)
	}
	if histResp.WerkHistory == nil {
		t.Fatalf("expected werkHistory in /rail/usage?history=1")
	}
	if histResp.WerkHistory.BucketMs != wsmeta.WerkUsageBucketMs || histResp.WerkHistory.RetentionDays != 14 {
		t.Fatalf("unexpected werkHistory metadata: %+v", histResp.WerkHistory)
	}
	if len(histResp.WerkHistory.ModelBuckets) != 3 {
		t.Fatalf("expected 3 non-expired active-account modelBuckets, got %+v", histResp.WerkHistory.ModelBuckets)
	}
	for _, mb := range histResp.WerkHistory.ModelBuckets {
		if mb.Model == "gpt-5.4-secret" || mb.Model == "old/model" {
			t.Fatalf("unexpected leaked or expired bucket in werkHistory: %+v", mb)
		}
	}

	// Inject transient SQLite error on first flush: pending batches must be restored.
	failCommit.Store(true)
	if err := s.flushWerkUsage(ctx); err == nil {
		t.Fatalf("expected injected flush error")
	}
	s.mu.Lock()
	pendLife := len(s.werkPending)
	pendBuck := len(s.werkBucketPending)
	s.mu.Unlock()
	if pendLife == 0 || pendBuck == 0 {
		t.Fatalf("expected pending lifetime (%d) and bucket (%d) batches restored after transient error", pendLife, pendBuck)
	}

	// Retry flush succeeds in exactly ONE WAL commit transaction.
	failCommit.Store(false)
	commitCalls.Store(0)
	if err := s.flushWerkUsage(ctx); err != nil {
		t.Fatalf("retry flush failed: %v", err)
	}
	if got := commitCalls.Load(); got != 1 {
		t.Fatalf("expected single combined WAL transaction on flush, got %d commits", got)
	}

	// Verify expired bucket was pruned from RAM on successful flush.
	s.mu.Lock()
	for k := range s.werkBuckets {
		if k.Model == "old/model" {
			s.mu.Unlock()
			t.Fatalf("expected expired bucket to be pruned from RAM after flush")
		}
	}
	s.mu.Unlock()

	// Close and reopen store to verify restart reload parity.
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
	s2.werkOpenAIClientID = "client-a"
	defer s2.close(ctx)

	wh2 := s2.werkHistoryView(now.UnixMilli())
	if wh2 == nil || len(wh2.ModelBuckets) != 3 {
		t.Fatalf("reloaded werkHistory mismatch: %+v", wh2)
	}
}
