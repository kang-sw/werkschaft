package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

func TestTokenMatrixDebouncedFlushCloseAndReload(t *testing.T) {
	ctx := context.Background()
	meta, dir := openTestMetaForUsage(t)
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 30, 14, 25, 0, 0, time.UTC)
	s := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	s.now = func() time.Time { return now }
	s.tokenFlushDebounce = time.Hour

	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: now.UnixMilli(), Harness: "claude", AccountKey: "slot-1", Model: "claude-sonnet-4-6",
		Input: 100, Output: 50, CacheRead: 400, CacheWrite: 20, Turns: 1,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: now.Add(15 * time.Minute).UnixMilli(), Harness: "claude", AccountKey: "slot-2", Model: "claude-sonnet-4-6",
		Input: 30, Output: 10, CacheRead: 50, CacheWrite: 5, Turns: 1,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: now.UnixMilli(), Harness: "codex", AccountKey: "acct-a", Model: "gpt-5.4",
		Input: 200, Output: 80, CacheRead: 120, CacheWrite: 0, Turns: 1,
	})

	// RAM view reflects deltas immediately before any SQLite write.
	view := s.tokenMatrixView(nil, now.UnixMilli())
	if view == nil || view.RetentionDays != 35 || view.WeeklyCount != 5 {
		t.Fatalf("unexpected tokenMatrix header: %+v", view)
	}
	cl := view.Harnesses["claude"]
	if cl.Totals35d.Input != 130 || cl.Totals35d.Output != 60 || cl.Totals35d.CacheRead != 450 || cl.Totals35d.CacheWrite != 25 || cl.Totals35d.Turns != 2 {
		t.Fatalf("unexpected claude RAM totals: %+v", cl.Totals35d)
	}

	// SQLite must still have zero rows prior to debounce or close flush.
	preFlush, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(preFlush.HarnessTokenUsageBuckets) != 0 {
		t.Fatalf("expected 0 SQLite token rows before flush, got %d", len(preFlush.HarnessTokenUsageBuckets))
	}

	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen and verify snapshot reload into a new store.
	reopened, err := wsmeta.Open(dir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2 := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, reopened, snap2)
	s2.now = func() time.Time { return now }
	defer s2.close(ctx)

	view2 := s2.tokenMatrixView(nil, now.UnixMilli())
	cl2 := view2.Harnesses["claude"]
	if cl2.Totals35d.Input != 130 || cl2.Totals35d.Output != 60 || cl2.Totals35d.CacheRead != 450 || cl2.Totals35d.CacheWrite != 25 || cl2.Totals35d.Turns != 2 {
		t.Fatalf("reloaded claude totals mismatch: %+v", cl2.Totals35d)
	}
	cx2 := view2.Harnesses["codex"]
	if cx2.Totals35d.Input != 200 || cx2.Totals35d.Output != 80 || cx2.Totals35d.CacheRead != 120 {
		t.Fatalf("reloaded codex totals mismatch: %+v", cx2.Totals35d)
	}
}

