package wsdashboard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Dashboard integration coverage for Pi OAuth OpenRouter slots: the fake
// store stands in for the wscred transport (wscred's own expiry parsing and
// transport handling are covered in internal/wscred), while slot snapshots
// are always read from real auth.json files through wscred. The fixture
// clock is frozen at 2026-12-10T15:37:00Z unless a case moves it.

const oauthTestResetAt = "2026-12-20T00:00:00Z"

func oauthHourMs() int64 { return int64(time.Hour / time.Millisecond) }

// writeOAuthAuth writes one OAuth openrouter entry. expiresLit is inserted
// verbatim as the raw "expires" value; "" omits the field. It returns the
// exact bytes written so tests can prove auth.json never mutates.
func writeOAuthAuth(t *testing.T, dir, access, refresh, expiresLit string) []byte {
	t.Helper()
	exp := ""
	if expiresLit != "" {
		exp = fmt.Sprintf(`,"expires":%s`, expiresLit)
	}
	raw := []byte(fmt.Sprintf(`{"openrouter":{"type":"oauth","access":%q,"refresh":%q%s}}`, access, refresh, exp))
	openRouterWriteAuthRaw(t, dir, raw)
	return raw
}

func openRouterWriteAuthRaw(t *testing.T, dir string, raw []byte) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "auth.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func readOAuthAuthBytes(t *testing.T, dir string) []byte {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func oauthSnapshot(asOf int64, credits, usage, remaining float64) wscred.OpenRouterUsageSnapshot {
	return wscred.OpenRouterUsageSnapshot{
		Credits: &wscred.OpenRouterCredits{TotalCredits: credits, TotalUsage: usage},
		Key: &wscred.OpenRouterKeyLimits{
			LimitRemaining: openRouterFloat(remaining),
			LimitReset:     "weekly",
			ResetsAt:       oauthTestResetAt,
		},
		AsOf: asOf,
	}
}

// oauthWaitDiscovery is the causal barrier for a discovery pass: it returns
// only after a pass has committed lastDiscovery and stopped running, so any
// probe launch it scheduled has already been spawned.
func oauthWaitDiscovery(t *testing.T, f *openRouterTestFixture) {
	t.Helper()
	wantEpoch := piSlotProviders.currentEpoch()
	wstestutil.Wait(t, "openrouter discovery pass completed", func() (bool, string) {
		f.s.mu.Lock()
		defer f.s.mu.Unlock()
		k := f.s.openRouterKeyed
		if k == nil {
			return false, "no keyed state yet"
		}
		if k.discovering {
			return false, "discovery in flight"
		}
		if k.lastDiscovery.IsZero() {
			return false, "discovery has not run"
		}
		if k.discoveryEpoch < wantEpoch {
			return false, fmt.Sprintf("discovery epoch=%d want>=%d", k.discoveryEpoch, wantEpoch)
		}
		return true, ""
	})
}

func oauthProviderFor(t *testing.T, f *openRouterTestFixture, slotID string) (wscred.PiSlotProvider, string) {
	t.Helper()
	code, body := piDoLocal(t, f.d, http.MethodGet, accountPrefix+"pi/providers", "")
	if code != http.StatusOK {
		t.Fatalf("pi providers = %d %s", code, body)
	}
	var wire struct {
		Slots map[string][]wscred.PiSlotProvider `json:"slots"`
	}
	if err := json.Unmarshal([]byte(body), &wire); err != nil {
		t.Fatalf("decode pi providers: %v (%s)", err, body)
	}
	for _, p := range wire.Slots[slotID] {
		if p.ID == string(wscred.ProviderOpenRouter) {
			return p, body
		}
	}
	t.Fatalf("providers for slot %q lack openrouter: %+v", slotID, wire.Slots[slotID])
	return wscred.PiSlotProvider{}, body
}

func oauthNoteSlot(t *testing.T, f *openRouterTestFixture, slotID, dir string) {
	t.Helper()
	snap, err := wscred.ReadPiSlotSnapshot(dir)
	if err != nil {
		t.Fatal(err)
	}
	f.s.notePiOpenRouterSlotWithExpiry(slotID, dir, snap.Fingerprint, snap.OpenRouterExpiry, piSlotProviders.currentEpoch())
}

type oauthRecheckResult struct {
	sum *wscred.PiOpenRouterSummary
	err error
}

func oauthCollectRecheck(t *testing.T, label string, ch <-chan oauthRecheckResult) oauthRecheckResult {
	t.Helper()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case res := <-ch:
		return res
	case <-ctx.Done():
		t.Fatalf("%s did not finish", label)
		return oauthRecheckResult{}
	}
}

