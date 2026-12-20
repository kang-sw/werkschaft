package wsdashboard

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

// Bounded-residency regressions for SQLite-mode quota history: startup
// keeps per-slot metadata only (even from a full Load snapshot), bodies are
// loaded lazily per requested slot, projections are cached under key/sample
// bounds with per-slot invalidation, and preseeded over-cap / aged rows are
// pruned physically by targeted deletes on later completions.

func orQuotaProjectLocked(t *testing.T, s *planUsageStore, slotID string, window planUsageWindow, nowMs int64) *planUsageHistoryProjection {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	entry := planUsageEntry{Group: slotID, Windows: []planUsageWindow{window}}
	return s.openRouterQuotaHistoryLocked(entry, nowMs)
}

func TestOpenRouterQuotaStartupKeepsColdSeriesOutOfMemory(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)
	reset := base + int64(3*24*time.Hour/time.Millisecond)

	e.accept(fpA, orQuotaSnapshot(base, 50, 5, orQuotaResetString(reset)), base)
	e.accept(fpA, orQuotaSnapshot(base+minute, 50, 10, orQuotaResetString(reset)), base+minute)
	e.accept(fpB, orQuotaSnapshot(base, 50, 20, orQuotaResetString(reset)), base)
	rowsBefore := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if len(rowsBefore) != 3 {
		t.Fatalf("seeded rows = %+v", rowsBefore)
	}

	// env.open loads through a full wsmeta.Load snapshot; the dashboard
	// must still retain no series, only metadata.
	e.reopen()
	e.s.mu.Lock()
	if len(e.s.openRouterQuotaSeries) != 0 {
		t.Fatalf("startup retained %d slot series, want 0", len(e.s.openRouterQuotaSeries))
	}
	metaA, heldA := e.s.openRouterQuotaMeta[slotA]
	metaB, heldB := e.s.openRouterQuotaMeta[slotB]
	latestA := e.s.openRouterQuotaLatest[slotA]
	heapLen := len(e.s.openRouterQuotaExpiry)
	e.s.mu.Unlock()
	if !heldA || metaA.count != 2 || !heldB || metaB.count != 1 {
		t.Fatalf("startup meta A=%+v held=%v B=%+v held=%v", metaA, heldA, metaB, heldB)
	}
	if latestA.AsOf != base+minute || latestA.Percent != 20 {
		t.Fatalf("startup latest A = %+v", latestA)
	}
	if heapLen != 2 {
		t.Fatalf("startup expiry heap = %d nodes, want 2 (one per slot)", heapLen)
	}

	winA := planUsageWindow{Kind: "seven_day", Percent: 20, ResetsAt: reset, AsOf: base + minute}
	projA := orQuotaProjectLocked(t, e.s, slotA, winA, base+minute)
	if projA == nil || projA.Status != "ok" || len(projA.Samples) != 2 {
		t.Fatalf("A projection = %+v", projA)
	}
	for _, sample := range projA.Samples {
		if sample.Group != slotA {
			t.Fatalf("A projection leaked neighbor: %+v", sample)
		}
	}
	e.s.mu.Lock()
	if len(e.s.openRouterQuotaSeries) != 0 {
		t.Fatalf("projection retained raw series: %d slots", len(e.s.openRouterQuotaSeries))
	}
	if len(e.s.openRouterQuotaViews) != 1 {
		t.Fatalf("views after A projection = %d, want 1", len(e.s.openRouterQuotaViews))
	}
	e.s.mu.Unlock()
	// Projection is read-only: durable rows are byte-identical.
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, rowsBefore) {
		t.Fatalf("projection changed durable rows:\nbefore %+v\nafter %+v", rowsBefore, got)
	}
	// Hot reuse: the same window returns the cached projection object.
	if again := orQuotaProjectLocked(t, e.s, slotA, winA, base+minute); again != projA {
		t.Fatalf("hot projection miss: %p vs %p", again, projA)
	}
	// Neighbor projection does not disturb A's hot view.
	winB := planUsageWindow{Kind: "seven_day", Percent: 40, ResetsAt: reset, AsOf: base}
	projB := orQuotaProjectLocked(t, e.s, slotB, winB, base+minute)
	if projB == nil || projB.Status != "ok" || len(projB.Samples) != 1 || projB.Samples[0].Group != slotB {
		t.Fatalf("B projection = %+v", projB)
	}
	if again := orQuotaProjectLocked(t, e.s, slotA, winA, base+minute); again != projA {
		t.Fatalf("A view evicted by B projection")
	}
}

