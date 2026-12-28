package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

type keyedOpenRouterStore struct {
	mu         sync.Mutex
	configured bool
	masked     string
	rejected   bool
	gen        uint64
	fp         string
	sharedCall int
	piCalls    map[string]int
	sharedFn   func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error)
	piFn       func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error)
}

func (s *keyedOpenRouterStore) OpenRouterUsageMeta() (bool, string, bool, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.configured, s.masked, s.rejected, s.gen
}

func (s *keyedOpenRouterStore) OpenRouterUsageFingerprint() (string, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fp, s.gen
}

func (s *keyedOpenRouterStore) ProbeSharedOpenRouterUsage(ctx context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
	s.mu.Lock()
	s.sharedCall++
	fn := s.sharedFn
	s.mu.Unlock()
	if fn == nil {
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrNotConfigured
	}
	return fn(ctx, expected)
}

func (s *keyedOpenRouterStore) ProbePiOpenRouterUsage(ctx context.Context, dir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
	s.mu.Lock()
	if s.piCalls == nil {
		s.piCalls = map[string]int{}
	}
	s.piCalls[dir]++
	s.piCalls[""]++
	fn := s.piFn
	s.mu.Unlock()
	if fn == nil {
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrNotConfigured
	}
	return fn(ctx, dir, expected)
}

func (s *keyedOpenRouterStore) setShared(configured, rejected bool, gen uint64, fp, masked string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.configured, s.rejected, s.gen, s.fp, s.masked = configured, rejected, gen, fp, masked
}

func (s *keyedOpenRouterStore) setSharedFn(fn func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error)) {
	s.mu.Lock()
	s.sharedFn = fn
	s.mu.Unlock()
}

func (s *keyedOpenRouterStore) setPiFn(fn func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error)) {
	s.mu.Lock()
	s.piFn = fn
	s.mu.Unlock()
}

func (s *keyedOpenRouterStore) calls() (int, int, map[string]int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	per := map[string]int{}
	for dir, n := range s.piCalls {
		if dir != "" {
			per[dir] = n
		}
	}
	return s.sharedCall, s.piCalls[""], per
}

type openRouterTestFixture struct {
	t     *testing.T
	d     *Daemon
	s     *planUsageStore
	store *keyedOpenRouterStore
	reg   *wscred.AccountSlotRegistry
	clock *atomic.Int64
	dir   string
	home  string
	slots map[string]string
}

func newKeyedOpenRouterFixture(t *testing.T) *openRouterTestFixture {
	t.Helper()
	piSlotProviders.invalidateAll()
	t.Cleanup(piSlotProviders.invalidateAll)
	dir := t.TempDir()
	home := t.TempDir()
	clock := &atomic.Int64{}
	clock.Store(time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli())
	s := newPlanUsageStoreBase(dir, home, func(string) string { return "" })
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	s.openRouterDebounce = 10 * time.Minute
	s.tokenFlushDebounce = time.Hour
	s.werkFlushDebounce = time.Hour
	store := &keyedOpenRouterStore{piCalls: map[string]int{}}
	s.credentials = store
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), "account-slots.json"))
	t.Cleanup(reg.Close)
	s.accountSlots = reg
	d := &Daemon{
		dir: dir, log: io.Discard, home: home,
		endpoint:     Endpoint{Port: 43210, Token: "endpoint-secret"},
		accountSlots: reg, planUsage: s,
		harnesses: testHarnessTraits(),
		index:     NewIndex(IndexOptions{Dir: dir}),
		snapshots: &SnapshotCache{},
	}
	t.Cleanup(func() { s.close(context.Background()) })
	return &openRouterTestFixture{t: t, d: d, s: s, store: store, reg: reg, clock: clock, dir: dir, home: home, slots: map[string]string{}}
}

func (f *openRouterTestFixture) piDir(slotID string) string {
	f.t.Helper()
	dir, ok := f.d.piSlotDir(slotID)
	if !ok || dir == "" {
		f.t.Fatalf("piSlotDir(%q) unavailable", slotID)
	}
	return dir
}

func (f *openRouterTestFixture) addSlot(slotID string) string {
	f.t.Helper()
	dir := f.t.TempDir()
	if slotID != wscred.DefaultAccountSlotID {
		if _, err := f.reg.AddSlot(wscred.AccountSlot{ID: slotID, Harness: piRPCHarnessName, Label: slotID, ConfigDir: dir}); err != nil {
			f.t.Fatalf("AddSlot(%s): %v", slotID, err)
		}
	} else {
		dir = f.piDir(slotID)
	}
	f.slots[slotID] = dir
	return dir
}

func openRouterWriteAuth(t *testing.T, dir string, doc map[string]any) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func openRouterWriteKey(t *testing.T, dir, key string) {
	t.Helper()
	openRouterWriteAuth(t, dir, map[string]any{
		"openrouter": map[string]any{"type": "api_key", "key": key},
	})
}

func openRouterWriteOAuth(t *testing.T, dir string) {
	t.Helper()
	openRouterWriteAuth(t, dir, map[string]any{
		"openrouter": map[string]any{"type": "oauth", "access": "fixture-access", "refresh": "fixture-refresh"},
	})
}

func openRouterProbeSnapshot(asOf int64, credits, usage, remaining float64) wscred.OpenRouterUsageSnapshot {
	return wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: credits, TotalUsage: usage},
		Key:     &wscred.OpenRouterKeyLimits{LimitRemaining: openRouterFloat(remaining)},
		AsOf:    asOf,
	}
}

func openRouterFloat(v float64) *float64 { return &v }

type openRouterRailWire struct {
	Entries                []planUsageEntry        `json:"entries"`
	OpenRouterSlots        []openRouterKeySlot     `json:"openRouterSlots"`
	OpenRouterUnattributed *openRouterUnattributed `json:"openRouterUnattributed"`
}

func (f *openRouterTestFixture) rail(query string) (openRouterRailWire, map[string]json.RawMessage, string) {
	f.t.Helper()
	rec := httptest.NewRecorder()
	f.d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage"+query, nil))
	if rec.Code != http.StatusOK {
		f.t.Fatalf("handlePlanUsage status=%d body=%s", rec.Code, rec.Body.String())
	}
	raw := rec.Body.String()
	var wire openRouterRailWire
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		f.t.Fatalf("decode rail usage: %v (%s)", err, raw)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		f.t.Fatal(err)
	}
	return wire, fields, raw
}