func TestOpenRouterOAuthExpiryBoundary(t *testing.T) {
	base := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli()
	hour := oauthHourMs()
	cases := []struct {
		name     string
		access   string
		expires  string
		eligible bool
		railSlot bool
	}{
		{"before-expiry", "fixture-oauth-before-access", fmt.Sprint(base + hour), true, true},
		{"equal-expiry", "fixture-oauth-equal-access", fmt.Sprint(base), false, true},
		{"elapsed-expiry", "fixture-oauth-elapsed-access", fmt.Sprint(base - hour), false, true},
		{"missing-expiry", "fixture-oauth-missing-access", "", true, true},
		{"null-expiry", "fixture-oauth-null-access", "null", true, true},
		{"malformed-string-expiry", "fixture-oauth-malformed-access", `"soon"`, false, true},
		{"malformed-fraction-expiry", "fixture-oauth-fraction-access", fmt.Sprintf("%d.5", base+hour), false, true},
		{"max-safe-integer-sentinel", "fixture-oauth-sentinel-access", "9007199254740991", true, true},
		{"empty-access", "", fmt.Sprint(base + hour), false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newPiOpenRouterRouteFixture(t)
			if f.clock.Load() != base {
				t.Fatalf("fixture clock = %d, want %d", f.clock.Load(), base)
			}
			dir := f.addSlot("a")
			refresh := "fixture-oauth-refresh-" + tc.name
			written := writeOAuthAuth(t, dir, tc.access, refresh, tc.expires)
			fp := wscred.OpenRouterFingerprint(tc.access)
			f.store.setShared(false, false, 1, "", "")
			var calls atomic.Int32
			f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
				calls.Add(1)
				if gotDir != dir || expected != fp {
					return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
				}
				if !tc.eligible {
					return wscred.OpenRouterUsageSnapshot{}, wscred.ErrPiOpenRouterIneligible
				}
				return oauthSnapshot(f.clock.Load(), 100, 22.5, 37.5), nil
			})

			want := openRouterSlotWant{fp: fp, piSlots: []string{"a"}}
			probeCalls := 0
			if tc.eligible {
				want.balance, want.remaining, probeCalls = openRouterFloat(77.5), openRouterFloat(37.5), 1
			} else {
				want.status = "usage unavailable"
			}
			if tc.railSlot {
				f.refreshAndWait(t, []openRouterSlotWant{want}, 0, probeCalls)
			} else {
				f.d.refreshPiOpenRouterWithRefresh(true)
				oauthWaitDiscovery(t, f.openRouterTestFixture)
			}
			f.s.probes.Wait()
			if got := calls.Load(); tc.eligible && got != 1 || !tc.eligible && got != 0 {
				t.Fatalf("probe calls = %d, eligible=%v", got, tc.eligible)
			}

			wire, _, raw := f.rail("")
			if tc.railSlot {
				slot, ok := openRouterSlotByFP(wire, fp)
				if !ok || slot.Entry.OpenRouter == nil {
					t.Fatalf("oauth rail slot missing: %+v", wire.OpenRouterSlots)
				}
				view := slot.Entry.OpenRouter
				if tc.eligible {
					if view.LimitReset != "weekly" || view.ResetsAt != oauthTestResetAt ||
						view.Balance == nil || *view.Balance != 77.5 {
						t.Fatalf("eligible rail view = %+v", view)
					}
					if !strings.Contains(raw, `"limitReset":"weekly"`) ||
						!strings.Contains(raw, `"resetsAt":"`+oauthTestResetAt+`"`) ||
						strings.Contains(raw, `"limit_reset"`) {
						t.Fatalf("rail reset casing wrong: %s", raw)
					}
				} else if view.Balance != nil || view.LimitRemaining != nil ||
					view.LimitReset != "" || view.ResetsAt != "" || view.CreditsRestricted {
					t.Fatalf("ineligible rail view carried stale metrics: %+v", view)
				}
			} else if len(wire.OpenRouterSlots) != 0 {
				t.Fatalf("empty-access rail slots = %+v", wire.OpenRouterSlots)
			}
			requireNoOpenRouterSecrets(t, "rail", raw, tc.access, refresh, fp)

			prov, provRaw := oauthProviderFor(t, f.openRouterTestFixture, "a")
			if prov.Type != "oauth" {
				t.Fatalf("provider type = %q, want oauth", prov.Type)
			}
			if prov.OpenRouter == nil {
				t.Fatal("provider missing openrouter summary")
			}
			if tc.eligible {
				if prov.OpenRouter.Verification != "verified" || prov.OpenRouter.Balance == nil ||
					*prov.OpenRouter.Balance != 77.5 || prov.OpenRouter.LimitReset != "weekly" ||
					prov.OpenRouter.ResetsAt != oauthTestResetAt {
					t.Fatalf("eligible provider summary = %+v", prov.OpenRouter)
				}
				if !strings.Contains(provRaw, `"limit_reset":"weekly"`) ||
					!strings.Contains(provRaw, `"resets_at":"`+oauthTestResetAt+`"`) ||
					strings.Contains(provRaw, `"limitReset"`) {
					t.Fatalf("provider reset casing is not snake_case: %s", provRaw)
				}
			} else if prov.OpenRouter.Verification != "unverified" || prov.OpenRouter.Balance != nil ||
				prov.OpenRouter.LimitReset != "" || prov.OpenRouter.ResetsAt != "" {
				t.Fatalf("ineligible provider summary = %+v", prov.OpenRouter)
			}
			requireNoOpenRouterSecrets(t, "providers", provRaw, tc.access, refresh, fp)

			callsBefore := calls.Load()
			rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
			rwire := decodePiOpenRouterRecheck(t, rec)
			if rwire.OpenRouter == nil {
				t.Fatal("recheck summary missing")
			}
			if tc.eligible {
				if rwire.OpenRouter.Verification != "verified" || rwire.OpenRouter.Balance == nil ||
					*rwire.OpenRouter.Balance != 77.5 || rwire.OpenRouter.LimitReset != "weekly" {
					t.Fatalf("eligible recheck = %+v", rwire.OpenRouter)
				}
				if !strings.Contains(rec.Body.String(), `"limit_reset":"weekly"`) {
					t.Fatalf("recheck reset must be snake_case: %s", rec.Body.String())
				}
				if calls.Load() != callsBefore+1 {
					t.Fatalf("eligible recheck calls %d -> %d, want +1", callsBefore, calls.Load())
				}
			} else {
				if rwire.OpenRouter.Verification != "unverified" || rwire.OpenRouter.Balance != nil ||
					rwire.OpenRouter.LimitReset != "" || rwire.OpenRouter.ResetsAt != "" {
					t.Fatalf("ineligible recheck = %+v", rwire.OpenRouter)
				}
				if calls.Load() != callsBefore {
					t.Fatalf("ineligible recheck probed: %d -> %d", callsBefore, calls.Load())
				}
			}
			requireNoOpenRouterSecrets(t, "recheck", rec.Body.String(), tc.access, refresh, fp)
			if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
				t.Fatalf("auth.json mutated by read/recheck:\n got %s\nwant %s", got, written)
			}
		})
	}
}

func TestOpenRouterOAuthClockAdvanceClearsStaleKeepsIdentityAndHistory(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	base := f.clock.Load()
	const access, refresh = "fixture-advance-access", "fixture-advance-refresh"
	dir := f.addSlot("a")
	written := writeOAuthAuth(t, dir, access, refresh, fmt.Sprint(base+oauthHourMs()))
	fp := wscred.OpenRouterFingerprint(access)
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir != dir || expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return oauthSnapshot(f.clock.Load(), 100, 20, 30), nil
	})
	// Seed attributed cost history before the credential lapses.
	delta := usageCostPiDelta("evt-oauth-advance", "reply-oauth-advance", "message", base-1000, 40, 10, 0.25, true)
	delta.Model = openRouterUsageDeepSeekModel
	delta.OpenRouterFingerprint = fp
	f.s.recordTokenUsage(delta)

	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp, piSlots: []string{"a"}, balance: openRouterFloat(80), remaining: openRouterFloat(30),
	}}, 0, 1)
	wire, _, _ := f.rail("?history=1")
	slot, ok := openRouterSlotByFP(wire, fp)
	if !ok || slot.Entry.OpenRouter == nil || len(slot.Entry.OpenRouter.Models) == 0 {
		t.Fatalf("pre-expiry slot/history missing: %+v", wire.OpenRouterSlots)
	}

	// Advance the fake clock onto the expiry instant; auth.json bytes are
	// stable throughout. The live summary must clear while identity and
	// attributed history remain, with no further probe.
	f.clock.Store(base + oauthHourMs())
	wstestutil.Wait(t, "expired oauth slot cleared but retained", func() (bool, string) {
		wire, _, _ := f.rail("?history=1")
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok {
			return false, "slot identity lost after expiry"
		}
		view := slot.Entry.OpenRouter
		if view == nil || view.Balance != nil || view.LimitRemaining != nil ||
			view.LimitReset != "" || view.ResetsAt != "" {
			return false, fmt.Sprintf("stale live metrics retained: %+v", view)
		}
		if len(view.Models) == 0 {
			return false, "attributed history lost after expiry"
		}
		if len(slot.PiSlots) != 1 || slot.PiSlots[0] != "a" {
			return false, "slot identity changed after expiry"
		}
		return true, ""
	})
	f.s.probes.Wait()
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("expiry triggered probes: pi=%d, want 1", pc)
	}
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	rwire := decodePiOpenRouterRecheck(t, rec)
	if rwire.OpenRouter.Verification != "unverified" || rwire.OpenRouter.Balance != nil {
		t.Fatalf("expired recheck = %+v", rwire.OpenRouter)
	}
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("expired recheck probed: pi=%d, want 1", pc)
	}
	prov, _ := oauthProviderFor(t, f.openRouterTestFixture, "a")
	if prov.OpenRouter == nil || prov.OpenRouter.Verification != "unverified" || prov.OpenRouter.Balance != nil {
		t.Fatalf("expired provider summary = %+v", prov.OpenRouter)
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatalf("auth.json mutated: got %s want %s", got, written)
	}
}

