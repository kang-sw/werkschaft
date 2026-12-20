package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

const piOpenRouterRecheckPath = accountPrefix + "pi/openrouter/recheck"

type piOpenRouterRecheckWire struct {
	SlotID     string                      `json:"slot_id"`
	OpenRouter *wscred.PiOpenRouterSummary `json:"openrouter"`
}

type piOpenRouterErrorWire struct {
	Error string `json:"error"`
}

type piOpenRouterRouteFixture struct {
	*openRouterTestFixture
	log *bytes.Buffer
}

func newPiOpenRouterRouteFixture(t *testing.T) *piOpenRouterRouteFixture {
	t.Helper()
	f := newKeyedOpenRouterFixture(t)
	buf := &bytes.Buffer{}
	f.d.log = buf
	f.d.piRuntime = testPiRuntime(t, false)
	return &piOpenRouterRouteFixture{openRouterTestFixture: f, log: buf}
}

func piOpenRouterRouteRequest(t *testing.T, d *Daemon, method, body string) *http.Request {
	t.Helper()
	req := authRequest(method, piOpenRouterRecheckPath, body)
	req.AddCookie(authCookie(t, d))
	req.Header.Set("Origin", "http://"+req.Host)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func piOpenRouterRoutePost(t *testing.T, f *openRouterTestFixture, body string) *httptest.ResponseRecorder {
	t.Helper()
	return authServe(f.d, piOpenRouterRouteRequest(t, f.d, http.MethodPost, body))
}

func piOpenRouterErrorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var wire piOpenRouterErrorWire
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return wire.Error
}

func decodePiOpenRouterRecheck(t *testing.T, rec *httptest.ResponseRecorder) piOpenRouterRecheckWire {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("recheck status=%d body=%s", rec.Code, rec.Body.String())
	}
	var wire piOpenRouterRecheckWire
	if err := json.Unmarshal(rec.Body.Bytes(), &wire); err != nil {
		t.Fatalf("decode recheck body %q: %v", rec.Body.String(), err)
	}
	return wire
}

func requireNoOpenRouterSecrets(t *testing.T, label, text string, secrets ...string) {
	t.Helper()
	for _, secret := range secrets {
		if secret != "" && strings.Contains(text, secret) {
			t.Fatalf("%s leaked raw secret material", label)
		}
	}
}