func openRouterSlotByFP(wire openRouterRailWire, fp string) (openRouterKeySlot, bool) {
	id := openRouterSlotID(fp)
	for _, slot := range wire.OpenRouterSlots {
		if slot.ID == id {
			return slot, true
		}
	}
	return openRouterKeySlot{}, false
}

type openRouterSlotWant struct {
	fp         string
	shared     bool
	piSlots    []string
	balance    *float64
	remaining  *float64
	restricted bool
	status     string
}

func openRouterFloatMatches(got, want *float64) bool {
	if got == nil || want == nil {
		return got == nil && want == nil
	}
	return *got == *want
}

func (f *openRouterTestFixture) refreshAndWait(t *testing.T, wants []openRouterSlotWant, sharedCalls, piCalls int) openRouterRailWire {
	t.Helper()
	f.d.refreshPiOpenRouterWithRefresh(true)
	var last openRouterRailWire
	wstestutil.Wait(t, "expected keyed OpenRouter slot states", func() (bool, string) {
		wire, _, _ := f.rail("")
		last = wire
		sc, pc, _ := f.store.calls()
		if len(wire.OpenRouterSlots) != len(wants) {
			return false, fmt.Sprintf("slots=%d want=%d", len(wire.OpenRouterSlots), len(wants))
		}
		if sc < sharedCalls || pc < piCalls {
			return false, fmt.Sprintf("probes shared=%d/%d pi=%d/%d", sc, sharedCalls, pc, piCalls)
		}
		for _, want := range wants {
			slot, ok := openRouterSlotByFP(wire, want.fp)
			if !ok {
				return false, "expected keyed slot missing"
			}
			if slot.Shared != want.shared || !slices.Equal(slot.PiSlots, want.piSlots) {
				return false, fmt.Sprintf("slot identity mismatch: shared=%t piSlots=%v", slot.Shared, slot.PiSlots)
			}
			entry := slot.Entry
			if entry.Status != want.status || entry.OpenRouter == nil ||
				entry.OpenRouter.CreditsRestricted != want.restricted ||
				!openRouterFloatMatches(entry.OpenRouter.Balance, want.balance) ||
				!openRouterFloatMatches(entry.OpenRouter.LimitRemaining, want.remaining) {
				return false, fmt.Sprintf("slot state pending: status=%q openrouter=%+v", entry.Status, entry.OpenRouter)
			}
		}
		return true, ""
	})
	return last
}

func TestOpenRouterProbeSharedOnlyAndPiOnlyIdentity(t *testing.T) {
	t.Run("shared-only", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-shared-only-key"
		fp := wscred.OpenRouterFingerprint(key)
		asOf := f.clock.Load()
		f.store.setShared(true, false, 1, fp, "sk-or-***shared")
		f.store.setSharedFn(func(_ context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if expected != fp {
				return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
			}
			return openRouterProbeSnapshot(asOf, 100, 22.5, 37.5), nil
		})
		wire := f.refreshAndWait(t, []openRouterSlotWant{{
			fp: fp, shared: true, balance: openRouterFloat(77.5), remaining: openRouterFloat(37.5),
		}}, 1, 0)
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || !slot.Shared || len(slot.PiSlots) != 0 || slot.ID == fp {
			t.Fatalf("shared-only slot = %+v, ok=%v", slot, ok)
		}
		if slot.Entry.AccountLabel != "sk-or-***shared" || slot.Entry.OpenRouter == nil ||
			slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 77.5 ||
			slot.Entry.OpenRouter.LimitRemaining == nil || *slot.Entry.OpenRouter.LimitRemaining != 37.5 {
			t.Fatalf("shared-only entry = %+v / %+v", slot.Entry, slot.Entry.OpenRouter)
		}
		sharedEntries := 0
		for _, entry := range wire.Entries {
			if entry.Harness == "openrouter" {
				sharedEntries++
			}
		}
		if sharedEntries != 1 {
			t.Fatalf("legacy openrouter entries = %d, want 1; entries=%+v", sharedEntries, wire.Entries)
		}
		_, _, raw := f.rail("?history=1")
		if strings.Contains(raw, key) || strings.Contains(raw, fp) {
			t.Fatalf("wire leaked key material or fingerprint: %s", raw)
		}
	})
	t.Run("pi-only", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-pi-only-key"
		fp := wscred.OpenRouterFingerprint(key)
		dir := f.addSlot("work")
		openRouterWriteKey(t, dir, key)
		asOf := f.clock.Load()
		f.store.setShared(false, false, 1, "", "")
		f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if gotDir != dir || expected != fp {
				return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
			}
			return openRouterProbeSnapshot(asOf, 50, 10, 7), nil
		})
		wire := f.refreshAndWait(t, []openRouterSlotWant{{
			fp: fp, piSlots: []string{"work"}, balance: openRouterFloat(40), remaining: openRouterFloat(7),
		}}, 0, 1)
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || slot.Shared || len(slot.PiSlots) != 1 || slot.PiSlots[0] != "work" {
			t.Fatalf("pi-only slot = %+v, ok=%v", slot, ok)
		}
		if slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 40 {
			t.Fatalf("pi-only balance = %+v", slot.Entry.OpenRouter)
		}
	})
}