func TestOpenRouterOAuthSharedBacksExpiredPiSlot(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	base := f.clock.Load()
	const access = "fixture-unified-access"
	fp := wscred.OpenRouterFingerprint(access)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	writeOAuthAuth(t, dirA, access, "fixture-unified-refresh-a", fmt.Sprint(base+oauthHourMs()))
	writeOAuthAuth(t, dirB, access, "fixture-unified-refresh-b", fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(true, false, 1, fp, "sk-or-***unified")
	f.store.setSharedFn(func(_ context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return oauthSnapshot(f.clock.Load(), 100, 20, 30), nil
	})
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{}, errors.New("unified key must probe via shared only")
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp, shared: true, piSlots: []string{"a", "b"}, balance: openRouterFloat(80), remaining: openRouterFloat(30),
	}}, 1, 0)

	// Slot A lapses; the shared singleton and slot B still back the key, so
	// the unified slot keeps its live summary and B stays verified while A
	// alone reports unverified.
	f.clock.Store(base + 2*oauthHourMs())
	wstestutil.Wait(t, "unified slot backed by shared after A expiry", func() (bool, string) {
		wire, _, _ := f.rail("")
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || !slot.Shared || len(slot.PiSlots) != 2 {
			return false, "unified identity lost"
		}
		if slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
			*slot.Entry.OpenRouter.Balance != 80 {
			return false, "shared-backed balance lost"
		}
		return true, ""
	})
	f.s.probes.Wait()
	if _, pc, _ := f.store.calls(); pc != 0 {
		t.Fatalf("unified key launched Pi probes: %d, want 0", pc)
	}
	provA, _ := oauthProviderFor(t, f.openRouterTestFixture, "a")
	provB, _ := oauthProviderFor(t, f.openRouterTestFixture, "b")
	if provA.OpenRouter == nil || provA.OpenRouter.Verification != "unverified" || provA.OpenRouter.Balance != nil {
		t.Fatalf("expired slot A summary = %+v", provA.OpenRouter)
	}
	if provB.OpenRouter == nil || provB.OpenRouter.Verification != "verified" || provB.OpenRouter.Balance == nil ||
		*provB.OpenRouter.Balance != 80 {
		t.Fatalf("eligible slot B summary = %+v", provB.OpenRouter)
	}
}

func TestOpenRouterOAuthExpiredSiblingDoesNotSuppressValid(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	base := f.clock.Load()
	const expAccess, okAccess = "fixture-sibling-expired-access", "fixture-sibling-valid-access"
	fpExp, fpOk := wscred.OpenRouterFingerprint(expAccess), wscred.OpenRouterFingerprint(okAccess)
	dirExp := f.addSlot("exp")
	dirOk := f.addSlot("ok")
	writeOAuthAuth(t, dirExp, expAccess, "fixture-sibling-expired-refresh", fmt.Sprint(base-oauthHourMs()))
	writeOAuthAuth(t, dirOk, okAccess, "fixture-sibling-valid-refresh", fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir == dirOk && expected == fpOk {
			return oauthSnapshot(f.clock.Load(), 80, 25, 12), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrPiOpenRouterIneligible
	})
	f.refreshAndWait(t, []openRouterSlotWant{
		{fp: fpExp, piSlots: []string{"exp"}, status: "usage unavailable"},
		{fp: fpOk, piSlots: []string{"ok"}, balance: openRouterFloat(55), remaining: openRouterFloat(12)},
	}, 0, 1)
	f.s.probes.Wait()
	_, pc, perDir := f.store.calls()
	if pc != 1 || perDir[dirExp] != 0 || perDir[dirOk] != 1 {
		t.Fatalf("sibling probe calls total=%d exp=%d ok=%d, want 1/0/1", pc, perDir[dirExp], perDir[dirOk])
	}

	sum, err := f.d.recheckPiOpenRouter(context.Background(), "exp", dirExp)
	if err != nil || sum == nil || sum.Verification != "unverified" || sum.Balance != nil {
		t.Fatalf("expired sibling recheck = %+v, %v", sum, err)
	}
	wire, _, _ := f.rail("")
	okSlot, ok := openRouterSlotByFP(wire, fpOk)
	if !ok || okSlot.Entry.OpenRouter == nil || okSlot.Entry.OpenRouter.Balance == nil ||
		*okSlot.Entry.OpenRouter.Balance != 55 {
		t.Fatalf("valid sibling suppressed by expired recheck: %+v", wire.OpenRouterSlots)
	}
	provExp, _ := oauthProviderFor(t, f.openRouterTestFixture, "exp")
	provOk, _ := oauthProviderFor(t, f.openRouterTestFixture, "ok")
	if provExp.OpenRouter == nil || provExp.OpenRouter.Verification != "unverified" {
		t.Fatalf("expired provider = %+v", provExp.OpenRouter)
	}
	if provOk.OpenRouter == nil || provOk.OpenRouter.Verification != "verified" ||
		provOk.OpenRouter.Balance == nil || *provOk.OpenRouter.Balance != 55 {
		t.Fatalf("valid provider = %+v", provOk.OpenRouter)
	}
}