func TestPiNativeOpenRouterRecheckRouteGuardsAndBodyValidation(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key = "fixture-route-guard-key"
	fp := wscred.OpenRouterFingerprint(key)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, key)
	asOf := f.clock.Load()
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir != dir || expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return openRouterProbeSnapshot(asOf, 100, 20, 12), nil
	})

	// Wrong methods are refused before any body or credential work.
	for _, method := range []string{http.MethodGet, http.MethodPut} {
		rec := authServe(f.d, piOpenRouterRouteRequest(t, f.d, method, `{"slot_id":"a"}`))
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodPost ||
			rec.Header().Get("Cache-Control") != "no-store" ||
			piOpenRouterErrorCode(t, rec) != "method_not_allowed" {
			t.Fatalf("%s recheck = %d allow=%q cache=%q body=%s", method, rec.Code,
				rec.Header().Get("Allow"), rec.Header().Get("Cache-Control"), rec.Body.String())
		}
	}

	// Cross-origin, missing-origin, duplicate-origin and cross-site POSTs are refused.
	for _, tc := range []struct {
		name   string
		mutate func(*http.Request)
	}{
		{"missing-origin", func(r *http.Request) { r.Header.Del("Origin") }},
		{"null-origin", func(r *http.Request) { r.Header.Set("Origin", "null") }},
		{"evil-origin", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }},
		{"duplicate-origin", func(r *http.Request) {
			r.Header.Add("Origin", "http://"+r.Host)
		}},
		{"cross-site-fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }},
		{"same-site-fetch", func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }},
	} {
		req := piOpenRouterRouteRequest(t, f.d, http.MethodPost, `{"slot_id":"a"}`)
		tc.mutate(req)
		rec := authServe(f.d, req)
		if rec.Code != http.StatusForbidden || piOpenRouterErrorCode(t, rec) != "origin_required" ||
			rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s = %d %s", tc.name, rec.Code, rec.Body.String())
		}
	}

	// Endpoint bearer token without the localhost cookie is not admitted.
	req := authRequest(http.MethodPost, piOpenRouterRecheckPath, `{"slot_id":"a"}`)
	req.Header.Set("Authorization", "Bearer "+f.d.endpoint.Token)
	req.Header.Set("Origin", "http://"+req.Host)
	req.Header.Set("Content-Type", "application/json")
	if rec := authServe(f.d, req); rec.Code == http.StatusOK {
		t.Fatalf("endpoint bearer admitted to recheck: %d", rec.Code)
	}

	// Non-loopback peers and non-loopback Host values see a missing route.
	lanReq := piOpenRouterRouteRequest(t, f.d, http.MethodPost, `{"slot_id":"a"}`)
	lanReq.RemoteAddr = "192.0.2.9:8888"
	lanRec := httptest.NewRecorder()
	f.d.handleAccount(lanRec, lanReq)
	if lanRec.Code != http.StatusNotFound {
		t.Fatalf("LAN peer recheck = %d, want 404", lanRec.Code)
	}
	hostReq := piOpenRouterRouteRequest(t, f.d, http.MethodPost, `{"slot_id":"a"}`)
	hostReq.Host = "dashboard.example"
	hostRec := httptest.NewRecorder()
	f.d.handleAccount(hostRec, hostReq)
	if hostRec.Code != http.StatusNotFound {
		t.Fatalf("non-loopback host recheck = %d, want 404", hostRec.Code)
	}

	// Malformed, unknown-field, trailing and invalid-slot bodies are rejected.
	for _, body := range []string{``, `{`, `{"slot_id":"a","extra":true}`, `{"slot_id":"a"}{}`} {
		rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, body)
		if rec.Code != http.StatusBadRequest || piOpenRouterErrorCode(t, rec) != "invalid_request" {
			t.Fatalf("body %q = %d %s", body, rec.Code, rec.Body.String())
		}
	}
	for _, slotID := range []string{"", "   ", "../a", "Bad", "a/b", "a b", strings.Repeat("a", 64)} {
		body, err := json.Marshal(map[string]string{"slot_id": slotID})
		if err != nil {
			t.Fatal(err)
		}
		rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, string(body))
		if rec.Code != http.StatusBadRequest || piOpenRouterErrorCode(t, rec) != "invalid_slot_id" {
			t.Fatalf("slot_id %q = %d %s", slotID, rec.Code, rec.Body.String())
		}
	}

	// Unknown slots and a missing default credential are reported without probing.
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"ghost"}`)
	if rec.Code != http.StatusNotFound || piOpenRouterErrorCode(t, rec) != "account_slot_not_found" {
		t.Fatalf("unknown slot = %d %s", rec.Code, rec.Body.String())
	}
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"default"}`)
	if rec.Code != http.StatusNotFound || piOpenRouterErrorCode(t, rec) != "credential_missing" {
		t.Fatalf("missing default credential = %d %s", rec.Code, rec.Body.String())
	}
	if sc, pc, _ := f.store.calls(); sc != 0 || pc != 0 {
		t.Fatalf("refused rechecks probed shared=%d pi=%d", sc, pc)
	}

	// A trimmed valid slot id reaches the real handler and returns the additive
	// recheck DTO without key or fingerprint material.
	invalidations := 0
	f.d.accountChangedHook = func() { invalidations++ }
	revBefore := f.d.accountRev.Load()
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"  a  "}`)
	wire := decodePiOpenRouterRecheck(t, rec)
	if wire.SlotID != "a" || wire.OpenRouter == nil || wire.OpenRouter.Verification != "verified" ||
		wire.OpenRouter.CheckedAt != asOf || wire.OpenRouter.Balance == nil || *wire.OpenRouter.Balance != 80 ||
		wire.OpenRouter.LimitRemaining == nil || *wire.OpenRouter.LimitRemaining != 12 {
		t.Fatalf("verified recheck = %+v", wire)
	}
	if rec.Header().Get("Cache-Control") != "no-store" || invalidations != 0 ||
		f.d.accountRev.Load() <= revBefore {
		t.Fatalf("recheck headers=%q invalidations=%d rev=%d->%d", rec.Header().Get("Cache-Control"),
			invalidations, revBefore, f.d.accountRev.Load())
	}
	requireNoOpenRouterSecrets(t, "recheck response", rec.Body.String(), key, fp)
	if sc, pc, _ := f.store.calls(); sc != 0 || pc != 1 {
		t.Fatalf("valid recheck probed shared=%d pi=%d, want 0/1", sc, pc)
	}
}

func TestPiNativeOpenRouterProvidersOAuthAndWarmReads(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key = "fixture-providers-key"
	const access, refresh = "fixture-oauth-access-token", "fixture-oauth-refresh-token"
	fp := wscred.OpenRouterFingerprint(key)
	dir := f.addSlot("a")
	oauthDir := f.addSlot("oauth")
	openRouterWriteKey(t, dir, key)
	openRouterWriteAuth(t, oauthDir, map[string]any{
		"openrouter": map[string]any{"type": "oauth", "access": access, "refresh": refresh},
		"anthropic":  map[string]any{"type": "oauth", "access": access, "refresh": refresh},
	})
	asOf := f.clock.Load()
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir != dir || expected != fp {
			return wscred.OpenRouterUsageSnapshot{}, fmt.Errorf("unexpected probe dir=%s", gotDir)
		}
		return openRouterProbeSnapshot(asOf, 100, 20, 12), nil
	})

	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	decodePiOpenRouterRecheck(t, rec)

	// GET /api/account/pi/providers preserves the legacy catalog/slots shape and
	// adds non-secret OpenRouter summaries for API-key and OAuth entries.
	req := authRequest(http.MethodGet, accountPrefix+"pi/providers", "")
	req.AddCookie(authCookie(t, f.d))
	rec = authServe(f.d, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("providers status=%d cache=%q body=%s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	providersBody := rec.Body.String()
	requireNoOpenRouterSecrets(t, "providers response", providersBody, key, fp, access, refresh)
	var providersWire struct {
		Version   string                             `json:"version"`
		Providers []piProviderInfo                   `json:"providers"`
		Slots     map[string][]wscred.PiSlotProvider `json:"slots"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &providersWire); err != nil {
		t.Fatal(err)
	}
	if providersWire.Version != piCatalog.Version || len(providersWire.Providers) != len(piCatalog.Providers) {
		t.Fatalf("providers catalog version=%q count=%d", providersWire.Version, len(providersWire.Providers))
	}
	apiKeyEntry := false
	for _, provider := range providersWire.Slots["a"] {
		if provider.ID != string(wscred.ProviderOpenRouter) {
			continue
		}
		apiKeyEntry = provider.Type == "api_key" && provider.Name != "" && provider.OpenRouter != nil &&
			provider.OpenRouter.Verification == "verified" && provider.OpenRouter.Balance != nil &&
			*provider.OpenRouter.Balance == 80 && provider.OpenRouter.LimitRemaining != nil &&
			*provider.OpenRouter.LimitRemaining == 12
	}
	if !apiKeyEntry {
		t.Fatalf("slot a providers = %+v", providersWire.Slots["a"])
	}
	oauthEntry := false
	for _, provider := range providersWire.Slots["oauth"] {
		if provider.ID == string(wscred.ProviderOpenRouter) {
			oauthEntry = provider.Type == "oauth" && provider.OpenRouter != nil &&
				provider.OpenRouter.Verification == "unverified" && provider.OpenRouter.Balance == nil
		}
	}
	if !oauthEntry {
		t.Fatalf("oauth slot providers = %+v", providersWire.Slots["oauth"])
	}
	var rawProviders map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &rawProviders); err != nil {
		t.Fatal(err)
	}
	var rawSlots map[string][]map[string]json.RawMessage
	if err := json.Unmarshal(rawProviders["slots"], &rawSlots); err != nil {
		t.Fatal(err)
	}
	for _, entry := range rawSlots["oauth"] {
		if id, _ := json.Marshal(entry["id"]); string(id) != `"openrouter"` {
			continue
		}
		rawSummary, present := entry["openrouter"]
		if !present {
			t.Fatalf("OAuth OpenRouter entry missing summary: %+v", entry)
		}
		var summary map[string]json.RawMessage
		if err := json.Unmarshal(rawSummary, &summary); err != nil {
			t.Fatal(err)
		}
		if string(summary["verification"]) != `"unverified"` {
			t.Fatalf("OAuth summary verification = %s", summary["verification"])
		}
		if _, present := summary["balance"]; present {
			t.Fatalf("unverified OAuth summary carried a balance: %+v", summary)
		}
	}

	// Warm status and rail reads use memory only once the slot cache is warm.
	reads := piSlotProviders.readCount()
	var statusBody string
	for i := 0; i < 3; i++ {
		code, body := piDoLocal(t, f.d, http.MethodGet, accountPrefix+"status", "")
		if code != http.StatusOK {
			t.Fatalf("status = %d %s", code, body)
		}
		statusBody = body
		requireNoOpenRouterSecrets(t, "status response", body, key, fp, access, refresh)
	}
	if got := piSlotProviders.readCount(); got != reads {
		t.Fatalf("warm status reads performed disk I/O: %d -> %d", reads, got)
	}
	var statusWire struct {
		Slots map[string][]struct {
			ID          string                  `json:"id"`
			PiProviders []wscred.PiSlotProvider `json:"pi_providers"`
		} `json:"slots"`
	}
	if err := json.Unmarshal([]byte(statusBody), &statusWire); err != nil {
		t.Fatal(err)
	}
	foundStatusSummary := false
	for _, slot := range statusWire.Slots[piRPCHarnessName] {
		if slot.ID != "a" {
			continue
		}
		for _, provider := range slot.PiProviders {
			if provider.ID == string(wscred.ProviderOpenRouter) && provider.OpenRouter != nil &&
				provider.OpenRouter.Verification == "verified" {
				foundStatusSummary = true
			}
		}
	}
	if !foundStatusSummary {
		t.Fatalf("warm account status missing OpenRouter summary: %s", statusBody)
	}
	for i := 0; i < 3; i++ {
		_, _, railRaw := f.rail("")
		requireNoOpenRouterSecrets(t, "rail response", railRaw, key, fp, access, refresh)
	}
	if got := piSlotProviders.readCount(); got != reads {
		t.Fatalf("warm rail reads performed disk I/O: %d -> %d", reads, got)
	}
}