func TestOpenRouterProbeDedupActiveSwitchAndRestrictedRejected(t *testing.T) {
	t.Run("same-key-dedup-and-active-switch", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const sharedKey, otherKey = "fixture-dedup-shared", "fixture-dedup-other"
		fpShared := wscred.OpenRouterFingerprint(sharedKey)
		fpOther := wscred.OpenRouterFingerprint(otherKey)
		asOf := f.clock.Load()
		p1, p2, p3 := f.addSlot("p1"), f.addSlot("p2"), f.addSlot("p3")
		openRouterWriteKey(t, p1, sharedKey)
		openRouterWriteKey(t, p2, sharedKey)
		openRouterWriteKey(t, p3, otherKey)
		if err := f.reg.SetActive(piRPCHarnessName, "p1"); err != nil {
			t.Fatal(err)
		}
		f.store.setShared(true, false, 1, fpShared, "sk-or-***dedup")
		f.store.setSharedFn(func(_ context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if expected != fpShared {
				return wscred.OpenRouterUsageSnapshot{}, errors.New("unexpected shared fingerprint")
			}
			return openRouterProbeSnapshot(asOf, 100, 20, 30), nil
		})
		f.store.setPiFn(func(_ context.Context, dir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if dir != p3 || expected != fpOther {
				return wscred.OpenRouterUsageSnapshot{}, errors.New("duplicate same-key Pi probe")
			}
			return openRouterProbeSnapshot(asOf, 60, 5, 12), nil
		})
		wire := f.refreshAndWait(t, []openRouterSlotWant{
			{fp: fpShared, shared: true, piSlots: []string{"p1", "p2"}, balance: openRouterFloat(80), remaining: openRouterFloat(30)},
			{fp: fpOther, piSlots: []string{"p3"}, balance: openRouterFloat(55), remaining: openRouterFloat(12)},
		}, 1, 1)
		sharedSlot, ok := openRouterSlotByFP(wire, fpShared)
		if !ok || !sharedSlot.Shared || len(sharedSlot.PiSlots) != 2 ||
			sharedSlot.PiSlots[0] != "p1" || sharedSlot.PiSlots[1] != "p2" ||
			sharedSlot.ActivePiSlot != "p1" {
			t.Fatalf("unified shared slot = %+v, ok=%v", sharedSlot, ok)
		}
		otherSlot, ok := openRouterSlotByFP(wire, fpOther)
		if !ok || otherSlot.Shared || len(otherSlot.PiSlots) != 1 || otherSlot.PiSlots[0] != "p3" ||
			otherSlot.ActivePiSlot != "" || otherSlot.Entry.OpenRouter == nil || otherSlot.Entry.OpenRouter.Balance == nil ||
			*otherSlot.Entry.OpenRouter.Balance != 55 {
			t.Fatalf("distinct slot = %+v, ok=%v", otherSlot, ok)
		}
		sc, pc, _ := f.store.calls()
		if sc != 1 || pc != 1 {
			t.Fatalf("dedup probe calls shared=%d pi=%d, want 1/1", sc, pc)
		}
		// Switching the active Pi slot changes the first following rail payload
		// immediately without another probe or credential read.
		if err := f.reg.SetActive(piRPCHarnessName, "p3"); err != nil {
			t.Fatal(err)
		}
		wire, _, _ = f.rail("")
		sharedSlot, _ = openRouterSlotByFP(wire, fpShared)
		otherSlot, _ = openRouterSlotByFP(wire, fpOther)
		if sharedSlot.ActivePiSlot != "" || otherSlot.ActivePiSlot != "p3" {
			t.Fatalf("active slot payload after switch = shared:%q other:%q", sharedSlot.ActivePiSlot, otherSlot.ActivePiSlot)
		}
		sc2, pc2, _ := f.store.calls()
		if sc2 != sc || pc2 != pc {
			t.Fatalf("active switch triggered probes: shared=%d/%d pi=%d/%d", sc2, sc, pc2, pc)
		}
		ones := 0
		for _, entry := range wire.Entries {
			if entry.Harness == "openrouter" {
				ones++
			}
		}
		if ones > 1 {
			t.Fatalf("legacy openrouter entries duplicated: %+v", wire.Entries)
		}
	})

	t.Run("restricted-rejected-and-shared-rejected-meta", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const sharedKey, rejectedKey = "fixture-restricted-shared", "fixture-rejected-pi"
		fpShared := wscred.OpenRouterFingerprint(sharedKey)
		fpRejected := wscred.OpenRouterFingerprint(rejectedKey)
		asOf := f.clock.Load()
		rejectedDir := f.addSlot("rej")
		openRouterWriteKey(t, rejectedDir, rejectedKey)
		f.store.setShared(true, false, 1, fpShared, "sk-or-***restricted")
		f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
			return wscred.OpenRouterUsageSnapshot{
				Key:               &wscred.OpenRouterKeyLimits{LimitRemaining: openRouterFloat(9)},
				CreditsRestricted: true,
				AsOf:              asOf,
			}, nil
		})
		f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
			return wscred.OpenRouterUsageSnapshot{AsOf: asOf}, wscred.ErrOpenRouterKeyRejected
		})
		wire := f.refreshAndWait(t, []openRouterSlotWant{
			{fp: fpShared, shared: true, remaining: openRouterFloat(9), restricted: true},
			{fp: fpRejected, piSlots: []string{"rej"}, status: "key rejected"},
		}, 1, 1)
		sharedSlot, _ := openRouterSlotByFP(wire, fpShared)
		if sharedSlot.Entry.OpenRouter == nil || sharedSlot.Entry.OpenRouter.Balance != nil ||
			!sharedSlot.Entry.OpenRouter.CreditsRestricted ||
			sharedSlot.Entry.OpenRouter.LimitRemaining == nil || *sharedSlot.Entry.OpenRouter.LimitRemaining != 9 ||
			sharedSlot.Entry.Status != "" {
			t.Fatalf("restricted shared slot = %+v / %+v", sharedSlot.Entry, sharedSlot.Entry.OpenRouter)
		}
		rejSlot, _ := openRouterSlotByFP(wire, fpRejected)
		if rejSlot.Entry.Status != "key rejected" || rejSlot.Entry.OpenRouter == nil ||
			rejSlot.Entry.OpenRouter.Balance != nil || rejSlot.Entry.OpenRouter.LimitRemaining != nil {
			t.Fatalf("rejected Pi slot = %+v / %+v", rejSlot.Entry, rejSlot.Entry.OpenRouter)
		}
		summary := f.s.openRouterSummaryForFingerprint(fpRejected)
		if summary == nil || summary.Verification != openRouterVerificationRejected || summary.Balance != nil {
			t.Fatalf("rejected Pi summary = %+v", summary)
		}
		sharedSummary := f.s.openRouterSummaryForFingerprint(fpShared)
		if sharedSummary == nil || sharedSummary.Balance != nil || !sharedSummary.CreditsRestricted {
			t.Fatalf("restricted shared summary = %+v", sharedSummary)
		}

		// Shared rejected metadata must not launch a probe and must render rejected.
		sc, _, _ := f.store.calls()
		f.store.setShared(true, true, 2, fpShared, "sk-or-***rejected")
		f.s.refreshOpenRouter()
		wire, _, _ = f.rail("")
		sharedSlot, _ = openRouterSlotByFP(wire, fpShared)
		if sharedSlot.Entry.Status != "key rejected" || sharedSlot.Entry.OpenRouter.Balance != nil {
			t.Fatalf("metadata-rejected shared slot = %+v", sharedSlot.Entry)
		}
		sc2, _, _ := f.store.calls()
		if sc2 != sc {
			t.Fatalf("rejected metadata launched a shared probe: %d -> %d", sc, sc2)
		}
	})
}

