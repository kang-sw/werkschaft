package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Probe-publication tests for OpenRouter weekly quotas. All probes are the
// existing mocked keyedOpenRouterStore with fake credentials; quota
// admission must happen exactly at successful per-fingerprint completion
// publication (shared and Pi OAuth, ordinary and manual), never on viewer
// reads or idle invalidation.

func orQuotaProbeSnapshot(asOf int64, limit, spend float64, resetsAtMs int64) wscred.OpenRouterUsageSnapshot {
	return wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: 100, TotalUsage: 20},
		Key: &wscred.OpenRouterKeyLimits{
			Limit:          orQuotaF64(limit),
			LimitRemaining: orQuotaF64(limit - spend),
			LimitReset:     "weekly",
			ResetsAt:       orQuotaResetString(resetsAtMs),
			Usage:          orQuotaF64(99999),
			UsageWeekly:    orQuotaF64(spend),
		},
		AsOf: asOf,
	}
}

func orQuotaAlmost(t *testing.T, label string, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
}

func orQuotaSlotWindow(t *testing.T, f *openRouterTestFixture, fp string) (openRouterKeySlot, planUsageWindow, bool) {
	t.Helper()
	wire, _, _ := f.rail("?history=1")
	slot, ok := openRouterSlotByFP(wire, fp)
	if !ok || len(slot.Entry.Windows) == 0 {
		return slot, planUsageWindow{}, ok
	}
	return slot, slot.Entry.Windows[0], true
}

func orQuotaWaitWindow(t *testing.T, f *openRouterTestFixture, fp string, wantPercent float64) openRouterKeySlot {
	t.Helper()
	var got openRouterKeySlot
	wstestutil.Wait(t, "openrouter quota window published", func() (bool, string) {
		slot, window, ok := orQuotaSlotWindow(t, f, fp)
		got = slot
		if !ok || window.Kind != "seven_day" {
			return false, "quota window not yet published"
		}
		if math.Abs(window.Percent-wantPercent) > 1e-9 {
			return false, fmt.Sprintf("percent=%v want=%v", window.Percent, wantPercent)
		}
		return true, ""
	})
	return got
}

func orQuotaProbeFileSamples(t *testing.T, f *openRouterTestFixture, fp string) []planUsageSample {
	t.Helper()
	if _, err := os.Stat(filepath.Join(f.s.dir, openRouterQuotaHistoryCache)); os.IsNotExist(err) {
		return nil
	}
	return orQuotaFileSamplesFor(t, f.s, openRouterSlotID(fp))
}

