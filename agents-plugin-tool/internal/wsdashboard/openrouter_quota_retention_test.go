package wsdashboard

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Focused regressions for the bounded per-slot expiry heap and the
// never-overwrite-unreadable fallback rule. All stores use temp dirs;
// no test writes into the package directory.

func orQuotaHeapLens(t *testing.T, s *planUsageStore) (int, int) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.openRouterQuotaExpiry), len(s.openRouterQuotaExpiryIdx)
}

func orQuotaIneligibleSnapshot(asOf int64) wscred.OpenRouterUsageSnapshot {
	snap := orQuotaValidSnapshot(asOf, 5)
	snap.Key.LimitReset = "daily"
	return snap
}

// Repeated ineligible (marker-only) completions must run expiry, keep
// exactly one heap node per slot, and physically expire the inactive
// slot's samples/marker through the fallback file rewrite.
func TestOpenRouterQuotaMarkerOnlyExpiryAndHeapBounds(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	dir, home := t.TempDir(), t.TempDir()
	s := newPlanUsageStoreBase(dir, home, func(string) string { return "" })
	t.Cleanup(func() { s.close(context.Background()) })

	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)
	states := map[string]*openRouterKeyState{}
	accept := func(fp string, snap wscred.OpenRouterUsageSnapshot, at int64) {
		st := states[fp]
		if st == nil {
			st = &openRouterKeyState{}
			states[fp] = st
		}
		orQuotaAcceptLocked(t, s, st, fp, snap, at)
	}

	accept(fpA, orQuotaValidSnapshot(base, 5), base)
	// Three successive markers for one slot: one heap node throughout.
	for i := int64(1); i <= 3; i++ {
		accept(fpA, orQuotaIneligibleSnapshot(base+i*minute), base+i*minute)
	}
	if heapLen, idxLen := orQuotaHeapLens(t, s); heapLen != 1 || idxLen != 1 {
		t.Fatalf("heap after repeated markers = %d nodes/%d indexed, want 1/1", heapLen, idxLen)
	}

	// At base+34m the last A marker (base+3m) is past its 30m expiry; a
	// marker-only completion for B must expire it (and persist that).
	at34 := base + 34*minute
	accept(fpB, orQuotaIneligibleSnapshot(at34), at34)
	s.mu.Lock()
	_, aMarked := s.openRouterQuotaMarkers[slotA]
	s.mu.Unlock()
	if aMarked {
		t.Fatalf("expired marker for A still active after B marker-only completion")
	}
	if got := orQuotaFileSamplesFor(t, s, slotA); len(got) != 1 {
		t.Fatalf("A sample aged out early: %+v", got)
	}

	// At base+36d a marker-only B completion physically expires A's
	// 35d sample and B's stale marker; only B's new marker node remains.
	at36d := base + int64(36*24*time.Hour/time.Millisecond)
	accept(fpB, orQuotaIneligibleSnapshot(at36d), at36d)
	if got := orQuotaFileSamplesFor(t, s, slotA); len(got) != 0 {
		t.Fatalf("A sample survived marker-only expiry: %+v", got)
	}
	if heapLen, idxLen := orQuotaHeapLens(t, s); heapLen != 1 || idxLen != 1 {
		t.Fatalf("heap after marker-only expiry = %d nodes/%d indexed, want 1/1 (B only)", heapLen, idxLen)
	}
	s.mu.Lock()
	_, aMarked = s.openRouterQuotaMarkers[slotA]
	_, bMarked := s.openRouterQuotaMarkers[slotB]
	s.mu.Unlock()
	if aMarked || !bMarked {
		t.Fatalf("markers after expiry: A marked=%v B marked=%v", aMarked, bMarked)
	}
}

// A corrupt or newer-schema fallback file must survive both eligible
// appends and ineligible marker notes, in either attempt order. The
// newer-schema body deliberately puts samples before schema_version.
func TestOpenRouterQuotaUnreadableFallbackNeverOverwritten(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	cases := []struct {
		name    string
		content string
		inelig  int64 // asOf/now for the ineligible attempt
		elig    int64
	}{
		{"corrupt ineligible first", "{not json", base + minute, base + 2*minute},
		{"newer schema eligible first", `{"future_keep":{"x":1},"samples":[],"schema_version":99}`, base + 2*minute, base + minute},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir, home := t.TempDir(), t.TempDir()
			path := filepath.Join(dir, openRouterQuotaHistoryCache)
			if err := os.WriteFile(path, []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			s := newPlanUsageStoreBase(dir, home, func(string) string { return "" })
			t.Cleanup(func() { s.close(context.Background()) })
			st := &openRouterKeyState{}
			attempts := []struct {
				snap wscred.OpenRouterUsageSnapshot
				at   int64
			}{
				{orQuotaIneligibleSnapshot(tc.inelig), tc.inelig},
				{orQuotaValidSnapshot(tc.elig, 5), tc.elig},
			}
			if tc.name == "newer schema eligible first" {
				attempts[0], attempts[1] = attempts[1], attempts[0]
			}
			for i, attempt := range attempts {
				orQuotaAcceptLocked(t, s, st, fpA, attempt.snap, attempt.at)
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if string(raw) != tc.content {
					t.Fatalf("attempt %d overwrote unreadable fallback: %s", i, raw)
				}
			}
		})
	}
}