func TestOpenRouterQuotaCachePerSlotInvalidationIdleAndKeyBounds(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA, slotB := openRouterSlotID(fpA), openRouterSlotID(fpB)
	reset := base + int64(3*24*time.Hour/time.Millisecond)

	e.accept(fpA, orQuotaSnapshot(base, 50, 5, orQuotaResetString(reset)), base)
	e.accept(fpB, orQuotaSnapshot(base, 50, 20, orQuotaResetString(reset)), base)
	e.reopen()

	winA := planUsageWindow{Kind: "seven_day", Percent: 10, ResetsAt: reset, AsOf: base}
	winB := planUsageWindow{Kind: "seven_day", Percent: 40, ResetsAt: reset, AsOf: base}
	projA := orQuotaProjectLocked(t, e.s, slotA, winA, base)
	projB := orQuotaProjectLocked(t, e.s, slotB, winB, base)
	if projA == nil || projB == nil || projA.Status != "ok" || projB.Status != "ok" {
		t.Fatalf("initial projections A=%+v B=%+v", projA, projB)
	}

	// A newer A sample invalidates only A's view; B stays hot.
	e.accept(fpA, orQuotaSnapshot(base+minute, 50, 10, orQuotaResetString(reset)), base+minute)
	e.s.mu.Lock()
	_, aHeld := e.s.openRouterQuotaViews[slotA]
	_, bHeld := e.s.openRouterQuotaViews[slotB]
	e.s.mu.Unlock()
	if aHeld || !bHeld {
		t.Fatalf("per-slot invalidation wrong: A held=%v B held=%v", aHeld, bHeld)
	}
	if again := orQuotaProjectLocked(t, e.s, slotB, winB, base+minute); again != projB {
		t.Fatalf("B view lost A's append")
	}
	winA2 := planUsageWindow{Kind: "seven_day", Percent: 20, ResetsAt: reset, AsOf: base + minute}
	projA2 := orQuotaProjectLocked(t, e.s, slotA, winA2, base+minute)
	if projA2 == nil || projA2.Status != "ok" || len(projA2.Samples) != 2 {
		t.Fatalf("A projection after append = %+v", projA2)
	}

	// Idle eviction (prune-tick entry point) drops views in RAM only.
	rowsBefore := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	e.s.mu.Lock()
	e.s.evictIdleOpenRouterQuotaViewsLocked(base + minute) // within TTL: keep
	kept := len(e.s.openRouterQuotaViews)
	e.s.evictIdleOpenRouterQuotaViewsLocked(base + minute + int64(openRouterQuotaViewIdleTTL/time.Millisecond) + 1)
	evicted := len(e.s.openRouterQuotaViews)
	e.s.mu.Unlock()
	if kept != 2 || evicted != 0 {
		t.Fatalf("idle eviction kept=%d evicted=%d, want 2/0", kept, evicted)
	}
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, rowsBefore) {
		t.Fatalf("idle eviction wrote to disk:\nbefore %+v\nafter %+v", rowsBefore, got)
	}

	// Key bound: more than openRouterQuotaMaxViews projections keep at most
	// that many cached, least-recently-used first out.
	var slots []string
	var adds []planUsageSample
	for i := 0; i < openRouterQuotaMaxViews+2; i++ {
		fp := wscred.OpenRouterFingerprint(fmt.Sprintf("fixture-quota-key-bound-%d", i))
		slot := openRouterSlotID(fp)
		slots = append(slots, slot)
		adds = append(adds, planUsageSample{
			Harness: "openrouter", Group: slot, Kind: "seven_day", Source: "via OpenRouter",
			SlotID: slot, ResetsAt: reset, AsOf: base, Percent: 10,
		})
	}
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, adds)
	e.reopen()
	win := planUsageWindow{Kind: "seven_day", Percent: 10, ResetsAt: reset, AsOf: base}
	for _, slot := range slots {
		proj := orQuotaProjectLocked(t, e.s, slot, win, base)
		if proj == nil || proj.Status != "ok" {
			t.Fatalf("bound projection %s = %+v", slot, proj)
		}
	}
	e.s.mu.Lock()
	defer e.s.mu.Unlock()
	if len(e.s.openRouterQuotaViews) > openRouterQuotaMaxViews {
		t.Fatalf("cached views = %d, want <= %d", len(e.s.openRouterQuotaViews), openRouterQuotaMaxViews)
	}
	if _, held := e.s.openRouterQuotaViews[slots[len(slots)-1]]; !held {
		t.Fatalf("most recent view evicted")
	}
	if _, held := e.s.openRouterQuotaViews[slots[0]]; held {
		t.Fatalf("least recent view retained past key bound")
	}
}