func TestOpenRouterProbeDebounceAndDelayedPiRotation(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	const key1, key2 = "fixture-debounce-key1", "fixture-debounce-key2"
	fp1, fp2 := wscred.OpenRouterFingerprint(key1), wscred.OpenRouterFingerprint(key2)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, key1)
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(_ context.Context, _ string, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected == fp1 {
			return openRouterProbeSnapshot(f.clock.Load(), 100, 10, 20), nil
		}
		return openRouterProbeSnapshot(f.clock.Load(), 80, 25, 5), nil
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp1, piSlots: []string{"a"}, balance: openRouterFloat(90), remaining: openRouterFloat(20),
	}}, 0, 1)
	// The probe counter advances on probe entry, so also require the probe state
	// to settle before moving the clock.
	waitSettled := func(condition string, wantCalls int) {
		t.Helper()
		wstestutil.Wait(t, condition, func() (bool, string) {
			_, pc, _ := f.store.calls()
			f.s.mu.Lock()
			defer f.s.mu.Unlock()
			var st *openRouterKeyState
			if f.s.openRouterKeyed != nil {
				st = f.s.openRouterKeyed.keys[fp1]
			}
			if st == nil {
				return false, fmt.Sprintf("pi probes=%d, no key state", pc)
			}
			now := f.clock.Load()
			return pc == wantCalls && !st.probing && st.lastProbe.UnixMilli() == now,
				fmt.Sprintf("pi probes=%d/%d probing=%t lastProbe=%d now=%d", pc, wantCalls, st.probing, st.lastProbe.UnixMilli(), now)
		})
	}
	waitSettled("first probe settled", 1)
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("probes after first settle = %d, want 1", pc)
	}

	f.clock.Add(int64(time.Minute))
	f.s.refreshOpenRouter()
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("probe inside debounce = %d, want 1", pc)
	}
	f.clock.Add(int64(10 * time.Minute))
	f.s.refreshOpenRouter()
	waitSettled("probe after debounce settled", 2)

	// Start a probe for fp1, rotate the credential while it is in flight, and
	// verify the stale result is discarded instead of published.
	entered := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	f.store.setPiFn(func(ctx context.Context, _ string, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected == fp1 {
			once.Do(func() { close(entered) })
			select {
			case <-release:
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
			return openRouterProbeSnapshot(f.clock.Load(), 999, 0, 999), nil
		}
		return openRouterProbeSnapshot(f.clock.Load(), 80, 25, 5), nil
	})
	f.clock.Add(int64(11 * time.Minute))
	f.s.refreshOpenRouter()
	wstestutil.WaitSignal(t, "delayed Pi probe entered", entered)
	openRouterWriteKey(t, dir, key2)
	close(release)
	wstestutil.Wait(t, "stale Pi slot removed after rotation", func() (bool, string) {
		wire, _, _ := f.rail("")
		if _, ok := openRouterSlotByFP(wire, fp1); ok {
			return false, "stale fp1 slot still present"
		}
		return true, ""
	})
	sum, err := f.d.recheckPiOpenRouter(context.Background(), "a", dir)
	if err != nil {
		t.Fatalf("recheck rotated key: %v", err)
	}
	if sum == nil || sum.Verification != openRouterVerificationVerified || sum.Balance == nil || *sum.Balance != 55 {
		t.Fatalf("rotated key summary = %+v", sum)
	}
	wire, _, _ := f.rail("")
	if _, ok := openRouterSlotByFP(wire, fp2); !ok {
		t.Fatalf("rotated fp2 slot missing: %+v", wire.OpenRouterSlots)
	}
}

type openRouterEnteredContext struct {
	context.Context
	once    sync.Once
	entered chan struct{}
}

// Done signals that a coalesced recheck reached its wait on an in-flight probe
// so the test can release that probe without racing the recheck goroutine.
func (c *openRouterEnteredContext) Done() <-chan struct{} {
	c.once.Do(func() { close(c.entered) })
	return c.Context.Done()
}