func TestOpenRouterOAuthInFlightExpiryDiscardsAndSiblingSurvives(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const accessA, keyB = "fixture-inflight-access", "fixture-inflight-valid-key"
	fpA, fpB := wscred.OpenRouterFingerprint(accessA), wscred.OpenRouterFingerprint(keyB)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	writeOAuthAuth(t, dirA, accessA, "fixture-inflight-refresh", fmt.Sprint(base+oauthHourMs()))
	openRouterWriteKey(t, dirB, keyB)
	f.store.setShared(false, false, 1, "", "")

	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	f.store.setPiFn(func(ctx context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		switch {
		case gotDir == dirA && expected == fpA:
			enterOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return oauthSnapshot(f.clock.Load(), 999, 0, 999), nil
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
		case gotDir == dirB && expected == fpB:
			return oauthSnapshot(f.clock.Load(), 80, 25, 12), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	f.d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.WaitSignal(t, "in-flight oauth probe entered", entered)
	wstestutil.Wait(t, "valid sibling settled during flight", func() (bool, string) {
		wire, _, _ := f.rail("")
		slot, ok := openRouterSlotByFP(wire, fpB)
		if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
			*slot.Entry.OpenRouter.Balance != 55 {
			return false, "sibling balance pending"
		}
		return true, ""
	})

	// The OAuth credential lapses while its probe is blocked; the stale
	// result must be discarded, never published, and must not disturb the
	// valid sibling.
	f.clock.Store(base + 2*oauthHourMs())
	releaseProbe()
	wstestutil.Wait(t, "in-flight result discarded, sibling intact", func() (bool, string) {
		wire, _, _ := f.rail("")
		slotA, okA := openRouterSlotByFP(wire, fpA)
		slotB, okB := openRouterSlotByFP(wire, fpB)
		if !okA || !okB {
			return false, "slot identity lost during in-flight expiry"
		}
		if slotA.Entry.OpenRouter == nil || slotA.Entry.OpenRouter.Balance != nil ||
			slotA.Entry.OpenRouter.LimitReset != "" || slotA.Entry.OpenRouter.ResetsAt != "" {
			return false, fmt.Sprintf("stale in-flight result published: %+v", slotA.Entry.OpenRouter)
		}
		if slotB.Entry.OpenRouter == nil || slotB.Entry.OpenRouter.Balance == nil ||
			*slotB.Entry.OpenRouter.Balance != 55 {
			return false, "valid sibling clobbered"
		}
		return true, ""
	})
	f.s.probes.Wait()
	if sum := f.s.openRouterSummaryForFingerprint(fpA); sum == nil || sum.Verification != "unverified" || sum.Balance != nil {
		t.Fatalf("in-flight expired summary = %+v", sum)
	}
	_, pc, perDir := f.store.calls()
	// The advanced clock lapses the sibling's debounce too, so it may
	// legitimately re-probe on later viewer reads; the expired slot must
	// never probe again.
	if perDir[dirA] != 1 || perDir[dirB] < 1 {
		t.Fatalf("in-flight probe calls a=%d b=%d total=%d, want a=1 b>=1", perDir[dirA], perDir[dirB], pc)
	}
}

func TestOpenRouterOAuthCoalescedExpiredWaiterPreservesSibling(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-coalesced-waiter-access"
	fp := wscred.OpenRouterFingerprint(access)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	writeOAuthAuth(t, dirA, access, "fixture-coalesced-waiter-refresh-a", fmt.Sprint(base+oauthHourMs()))
	writeOAuthAuth(t, dirB, access, "fixture-coalesced-waiter-refresh-b", fmt.Sprint(base+10*oauthHourMs()))
	oauthNoteSlot(t, f, "a", dirA)
	oauthNoteSlot(t, f, "b", dirB)
	f.store.setShared(false, false, 1, "", "")

	entered, release := make(chan struct{}), make(chan struct{})
	var enterOnce, releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	f.store.setPiFn(func(ctx context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		enterOnce.Do(func() { close(entered) })
		select {
		case <-release:
			return oauthSnapshot(f.clock.Load(), 100, 20, 20), nil
		case <-ctx.Done():
			return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
		}
	})

	leaderCh := make(chan oauthRecheckResult, 1)
	go func() {
		sum, err := f.d.recheckPiOpenRouter(context.Background(), "b", dirB)
		leaderCh <- oauthRecheckResult{sum, err}
	}()
	wstestutil.WaitSignal(t, "sibling leader probe entered", entered)

	waiterCtx := &openRouterEnteredContext{Context: context.Background(), entered: make(chan struct{})}
	waiterCh := make(chan oauthRecheckResult, 1)
	go func() {
		sum, err := f.s.recheckPiOpenRouterProbe(waiterCtx, fp, openRouterProbeTarget{dir: dirA, slotID: "a"})
		waiterCh <- oauthRecheckResult{sum, err}
	}()
	wstestutil.WaitSignal(t, "expired coalesced waiter entered", waiterCtx.entered)

	// Slot A lapses during the shared generation; its waiter must report
	// unverified for A only, while B's leader publishes normally.
	f.clock.Store(base + 2*oauthHourMs())
	releaseProbe()
	leader := oauthCollectRecheck(t, "sibling leader recheck", leaderCh)
	if leader.err != nil || leader.sum == nil || leader.sum.Verification != "verified" ||
		leader.sum.Balance == nil || *leader.sum.Balance != 80 {
		t.Fatalf("leader = %+v, %v", leader.sum, leader.err)
	}
	waiter := oauthCollectRecheck(t, "expired waiter recheck", waiterCh)
	if waiter.err != nil || waiter.sum == nil || waiter.sum.Verification != "unverified" || waiter.sum.Balance != nil {
		t.Fatalf("expired waiter = %+v, %v", waiter.sum, waiter.err)
	}
	f.s.probes.Wait()
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("coalesced probes = %d, want 1", pc)
	}
	wire, _, _ := f.rail("")
	slot, ok := openRouterSlotByFP(wire, fp)
	if !ok || len(slot.PiSlots) != 2 || slot.Entry.OpenRouter == nil ||
		slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 80 ||
		slot.Entry.OpenRouter.LimitReset != "weekly" {
		t.Fatalf("sibling summary clobbered by expired waiter: %+v", wire.OpenRouterSlots)
	}

	sum, err := f.d.recheckPiOpenRouter(context.Background(), "a", dirA)
	if err != nil || sum == nil || sum.Verification != "unverified" {
		t.Fatalf("expired slot recheck = %+v, %v", sum, err)
	}
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("expired recheck probed: pi=%d, want 1", pc)
	}
	wire, _, _ = f.rail("")
	slot, ok = openRouterSlotByFP(wire, fp)
	if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
		*slot.Entry.OpenRouter.Balance != 80 {
		t.Fatalf("post-waiter rail lost sibling balance: %+v", wire.OpenRouterSlots)
	}
}

func TestOpenRouterOAuthCoalescedLeaderExpirySiblingRecovers(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-coalesced-leader-access"
	fp := wscred.OpenRouterFingerprint(access)
	dirA := f.addSlot("a")
	dirB := f.addSlot("b")
	writeOAuthAuth(t, dirA, access, "fixture-coalesced-leader-refresh-a", fmt.Sprint(base+oauthHourMs()))
	writeOAuthAuth(t, dirB, access, "fixture-coalesced-leader-refresh-b", fmt.Sprint(base+10*oauthHourMs()))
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
		if probeN.Add(1) == 1 {
			enterOnce.Do(func() { close(entered) })
			select {
			case <-release:
				return oauthSnapshot(f.clock.Load(), 100, 20, 20), nil
			case <-ctx.Done():
				return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
			}
		}
		return oauthSnapshot(f.clock.Load(), 86, 20, 9), nil
	})

	// Discovery launches one coalesced probe for the shared fingerprint
	// (targeted at slot A, the first sorted slot). B waits on it, A lapses
	// mid-flight, and B must recover with its own fresh probe.
	f.d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.WaitSignal(t, "leader probe entered", entered)
	waiterCtx := &openRouterEnteredContext{Context: context.Background(), entered: make(chan struct{})}
	waiterCh := make(chan oauthRecheckResult, 1)
	go func() {
		sum, err := f.s.recheckPiOpenRouterProbe(waiterCtx, fp, openRouterProbeTarget{dir: dirB, slotID: "b"})
		waiterCh <- oauthRecheckResult{sum, err}
	}()
	wstestutil.WaitSignal(t, "sibling waiter entered", waiterCtx.entered)
	f.clock.Store(base + 2*oauthHourMs())
	releaseProbe()
	waiter := oauthCollectRecheck(t, "sibling waiter", waiterCh)
	if waiter.err != nil || waiter.sum == nil || waiter.sum.Verification != "unverified" || waiter.sum.Balance != nil {
		t.Fatalf("waiter on lapsed leader = %+v, %v", waiter.sum, waiter.err)
	}
	f.s.probes.Wait()
	if _, pc, _ := f.store.calls(); pc != 1 {
		t.Fatalf("leader probes = %d, want 1", pc)
	}
	if sum := f.s.openRouterSummaryForFingerprint(fp); sum == nil || sum.Balance != nil {
		t.Fatalf("lapsed leader published a summary: %+v", sum)
	}

	sum, err := f.d.recheckPiOpenRouter(context.Background(), "b", dirB)
	if err != nil || sum == nil || sum.Verification != "verified" || sum.Balance == nil || *sum.Balance != 66 {
		t.Fatalf("sibling recovery recheck = %+v, %v", sum, err)
	}
	if _, pc, _ := f.store.calls(); pc != 2 {
		t.Fatalf("sibling recovery probes = %d, want 2", pc)
	}
	sumA, err := f.d.recheckPiOpenRouter(context.Background(), "a", dirA)
	if err != nil || sumA == nil || sumA.Verification != "unverified" {
		t.Fatalf("lapsed leader slot recheck = %+v, %v", sumA, err)
	}
	if _, pc, _ := f.store.calls(); pc != 2 {
		t.Fatalf("lapsed slot recheck probed: %d, want 2", pc)
	}
	wire, _, _ := f.rail("")
	slot, ok := openRouterSlotByFP(wire, fp)
	if !ok || len(slot.PiSlots) != 2 || slot.Entry.OpenRouter == nil ||
		slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 66 {
		t.Fatalf("sibling balance after leader lapse = %+v", wire.OpenRouterSlots)
	}
}