func TestOpenRouterQuotaPreseededOverCapAndInactiveAfterReopen(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	fpX := wscred.OpenRouterFingerprint("fixture-quota-key-xinactive")
	slotA, slotB, slotX := openRouterSlotID(fpA), openRouterSlotID(fpB), openRouterSlotID(fpX)
	reset := base + int64(3*24*time.Hour/time.Millisecond)
	day36 := base + int64(36*24*time.Hour/time.Millisecond)
	seeded := planUsageHistoryCap + 3
	// A/B preseeds sit just before day36 so they survive its 35d sweep;
	// X sits at base so the sweep must expire it.
	aStart := day36 - int64(seeded)*1000 - 60_000

	// Neighbor B sample via the real path, then preseed X (one aged row)
	// and A (cap+3 rows) directly, bypassing the store.
	e.accept(fpB, orQuotaSnapshot(aStart, 50, 5, orQuotaResetString(aStart+int64(3*24*time.Hour/time.Millisecond))), aStart)
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, []planUsageSample{{
		Harness: "openrouter", Group: slotX, Kind: "seven_day", Source: "via OpenRouter",
		SlotID: slotX, ResetsAt: reset, AsOf: base, Percent: 15,
	}})
	var adds []planUsageSample
	for i := 0; i < seeded; i++ {
		asOf := aStart + int64(i)*1000
		adds = append(adds, planUsageSample{
			Harness: "openrouter", Group: slotA, Kind: "seven_day", Source: "via OpenRouter",
			SlotID: slotA, ResetsAt: asOf + int64(7*24*time.Hour/time.Millisecond),
			AsOf: asOf, Percent: float64(i % 100),
		})
	}
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, adds)

	e.reopen()
	e.s.mu.Lock()
	metaA := e.s.openRouterQuotaMeta[slotA]
	seriesSlots := len(e.s.openRouterQuotaSeries)
	e.s.mu.Unlock()
	if seriesSlots != 0 || metaA.count != int64(seeded) {
		t.Fatalf("reopen retained series=%d metaA=%+v, want 0/%d preseeded count", seriesSlots, metaA, seeded)
	}

	// A completion 36 days later physically expires preseeded inactive X
	// (never projected) while leaving A and B intact.
	e.accept(fpB, orQuotaValidSnapshot(day36, 6), day36)
	rows := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	if got := orQuotaRowsForSlot(rows, slotX); len(got) != 0 {
		t.Fatalf("inactive preseeded X survived expiry: %+v", got)
	}
	if got := len(orQuotaRowsForSlot(rows, slotA)); got != seeded {
		t.Fatalf("A rows disturbed by X expiry: %d, want %d", got, seeded)
	}
	if got := len(orQuotaRowsForSlot(rows, slotB)); got != 2 {
		t.Fatalf("neighbor B rows = %d, want 2", got)
	}

	// A's next append physically truncates the preseeded over-cap series
	// to the cap, dropping the oldest excess rows.
	newAsOf := aStart + int64(seeded)*1000
	e.accept(fpA, orQuotaSnapshot(newAsOf, 50, 25, orQuotaResetString(newAsOf+int64(time.Hour/time.Millisecond))), newAsOf)
	rows = orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	gotA := orQuotaRowsForSlot(rows, slotA)
	if len(gotA) != planUsageHistoryCap {
		t.Fatalf("capped rows = %d, want %d", len(gotA), planUsageHistoryCap)
	}
	if gotA[0].AsOf != aStart+4000 || gotA[len(gotA)-1].AsOf != newAsOf {
		t.Fatalf("cap kept wrong end: first=%d last=%d", gotA[0].AsOf, gotA[len(gotA)-1].AsOf)
	}
	if got := orQuotaRowsForSlot(rows, slotB); len(got) != 2 {
		t.Fatalf("neighbor B changed by A cap: %+v", got)
	}
}