func orQuotaProbeFileBytes(t *testing.T, f *openRouterTestFixture) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.s.dir, openRouterQuotaHistoryCache))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestOpenRouterQuotaProbeSharedOrdinaryForcedAndViewerNoWrite(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	const key = "fixture-quota-shared-key"
	fp := wscred.OpenRouterFingerprint(key)
	f.store.setShared(true, false, 1, fp, "sk-or-***qshared")
	// The provider source clock is pinned separately from the completion
	// clock so an identical forced repeat stays identical after the
	// 10-minute probe debounce lapses.
	snapAsOf := atomic.Int64{}
	snapAsOf.Store(f.clock.Load())
	f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
		asOf := snapAsOf.Load()
		return orQuotaProbeSnapshot(asOf, 50, 38.6655, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
	})

	// Ordinary viewer-triggered publication.
	slot := orQuotaWaitWindow(t, f, fp, 77.331)
	if slot.QuotaHistory == nil || len(slot.QuotaHistory.Samples) != 1 {
		t.Fatalf("quota history after first probe = %+v", slot.QuotaHistory)
	}
	sample := slot.QuotaHistory.Samples[0]
	if sample.Group != slot.ID || sample.SlotID != slot.ID || sample.Harness != "openrouter" || sample.Kind != "seven_day" {
		t.Fatalf("quota history identity = %+v slot=%q", sample, slot.ID)
	}

	// Viewer reads inside the debounce window append nothing and write
	// no bytes: publication is probe-completion only.
	bytesBefore := orQuotaProbeFileBytes(t, f)
	sharedBefore, _, _ := f.store.calls()
	for range 3 {
		gotSlot, window, ok := orQuotaSlotWindow(t, f, fp)
		if !ok || window.Percent != 77.331 {
			t.Fatalf("viewer reread window = %+v ok=%v", gotSlot.Entry.Windows, ok)
		}
	}
	f.s.probes.Wait()
	if sharedAfter, _, _ := f.store.calls(); sharedAfter != sharedBefore {
		t.Fatalf("viewer rereads probed: shared calls %d -> %d", sharedBefore, sharedAfter)
	}
	if got := orQuotaProbeFileBytes(t, f); string(got) != string(bytesBefore) {
		t.Fatalf("viewer rereads rewrote quota history")
	}
	// The single legacy shared entry mirrors the same window and group.
	wire, _, _ := f.rail("?history=1")
	orEntries := 0
	for _, entry := range wire.Entries {
		if entry.Harness != "openrouter" {
			continue
		}
		orEntries++
		if entry.Group != slot.ID || len(entry.Windows) != 1 || entry.Windows[0].Kind != "seven_day" {
			t.Fatalf("legacy shared entry = %+v", entry)
		}
		orQuotaAlmost(t, "legacy window percent", entry.Windows[0].Percent, 77.331)
	}
	if orEntries != 1 {
		t.Fatalf("legacy openrouter entries = %d, want 1", orEntries)
	}

	// Forced recheck with the identical source observation: after the
	// debounce lapses the probe runs, but no duplicate sample is written.
	f.clock.Add(int64(11 * time.Minute / time.Millisecond))
	f.d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.Wait(t, "identical forced recheck probed", func() (bool, string) {
		sc, _, _ := f.store.calls()
		return sc > sharedBefore, fmt.Sprintf("shared calls=%d want>%d", sc, sharedBefore)
	})
	f.s.probes.Wait()
	if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 1 {
		t.Fatalf("identical forced observation appended: %+v", got)
	}

	// Forced recheck with a newer source AsOf appends exactly one sample,
	// once the completion debounce has lapsed again.
	f.clock.Add(int64(11 * time.Minute / time.Millisecond))
	snapAsOf.Store(f.clock.Load())
	f.d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.Wait(t, "newer forced observation appended", func() (bool, string) {
		current, _, _ := f.rail("?history=1")
		s, ok := openRouterSlotByFP(current, fp)
		return ok && s.QuotaHistory != nil && len(s.QuotaHistory.Samples) == 2,
			"quota history does not yet hold both samples"
	})
	f.s.probes.Wait()
	if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 2 || got[1].AsOf != f.clock.Load() {
		t.Fatalf("samples after newer forced probe = %+v", got)
	}
}