func TestOpenRouterOAuthRecheckGuardedTransitions(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	base := f.clock.Load()
	const access1, refresh1 = "fixture-transition-access1", "fixture-transition-refresh1"
	const access2, refresh2 = "fixture-transition-access2", "fixture-transition-refresh2"
	dir := f.addSlot("a")
	fp1, fp2 := wscred.OpenRouterFingerprint(access1), wscred.OpenRouterFingerprint(access2)
	f.store.setShared(false, false, 1, "", "")
	var calls atomic.Int32
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		calls.Add(1)
		switch expected {
		case fp1:
			return oauthSnapshot(f.clock.Load(), 100, 20, 30), nil
		case fp2:
			return oauthSnapshot(f.clock.Load(), 75, 20, 12), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	recheck := func(label string) *wscred.PiOpenRouterSummary {
		rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
		wire := decodePiOpenRouterRecheck(t, rec)
		requireNoOpenRouterSecrets(t, label, rec.Body.String(), access1, refresh1, access2, refresh2)
		return wire.OpenRouter
	}

	written := writeOAuthAuth(t, dir, access1, refresh1, fmt.Sprint(base+oauthHourMs()))
	sum := recheck("valid oauth")
	if sum.Verification != "verified" || sum.Balance == nil || *sum.Balance != 80 || sum.LimitReset != "weekly" {
		t.Fatalf("valid recheck = %+v", sum)
	}
	if calls.Load() != 1 {
		t.Fatalf("valid recheck calls = %d, want 1", calls.Load())
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatal("auth.json mutated on valid recheck")
	}

	// Exactly at expiry: unverified, no probe, bytes stable.
	f.clock.Store(base + oauthHourMs())
	sum = recheck("equal expiry")
	if sum.Verification != "unverified" || sum.Balance != nil || sum.LimitReset != "" || calls.Load() != 1 {
		t.Fatalf("equal-expiry recheck = %+v calls=%d", sum, calls.Load())
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatal("auth.json mutated on expired recheck")
	}

	// Malformed expiry replaces the valid window: still unverified.
	written = writeOAuthAuth(t, dir, access1, refresh1, `"soon"`)
	sum = recheck("malformed expiry")
	if sum.Verification != "unverified" || sum.Balance != nil || calls.Load() != 1 {
		t.Fatalf("malformed recheck = %+v calls=%d", sum, calls.Load())
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatal("auth.json mutated on malformed recheck")
	}

	// Empty access: unverified, no probe.
	written = writeOAuthAuth(t, dir, "", refresh1, fmt.Sprint(base+10*oauthHourMs()))
	sum = recheck("empty access")
	if sum.Verification != "unverified" || sum.Balance != nil || calls.Load() != 1 {
		t.Fatalf("empty-access recheck = %+v calls=%d", sum, calls.Load())
	}

	// A rotated, still-valid credential re-verifies through the same slot.
	written = writeOAuthAuth(t, dir, access2, refresh2, fmt.Sprint(base+10*oauthHourMs()))
	sum = recheck("rotated valid")
	if sum.Verification != "verified" || sum.Balance == nil || *sum.Balance != 55 || calls.Load() != 2 {
		t.Fatalf("rotated recheck = %+v calls=%d", sum, calls.Load())
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatal("auth.json mutated on rotated recheck")
	}
	requireNoOpenRouterSecrets(t, "daemon log", f.log.String(), access1, refresh1, access2, refresh2)
	wire, _, _ := f.rail("")
	slot, ok := openRouterSlotByFP(wire, fp2)
	if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
		*slot.Entry.OpenRouter.Balance != 55 {
		t.Fatalf("rotated rail slot = %+v", wire.OpenRouterSlots)
	}
	if _, stale := openRouterSlotByFP(wire, fp1); stale {
		t.Fatalf("rail kept pre-rotation slot: %+v", wire.OpenRouterSlots)
	}
}

func TestOpenRouterOAuthRestrictedAndRejected(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-restricted-access"
	fp := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	writeOAuthAuth(t, dir, access, "fixture-restricted-refresh", fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{
			CreditsRestricted: true,
			Key: &wscred.OpenRouterKeyLimits{
				LimitRemaining: openRouterFloat(9),
				LimitReset:     "weekly",
				ResetsAt:       oauthTestResetAt,
			},
			AsOf: f.clock.Load(),
		}, nil
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp, piSlots: []string{"a"}, remaining: openRouterFloat(9), restricted: true,
	}}, 0, 1)
	sum := f.s.openRouterSummaryForFingerprint(fp)
	if sum == nil || sum.Verification != "verified" || !sum.CreditsRestricted || sum.Balance != nil ||
		sum.LimitRemaining == nil || *sum.LimitRemaining != 9 || sum.LimitReset != "weekly" {
		t.Fatalf("restricted summary = %+v", sum)
	}
	wire, _, raw := f.rail("")
	slot, ok := openRouterSlotByFP(wire, fp)
	if !ok || slot.Entry.OpenRouter == nil || !slot.Entry.OpenRouter.CreditsRestricted ||
		slot.Entry.OpenRouter.Balance != nil || slot.Entry.OpenRouter.ResetsAt != oauthTestResetAt {
		t.Fatalf("restricted rail slot = %+v", wire.OpenRouterSlots)
	}
	if !strings.Contains(raw, `"creditsRestricted":true`) {
		t.Fatalf("restricted rail casing missing: %s", raw)
	}

	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{AsOf: f.clock.Load()}, wscred.ErrOpenRouterKeyRejected
	})
	sum, err := f.d.recheckPiOpenRouter(context.Background(), "a", dir)
	if err != nil || sum == nil || sum.Verification != "rejected" || sum.Balance != nil || sum.LimitReset != "" {
		t.Fatalf("rejected recheck = %+v, %v", sum, err)
	}
	wstestutil.Wait(t, "rejected rail state", func() (bool, string) {
		wire, _, raw := f.rail("")
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || slot.Entry.Status != "key rejected" {
			return false, "rail not rejected"
		}
		if slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance != nil ||
			slot.Entry.OpenRouter.LimitReset != "" || strings.Contains(raw, `"limitReset"`) {
			return false, "rejected rail kept metrics/reset"
		}
		return true, ""
	})

	// Recovery: a later valid probe re-verifies the same slot identity.
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return oauthSnapshot(f.clock.Load(), 90, 20, 70), nil
	})
	sum, err = f.d.recheckPiOpenRouter(context.Background(), "a", dir)
	if err != nil || sum == nil || sum.Verification != "verified" || sum.Balance == nil || *sum.Balance != 70 {
		t.Fatalf("recovery recheck = %+v, %v", sum, err)
	}
}