// Over-cap records dropped at load create no heap tombstones: the slot
// keeps exactly one expiry node before and after the capped append.
func TestOpenRouterQuotaExpiryHeapBoundedAtCap(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	slotA := openRouterSlotID(fpA)

	seeded := planUsageHistoryCap + 5
	var adds []planUsageSample
	for i := 0; i < seeded; i++ {
		asOf := base + int64(i)*1000
		adds = append(adds, planUsageSample{
			Harness: "openrouter", Group: slotA, Kind: "seven_day", Source: "via OpenRouter",
			SlotID: slotA, ResetsAt: asOf + int64(7*24*time.Hour/time.Millisecond),
			AsOf: asOf, Percent: float64(i % 100),
		})
	}
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, adds)
	e.reopen()

	if heapLen, idxLen := orQuotaHeapLens(t, e.s); heapLen != 1 || idxLen != 1 {
		t.Fatalf("heap after over-cap load = %d nodes/%d indexed, want 1/1", heapLen, idxLen)
	}
	newAsOf := base + int64(seeded)*1000
	e.accept(fpA, orQuotaSnapshot(newAsOf, 50, 25, orQuotaResetString(newAsOf+int64(time.Hour/time.Millisecond))), newAsOf)
	if heapLen, idxLen := orQuotaHeapLens(t, e.s); heapLen != 1 || idxLen != 1 {
		t.Fatalf("heap after capped append = %d nodes/%d indexed, want 1/1", heapLen, idxLen)
	}
	if got := len(orQuotaRowsForSlot(orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey), slotA)); got != planUsageHistoryCap {
		t.Fatalf("physical rows after capped append = %d, want cap %d", got, planUsageHistoryCap)
	}
}