func TestOpenRouterProbeStaleCoalescedRecheckAndSharedMirrorRotation(t *testing.T) {
	t.Run("coalesced-recheck-revalidates-after-rotation", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key1, key2 = "fixture-coalesce-key1", "fixture-coalesce-key2"
		fp1 := wscred.OpenRouterFingerprint(key1)
		dir := f.addSlot("a")
		openRouterWriteKey(t, dir, key1)
		asOf := f.clock.Load()
		f.store.setShared(true, false, 1, fp1, "sk-or-***coalesce")
		sharedEntered, sharedRelease := make(chan struct{}), make(chan struct{})
		var sharedOnce sync.Once
		f.store.setSharedFn(func(_ context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if expected != fp1 {
				return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
			}
			return openRouterProbeSnapshot(asOf, 100, 20, 30), nil
		})
		f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
			return wscred.OpenRouterUsageSnapshot{}, errors.New("unexpected Pi probe")
		})
		f.refreshAndWait(t, []openRouterSlotWant{{
			fp: fp1, shared: true, piSlots: []string{"a"}, balance: openRouterFloat(80), remaining: openRouterFloat(30),
		}}, 1, 0)
		wstestutil.Wait(t, "initial unified slot includes Pi slot A", func() (bool, string) {
			wire, _, _ := f.rail("")
			slot, ok := openRouterSlotByFP(wire, fp1)
			if !ok || len(slot.PiSlots) != 1 || slot.PiSlots[0] != "a" {
				return false, "waiting for slot A on the shared key"
			}
			return true, ""
		})
		// Hold a fresh shared probe for fp1 in flight.
		f.clock.Add(int64(11 * time.Minute))
		f.store.setSharedFn(func(ctx context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if expected == fp1 {
				sharedOnce.Do(func() { close(sharedEntered) })
				select {
				case <-sharedRelease:
				case <-ctx.Done():
					return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
				}
			}
			return openRouterProbeSnapshot(f.clock.Load(), 90, 20, 30), nil
		})
		f.s.refreshOpenRouter()
		wstestutil.WaitSignal(t, "shared probe in flight", sharedEntered)
		// The Pi slot rotates after the shared probe began; a coalesced recheck
		// that captured fp1 must fail identity revalidation and not return the
		// in-flight summary.
		openRouterWriteKey(t, dir, key2)
		type result struct {
			sum *wscred.PiOpenRouterSummary
			err error
		}
		resCh := make(chan result, 1)
		baseCtx, cancelBase := context.WithCancel(context.Background())
		defer cancelBase()
		coalescedCtx := &openRouterEnteredContext{Context: baseCtx, entered: make(chan struct{})}
		var releaseOnce sync.Once
		releaseShared := func() { releaseOnce.Do(func() { close(sharedRelease) }) }
		t.Cleanup(releaseShared)
		go func() {
			sum, err := f.s.recheckPiOpenRouterProbe(coalescedCtx, fp1, openRouterProbeTarget{dir: dir, slotID: "a"})
			resCh <- result{sum, err}
		}()
		wstestutil.WaitSignal(t, "coalesced recheck entered", coalescedCtx.entered)
		releaseShared()
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case res := <-resCh:
			if res.sum != nil || !errors.Is(res.err, wscred.ErrOpenRouterFingerprintMismatch) {
				t.Fatalf("stale coalesced recheck = (%+v, %v), want fingerprint mismatch", res.sum, res.err)
			}
		case <-ctx.Done():
			t.Fatal("stale coalesced recheck did not finish")
		}
	})

	t.Run("shared-rotation-does-not-mirror-pi-probe", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const sharedKey, sharedKey2 = "fixture-mirror-shared1", "fixture-mirror-shared2"
		fpShared, fpShared2 := wscred.OpenRouterFingerprint(sharedKey), wscred.OpenRouterFingerprint(sharedKey2)
		dir := f.addSlot("a")
		openRouterWriteKey(t, dir, sharedKey) // Pi begins on the same key as shared
		asOf := f.clock.Load()
		f.store.setShared(true, false, 1, fpShared, "sk-or-***mirror")
		f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
			return openRouterProbeSnapshot(asOf, 100, 20, 30), nil
		})
		f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
			return wscred.OpenRouterUsageSnapshot{}, errors.New("unexpected Pi probe")
		})
		f.refreshAndWait(t, []openRouterSlotWant{{
			fp: fpShared, shared: true, piSlots: []string{"a"}, balance: openRouterFloat(80), remaining: openRouterFloat(30),
		}}, 1, 0)
		// Capture shared legacy bucket from the shared probe.
		f.s.mu.Lock()
		beforeLegacy := map[int64]float64{}
		for bucket, row := range f.s.openRouterBuckets {
			beforeLegacy[bucket] = row.BalanceUSD
		}
		f.s.mu.Unlock()
		if len(beforeLegacy) == 0 {
			t.Fatal("fixture shared probe did not persist a legacy bucket")
		}

		// Now start a Pi-originated probe for the same fingerprint while rotating
		// the shared key to a new identity generation.
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		f.store.setPiFn(func(ctx context.Context, _ string, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if expected != fpShared {
				return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
			}
			once.Do(func() { close(entered) })
			select {
			case <-release:
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
			return openRouterProbeSnapshot(f.clock.Load(), 500, 10, 490), nil
		})
		type result struct {
			sum *wscred.PiOpenRouterSummary
			err error
		}
		resCh := make(chan result, 1)
		go func() {
			sum, err := f.s.recheckPiOpenRouterProbe(context.Background(), fpShared, openRouterProbeTarget{dir: dir, slotID: "a"})
			resCh <- result{sum, err}
		}()
		wstestutil.WaitSignal(t, "Pi probe captured shared start", entered)
		f.clock.Add(int64(time.Minute))
		f.store.setShared(true, false, 2, fpShared2, "sk-or-***mirror2")
		close(release)
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		select {
		case res := <-resCh:
			if res.err != nil {
				t.Fatalf("Pi probe failed: %v", res.err)
			}
			if res.sum == nil || res.sum.Balance == nil || *res.sum.Balance != 490 {
				t.Fatalf("Pi key summary = %+v", res.sum)
			}
		case <-ctx.Done():
			t.Fatal("Pi probe did not finish")
		}
		f.s.mu.Lock()
		for bucket, balance := range beforeLegacy {
			if got := f.s.openRouterBuckets[bucket].BalanceUSD; got != balance {
				f.s.mu.Unlock()
				t.Fatalf("legacy shared bucket %d overwritten by Pi probe: %v -> %v", bucket, balance, got)
			}
		}
		if f.s.openRouterSnap != nil {
			if c := f.s.openRouterSnap.Credits; c != nil && c.TotalCredits == 500 {
				f.s.mu.Unlock()
				t.Fatalf("legacy shared snapshot mirrored stale rotated Pi probe: %+v", f.s.openRouterSnap)
			}
		}
		f.s.mu.Unlock()
		// The new shared slot is distinct from the old Pi key slot.
		wire, _, _ := f.rail("")
		if _, ok := openRouterSlotByFP(wire, fpShared2); !ok {
			t.Fatalf("rotated shared key slot missing: %+v", wire.OpenRouterSlots)
		}
	})
}