func TestOpenRouterQuotaMarkerOnlyExpirySQLite(t *testing.T) {
	base := orQuotaBase()
	minute := int64(time.Minute / time.Millisecond)
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpB := wscred.OpenRouterFingerprint(orQuotaFakeKeyB)
	slotA := openRouterSlotID(fpA)

	ineligible := orQuotaValidSnapshot(base, 5)
	ineligible.Key.LimitReset = "monthly"
	e.accept(fpA, ineligible, base)
	e.s.mu.Lock()
	_, metaHeld := e.s.openRouterQuotaMeta[slotA]
	markerA, markedA := e.s.openRouterQuotaMarkers[slotA]
	_, heapHeld := e.s.openRouterQuotaExpiryIdx[slotA]
	e.s.mu.Unlock()
	if metaHeld || !markedA || markerA != base || !heapHeld {
		t.Fatalf("marker-only slot state: metaHeld=%v marker=%d marked=%v heapHeld=%v", metaHeld, markerA, markedA, heapHeld)
	}

	// A neighbor completion after the marker's 30m expiry must expire and
	// persistently delete the marker-only slot (and terminate).
	at := base + 31*minute
	e.accept(fpB, orQuotaValidSnapshot(at, 5), at)
	e.s.mu.Lock()
	_, markedA = e.s.openRouterQuotaMarkers[slotA]
	heapLen := len(e.s.openRouterQuotaExpiry)
	e.s.mu.Unlock()
	if markedA {
		t.Fatalf("expired marker-only slot still marked")
	}
	if heapLen != 1 {
		t.Fatalf("heap after marker expiry = %d, want 1 (B only)", heapLen)
	}
	for _, entry := range e.snapshot().LatestUsage[openRouterQuotaMarkerSource].Entries {
		if entry.Key == slotA {
			t.Fatalf("expired marker persisted: %s", entry.Body)
		}
	}
}

func TestOpenRouterQuotaInvalidSlotIsolatedFromNeighbors(t *testing.T) {
	base := orQuotaBase()
	e := orQuotaNewMetaEnv(t)
	fpA := wscred.OpenRouterFingerprint(orQuotaFakeKeyA)
	fpBad := wscred.OpenRouterFingerprint("fixture-quota-key-corrupt")
	slotA, slotBad := openRouterSlotID(fpA), openRouterSlotID(fpBad)
	reset := base + int64(3*24*time.Hour/time.Millisecond)

	e.accept(fpA, orQuotaSnapshot(base, 50, 5, orQuotaResetString(reset)), base)
	// Corrupt preseed: percent outside the valid range in the stored body.
	orQuotaAppendHistory(t, e.meta, openRouterQuotaHistoryStoreKey, []planUsageSample{{
		Harness: "openrouter", Group: slotBad, Kind: "seven_day", Source: "via OpenRouter",
		SlotID: slotBad, ResetsAt: reset, AsOf: base, Percent: 200,
	}})
	e.reopen()

	winBad := planUsageWindow{Kind: "seven_day", Percent: 10, ResetsAt: reset, AsOf: base}
	if proj := orQuotaProjectLocked(t, e.s, slotBad, winBad, base); proj == nil || proj.Status != "unavailable" {
		t.Fatalf("corrupt slot projection = %+v, want unavailable", proj)
	}
	winA := planUsageWindow{Kind: "seven_day", Percent: 10, ResetsAt: reset, AsOf: base}
	if proj := orQuotaProjectLocked(t, e.s, slotA, winA, base); proj == nil || proj.Status != "ok" || len(proj.Samples) != 1 {
		t.Fatalf("neighbor projection after corrupt slot = %+v", proj)
	}
	e.s.mu.Lock()
	failedBad := e.s.openRouterQuotaFailed[slotBad]
	failedA := e.s.openRouterQuotaFailed[slotA]
	e.s.mu.Unlock()
	if !failedBad || failedA {
		t.Fatalf("slot failure isolation: bad=%v A=%v", failedBad, failedA)
	}
	// Appends for the failed slot are refused; the neighbor still appends.
	rowsBefore := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey)
	e.accept(fpBad, orQuotaSnapshot(base+1000, 50, 5, orQuotaResetString(reset)), base+1000)
	if got := orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey); !reflect.DeepEqual(got, rowsBefore) {
		t.Fatalf("failed slot append wrote rows:\nbefore %+v\nafter %+v", rowsBefore, got)
	}
	e.accept(fpA, orQuotaSnapshot(base+1000, 50, 6, orQuotaResetString(reset)), base+1000)
	if got := len(orQuotaRowsForSlot(orQuotaRows(e.snapshot(), openRouterQuotaHistoryStoreKey), slotA)); got != 2 {
		t.Fatalf("neighbor appends after corrupt slot = %d rows, want 2", got)
	}
}