func TestOpenRouterQuotaExpiryMissingSurvivorRestoresHeapAndState(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	freshAsOf := base + minute
	nowMs := base + planUsageHistoryAge.Milliseconds() + minute
	e := orQuotaNewMetaEnv(t)
	fp := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	slot := openRouterSlotID(fp)

	e.accept(fp, orQuotaSnapshot(base, 50, 5, orQuotaResetString(base+int64(3*24*time.Hour/time.Millisecond))), base)
	e.accept(fp, orQuotaSnapshot(freshAsOf, 50, 10, orQuotaResetString(freshAsOf+int64(3*24*time.Hour/time.Millisecond))), freshAsOf)
	rows := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if len(rows) != 2 {
		t.Fatalf("seeded quota rows = %d, want 2", len(rows))
	}
	var oldRow, freshRow orQuotaStoredRow
	for _, row := range rows {
		switch row.AsOf {
		case base:
			oldRow = row
		case freshAsOf:
			freshRow = row
		}
	}
	if oldRow.Seq == 0 && freshRow.Seq == 0 {
		t.Fatalf("seeded rows did not expose distinct seqs: %+v", rows)
	}

	// Warm the slot view so a failed sweep must preserve its cache too, then
	// capture every in-memory state that the expiry path could publish.
	e.s.mu.Lock()
	latestBefore := e.s.openRouterQuotaLatest[slot]
	metaBefore := e.s.openRouterQuotaMeta[slot]
	heapAtBefore := e.s.openRouterQuotaExpiryIdx[slot].at
	markerBefore := map[string]int64{}
	for key, value := range e.s.openRouterQuotaMarkers {
		markerBefore[key] = value
	}
	pendingBefore := append([]int64(nil), e.s.openRouterQuotaPendingSeqs...)
	e.s.mu.Unlock()
	if got := orQuotaProjectLocked(t, e.s, slot, latestBefore, freshAsOf); got == nil || got.Status != "ok" {
		t.Fatalf("seeded quota projection = %+v", got)
	}
	e.s.mu.Lock()
	viewBefore := e.s.openRouterQuotaViews[slot]
	e.s.mu.Unlock()

	// Remove only the fresh row after metadata is captured. The expired-row
	// query still finds the old row, but the survivor query unexpectedly finds
	// none, without any production test hook.
	if _, err := e.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, nil, nil, []int64{freshRow.Seq}); err != nil {
		t.Fatal(err)
	}
	e.s.mu.Lock()
	deleted := e.s.expireOpenRouterQuotaLocked(nowMs)
	metaAfter := e.s.openRouterQuotaMeta[slot]
	latestAfter := e.s.openRouterQuotaLatest[slot]
	heapAtAfter := e.s.openRouterQuotaExpiryIdx[slot].at
	viewAfter := e.s.openRouterQuotaViews[slot]
	markerAfter := map[string]int64{}
	for key, value := range e.s.openRouterQuotaMarkers {
		markerAfter[key] = value
	}
	pendingAfter := append([]int64(nil), e.s.openRouterQuotaPendingSeqs...)
	heapLen := len(e.s.openRouterQuotaExpiry)
	e.s.mu.Unlock()
	if len(deleted) != 0 || !reflect.DeepEqual(metaAfter, metaBefore) || latestAfter != latestBefore ||
		heapAtAfter != heapAtBefore || !reflect.DeepEqual(viewAfter, viewBefore) ||
		!reflect.DeepEqual(markerAfter, markerBefore) || !reflect.DeepEqual(pendingAfter, pendingBefore) || heapLen != 1 {
		t.Fatalf("missing-survivor failure published state: meta=%+v/%+v latest=%+v/%+v heap=%d/%d view=%v/%v markers=%v/%v pending=%v/%v heapLen=%d",
			metaAfter, metaBefore, latestAfter, latestBefore, heapAtAfter, heapAtBefore,
			viewAfter, viewBefore, markerAfter, markerBefore, pendingAfter, pendingBefore, heapLen)
	}
	if got := len(orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)); got != 1 {
		t.Fatalf("missing-survivor sweep wrote a delete: rows=%d, want 1", got)
	}

	// Restore the removed row through the real SQLite mutation API. A retry
	// now returns exactly the aged row and advances metadata to the fresh one.
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, []planUsageSample{orQuotaDecodeRow(t, freshRow)})
	e.s.mu.Lock()
	deleted = e.s.expireOpenRouterQuotaLocked(nowMs)
	metaAfter = e.s.openRouterQuotaMeta[slot]
	heapAtAfter = e.s.openRouterQuotaExpiryIdx[slot].at
	e.s.openRouterQuotaPendingSeqs = append(e.s.openRouterQuotaPendingSeqs, deleted...)
	secondRetry := e.s.expireOpenRouterQuotaLocked(nowMs)
	e.s.mu.Unlock()
	if len(deleted) != 1 || deleted[0] != oldRow.Seq {
		t.Fatalf("restored-row expiry seqs = %v, want [%d]", deleted, oldRow.Seq)
	}
	if metaAfter.count != 1 || metaAfter.oldestAsOf != freshAsOf || !metaAfter.hasOldest || !metaAfter.hasNewest {
		t.Fatalf("restored-row metadata = %+v, want one fresh survivor", metaAfter)
	}
	if len(secondRetry) != 0 || heapAtAfter < nowMs {
		t.Fatalf("stable retry = seqs %v heapAt=%d now=%d", secondRetry, heapAtAfter, nowMs)
	}
	if _, err := e.meta.MutateUsageHistory(context.Background(), openRouterQuotaHistoryStoreKey, nil, nil, deleted); err != nil {
		t.Fatal(err)
	}
	e.s.mu.Lock()
	e.s.openRouterQuotaPendingSeqs = nil
	e.s.mu.Unlock()
	if got := orQuotaRowsForSlot(orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey), slot); len(got) != 1 || got[0].AsOf != freshAsOf {
		t.Fatalf("restored-row physical survivors = %+v, want one fresh row", got)
	}

	// Closing the real SQLite store makes the expired-row query fail. The
	// same failure contract must restore the due node without publishing state.
	if err := e.meta.Close(); err != nil {
		t.Fatal(err)
	}
	e.meta = nil
	e.s.mu.Lock()
	queryErrorMetaBefore := e.s.openRouterQuotaMeta[slot]
	queryErrorHeapAtBefore := e.s.openRouterQuotaExpiryIdx[slot].at
	deleted = e.s.expireOpenRouterQuotaLocked(freshAsOf + planUsageHistoryAge.Milliseconds() + 1)
	heapLen = len(e.s.openRouterQuotaExpiry)
	metaAfter = e.s.openRouterQuotaMeta[slot]
	heapAtAfter = e.s.openRouterQuotaExpiryIdx[slot].at
	e.s.mu.Unlock()
	if len(deleted) != 0 || heapLen != 1 || !reflect.DeepEqual(metaAfter, queryErrorMetaBefore) || heapAtAfter != queryErrorHeapAtBefore {
		t.Fatalf("query-error expiry = seqs %v heap=%d meta=%+v", deleted, heapLen, metaAfter)
	}
}