func TestOpenRouterProbeHistoriesRestartUnattributedAndLegacyWire(t *testing.T) {
	metaDir := t.TempDir()
	t.Cleanup(piSlotProviders.invalidateAll)
	piSlotProviders.invalidateAll()
	ctx := context.Background()
	openMeta := func() *wsmeta.Store {
		m, err := wsmeta.Open(metaDir, wsmeta.Options{CheckpointIdle: -1})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
			t.Fatal(err)
		}
		return m
	}
	meta := openMeta()
	t.Cleanup(func() { _ = meta.Close() })
	clock := &atomic.Int64{}
	clock.Store(time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli())
	home := t.TempDir()
	store := &keyedOpenRouterStore{piCalls: map[string]int{}}
	reg := wscred.NewAccountSlotRegistry(filepath.Join(t.TempDir(), "account-slots.json"))
	t.Cleanup(reg.Close)
	s := newPlanUsageStoreBase(t.TempDir(), home, func(string) string { return "" })
	s.meta = meta
	s.accountSlots = reg
	s.credentials = store
	s.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	s.openRouterDebounce = 10 * time.Minute
	s.tokenFlushDebounce = time.Hour
	s.werkFlushDebounce = time.Hour
	t.Cleanup(func() { s.close(context.Background()) })
	d := &Daemon{
		dir: t.TempDir(), log: io.Discard, home: home,
		endpoint:     Endpoint{Port: 43210, Token: "endpoint-secret"},
		accountSlots: reg, planUsage: s, harnesses: testHarnessTraits(),
		index: NewIndex(IndexOptions{Dir: t.TempDir()}), snapshots: &SnapshotCache{},
	}

	const sharedKey, piKey = "fixture-history-shared", "fixture-history-pi"
	fpShared, fpPi := wscred.OpenRouterFingerprint(sharedKey), wscred.OpenRouterFingerprint(piKey)
	piDir := t.TempDir()
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "work", Harness: piRPCHarnessName, Label: "work", ConfigDir: piDir}); err != nil {
		t.Fatal(err)
	}
	openRouterWriteKey(t, piDir, piKey)
	asOf := clock.Load()
	store.setShared(true, false, 1, fpShared, "sk-or-***history")
	store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(asOf, 100, 20, 30), nil
	})
	store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(asOf, 60, 5, 12), nil
	})
	d.refreshPiOpenRouterWithRefresh(true)
	view := &openRouterTestFixture{t: t, d: d, s: s, store: store, clock: clock, slots: map[string]string{}}
	wstestutil.Wait(t, "keyed balances persisted", func() (bool, string) {
		wire, _, _ := view.rail("")
		if _, ok := openRouterSlotByFP(wire, fpShared); !ok {
			return false, "shared slot pending"
		}
		if _, ok := openRouterSlotByFP(wire, fpPi); !ok {
			return false, "pi slot pending"
		}
		snap, err := meta.Load(ctx)
		if err != nil {
			return false, err.Error()
		}
		return len(snap.OpenRouterKeyBalances[fpShared]) > 0 &&
			len(snap.OpenRouterKeyBalances[fpPi]) > 0 &&
			len(snap.OpenRouterBalanceBuckets) > 0, "balances not in SQLite yet"
	})
	snap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.OpenRouterKeyBalances[fpShared]) == 0 || len(snap.OpenRouterKeyBalances[fpPi]) == 0 {
		t.Fatalf("isolated keyed balances missing: %+v", snap.OpenRouterKeyBalances)
	}
	if len(snap.OpenRouterBalanceBuckets) != 1 {
		t.Fatalf("legacy singleton table rows = %+v, want shared-only", snap.OpenRouterBalanceBuckets)
	}
	for _, row := range snap.OpenRouterBalanceBuckets {
		if row.BalanceUSD != 80 {
			t.Fatalf("legacy singleton row = %+v, want shared balance 80", row)
		}
	}

	// Record key-scoped and unattributed usage, then flush and reopen.
	at := clock.Load() - 1000
	keyed := usageCostPiDelta("evt-keyed-pi", "reply-keyed", "message", at, 100, 20, 0.25, true)
	keyed.Model, keyed.OpenRouterFingerprint = openRouterUsageDeepSeekModel, fpPi
	s.recordTokenUsage(keyed)
	legacy := usageCostPiDelta("evt-unattributed", "reply-legacy", "message", at, 10, 5, 0.10, true)
	legacy.Model = openRouterUsageDeepSeekModel
	s.recordTokenUsage(legacy)
	s.recordWerkUsage(WerkUsageDelta{
		Provider: "openrouter", Model: openRouterUsageDeepSeekCanonical,
		InputTokens: 50, OutputTokens: 10, CostUSD: 0.30, At: at,
	})
	wstestutil.Wait(t, "cost events staged", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return len(s.costPending) >= 2 || len(s.costReserved) >= 2, "cost pending not ready"
	})
	if err := s.flushTokenUsage(ctx); err != nil {
		t.Fatal(err)
	}
	wire, _, raw := view.rail("?history=1")
	if wire.OpenRouterUnattributed == nil || len(wire.OpenRouterUnattributed.Usage.Models) == 0 {
		t.Fatalf("unattributed section missing: %s", raw)
	}
	if slot, ok := openRouterSlotByFP(wire, fpPi); !ok || slot.History == nil || len(slot.History.ModelBuckets) == 0 {
		t.Fatalf("Pi key history missing: %+v", slot)
	}

	// Restart from SQLite and verify key histories + unattributed survive.
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := openMeta()
	t.Cleanup(func() { _ = reopened.Close() })
	snap2, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s2, err := newPlanUsageStoreFromMeta(t.TempDir(), home, func(string) string { return "" }, reopened, snap2)
	if err != nil {
		t.Fatal(err)
	}
	s2.accountSlots = reg
	s2.credentials = store
	s2.now = func() time.Time { return time.UnixMilli(clock.Load()) }
	t.Cleanup(func() { s2.close(context.Background()) })
	d2 := &Daemon{dir: t.TempDir(), log: io.Discard, planUsage: s2, accountSlots: reg, harnesses: testHarnessTraits()}
	view2 := &openRouterTestFixture{t: t, d: d2, s: s2, store: store, clock: clock, slots: map[string]string{}}
	wire2, _, raw2 := view2.rail("?history=1")
	if _, ok := openRouterSlotByFP(wire2, fpShared); !ok {
		t.Fatalf("restart lost shared slot: %s", raw2)
	}
	if wire2.OpenRouterUnattributed == nil || len(wire2.OpenRouterUnattributed.Usage.Models) == 0 {
		t.Fatalf("restart lost unattributed section: %s", raw2)
	}
	// Secret material must not appear in the SQLite file either.
	dbBytes, err := os.ReadFile(filepath.Join(metaDir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{sharedKey, piKey} {
		if strings.Contains(string(dbBytes), secret) {
			t.Fatalf("SQLite contains raw key material %q", secret)
		}
	}
}

type legacyOnlyOpenRouterStore struct {
	mu         sync.Mutex
	configured bool
	masked     string
	rejected   bool
	gen        uint64
	calls      int
	snap       wscred.OpenRouterUsageSnapshot
}

func (s *legacyOnlyOpenRouterStore) OpenRouterUsageMeta() (bool, string, bool, uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.configured, s.masked, s.rejected, s.gen
}

func (s *legacyOnlyOpenRouterStore) ProbeOpenRouterUsage(context.Context) (wscred.OpenRouterUsageSnapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return s.snap, nil
}

func TestOpenRouterProbeLegacyStoreWireCompatibility(t *testing.T) {
	piSlotProviders.invalidateAll()
	t.Cleanup(piSlotProviders.invalidateAll)
	dir := t.TempDir()
	s := newPlanUsageStoreBase(dir, dir, func(string) string { return "" })
	now := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	t.Cleanup(func() { s.close(context.Background()) })
	legacy := &legacyOnlyOpenRouterStore{
		configured: true, masked: "sk-or-***legacy", gen: 1,
		snap: wscred.OpenRouterUsageSnapshot{
			Credits: &wscred.OpenRouterCredits{TotalCredits: 100, TotalUsage: 22.5},
			AsOf:    now.UnixMilli(),
		},
	}
	s.credentials = legacy
	d := &Daemon{dir: dir, log: io.Discard, planUsage: s, harnesses: testHarnessTraits(), index: NewIndex(IndexOptions{Dir: dir}), snapshots: &SnapshotCache{}}
	first := httptest.NewRecorder()
	d.handlePlanUsage(first, httptest.NewRequest(http.MethodGet, "/rail/usage", nil))
	if first.Code != http.StatusOK {
		t.Fatalf("legacy rail status=%d body=%s", first.Code, first.Body.String())
	}
	wstestutil.Wait(t, "legacy OpenRouter probe published", func() (bool, string) {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.openRouterSnap != nil, "waiting for legacy OpenRouter snapshot"
	})
	rec := httptest.NewRecorder()
	d.handlePlanUsage(rec, httptest.NewRequest(http.MethodGet, "/rail/usage", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("legacy rail status=%d body=%s", rec.Code, rec.Body.String())
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if _, present := fields["openRouterSlots"]; present {
		t.Fatalf("legacy store gained keyed openRouterSlots field: %s", rec.Body.String())
	}
	var wire openRouterRailWire
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatal(err)
	}
	ones := 0
	for _, entry := range wire.Entries {
		if entry.Harness == "openrouter" {
			ones++
			if entry.AccountLabel != "sk-or-***legacy" || entry.OpenRouter == nil || entry.OpenRouter.Balance == nil {
				t.Fatalf("legacy openrouter entry = %+v", entry)
			}
		}
	}
	if ones != 1 {
		t.Fatalf("legacy openrouter entries = %d, want 1", ones)
	}
}

func TestOpenRouterProbeEpochInvalidationAndWarmDiscoveryThrottle(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	const key1, key2 = "fixture-warm-key1", "fixture-warm-key2"
	fp1, fp2 := wscred.OpenRouterFingerprint(key1), wscred.OpenRouterFingerprint(key2)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, key1)
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(_ context.Context, _ string, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(f.clock.Load(), 90, 10, 20), nil
	})
	wire := f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp1, piSlots: []string{"a"}, balance: openRouterFloat(80), remaining: openRouterFloat(20),
	}}, 0, 1)
	if _, ok := openRouterSlotByFP(wire, fp1); !ok {
		t.Fatalf("initial warm fixture missing fp1: %+v", wire.OpenRouterSlots)
	}
	// Warm repeated reads do not rescan disk while the cache epoch is stable.
	// Measure before any invalidation so no async epoch rediscovery is pending.
	readsBefore := piSlotProviders.readCount()
	for i := 0; i < 3; i++ {
		_, _, _ = f.rail("")
	}
	if got := piSlotProviders.readCount(); got != readsBefore {
		t.Fatalf("warm rail reads performed extra disk reads: %d -> %d", readsBefore, got)
	}
	// primeAtEpoch must reject a stale generation.
	rawSnap, err := wscred.ReadPiSlotSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	staleEpoch := piSlotProviders.currentEpoch()
	piSlotProviders.invalidate(dir)
	if piSlotProviders.primeAtEpoch(dir, rawSnap, staleEpoch) {
		t.Fatal("primeAtEpoch resurrected a snapshot from an invalidated epoch")
	}
	// External login/logout invalidation changes the epoch and triggers one
	// fresh discovery read with the rotated key.
	openRouterWriteKey(t, dir, key2)
	piSlotProviders.invalidate(dir)
	f.d.refreshPiOpenRouterWithRefresh(false)
	wstestutil.Wait(t, "invalidated discovery reread", func() (bool, string) {
		if piSlotProviders.readCount() <= readsBefore {
			return false, "no reread after epoch invalidation"
		}
		wire, _, _ := f.rail("")
		_, hasNew := openRouterSlotByFP(wire, fp2)
		_, hasOld := openRouterSlotByFP(wire, fp1)
		return hasNew && !hasOld, "rotated slot not projected"
	})
}