func TestOpenRouterOAuthViewerDebounceAndIdleInvalidation(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-debounce-oauth-access"
	fp := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	writeOAuthAuth(t, dir, access, "fixture-debounce-oauth-refresh", fmt.Sprint(base+24*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	var probeN atomic.Int32
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir != dir || expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		n := probeN.Add(1)
		return oauthSnapshot(f.clock.Load(), 100, float64((n-1)*10), 5), nil
	})
	waitBalance := func(label string, wantCalls int32, wantBalance float64) {
		t.Helper()
		wstestutil.Wait(t, label, func() (bool, string) {
			wire, _, _ := f.rail("")
			slot, ok := openRouterSlotByFP(wire, fp)
			if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil {
				return false, "balance pending"
			}
			if probeN.Load() < wantCalls {
				return false, fmt.Sprintf("calls=%d want>=%d", probeN.Load(), wantCalls)
			}
			if *slot.Entry.OpenRouter.Balance != wantBalance {
				return false, fmt.Sprintf("balance=%v want %v", *slot.Entry.OpenRouter.Balance, wantBalance)
			}
			return true, ""
		})
	}
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp, piSlots: []string{"a"}, balance: openRouterFloat(100), remaining: openRouterFloat(5),
	}}, 0, 1)

	// Ordinary viewer reads inside the debounce window never re-probe.
	f.clock.Add(int64(time.Minute / time.Millisecond))
	_, _, _ = f.rail("")
	f.s.probes.Wait()
	if probeN.Load() != 1 {
		t.Fatalf("debounced viewer probed: calls=%d, want 1", probeN.Load())
	}
	// After the debounce lapses an ordinary viewer read re-probes once.
	f.clock.Add(int64(10 * time.Minute / time.Millisecond))
	waitBalance("viewer reprobe after debounce", 2, 90)

	// Idle invalidation with no viewer refreshes identity only: the
	// listener-driven pass completes with zero network calls.
	f.clock.Add(int64(11 * time.Minute / time.Millisecond))
	piSlotProviders.invalidateAll()
	oauthWaitDiscovery(t, f)
	f.s.probes.Wait()
	if probeN.Load() != 2 {
		t.Fatalf("idle invalidation probed without viewer: calls=%d, want 2", probeN.Load())
	}
	// The next ordinary viewer read is what schedules the next probe.
	waitBalance("viewer probe after idle invalidation", 3, 80)

	// Inside the new debounce window ordinary reads stay quiet again.
	f.clock.Add(int64(5 * time.Minute / time.Millisecond))
	_, _, _ = f.rail("")
	f.s.probes.Wait()
	if probeN.Load() != 3 {
		t.Fatalf("second debounce window probed: calls=%d, want 3", probeN.Load())
	}
	f.clock.Add(int64(6 * time.Minute / time.Millisecond))
	waitBalance("viewer reprobe after second debounce", 4, 70)
}

func TestOpenRouterOAuthLazyExternalRotationOnOrdinaryViewer(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access1, access2 = "fixture-lazy-old-access", "fixture-lazy-new-access"
	fp1, fp2 := wscred.OpenRouterFingerprint(access1), wscred.OpenRouterFingerprint(access2)
	dir := f.addSlot("a")
	writeOAuthAuth(t, dir, access1, "fixture-lazy-refresh1", fmt.Sprint(base-oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	var calls atomic.Int32
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		calls.Add(1)
		switch expected {
		case fp2:
			return oauthSnapshot(f.clock.Load(), 86, 20, 66), nil
		case fp1:
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrPiOpenRouterIneligible
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp1, piSlots: []string{"a"}, status: "usage unavailable",
	}}, 0, 0)
	f.s.probes.Wait()
	readsBefore := piSlotProviders.readCount()

	// External rotation with no dashboard invalidation: replace the token
	// with a valid one while the slot snapshot stays warm.
	written := writeOAuthAuth(t, dir, access2, "fixture-lazy-refresh2", fmt.Sprint(base+10*oauthHourMs()))

	// Before the one-minute lazy window, an ordinary viewer read keeps the
	// warm snapshot: no disk re-read and no probe.
	f.clock.Store(base + int64(30*time.Second/time.Millisecond))
	_, _, _ = f.rail("")
	f.s.probes.Wait()
	if calls.Load() != 0 {
		t.Fatalf("warm-window viewer probed rotated credential: calls=%d, want 0", calls.Load())
	}
	if got := piSlotProviders.readCount(); got != readsBefore {
		t.Fatalf("warm-window viewer re-read auth.json: reads %d -> %d", readsBefore, got)
	}
	wire, _, _ := f.rail("")
	if _, ok := openRouterSlotByFP(wire, fp1); !ok {
		t.Fatalf("warm-window rail lost expired slot identity: %+v", wire.OpenRouterSlots)
	}
	if _, ok := openRouterSlotByFP(wire, fp2); ok {
		t.Fatalf("warm-window rail exposed rotated slot early: %+v", wire.OpenRouterSlots)
	}

	// Past the window, an ordinary (non-forced) viewer read must trigger
	// fresh discovery, pick up the rotated token, and probe it.
	f.clock.Store(base + int64(61*time.Second/time.Millisecond))
	wstestutil.Wait(t, "lazy external rotation discovered", func() (bool, string) {
		wire, _, _ := f.rail("")
		slot, ok := openRouterSlotByFP(wire, fp2)
		if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
			*slot.Entry.OpenRouter.Balance != 66 {
			return false, "rotated slot not probed by ordinary viewer"
		}
		if _, stale := openRouterSlotByFP(wire, fp1); stale {
			return false, "stale pre-rotation slot retained"
		}
		return true, ""
	})
	f.s.probes.Wait()
	if calls.Load() != 1 {
		t.Fatalf("lazy rotation probes = %d, want 1", calls.Load())
	}
	if got := readOAuthAuthBytes(t, dir); string(got) != string(written) {
		t.Fatalf("auth.json mutated: got %s want %s", got, written)
	}
}