func TestOpenRouterQuotaProbePiOAuthOrdinaryAndManualRecheck(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	base := f.clock.Load()
	const access, refresh = "fixture-quota-pi-access", "fixture-quota-pi-refresh"
	fp := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	written := writeOAuthAuth(t, dir, access, refresh, fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	var calls atomic.Int32
	f.store.setPiFn(func(_ context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		asOf := f.clock.Load()
		spend := 10.0
		if calls.Add(1) > 1 {
			spend = 20
		}
		return orQuotaProbeSnapshot(asOf, 50, spend, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
	})

	// Ordinary viewer-triggered discovery publishes the Pi window.
	slot := orQuotaWaitWindow(t, f.openRouterTestFixture, fp, 20)
	if slot.Shared || len(slot.PiSlots) != 1 || slot.PiSlots[0] != "a" {
		t.Fatalf("Pi slot identity = %+v", slot)
	}

	// Manual recheck with a newer source AsOf appends; repeating the same
	// manual observation does not.
	f.clock.Add(int64(time.Minute / time.Millisecond))
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	wire := decodePiOpenRouterRecheck(t, rec)
	if wire.OpenRouter == nil || wire.OpenRouter.Verification != "verified" {
		t.Fatalf("manual recheck = %+v", wire.OpenRouter)
	}
	requireNoOpenRouterSecrets(t, "quota recheck response", rec.Body.String(), access, refresh, fp)
	orQuotaWaitWindow(t, f.openRouterTestFixture, fp, 40)
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	decodePiOpenRouterRecheck(t, rec)
	if got := orQuotaProbeFileSamples(t, f.openRouterTestFixture, fp); len(got) != 2 {
		t.Fatalf("repeated manual observation appended: %+v", got)
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatalf("manual recheck mutated auth.json")
	}
}

func TestOpenRouterQuotaProbeRestrictedCreditsAndErrors(t *testing.T) {
	t.Run("restricted credits still samples", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-quota-restricted"
		fp := wscred.OpenRouterFingerprint(key)
		f.store.setShared(true, false, 1, fp, "sk-or-***qrest")
		f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
			asOf := f.clock.Load()
			snap := orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond))
			snap.Credits = nil
			snap.CreditsRestricted = true
			return snap, nil
		})
		slot := orQuotaWaitWindow(t, f, fp, 50)
		if slot.Entry.OpenRouter == nil || !slot.Entry.OpenRouter.CreditsRestricted || slot.Entry.OpenRouter.Balance != nil {
			t.Fatalf("restricted slot entry = %+v", slot.Entry.OpenRouter)
		}
		if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 1 {
			t.Fatalf("restricted success did not sample: %+v", got)
		}
	})

	t.Run("probe error adds no sample", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-quota-probe-error"
		fp := wscred.OpenRouterFingerprint(key)
		f.store.setShared(true, false, 1, fp, "sk-or-***qerr")
		f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
			asOf := f.clock.Load()
			return orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond)),
				errors.New("fixture probe failure")
		})
		wstestutil.Wait(t, "error probe published unavailable", func() (bool, string) {
			wire, _, _ := f.rail("")
			slot, ok := openRouterSlotByFP(wire, fp)
			return ok && slot.Entry.Status == "usage unavailable",
				fmt.Sprintf("slot=%+v ok=%v", slot.Entry, ok)
		})
		f.s.probes.Wait()
		slot, ok := openRouterSlotByFP(mustRail(t, f), fp)
		if !ok || len(slot.Entry.Windows) != 0 || slot.QuotaHistory != nil {
			t.Fatalf("error probe projected a quota window: %+v ok=%v", slot, ok)
		}
		if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 0 {
			t.Fatalf("error probe appended samples: %+v", got)
		}
	})

	t.Run("key rejected adds no sample", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-quota-rejected"
		fp := wscred.OpenRouterFingerprint(key)
		dir := f.addSlot("a")
		openRouterWriteKey(t, dir, key)
		f.store.setShared(false, false, 1, "", "")
		f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
			asOf := f.clock.Load()
			snap := orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond))
			return snap, wscred.ErrOpenRouterKeyRejected
		})
		wstestutil.Wait(t, "rejected probe published", func() (bool, string) {
			wire, _, _ := f.rail("")
			slot, ok := openRouterSlotByFP(wire, fp)
			return ok && slot.Entry.Status == "key rejected",
				fmt.Sprintf("slot=%+v ok=%v", slot.Entry, ok)
		})
		f.s.probes.Wait()
		if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 0 {
			t.Fatalf("rejected probe appended samples: %+v", got)
		}
	})
}

func mustRail(t *testing.T, f *openRouterTestFixture) openRouterRailWire {
	t.Helper()
	wire, _, _ := f.rail("?history=1")
	return wire
}