func TestTokenMatrixTimerFlushAndTransientRetry(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "dashboard")
	var failWrites atomic.Bool
	meta, err := wsmeta.Open(dir, wsmeta.Options{
		CheckpointIdle: -1,
		Fault: func(stage string) error {
			if stage == "before-commit" && failWrites.Load() {
				return errors.New("busy fault")
			}
			return nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer meta.Close()
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	failWrites.Store(true)

	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	s := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	s.now = func() time.Time { return now }
	s.tokenFlushDebounce = 25 * time.Millisecond
	defer s.close(ctx)

	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: now.UnixMilli(), Harness: "pi-rpc", Model: "claude-opus-4-6",
		Input: 300, Output: 90, CacheRead: 600, CacheWrite: 40, Turns: 1,
	})

	// Explicit flush hits injected error and keeps pending batch intact.
	if err := s.flushTokenUsage(ctx); err == nil {
		t.Fatal("expected transient fault on flushTokenUsage")
	}
	failWrites.Store(false)

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		loaded, err := meta.Load(ctx)
		if err == nil && len(loaded.HarnessTokenUsageBuckets) == 1 {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("pending token batch was not retried and persisted after transient fault")
}

func TestTokenMatrixWeeklyResetAnchoring3HBucketsAndZeroIOHTTP(t *testing.T) {
	ctx := context.Background()
	meta, dir := openTestMetaForUsage(t)
	defer meta.Close()
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	now := time.Date(2026, 11, 30, 15, 30, 0, 0, time.UTC) // Monday 15:30 UTC
	nowMs := now.UnixMilli()

	// Seed Claude live seven_day reset at Wednesday Dec 2 10:00 UTC.
	claudeResetMs := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC).UnixMilli()
	s := newPlanUsageStoreFromMeta(dir, t.TempDir(), func(string) string { return "" }, meta, snap)
	s.now = func() time.Time { return now }
	s.tokenFlushDebounce = time.Hour
	defer s.close(ctx)

	if empty := s.tokenMatrixView(nil, nowMs); empty != nil {
		t.Fatalf("empty store must omit tokenMatrix, got %+v", empty)
	}

	s.mu.Lock()
	s.claude = planUsageEntry{
		Harness: "claude",
		Source:  "Claude push",
		AsOf:    nowMs,
		Windows: []planUsageWindow{{Kind: wslive.LimitSevenDay, Percent: 12, ResetsAt: claudeResetMs, AsOf: nowMs}},
	}
	s.mu.Unlock()

	// Record Claude usage in:
	// - current 7D window (today 13:10 UTC & 14:20 UTC -> same 3H bucket 12:00 UTC)
	// - previous 7D window (8 days ago, outside 8d 3h window but inside 35d / week 3)
	// - 4 weeks ago (30 days ago -> week 0)
	// - stale >35 days ago (36 days ago -> pruned/ignored)
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: time.Date(2026, 11, 30, 13, 10, 0, 0, time.UTC).UnixMilli(),
		Harness: "claude", Model: "claude-sonnet-4-6",
		Input: 100, Output: 20, CacheRead: 500, CacheWrite: 10,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: time.Date(2026, 11, 30, 14, 20, 0, 0, time.UTC).UnixMilli(),
		Harness: "claude", Model: "claude-haiku-4-5",
		Input: 50, Output: 5, CacheRead: 20,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: time.Date(2026, 11, 22, 9, 0, 0, 0, time.UTC).UnixMilli(),
		Harness: "claude", Model: "claude-sonnet-4-6",
		Input: 300, Output: 60,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: time.Date(2026, 10, 31, 9, 0, 0, 0, time.UTC).UnixMilli(),
		Harness: "claude", Model: "claude-sonnet-4-6",
		Input: 700, Output: 140,
	})
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: now.Add(-36 * 24 * time.Hour).UnixMilli(),
		Harness: "claude", Model: "claude-sonnet-4-6",
		Input: 9999, Output: 9999,
	})
	// Record Werk usage with no 7D reset -> UTC Monday fallback (Dec 7 00:00 UTC).
	s.recordTokenUsage(HarnessTokenUsageDelta{
		AtMs: time.Date(2026, 11, 30, 14, 5, 0, 0, time.UTC).UnixMilli(),
		Harness: "werk", AccountKey: "openrouter", Model: "openai/gpt-5",
		Input: 400, Output: 90, CacheRead: 100,
	})

	// Count file reads/stats on /rail/usage?history=1 -> zero disk I/O for tokenMatrix.
	var fileReads atomic.Int64
	origRead := s.readFile
	s.readFile = func(p string) ([]byte, error) {
		fileReads.Add(1)
		if origRead != nil {
			return origRead(p)
		}
		return nil, errors.New("unexpected disk read")
	}

	d := &Daemon{planUsage: s}
	req := httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil)
	rec := httptest.NewRecorder()
	d.handlePlanUsage(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /rail/usage?history=1 status = %d: %s", rec.Code, rec.Body.String())
	}
	if fileReads.Load() != 0 {
		t.Fatalf("expected 0 filesystem reads on /rail/usage?history=1 with wsmeta store, got %d", fileReads.Load())
	}

	var payload struct {
		TokenMatrix *tokenMatrixPayload `json:"tokenMatrix"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	if payload.TokenMatrix == nil {
		t.Fatal("missing tokenMatrix in /rail/usage?history=1 response")
	}
	tm := payload.TokenMatrix
	if tm.SchemaVersion != 1 || tm.RetentionDays != 35 || tm.BucketMs != 3600000 || tm.Bucket3hMs != 10800000 || tm.WeeklyCount != 5 {
		t.Fatalf("unexpected tokenMatrix metadata: %+v", tm)
	}
	for _, h := range []string{"claude", "codex", "agy", "pi-rpc", "werk"} {
		if _, ok := tm.Harnesses[h]; !ok {
			t.Fatalf("missing canonical harness %q in tokenMatrix", h)
		}
	}

	cl := tm.Harnesses["claude"]
	if cl.ResetAnchor != "seven_day" || cl.ResetsAt != claudeResetMs {
		t.Fatalf("claude reset anchor = (%q, %d), want (seven_day, %d)", cl.ResetAnchor, cl.ResetsAt, claudeResetMs)
	}
	if len(cl.WeeklyWindows) != 5 || !cl.WeeklyWindows[4].Current {
		t.Fatalf("unexpected claude weeklyWindows: %+v", cl.WeeklyWindows)
	}
	// Stale 36d sample excluded; 35d = 100+50+300+700 = 1150 input, 20+5+60+140 = 225 output.
	if cl.Totals35d.Input != 1150 || cl.Totals35d.Output != 225 || cl.Totals35d.CacheRead != 520 || cl.Totals35d.CacheWrite != 10 {
		t.Fatalf("unexpected claude 35d totals: %+v", cl.Totals35d)
	}
	// Current 7D window [Nov 25 10:00, Dec 2 10:00): 150 input, 25 output.
	if cl.Totals7d.Input != 150 || cl.Totals7d.Output != 25 || cl.WeeklyWindows[4].Totals.Input != 150 {
		t.Fatalf("unexpected claude 7d totals: %+v / win4=%+v", cl.Totals7d, cl.WeeklyWindows[4].Totals)
	}
	// Nov 22 is in [Nov 18 10:00, Nov 25 10:00) -> window index 3.
	if cl.WeeklyWindows[3].Totals.Input != 300 {
		t.Fatalf("unexpected claude week 3 totals: %+v", cl.WeeklyWindows[3].Totals)
	}
	// Oct 31 is in [Oct 28 10:00, Nov 4 10:00) -> window index 0.
	if cl.WeeklyWindows[0].Totals.Input != 700 {
		t.Fatalf("unexpected claude week 0 totals: %+v", cl.WeeklyWindows[0].Totals)
	}
	// 13:10 UTC and 14:20 UTC on Nov 30 both merge into the single 12:00 UTC 3H bucket.
	wantBucket12 := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC).UnixMilli()
	if len(cl.Buckets3h) != 1 || cl.Buckets3h[0].BucketStart != wantBucket12 || cl.Buckets3h[0].Totals.Input != 150 || len(cl.Buckets3h[0].Models) != 2 {
		t.Fatalf("unexpected claude 3h buckets: %+v", cl.Buckets3h)
	}

	wk := tm.Harnesses["werk"]
	wantWerkEnd := time.Date(2026, 12, 7, 0, 0, 0, 0, time.UTC).UnixMilli()
	if wk.ResetAnchor != "utc_week" || wk.ResetsAt != wantWerkEnd {
		t.Fatalf("werk reset anchor = (%q, %d), want (utc_week, %d)", wk.ResetAnchor, wk.ResetsAt, wantWerkEnd)
	}
	if wk.Totals7d.Input != 400 || wk.Totals7d.Output != 90 || wk.Totals7d.CacheRead != 100 {
		t.Fatalf("unexpected werk totals: %+v", wk.Totals7d)
	}

	// Verify planUsageHistoryAge was extended to 35 days.
	if planUsageHistoryAge != 35*24*time.Hour {
		t.Fatalf("planUsageHistoryAge = %v, want 35d", planUsageHistoryAge)
	}
}