func TestOpenRouterOAuthRailCamelProviderSnakeAndOldClientDecode(t *testing.T) {
	f := newKeyedOpenRouterFixture(t)
	base := f.clock.Load()
	const access = "fixture-wire-access"
	fp := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	writeOAuthAuth(t, dir, access, "fixture-wire-refresh", fmt.Sprint(base+10*oauthHourMs()))
	f.store.setShared(false, false, 1, "", "")
	f.store.setPiFn(func(_ context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return oauthSnapshot(f.clock.Load(), 100, 22.5, 37.5), nil
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fp, piSlots: []string{"a"}, balance: openRouterFloat(77.5), remaining: openRouterFloat(37.5),
	}}, 0, 1)

	_, _, raw := f.rail("")
	for _, want := range []string{`"limitReset":"weekly"`, `"resetsAt":"` + oauthTestResetAt + `"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("rail missing camelCase reset %s: %s", want, raw)
		}
	}
	for _, bad := range []string{`"limit_reset"`, `"resets_at"`} {
		if strings.Contains(raw, bad) {
			t.Fatalf("rail leaked provider snake_case %s: %s", bad, raw)
		}
	}

	// Provider-facing summaries and the wscred key-limits wire stay
	// snake_case.
	summary := f.s.openRouterSummaryForFingerprint(fp)
	summaryJSON, err := json.Marshal(summary)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"limit_reset":"weekly"`, `"resets_at":"` + oauthTestResetAt + `"`} {
		if !strings.Contains(string(summaryJSON), want) {
			t.Fatalf("provider summary missing snake_case %s: %s", want, summaryJSON)
		}
	}
	if strings.Contains(string(summaryJSON), "limitReset") {
		t.Fatalf("provider summary leaked camelCase: %s", summaryJSON)
	}
	keyJSON, err := json.Marshal(oauthSnapshot(base, 100, 20, 30).Key)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(keyJSON), `"limit_reset":"weekly"`) ||
		!strings.Contains(string(keyJSON), `"resets_at":"`+oauthTestResetAt+`"`) {
		t.Fatalf("wscred key limits wire not snake_case: %s", keyJSON)
	}

	// An old client that predates the reset fields decodes both wires and
	// keeps every pre-existing field.
	var oldRail struct {
		OpenRouterSlots []struct {
			Entry struct {
				OpenRouter *struct {
					Balance           *float64 `json:"balance"`
					LimitRemaining    *float64 `json:"limitRemaining"`
					CreditsRestricted bool     `json:"creditsRestricted"`
				} `json:"openrouter"`
			} `json:"entry"`
		} `json:"openRouterSlots"`
	}
	if err := json.Unmarshal([]byte(raw), &oldRail); err != nil {
		t.Fatalf("old client rail decode: %v", err)
	}
	if len(oldRail.OpenRouterSlots) != 1 || oldRail.OpenRouterSlots[0].Entry.OpenRouter == nil ||
		oldRail.OpenRouterSlots[0].Entry.OpenRouter.Balance == nil ||
		*oldRail.OpenRouterSlots[0].Entry.OpenRouter.Balance != 77.5 {
		t.Fatalf("old client rail view = %+v", oldRail.OpenRouterSlots)
	}
	var oldSummary struct {
		Verification string   `json:"verification"`
		Balance      *float64 `json:"balance"`
	}
	if err := json.Unmarshal(summaryJSON, &oldSummary); err != nil {
		t.Fatalf("old client provider decode: %v", err)
	}
	if oldSummary.Verification != "verified" || oldSummary.Balance == nil || *oldSummary.Balance != 77.5 {
		t.Fatalf("old client provider view = %+v", oldSummary)
	}
}