func openRouterRailPendingField(t *testing.T, fields map[string]json.RawMessage) bool {
	t.Helper()
	raw, ok := fields["openRouterPending"]
	if !ok {
		return false
	}
	if string(raw) != "true" {
		t.Fatalf("openRouterPending = %s, want true", raw)
	}
	return true
}

func TestOpenRouterProbeRailPendingDiscoveryAndProbeStates(t *testing.T) {
	t.Run("cold-discovery-delay-settles-empty", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		f.store.setShared(false, false, 1, "", "")
		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		releaseDiscovery := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseDiscovery)
		var enteredOnce sync.Once
		discover := func() piOpenRouterDiscovery {
			enteredOnce.Do(func() { close(entered) })
			<-release
			return f.d.piOpenRouterDiscovery()
		}
		f.s.signalPiOpenRouterRefresh(discover, f.store, false)
		wstestutil.WaitSignal(t, "cold discovery entered", entered)

		_, fields, raw := f.rail("")
		if !openRouterRailPendingField(t, fields) {
			t.Fatalf("cold discovery response omitted openRouterPending: %s", raw)
		}
		releaseDiscovery()
		wstestutil.Wait(t, "cold discovery settles without pending", func() (bool, string) {
			_, fields, _ := f.rail("")
			if openRouterRailPendingField(t, fields) {
				return false, "cold discovery still pending"
			}
			return true, ""
		})
	})

	t.Run("post-login-discovery-delay-and-settle", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		f.store.setShared(false, false, 1, "", "")
		dir := f.addSlot("a")
		f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
			return openRouterProbeSnapshot(f.clock.Load(), 90, 10, 20), nil
		})
		f.d.refreshPiOpenRouterWithRefresh(false)
		wstestutil.Wait(t, "initial discovery settles", func() (bool, string) {
			_, _, _, pending := f.s.openRouterRailProjectionForActive(f.clock.Load(), false, wscred.DefaultAccountSlotID)
			return !pending, "initial discovery still pending"
		})

		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		releaseDiscovery := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseDiscovery)
		var enteredOnce sync.Once
		blocking := func() piOpenRouterDiscovery {
			enteredOnce.Do(func() { close(entered) })
			<-release
			return f.d.piOpenRouterDiscovery()
		}
		f.s.mu.Lock()
		f.s.openRouterKeyed.discover = blocking
		f.s.mu.Unlock()

		const key = "fixture-rail-post-login"
		fp := wscred.OpenRouterFingerprint(key)
		openRouterWriteKey(t, dir, key)
		piSlotProviders.invalidate(dir)
		wstestutil.WaitSignal(t, "post-login discovery entered", entered)

		f.s.mu.Lock()
		refreshPending := f.s.openRouterKeyed.refreshPending
		f.s.mu.Unlock()
		if refreshPending != 0 {
			t.Fatalf("refreshPending = %d after discovery started, want cleared", refreshPending)
		}
		_, _, _, pending := f.s.openRouterRailProjectionForActive(f.clock.Load(), false, wscred.DefaultAccountSlotID)
		if !pending {
			t.Fatal("stale discovery epoch omitted pending after refreshPending cleared")
		}
		_, fields, raw := f.rail("")
		if !openRouterRailPendingField(t, fields) {
			t.Fatalf("post-login discovery response omitted openRouterPending: %s", raw)
		}
		if strings.Contains(raw, key) || strings.Contains(raw, fp) {
			t.Fatalf("post-login pending response leaked key material or fingerprint: %s", raw)
		}

		releaseDiscovery()
		wstestutil.Wait(t, "post-login slot settles", func() (bool, string) {
			wire, fields, _ := f.rail("")
			if openRouterRailPendingField(t, fields) {
				return false, "post-login discovery still pending"
			}
			slot, ok := openRouterSlotByFP(wire, fp)
			if !ok {
				return false, "post-login slot missing"
			}
			if slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 80 {
				return false, fmt.Sprintf("post-login balance pending: %+v", slot.Entry.OpenRouter)
			}
			return true, ""
		})
	})

	t.Run("pending-probe-with-usage-models-then-settles", func(t *testing.T) {
		f := newKeyedOpenRouterFixture(t)
		const key = "fixture-rail-probe-key"
		fp := wscred.OpenRouterFingerprint(key)
		dir := f.addSlot("a")
		openRouterWriteKey(t, dir, key)
		f.store.setShared(false, false, 1, "", "")
		at := f.clock.Load() - 1000
		delta := usageCostPiDelta("evt-rail-pending", "reply-rail-pending", "message", at, 100, 20, 0.25, true)
		delta.Model = openRouterUsageDeepSeekModel
		delta.OpenRouterFingerprint = fp
		f.s.recordTokenUsage(delta)

		entered, release := make(chan struct{}), make(chan struct{})
		var releaseOnce sync.Once
		releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
		t.Cleanup(releaseProbe)
		var enteredOnce sync.Once
		f.store.setPiFn(func(ctx context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
			if gotDir != dir || expected != fp {
				return wscred.OpenRouterUsageSnapshot{}, errors.New("unexpected Pi probe")
			}
			enteredOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return openRouterProbeSnapshot(f.clock.Load(), 50, 10, 7), nil
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
		})
		f.d.refreshPiOpenRouterWithRefresh(true)
		wstestutil.WaitSignal(t, "keyed probe entered", entered)

		wire, fields, raw := f.rail("")
		if !openRouterRailPendingField(t, fields) {
			t.Fatalf("pending probe response omitted openRouterPending: %s", raw)
		}
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || slot.Entry.OpenRouter == nil || len(slot.Entry.OpenRouter.Models) == 0 {
			t.Fatalf("expected projected usage models while probe pending: %+v", slot.Entry.OpenRouter)
		}
		if strings.Contains(raw, key) || strings.Contains(raw, fp) {
			t.Fatalf("pending probe response leaked key material or fingerprint: %s", raw)
		}

		releaseProbe()
		wstestutil.Wait(t, "pending probe settles", func() (bool, string) {
			wire, fields, _ := f.rail("")
			if openRouterRailPendingField(t, fields) {
				return false, "probe still pending"
			}
			slot, ok := openRouterSlotByFP(wire, fp)
			if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil {
				return false, "probe balance not published"
			}
			if *slot.Entry.OpenRouter.Balance != 40 {
				return false, fmt.Sprintf("balance = %v, want 40", *slot.Entry.OpenRouter.Balance)
			}
			return true, ""
		})
	})
}