func TestOpenRouterQuotaProbeSourceClockBeatsLocalActivity(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	const key = "fixture-quota-stale-source"
	fp := wscred.OpenRouterFingerprint(key)
	now := f.clock.Load()
	// Fresh local cost activity at the frozen clock.
	f.s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: "fixture/model",
		InputTokens: 100, OutputTokens: 10, CostUSD: 0.5, At: now,
	})
	f.store.setShared(true, false, 1, fp, "sk-or-***qstale")
	f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
		// Provider snapshot is 31 minutes old at completion: stale by
		// source time even though local activity is at the clock.
		asOf := now - int64(31*time.Minute/time.Millisecond)
		return orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
	})
	wstestutil.Wait(t, "stale-source probe published summary", func() (bool, string) {
		wire, _, _ := f.rail("?history=1")
		slot, ok := openRouterSlotByFP(wire, fp)
		return ok && slot.Entry.OpenRouter != nil && slot.Entry.OpenRouter.Balance != nil,
			"summary not yet published"
	})
	f.s.probes.Wait()
	wire, _, _ := f.rail("?history=1")
	slot, _ := openRouterSlotByFP(wire, fp)
	if len(slot.Entry.Windows) != 0 || slot.QuotaHistory != nil {
		t.Fatalf("stale source admitted via local clock: %+v", slot.Entry)
	}
	if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 0 {
		t.Fatalf("stale source appended samples: %+v", got)
	}
}