func TestOpenRouterOAuthSQLiteJoinRotationAndReopenReprobe(t *testing.T) {
	piSlotProviders.invalidateAll()
	t.Cleanup(piSlotProviders.invalidateAll)
	ctx := context.Background()
	metaDir := t.TempDir()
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
	base := time.Date(2026, 12, 10, 15, 37, 0, 0, time.UTC).UnixMilli()
	clock.Store(base)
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
	view := &openRouterTestFixture{t: t, d: d, s: s, store: store, clock: clock, slots: map[string]string{}}

	const access1, access2 = "fixture-sqlite-access1", "fixture-sqlite-access2"
	const refresh1, refresh2 = "fixture-sqlite-refresh1", "fixture-sqlite-refresh2"
	fp1, fp2 := wscred.OpenRouterFingerprint(access1), wscred.OpenRouterFingerprint(access2)
	slotDir := t.TempDir()
	if _, err := reg.AddSlot(wscred.AccountSlot{ID: "a", Harness: piRPCHarnessName, Label: "a", ConfigDir: slotDir}); err != nil {
		t.Fatal(err)
	}
	writeOAuthAuth(t, slotDir, access1, refresh1, fmt.Sprint(base+oauthHourMs()))
	store.setShared(false, false, 1, "", "")
	store.setPiFn(func(_ context.Context, _, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		switch expected {
		case fp1:
			return oauthSnapshot(clock.Load(), 100, 20, 30), nil
		case fp2:
			return oauthSnapshot(clock.Load(), 75, 20, 12), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	flushDelta := func(event, reply string, fp string, usd float64) {
		t.Helper()
		delta := usageCostPiDelta(event, reply, "message", base-1000, 100, 20, usd, true)
		delta.Model = openRouterUsageDeepSeekModel
		delta.OpenRouterFingerprint = fp
		s.recordTokenUsage(delta)
		wstestutil.Wait(t, "cost event staged", func() (bool, string) {
			s.mu.Lock()
			defer s.mu.Unlock()
			return len(s.costPending)+len(s.costReserved) >= 1, "cost pending not ready"
		})
		if err := s.flushTokenUsage(ctx); err != nil {
			t.Fatal(err)
		}
	}
	slotCost := func(wire openRouterRailWire, fp string) (float64, bool) {
		slot, ok := openRouterSlotByFP(wire, fp)
		if !ok || slot.Entry.OpenRouter == nil {
			return 0, false
		}
		return slot.Entry.OpenRouter.TotalCostUSD, true
	}

	d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.Wait(t, "fp1 balances persisted to sqlite", func() (bool, string) {
		snap, err := meta.Load(ctx)
		if err != nil {
			return false, err.Error()
		}
		if len(snap.OpenRouterKeyBalances[fp1]) == 0 {
			return false, "fp1 keyed balances not in sqlite yet"
		}
		return true, ""
	})
	flushDelta("evt-oauth-sqlite1", "reply-oauth-sqlite1", fp1, 0.25)
	wire, _, _ := view.rail("?history=1")
	slot1, ok1 := openRouterSlotByFP(wire, fp1)
	cost1, hasCost1 := slotCost(wire, fp1)
	if !ok1 || slot1.History == nil || len(slot1.History.ModelBuckets) == 0 || !hasCost1 || math.Abs(cost1-0.25) > 1e-9 {
		t.Fatalf("fp1 joined history missing: ok=%v cost=%v view=%+v", ok1, cost1, wire.OpenRouterSlots)
	}

	// Expire access1 (bytes stable): live metrics clear, joined history and
	// fingerprint identity persist.
	clock.Store(base + 2*oauthHourMs())
	wstestutil.Wait(t, "expired fp1 keeps joined history", func() (bool, string) {
		wire, _, _ := view.rail("?history=1")
		slot, ok := openRouterSlotByFP(wire, fp1)
		if !ok {
			return false, "fp1 slot lost after expiry"
		}
		if slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance != nil ||
			slot.Entry.OpenRouter.LimitReset != "" {
			return false, "expired fp1 kept live metrics"
		}
		cost, has := slotCost(wire, fp1)
		if !has || math.Abs(cost-0.25) > 1e-9 {
			return false, "expired fp1 lost joined cost history"
		}
		return true, ""
	})

	// Rotate to access2 through a login-style invalidation; its costs must
	// land on a distinct fingerprint while fp1 history stays put.
	writeOAuthAuth(t, slotDir, access2, refresh2, fmt.Sprint(base+12*oauthHourMs()))
	piSlotProviders.invalidate(slotDir)
	d.refreshPiOpenRouterWithRefresh(true)
	wstestutil.Wait(t, "fp2 balances persisted to sqlite", func() (bool, string) {
		snap, err := meta.Load(ctx)
		if err != nil {
			return false, err.Error()
		}
		if len(snap.OpenRouterKeyBalances[fp2]) == 0 {
			return false, "fp2 keyed balances not in sqlite yet"
		}
		return true, ""
	})
	flushDelta("evt-oauth-sqlite2", "reply-oauth-sqlite2", fp2, 0.10)
	// The rotated-away fingerprint leaves the rail (established rotation
	// semantics), while the new fingerprint carries only its own joined
	// cost; both identities remain distinct in the keyed SQLite balances
	// asserted below.
	wstestutil.Wait(t, "rotated histories distinct and stable", func() (bool, string) {
		wire, _, _ := view.rail("?history=1")
		if _, stale := openRouterSlotByFP(wire, fp1); stale {
			return false, "rotated-away fp1 slot retained on rail"
		}
		c2, h2 := slotCost(wire, fp2)
		if !h2 {
			return false, "fp2 slot missing after rotation"
		}
		if math.Abs(c2-0.10) > 1e-9 {
			return false, fmt.Sprintf("fp2 joined cost merged with fp1: %v", c2)
		}
		s2, ok := openRouterSlotByFP(wire, fp2)
		if !ok || s2.Entry.OpenRouter == nil || s2.Entry.OpenRouter.Balance == nil ||
			*s2.Entry.OpenRouter.Balance != 55 {
			return false, "fp2 live balance missing"
		}
		return true, ""
	})
	snapMid, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapMid.OpenRouterKeyBalances[fp1]) == 0 || len(snapMid.OpenRouterKeyBalances[fp2]) == 0 {
		t.Fatalf("keyed sqlite balances merged: %+v", snapMid.OpenRouterKeyBalances)
	}

	// Restart from sqlite. Neither credential secret may appear in the
	// database file, history must survive the reopen, and an ordinary
	// viewer read must re-probe the current credential (reset metadata is
	// never persisted, so it comes back only through the reprobe) — the
	// T0 reopen path.
	s.close(ctx)
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	dbBytes, err := os.ReadFile(filepath.Join(metaDir, wsmeta.DBName))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{access1, refresh1, access2, refresh2} {
		if strings.Contains(string(dbBytes), secret) {
			t.Fatalf("sqlite contains raw credential material %q", secret)
		}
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
	s2.openRouterDebounce = 10 * time.Minute
	s2.tokenFlushDebounce = time.Hour
	s2.werkFlushDebounce = time.Hour
	t.Cleanup(func() { s2.close(context.Background()) })
	d2 := &Daemon{dir: t.TempDir(), log: io.Discard, home: home, planUsage: s2,
		accountSlots: reg, harnesses: testHarnessTraits(), index: NewIndex(IndexOptions{Dir: t.TempDir()}),
		snapshots: &SnapshotCache{}}
	view2 := &openRouterTestFixture{t: t, d: d2, s: s2, store: store, clock: clock, slots: map[string]string{}}
	_, piBefore, _ := store.calls()
	wstestutil.Wait(t, "reopened histories survive and current credential reprobes", func() (bool, string) {
		wire, _, raw := view2.rail("?history=1")
		c2, h2 := slotCost(wire, fp2)
		if !h2 || math.Abs(c2-0.10) > 1e-9 {
			return false, "fp2 joined history lost across reopen"
		}
		slot, ok := openRouterSlotByFP(wire, fp2)
		if !ok || slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil ||
			*slot.Entry.OpenRouter.Balance != 55 {
			return false, "fp2 not reprobed after reopen"
		}
		if slot.Entry.OpenRouter.LimitReset != "weekly" || !strings.Contains(raw, `"limitReset":"weekly"`) {
			return false, "fp2 reset metadata not restored by reprobe"
		}
		_, pc, _ := store.calls()
		if pc <= piBefore {
			return false, "no reprobe call after reopen"
		}
		return true, ""
	})
	// Both rotated identities stay distinct and stable in the persisted
	// keyed-balance mapping after the reopen.
	snapAfter, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapAfter.OpenRouterKeyBalances[fp1]) == 0 || len(snapAfter.OpenRouterKeyBalances[fp2]) == 0 {
		t.Fatalf("reopened keyed balances merged or lost: %+v", snapAfter.OpenRouterKeyBalances)
	}
}