func TestPiNativeOpenRouterRouteSummaryStatesAndFailures(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key = "fixture-state-key"
	fp := wscred.OpenRouterFingerprint(key)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, key)
	asOf := f.clock.Load()

	// Verified summary from a regular probe snapshot.
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(asOf, 100, 25, 5), nil
	})
	wire := decodePiOpenRouterRecheck(t, piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`))
	if wire.OpenRouter.Verification != "verified" || wire.OpenRouter.Balance == nil ||
		*wire.OpenRouter.Balance != 75 || wire.OpenRouter.LimitRemaining == nil ||
		*wire.OpenRouter.LimitRemaining != 5 || wire.OpenRouter.CheckedAt != asOf {
		t.Fatalf("verified summary = %+v", wire.OpenRouter)
	}

	// Rejected key maps to a rejected summary without balancing figures.
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{AsOf: asOf + 1000}, wscred.ErrOpenRouterKeyRejected
	})
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	wire = decodePiOpenRouterRecheck(t, rec)
	if wire.OpenRouter.Verification != "rejected" || wire.OpenRouter.Balance != nil ||
		wire.OpenRouter.LimitRemaining != nil || wire.OpenRouter.CheckedAt != asOf+1000 {
		t.Fatalf("rejected summary = %+v", wire.OpenRouter)
	}
	requireNoOpenRouterSecrets(t, "rejected response", rec.Body.String(), key, fp)

	// Restricted credits keep the verification flag and omit balance.
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{
			CreditsRestricted: true,
			Key:               &wscred.OpenRouterKeyLimits{LimitRemaining: openRouterFloat(9)},
			AsOf:              asOf + 2000,
		}, nil
	})
	wire = decodePiOpenRouterRecheck(t, piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`))
	if wire.OpenRouter.Verification != "verified" || !wire.OpenRouter.CreditsRestricted ||
		wire.OpenRouter.Balance != nil || wire.OpenRouter.LimitRemaining == nil ||
		*wire.OpenRouter.LimitRemaining != 9 {
		t.Fatalf("restricted summary = %+v", wire.OpenRouter)
	}

	// A fresh slot whose upstream probe fails is unverified and never surfaces
	// the upstream error text.
	failDir := f.addSlot("b")
	openRouterWriteKey(t, failDir, "fixture-failing-key")
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{}, fmt.Errorf("upstream error contained fixture-failing-key")
	})
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"b"}`)
	wire = decodePiOpenRouterRecheck(t, rec)
	if wire.OpenRouter.Verification != "unverified" {
		t.Fatalf("failed probe summary = %+v", wire.OpenRouter)
	}
	requireNoOpenRouterSecrets(t, "failed probe response", rec.Body.String(), "fixture-failing-key", "upstream error")

	// Malformed auth.json is sanitized to a fixed code and recovers once the
	// credential is repaired.
	const badKey = "fixture-malformed-secret"
	badDir := f.addSlot("c")
	if err := os.WriteFile(filepath.Join(badDir, "auth.json"), []byte(`{"openrouter":{"type":"api_key","key":"fixture-malformed-secret"`), 0o600); err != nil {
		t.Fatal(err)
	}
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"c"}`)
	if rec.Code != http.StatusServiceUnavailable || piOpenRouterErrorCode(t, rec) != "credential_unavailable" {
		t.Fatalf("malformed auth = %d %s", rec.Code, rec.Body.String())
	}
	requireNoOpenRouterSecrets(t, "malformed auth response", rec.Body.String(), badKey, "parse pi auth.json")
	openRouterWriteKey(t, badDir, "fixture-repaired-key")
	repairedFP := wscred.OpenRouterFingerprint("fixture-repaired-key")
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir != badDir || expected != repairedFP {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		return openRouterProbeSnapshot(asOf+3000, 50, 10, 40), nil
	})
	wire = decodePiOpenRouterRecheck(t, piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"c"}`))
	if wire.OpenRouter.Verification != "verified" || wire.OpenRouter.Balance == nil ||
		*wire.OpenRouter.Balance != 40 {
		t.Fatalf("repaired summary = %+v", wire.OpenRouter)
	}
}

func TestPiNativeOpenRouterRecheckVerificationOnlyRefreshesAccountView(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key = "fixture-recheck-verify-key"
	fp := wscred.OpenRouterFingerprint(key)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, key)
	oauthDir := f.addSlot("oauth")
	openRouterWriteOAuth(t, oauthDir)
	f.addSlot("missing")
	asOf := f.clock.Load()
	fpOAuth := wscred.OpenRouterFingerprint("fixture-access")
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if gotDir == dir && expected == fp {
			return openRouterProbeSnapshot(asOf, 100, 20, 12), nil
		}
		if gotDir == oauthDir && expected == fpOAuth {
			return openRouterProbeSnapshot(asOf, 100, 20, 12), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})

	invalidations := 0
	f.d.accountChangedHook = func() { invalidations++ }
	check := func(name, body string, wantCode int, wantError string) {
		t.Helper()
		revBefore := f.d.accountRev.Load()
		rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, body)
		if rec.Code != wantCode {
			t.Fatalf("%s recheck status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		if wantError != "" {
			if got := piOpenRouterErrorCode(t, rec); got != wantError {
				t.Fatalf("%s recheck error=%q, want %q", name, got, wantError)
			}
		}
		if invalidations != 0 {
			t.Fatalf("%s recheck invalidated warm workers: %d", name, invalidations)
		}
		if got := f.d.accountRev.Load(); got <= revBefore {
			t.Fatalf("%s recheck did not refresh account view: rev %d -> %d", name, revBefore, got)
		}
	}
	check("same-key success", `{"slot_id":"a"}`, http.StatusOK, "")
	check("missing credential", `{"slot_id":"missing"}`, http.StatusNotFound, "credential_missing")
	check("oauth credential", `{"slot_id":"oauth"}`, http.StatusOK, "")
}

func TestPiNativeOpenRouterStaleInvalidationAcrossCredentialTransitions(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key1, key2 = "fixture-transition-key1", "fixture-transition-key2"
	const access, refresh = "fixture-transition-access", "fixture-transition-refresh"
	fp1, fp2 := wscred.OpenRouterFingerprint(key1), wscred.OpenRouterFingerprint(key2)
	fpAccess := wscred.OpenRouterFingerprint(access)
	dir := f.addSlot("a")
	asOf := f.clock.Load()
	f.store.setPiFn(func(_ context.Context, _ string, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		switch expected {
		case fp1:
			return openRouterProbeSnapshot(asOf, 100, 30, 70), nil
		case fp2:
			return openRouterProbeSnapshot(asOf+1000, 100, 45, 55), nil
		case fpAccess:
			return openRouterProbeSnapshot(asOf+2000, 80, 30, 50), nil
		default:
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
	})

	// API-key login snapshot is verified and projected on the rail.
	openRouterWriteKey(t, dir, key1)
	wire := decodePiOpenRouterRecheck(t, piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`))
	if wire.OpenRouter.Verification != "verified" || wire.OpenRouter.Balance == nil || *wire.OpenRouter.Balance != 70 {
		t.Fatalf("initial summary = %+v", wire.OpenRouter)
	}
	railWire, _, railRaw := f.rail("")
	if slot, ok := openRouterSlotByFP(railWire, fp1); !ok || slot.Shared || len(slot.PiSlots) != 1 ||
		slot.Entry.OpenRouter == nil || slot.Entry.OpenRouter.Balance == nil || *slot.Entry.OpenRouter.Balance != 70 {
		t.Fatalf("initial rail slot = %+v ok=%v", slot, ok)
	}
	requireNoOpenRouterSecrets(t, "initial rail", railRaw, key1, fp1)

	// Switching the slot credential to OAuth probes the OAuth access token
	// (no recorded expiry) and drops the old API-key identity.
	openRouterWriteAuth(t, dir, map[string]any{
		"openrouter": map[string]any{"type": "oauth", "access": access, "refresh": refresh},
	})
	_, callsBefore, _ := f.store.calls()
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	wire = decodePiOpenRouterRecheck(t, rec)
	requireNoOpenRouterSecrets(t, "OAuth recheck", rec.Body.String(), key1, access, refresh)
	if wire.OpenRouter.Verification != "verified" || wire.OpenRouter.Balance == nil || *wire.OpenRouter.Balance != 50 {
		t.Fatalf("OAuth summary = %+v", wire.OpenRouter)
	}
	_, callsAfter, _ := f.store.calls()
	if callsAfter != callsBefore+1 {
		t.Fatalf("OAuth recheck probe calls: %d -> %d, want +1", callsBefore, callsAfter)
	}
	railWire, _, railRaw = f.rail("")
	if _, ok := openRouterSlotByFP(railWire, fp1); ok {
		t.Fatalf("OAuth transition kept stale rail slot: %s", railRaw)
	}
	code, providersBody := piDoLocal(t, f.d, http.MethodGet, accountPrefix+"pi/providers", "")
	if code != http.StatusOK {
		t.Fatalf("providers after OAuth = %d %s", code, providersBody)
	}
	requireNoOpenRouterSecrets(t, "providers after OAuth", providersBody, key1, access, refresh)
	var providersWire struct {
		Slots map[string][]wscred.PiSlotProvider `json:"slots"`
	}
	if err := json.Unmarshal([]byte(providersBody), &providersWire); err != nil {
		t.Fatal(err)
	}
	oauthOK := false
	for _, provider := range providersWire.Slots["a"] {
		if provider.ID == string(wscred.ProviderOpenRouter) {
			oauthOK = provider.Type == "oauth" && provider.OpenRouter != nil &&
				provider.OpenRouter.Verification == "verified" && provider.OpenRouter.Balance != nil &&
				*provider.OpenRouter.Balance == 50
		}
	}
	if !oauthOK {
		t.Fatalf("providers after OAuth = %+v", providersWire.Slots["a"])
	}

	// A subsequent API-key login verifies the new key and drops the old slot.
	openRouterWriteKey(t, dir, key2)
	wire = decodePiOpenRouterRecheck(t, piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`))
	if wire.OpenRouter.Verification != "verified" || wire.OpenRouter.Balance == nil ||
		*wire.OpenRouter.Balance != 55 {
		t.Fatalf("rotated summary = %+v", wire.OpenRouter)
	}
	railWire, _, railRaw = f.rail("")
	if _, ok := openRouterSlotByFP(railWire, fp1); ok {
		t.Fatalf("rail kept stale key after rotation: %s", railRaw)
	}
	newSlot, ok := openRouterSlotByFP(railWire, fp2)
	if !ok || newSlot.Shared || len(newSlot.PiSlots) != 1 || newSlot.PiSlots[0] != "a" ||
		newSlot.Entry.OpenRouter == nil || newSlot.Entry.OpenRouter.Balance == nil ||
		*newSlot.Entry.OpenRouter.Balance != 55 {
		t.Fatalf("rotated rail slot = %+v ok=%v", newSlot, ok)
	}

	// Logout removes the credential file; recheck reports missing and clears
	// both the provider summary and rail slots.
	if err := os.Remove(filepath.Join(dir, "auth.json")); err != nil {
		t.Fatal(err)
	}
	_, callsBefore, _ = f.store.calls()
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	if rec.Code != http.StatusNotFound || piOpenRouterErrorCode(t, rec) != "credential_missing" {
		t.Fatalf("logout recheck = %d %s", rec.Code, rec.Body.String())
	}
	_, callsAfter, _ = f.store.calls()
	if callsAfter != callsBefore {
		t.Fatalf("logout recheck probed shared/Pi: %d -> %d", callsBefore, callsAfter)
	}
	railWire, _, railRaw = f.rail("")
	if _, ok := openRouterSlotByFP(railWire, fp2); ok {
		t.Fatalf("logout kept stale rail slot: %s", railRaw)
	}
	code, providersBody = piDoLocal(t, f.d, http.MethodGet, accountPrefix+"pi/providers", "")
	if code != http.StatusOK {
		t.Fatalf("providers after logout = %d %s", code, providersBody)
	}
	if err := json.Unmarshal([]byte(providersBody), &providersWire); err != nil {
		t.Fatal(err)
	}
	if len(providersWire.Slots["a"]) != 0 {
		t.Fatalf("providers after logout = %+v", providersWire.Slots["a"])
	}
}

func TestPiNativeOpenRouterCoalescedRecheckUsesRotatedKey(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const sharedKey, piKey2 = "fixture-coalesce-shared", "fixture-coalesce-pi2"
	fpShared, fpPi2 := wscred.OpenRouterFingerprint(sharedKey), wscred.OpenRouterFingerprint(piKey2)
	dir := f.addSlot("a")
	openRouterWriteKey(t, dir, sharedKey)
	asOf := f.clock.Load()
	f.store.setShared(true, false, 1, fpShared, "sk-or-***coalesce")
	f.store.setSharedFn(func(context.Context, string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(asOf, 100, 20, 80), nil
	})
	var piMu sync.Mutex
	piExpected := []string{}
	f.store.setPiFn(func(_ context.Context, gotDir, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		piMu.Lock()
		piExpected = append(piExpected, expected)
		piMu.Unlock()
		if gotDir == dir && expected == fpPi2 {
			return openRouterProbeSnapshot(asOf+1000, 60, 16, 44), nil
		}
		return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
	})
	f.refreshAndWait(t, []openRouterSlotWant{{
		fp: fpShared, shared: true, piSlots: []string{"a"},
		balance: openRouterFloat(80), remaining: openRouterFloat(80),
	}}, 1, 0)
	wstestutil.Wait(t, "initial unified slot includes slot A", func() (bool, string) {
		railWire, _, _ := f.rail("")
		slot, ok := openRouterSlotByFP(railWire, fpShared)
		if !ok || len(slot.PiSlots) != 1 || slot.PiSlots[0] != "a" {
			return false, "waiting for slot A on shared key"
		}
		return true, ""
	})

	// Hold a fresh shared probe for the old key in flight.
	f.clock.Add(int64(11 * time.Minute))
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan struct{})
	var once sync.Once
	var releaseOnce sync.Once
	releaseProbe := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseProbe)
	f.store.setSharedFn(func(ctx context.Context, expected string) (wscred.OpenRouterUsageSnapshot, error) {
		if expected != fpShared {
			return wscred.OpenRouterUsageSnapshot{}, wscred.ErrOpenRouterFingerprintMismatch
		}
		once.Do(func() { close(entered) })
		select {
		case <-release:
			close(done)
		case <-ctx.Done():
			return wscred.OpenRouterUsageSnapshot{}, ctx.Err()
		}
		return openRouterProbeSnapshot(f.clock.Load(), 100, 20, 80), nil
	})
	f.s.refreshOpenRouter()
	wstestutil.WaitSignal(t, "shared probe in flight", entered)

	// Rotate Pi slot A while shared B still probes the old key, then recheck
	// through the real route. It must probe the new Pi key, not coalesce onto
	// the shared in-flight summary for the old identity.
	openRouterWriteKey(t, dir, piKey2)
	recCh := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		recCh <- piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	}()
	ctx, cancel := wstestutil.WaitContext(t)
	defer cancel()
	select {
	case rec := <-recCh:
		wire := decodePiOpenRouterRecheck(t, rec)
		if wire.SlotID != "a" || wire.OpenRouter == nil || wire.OpenRouter.Verification != "verified" ||
			wire.OpenRouter.Balance == nil || *wire.OpenRouter.Balance != 44 ||
			wire.OpenRouter.CheckedAt != asOf+1000 {
			t.Fatalf("coalesced route recheck = %+v", wire)
		}
		requireNoOpenRouterSecrets(t, "coalesced recheck", rec.Body.String(), sharedKey, piKey2)
	case <-ctx.Done():
		t.Fatal("coalesced route recheck did not finish")
	}
	piMu.Lock()
	gotExpected := append([]string(nil), piExpected...)
	piMu.Unlock()
	if len(gotExpected) != 1 || gotExpected[0] != fpPi2 {
		t.Fatalf("Pi recheck probed %v, want only rotated fp", gotExpected)
	}
	releaseProbe()
	wstestutil.WaitSignal(t, "shared probe completed", done)

	railWire, _, _ := f.rail("")
	oldSlot, ok := openRouterSlotByFP(railWire, fpShared)
	if !ok || !oldSlot.Shared || oldSlot.Entry.OpenRouter == nil || oldSlot.Entry.OpenRouter.Balance == nil ||
		*oldSlot.Entry.OpenRouter.Balance != 80 {
		t.Fatalf("old shared slot = %+v ok=%v", oldSlot, ok)
	}
	newSlot, ok := openRouterSlotByFP(railWire, fpPi2)
	if !ok || newSlot.Shared || len(newSlot.PiSlots) != 1 || newSlot.PiSlots[0] != "a" ||
		newSlot.Entry.OpenRouter == nil || newSlot.Entry.OpenRouter.Balance == nil ||
		*newSlot.Entry.OpenRouter.Balance != 44 {
		t.Fatalf("rotated Pi slot = %+v ok=%v", newSlot, ok)
	}
}

func TestPiNativeOpenRouterSecretsExcludedFromResponsesLogsAndStorage(t *testing.T) {
	f := newPiOpenRouterRouteFixture(t)
	const key = "fixture-storage-openrouter-secret-key"
	const access, refresh = "fixture-storage-oauth-access", "fixture-storage-oauth-refresh"
	fp := wscred.OpenRouterFingerprint(key)
	dir := f.addSlot("a")
	openRouterWriteAuth(t, dir, map[string]any{
		"openrouter": map[string]any{"type": "api_key", "key": key},
		"anthropic":  map[string]any{"type": "oauth", "access": access, "refresh": refresh},
	})
	metaDir := t.TempDir()
	ctx := context.Background()
	meta, err := wsmeta.Open(metaDir, wsmeta.Options{CheckpointIdle: -1})
	if err != nil {
		t.Fatal(err)
	}
	metaClosed := false
	t.Cleanup(func() {
		if !metaClosed {
			_ = meta.Close()
		}
	})
	if _, err := meta.Cutover(ctx, wsmeta.CutoverOptions{}); err != nil {
		t.Fatal(err)
	}
	f.s.meta = meta
	asOf := f.clock.Load()

	// A failing upstream message containing the raw key never reaches the wire.
	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return wscred.OpenRouterUsageSnapshot{}, fmt.Errorf("upstream echoed %s", key)
	})
	rec := piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	decodePiOpenRouterRecheck(t, rec)
	requireNoOpenRouterSecrets(t, "upstream failure response", rec.Body.String(), key, access, refresh, "upstream echoed")

	f.store.setPiFn(func(context.Context, string, string) (wscred.OpenRouterUsageSnapshot, error) {
		return openRouterProbeSnapshot(asOf, 100, 20, 80), nil
	})
	rec = piOpenRouterRoutePost(t, f.openRouterTestFixture, `{"slot_id":"a"}`)
	decodePiOpenRouterRecheck(t, rec)
	requireNoOpenRouterSecrets(t, "successful recheck response", rec.Body.String(), key, access, refresh)
	wstestutil.Wait(t, "keyed OpenRouter balance persisted", func() (bool, string) {
		snap, err := meta.Load(ctx)
		if err != nil {
			return false, err.Error()
		}
		return len(snap.OpenRouterKeyBalances[fp]) > 0, "waiting for keyed balance row"
	})

	responses := map[string]string{"recheck": rec.Body.String()}
	_, _, railRaw := f.rail("")
	responses["rail"] = railRaw
	code, providersBody := piDoLocal(t, f.d, http.MethodGet, accountPrefix+"pi/providers", "")
	if code != http.StatusOK {
		t.Fatalf("providers = %d %s", code, providersBody)
	}
	responses["providers"] = providersBody
	code, statusBody := piDoLocal(t, f.d, http.MethodGet, accountPrefix+"status", "")
	if code != http.StatusOK {
		t.Fatalf("status = %d %s", code, statusBody)
	}
	responses["status"] = statusBody
	for name, body := range responses {
		requireNoOpenRouterSecrets(t, name+" response", body, key, access, refresh, "upstream echoed")
	}
	requireNoOpenRouterSecrets(t, "daemon log", f.log.String(), key, access, refresh, "upstream echoed")

	if err := meta.Checkpoint(ctx); err != nil {
		t.Fatal(err)
	}
	if err := meta.Close(); err != nil {
		t.Fatal(err)
	}
	metaClosed = true
	for _, root := range []string{metaDir, f.dir} {
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return walkErr
			}
			if entry.IsDir() {
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, secret := range []string{key, access, refresh} {
				if strings.Contains(string(raw), secret) {
					t.Fatalf("persisted file %s leaked raw secret material", filepath.Base(path))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}