func TestOpenRouterQuotaProbeSharedUnifiedDistinctCurrentResetAndOAuthExpiry(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const accessShared = "fixture-quota-unified-access"
	const accessDistinct = "fixture-quota-distinct-access"
	const accessShort = "fixture-quota-short-access"
	fpShared := wscred.OpenRouterFingerprint(accessShared)
	fpDistinct := wscred.OpenRouterFingerprint(accessDistinct)
	fpShort := wscred.OpenRouterFingerprint(accessShort)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	dirC := f.addSlot("c")
	writeOAuthAuth(t, dirA, accessShared, "fixture-quota-unified-refresh", fmt.Sprint(base+oauthHourMs()))
	writeOAuthAuth(t, dirB, accessDistinct, "fixture-quota-distinct-refresh", fmt.Sprint(base+10*oauthHourMs()))
	writeOAuthAuth(t, dirC, accessShort, "fixture-quota-short-refresh", fmt.Sprint(base+int64(20*time.Minute/time.Millisecond)))
	resetShared := base + int64(3*24*time.Hour/time.Millisecond)
	resetDistinct := base + int64(5*24*time.Hour/time.Millisecond)
	f.store.setShared(true, false, 1, fpShared, "sk-or-***qunified")
	f.store.setSharedFn(func(_ context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fpShared {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return orQuotaProbeSnapshot(base, 50, 25, resetShared), nil
	})
	f.store.setPiFn(func(_ context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		switch expected {
		case fpDistinct:
			return orQuotaProbeSnapshot(base, 50, 10, resetDistinct), nil
		case fpShort:
			return orQuotaProbeSnapshot(base, 50, 40, resetShared), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	f.refreshAndWait(t, []openRouterSlotWant{
		{fp: fpShared, shared: true, piSlots: []string{"a"}, balance: openRouterFloat(80), remaining: openRouterFloat(25)},
		{fp: fpDistinct, piSlots: []string{"b"}, balance: openRouterFloat(80), remaining: openRouterFloat(40)},
		{fp: fpShort, piSlots: []string{"c"}, balance: openRouterFloat(80), remaining: openRouterFloat(10)},
	}, 1, 2)

	wire, _, _ := f.rail("?history=1")
	if len(wire.OpenRouterSlots) != 3 {
		t.Fatalf("slots = %+v, want unified+distinct+short", wire.OpenRouterSlots)
	}
	unified, _ := openRouterSlotByFP(wire, fpShared)
	if !unified.Shared || len(unified.PiSlots) != 1 || unified.PiSlots[0] != "a" {
		t.Fatalf("unified slot = %+v", unified)
	}
	if len(unified.Entry.Windows) != 1 {
		t.Fatalf("unified windows = %+v", unified.Entry.Windows)
	}
	orQuotaAlmost(t, "unified percent", unified.Entry.Windows[0].Percent, 50)
	distinct, _ := openRouterSlotByFP(wire, fpDistinct)
	if len(distinct.Entry.Windows) != 1 || distinct.Entry.Windows[0].ResetsAt != resetDistinct {
		t.Fatalf("distinct window = %+v, want current reset %d", distinct.Entry.Windows, resetDistinct)
	}
	orCount := 0
	for _, entry := range wire.Entries {
		if entry.Harness != "openrouter" {
			continue
		}
		orCount++
		if entry.Group != unified.ID || len(entry.Windows) != 1 {
			t.Fatalf("legacy entry must mirror only the shared window: %+v", entry)
		}
		orQuotaAlmost(t, "legacy shared percent", entry.Windows[0].Percent, 50)
	}
	if orCount != 1 {
		t.Fatalf("legacy openrouter entries = %d, want 1", orCount)
	}

	// Past C's 20-minute OAuth expiry but inside the 30-minute source
	// freshness bound: C's window hides while unified (shared-backed)
	// and distinct remain, and C's retained sample stays on disk.
	f.clock.Store(base + int64(21*time.Minute/time.Millisecond))
	wstestutil.Wait(t, "expired Pi window hidden, eligible windows remain", func() (bool, string) {
		current, _, _ := f.rail("?history=1")
		short, okShort := openRouterSlotByFP(current, fpShort)
		uni, okUni := openRouterSlotByFP(current, fpShared)
		dist, okDist := openRouterSlotByFP(current, fpDistinct)
		if !okShort || !okUni || !okDist {
			return false, "slot identity lost"
		}
		if len(short.Entry.Windows) != 0 || short.QuotaHistory != nil {
			return false, fmt.Sprintf("expired short window projected: %+v", short.Entry.Windows)
		}
		if len(uni.Entry.Windows) != 1 || len(dist.Entry.Windows) != 1 {
			return false, "eligible windows hidden by sibling expiry"
		}
		return true, ""
	})
	f.s.probes.Wait()
	if got := orQuotaProbeFileSamples(t, f, fpShort); len(got) != 1 {
		t.Fatalf("expired key retained samples = %+v", got)
	}
}

func TestOpenRouterQuotaProbeInFlightExpirySiblingPreservesAndPublishes(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-quota-inflight-expiry"
	fp := wscred.OpenRouterFingerprint(access)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	writeOAuthAuth(t, dirA, access, "fixture-quota-inflight-refresh-a", fmt.Sprint(base+oauthHourMs()))
	writeOAuthAuth(t, dirB, access, "fixture-quota-inflight-refresh-b", fmt.Sprint(base+10*oauthHourMs()))
	oauthNoteSlot(t, f, "a", dirA)
	oauthNoteSlot(t, f, "b", dirB)
	f.store.setShared(false, false, 1, "", "")

	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	var probeN atomic.Int32
	f.store.setPiFn(func(ctx context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		asOf := f.clock.Load()
		if probeN.Add(1) == 1 {
			enterOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return orQuotaProbeSnapshot(asOf, 50, 20, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
		}
		return orQuotaProbeSnapshot(asOf, 50, 10, asOf+int64(2*24*time.Hour/time.Millisecond)), nil
	})

	f.d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.WaitSignal(t, "leader quota probe entered", entered)
	// Leader target A lapses mid-flight; B stays valid.
	f.clock.Store(base + 2*oauthHourMs())
	releaseProbe()
	f.s.probes.Wait()
	// The discarded completion published nothing.
	if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 0 {
		t.Fatalf("lapsed in-flight completion sampled: %+v", got)
	}
	if sum := f.s.openRouterSummaryForFingerprint(fp); sum != nil && sum.Balance != nil {
		t.Fatalf("lapsed completion published a summary: %+v", sum)
	}
	// The eligible sibling recovers and samples exactly once.
	sum, err := f.d.recheckPiOpenRouter(context.Background(), "b", dirB)
	if err != nil || sum == nil || sum.Verification != "verified" {
		t.Fatalf("sibling recovery = %+v, %v", sum, err)
	}
	slot := orQuotaWaitWindow(t, f, fp, 20)
	if len(slot.PiSlots) != 2 {
		t.Fatalf("sibling slot identity = %+v", slot.PiSlots)
	}
	if got := orQuotaProbeFileSamples(t, f, fp); len(got) != 1 {
		t.Fatalf("sibling recovery samples = %+v", got)
	}
}

func TestOpenRouterQuotaProbeInFlightRotationAndLogoutDiscard(t *testing.T) {
	blockingFixture := func(t *testing.T, access1 string) (*openRouterTestFixture, string, chan struct{}, chan struct{}, func()) {
		t.Helper()
		f := newKeyedOpenRouterFixture(t)
		base := f.clock.Load()
		dir := f.addSlot("a")
		writeOAuthAuth(t, dir, access1, "fixture-quota-rotate-refresh", fmt.Sprint(base+10*oauthHourMs()))
		f.store.setShared(false, false, 1, "", "")
		entered, release := make(chan struct{}), make(chan struct{})
		var enterOnce, releaseOnce sync.Once
		releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseProbe)
		var first atomic.Bool
		f.store.setPiFn(func(ctx context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			asOf := f.clock.Load()
			if first.CompareAndSwap(false, true) {
				enterOnce.Do(func() { close(entered) })
				select {
				case <-release:
					return orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
				case <-ctx.Done():
					return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
				}
			}
			return orQuotaProbeSnapshot(asOf, 50, 15, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
		})
		return f, dir, entered, release, releaseProbe
	}

	t.Run("rotation during flight discards old fingerprint", func(t *testing.T) {
		const access1 = "fixture-quota-rotate-old"
		const access2 = "fixture-quota-rotate-new"
		f, dir, entered, _, releaseProbe := blockingFixture(t, access1)
		base := f.clock.Load()
		fp1 := wscred.OpenRouterFingerprint(access1)
		fp2 := wscred.OpenRouterFingerprint(access2)
		f.d.refreshPiOpenRouterWithRefresh(true)
		wstestutil.WaitSignal(t, "rotation probe entered", entered)
		writeOAuthAuth(t, dir, access2, "fixture-quota-rotate-refresh2", fmt.Sprint(base+10*oauthHourMs()))
		piSlotProviders.invalidateAll()
		releaseProbe()
		f.s.probes.Wait()
		if got := orQuotaProbeFileSamples(t, f, fp1); len(got) != 0 {
			t.Fatalf("rotated-away completion sampled old key: %+v", got)
		}
		// The rotated credential is then discovered and sampled on its
		// own identity.
		orQuotaWaitWindow(t, f, fp2, 30)
		if got := orQuotaProbeFileSamples(t, f, fp2); len(got) != 1 {
			t.Fatalf("rotated key samples = %+v", got)
		}
		if got := orQuotaProbeFileSamples(t, f, fp1); len(got) != 0 {
			t.Fatalf("old key gained samples after rotation: %+v", got)
		}
	})

	t.Run("logout during flight discards completion", func(t *testing.T) {
		const access1 = "fixture-quota-logout-access"
		f, dir, entered, _, releaseProbe := blockingFixture(t, access1)
		fp1 := wscred.OpenRouterFingerprint(access1)
		f.d.refreshPiOpenRouterWithRefresh(true)
		wstestutil.WaitSignal(t, "logout probe entered", entered)
		// Logout removes the OpenRouter provider entirely.
		openRouterWriteAuth(t, dir, map[string]any{
			"anthropic": map[string]any{"type": "oauth", "access": "fixture-other", "refresh": "fixture-other-refresh"},
		})
		piSlotProviders.invalidateAll()
		releaseProbe()
		f.s.probes.Wait()
		if got := orQuotaProbeFileSamples(t, f, fp1); len(got) != 0 {
			t.Fatalf("logged-out completion sampled: %+v", got)
		}
		wstestutil.Wait(t, "logged-out slot forgotten", func() (bool, string) {
			wire, _, _ := f.rail("")
			_, ok := openRouterSlotByFP(wire, fp1)
			return !ok, "logged-out slot still projected"
		})
	})
}

func TestOpenRouterQuotaProbeLegacyNoFingerprintNoSample(t *testing.T) {
	piSlotProviders.invalidateAll()
	t.Cleanup(piSlotProviders.invalidateAll)
	dir := t.TempDir()
	s := newPlanUsageStoreBase(dir, dir, func(string) string { return "" })
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	t.Cleanup(func() { s.close(context.Background()) })
	asOf := now.UnixMilli()
	legacy := &legacyOnlyOpenRouterStore{
		configured: true, masked: "sk-or-***qlegacy", gen: 1,
		snap: orQuotaProbeSnapshot(asOf, 50, 25, asOf+int64(3*24*time.Hour/time.Millisecond)),
	}
	s.credentials = legacy
	d := &Daemon{dir: dir, log: io.Discard, planUsage: s, harnesses: testHarnessTraits(),
		index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{}}
	rec := httptest.NewRecorder()
	d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy rail status=%d body=%s", rec.Code, rec.Body.String())
	}
	wstestutil.Wait(t, "legacy probe published summary", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.openRouterSnap != nil, "waiting for legacy snapshot"
	})
	rec = httptest.NewRecorder()
	d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage?history=1", nil))
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["openRouterSlots"]; present {
		t.Fatalf("legacy store gained keyed slots: %s", rec.Body.String())
	}
	var wire openRouterRailWire
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	ones := 0
	for _, entry := range wire.Entries {
		if entry.Harness != "openrouter" {
			continue
		}
		ones++
		if len(entry.Windows) != 0 {
			t.Fatalf("fingerprint-less legacy probe fabricated a window: %+v", entry.Windows)
		}
		if entry.OpenRouter == nil || entry.OpenRouter.Balance == nil {
			t.Fatalf("legacy summary behavior lost: %+v", entry.OpenRouter)
		}
	}
	if ones != 1 {
		t.Fatalf("legacy entries = %d, want 1", ones)
	}
	if _, err := os.Stat(filepath.Join(dir, openRouterQuotaHistoryCache)); !os.IsNotExist(err) {
		t.Fatalf("fingerprint-less probe created quota history (stat err=%v)", err)
	}
}

func TestOpenRouterQuotaProbeNoIdleActivity(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-quota-idle-access"
	fp := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	writeOAuthAuth(t, dir, access, "fixture-quota-idle-refresh", fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		asOf := f.clock.Load()
		return orQuotaProbeSnapshot(asOf, 50, 10, asOf+int64(3*24*time.Hour/time.Millisecond)), nil
	})
	orQuotaWaitWindow(t, f, fp, 20)
	f.s.probes.Wait()
	_, piBefore, _ := f.store.calls()
	bytesBefore := orQuotaProbeFileBytes(t, f)

	// Credential-cache invalidation with no viewer activity performs
	// identity work only: zero probes and zero quota writes.
	f.clock.Add(int64(11 * time.Minute / time.Millisecond))
	piSlotProviders.invalidateAll()
	oauthWaitDiscovery(t, f)
	f.s.probes.Wait()
	if _, piAfter, _ := f.store.calls(); piAfter != piBefore {
		t.Fatalf("idle invalidation probed: pi calls %d -> %d", piBefore, piAfter)
	}
	if got := orQuotaProbeFileBytes(t, f); string(got) != string(bytesBefore) {
		t.Fatalf("idle invalidation rewrote quota history")
	}
}
