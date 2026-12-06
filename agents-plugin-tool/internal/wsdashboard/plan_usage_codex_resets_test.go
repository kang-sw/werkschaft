package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsmeta"
)

var uuidV4Pattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func newCodexResetFixture(t *testing.T) (*Daemon, *planUsageStore, *wscred.AccountSlotRegistry, string) {
	t.Helper()
	d := authFixture(t)
	home := t.TempDir()
	slotsFile := filepath.Join(t.TempDir(), "auth", wscred.AccountSlotsFileName)
	slots := wscred.NewAccountSlotRegistry(slotsFile)
	t.Cleanup(slots.Close)

	s := newTestPlanUsageStore(d.dir, home, func(string) string { return "" })
	t.Cleanup(func() { s.close(context.Background()) })
	s.accountSlots = slots
	s.harnesses = testHarnessTraits()
	d.accountSlots = slots
	d.planUsage = s
	d.harnesses = testHarnessTraits()
	return d, s, slots, home
}

func authedCodexRequest(t *testing.T, d *Daemon, method, target, body string) *http.Request {
	t.Helper()
	req := authRequest(method, target, body)
	req.AddCookie(authCookie(t, d))
	if method == http.MethodPost {
		req.Header.Set("Origin", "http://"+req.Host)
		req.Header.Set("Content-Type", "application/json")
	}
	return req
}

func TestCodexResetSlotIsolationAndCredentialRejection(t *testing.T) {
	d, s, slots, home := newCodexResetFixture(t)
	workDir := filepath.Join(t.TempDir(), "codex-work")
	apiDir := filepath.Join(t.TempDir(), "codex-api")
	expiredDir := filepath.Join(t.TempDir(), "codex-expired")

	writeCodexAuthToken(t, filepath.Join(home, ".codex"), "tok-default", "acct-default")
	writeCodexAuthToken(t, workDir, "tok-work", "acct-work")
	usageWrite(t, filepath.Join(apiDir, "auth.json"), `{"auth_mode":"apikey","OPENAI_API_KEY":"sk-test"}`)
	usageWrite(t, filepath.Join(expiredDir, "auth.json"), fmt.Sprintf(`{"auth_mode":"chatgpt","tokens":{"access_token":%q,"account_id":"acct-exp"}}`, usageJWT(`{"exp":1}`)))

	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "codex", Label: "Work", ConfigDir: workDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "api", Harness: "codex", Label: "API", ConfigDir: apiDir}); err != nil {
		t.Fatal(err)
	}
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "expired", Harness: "codex", Label: "Expired", ConfigDir: expiredDir}); err != nil {
		t.Fatal(err)
	}
	s.seedSlots()

	var seenAuth []string
	var seenAcct []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("originator") != "codex_cli_rs" {
			t.Errorf("missing originator header: %q", r.Header.Get("originator"))
		}
		seenAuth = append(seenAuth, r.Header.Get("Authorization"))
		seenAcct = append(seenAcct, r.Header.Get("ChatGPT-Account-Id"))
		_ = json.NewEncoder(w).Encode(map[string]any{
			"available_count": 1,
			"credits": []map[string]any{{
				"credit_id":     "cred-" + r.Header.Get("ChatGPT-Account-Id"),
				"status":        "available",
				"title":         "Reset",
				"windows_reset": []string{"five_hour"},
			}},
		})
	}))
	defer srv.Close()
	s.codexResetCreditsURL = srv.URL

	// Query inactive "work" without switching active "default".
	w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=work", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("GET work status=%d body=%s", w.Code, w.Body.String())
	}
	var workResp codexResetCreditsResponse
	if err := json.Unmarshal(w.Body.Bytes(), &workResp); err != nil {
		t.Fatal(err)
	}
	if workResp.SlotID != "work" || workResp.AvailableCount != 1 || len(workResp.Credits) != 1 {
		t.Fatalf("unexpected work resets: %+v", workResp)
	}
	if active := slots.ActiveSlot("codex").ID; active != wscred.DefaultAccountSlotID {
		t.Fatalf("active slot mutated to %q", active)
	}

	// Query "default" uses default home.
	w = authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default", ""))
	if w.Code != http.StatusOK {
		t.Fatalf("GET default status=%d", w.Code)
	}
	if len(seenAuth) != 2 || seenAuth[0] != "Bearer tok-work" || seenAuth[1] != "Bearer tok-default" {
		t.Fatalf("slot auth headers mismatch: %v %v", seenAuth, seenAcct)
	}

	// API-key mode and expired JWT fail closed before upstream transport.
	callsBefore := len(seenAuth)
	wAPI := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=api", ""))
	var apiResp codexResetCreditsResponse
	_ = json.Unmarshal(wAPI.Body.Bytes(), &apiResp)
	if wAPI.Code != http.StatusOK || apiResp.ErrorCode != "api_key_mode" || len(apiResp.Credits) != 0 {
		t.Fatalf("api-key slot unexpected response: code=%d %+v", wAPI.Code, apiResp)
	}

	wExp := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=expired", ""))
	var expResp codexResetCreditsResponse
	_ = json.Unmarshal(wExp.Body.Bytes(), &expResp)
	if wExp.Code != http.StatusOK || expResp.ErrorCode != "auth_expired" {
		t.Fatalf("expired slot unexpected response: code=%d %+v", wExp.Code, expResp)
	}
	if len(seenAuth) != callsBefore {
		t.Fatalf("ineligible credentials hit upstream")
	}

	// Unknown and empty slot_id must NOT fall back to default home.
	wEmpty := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute, ""))
	if wEmpty.Code != http.StatusBadRequest {
		t.Fatalf("empty slot_id status=%d, want 400", wEmpty.Code)
	}
	wUnknown := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=does-not-exist", ""))
	if wUnknown.Code != http.StatusNotFound {
		t.Fatalf("unknown slot_id status=%d, want 404", wUnknown.Code)
	}
}

func writeCodexAuthToken(t *testing.T, dir, access, account string) {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]string{
			"access_token":  access,
			"account_id":    account,
			"refresh_token": "refresh-" + account,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	usageWrite(t, filepath.Join(dir, "auth.json"), string(raw))
}

func TestCodexResetForwardTolerantParsingAndOutcomes(t *testing.T) {
	s := usageTestStore(t)
	defer s.close(context.Background())
	writeCodexAuthToken(t, filepath.Join(s.home, ".codex"), "tok-parse", "acct-parse")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{
			"availableCount": 2,
			"unknown_top_field": {"nested": true},
			"credits": [
				{
					"credit_id": "c1",
					"status": "AVAILABLE",
					"title": "5h & Weekly",
					"description": "Reset usage windows",
					"reset_type": "manual_credit",
					"granted_at": 1765000000,
					"expires_at": "2027-01-15T08:00:00Z",
					"windows_reset": ["5h", {"kind": "seven_day"}, {"limit_window_seconds": 18000}],
					"extra_field": 123
				},
				{
					"creditId": "c2",
					"status": "redeemed",
					"grantedAt": 1765000100000,
					"windowsReset": [{"name": "7d"}]
				}
			]
		}`)
	}))
	defer srv.Close()
	s.codexResetCreditsURL = srv.URL

	resp, err := s.getCodexResetCredits(context.Background(), wscred.DefaultAccountSlotID, true)
	if err != nil {
		t.Fatal(err)
	}
	if resp.ErrorCode != "" || resp.AvailableCount != 2 || len(resp.Credits) != 2 {
		t.Fatalf("unexpected parsed credits: %+v", resp)
	}
	c1 := resp.Credits[0]
	if c1.CreditID != "c1" || c1.Status != "available" || c1.GrantedAt != 1765000000000 || c1.ExpiresAt != 1800000000000 {
		t.Fatalf("unexpected c1: %+v", c1)
	}
	if len(c1.WindowsReset) != 2 || c1.WindowsReset[0] != "five_hour" || c1.WindowsReset[1] != "seven_day" {
		t.Fatalf("unexpected c1 windows_reset: %v", c1.WindowsReset)
	}
	if resp.Credits[1].CreditID != "c2" || resp.Credits[1].WindowsReset[0] != "seven_day" {
		t.Fatalf("unexpected c2: %+v", resp.Credits[1])
	}

	// All 7 outcome variants (snake_case + camelCase + status fallback).
	for raw, want := range map[string]string{
		`{"outcome":"redeemed"}`:         "redeemed",
		`{"outcome":"nothing_to_reset"}`: "nothingToReset",
		`{"outcome":"nothingToReset"}`:   "nothingToReset",
		`{"outcome":"no_credit"}`:        "noCredit",
		`{"outcome":"noCredit"}`:         "noCredit",
		`{"outcome":"already_redeemed"}`: "alreadyRedeemed",
		`{"outcome":"alreadyRedeemed"}`:  "alreadyRedeemed",
		`{"outcome":"not_ready"}`:        "notReady",
		`{"outcome":"notReady"}`:         "notReady",
		`{"outcome":"not_found"}`:        "notFound",
		`{"outcome":"notFound"}`:         "notFound",
		`{"status":"canceled"}`:          "canceled",
		`{"result":"cancelled"}`:         "canceled",
	} {
		got, ok := parseCodexConsumeOutcomePayload([]byte(raw))
		if !ok || got != want {
			t.Fatalf("parseCodexConsumeOutcomePayload(%s) = (%q, %v), want (%q, true)", raw, got, ok, want)
		}
	}
}

func TestCodexResetRoutesAccessAndMutationGuards(t *testing.T) {
	d, s, _, home := newCodexResetFixture(t)
	d.lan = true
	lanToken, err := d.lanToken()
	if err != nil {
		t.Fatal(err)
	}
	writeCodexAuthToken(t, filepath.Join(home, ".codex"), "tok-guard", "acct-guard")

	var upstreamCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"credits": []any{}})
	}))
	defer srv.Close()
	s.codexResetCreditsURL = srv.URL
	s.codexResetConsumeURL = srv.URL

	localPeer := authRequest(http.MethodGet, "/", "").RemoteAddr
	lanPeer := net.JoinHostPort(net.IPv4(192, 0, 2, 8).String(), "8888")

	// LAN viewer rejected with 404 on both GET and POST.
	for _, route := range []struct{ method, path, body string }{
		{http.MethodGet, codexResetCreditsRoute + "?slot_id=default", ""},
		{http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"c1"}`},
	} {
		for _, v := range []viewer{
			{peer: lanPeer, host: "dashboard.example", cookie: lanToken},
			{peer: lanPeer, host: "localhost:43210", cookie: lanToken},
			{peer: localPeer, host: "dashboard.example", cookie: lanToken},
		} {
			if w := serve(d, v, route.method, route.path, route.body); w.Code != http.StatusNotFound {
				t.Fatalf("LAN %s %s = %d, want 404", route.method, route.path, w.Code)
			}
		}
		// Endpoint bearer without localhost cookie rejected with 401.
		req := authRequest(route.method, route.path, route.body)
		req.Header.Set("Authorization", "Bearer "+d.endpoint.Token)
		req.Header.Set("Origin", "http://"+req.Host)
		if w := authServe(d, req); w.Code != http.StatusUnauthorized {
			t.Fatalf("endpoint bearer %s %s = %d, want 401", route.method, route.path, w.Code)
		}
	}

	// Wrong HTTP methods return 405 with Allow header.
	wGetOnPost := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsConsumeRoute, ""))
	if wGetOnPost.Code != http.StatusMethodNotAllowed || wGetOnPost.Header().Get("Allow") != http.MethodPost {
		t.Fatalf("GET on consume: status=%d allow=%q", wGetOnPost.Code, wGetOnPost.Header().Get("Allow"))
	}
	wPostOnGet := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsRoute+"?slot_id=default", "{}"))
	if wPostOnGet.Code != http.StatusMethodNotAllowed || wPostOnGet.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("POST on get: status=%d allow=%q", wPostOnGet.Code, wPostOnGet.Header().Get("Allow"))
	}

	// Strict POST origin / fetch-metadata checks.
	for _, tc := range []struct {
		name    string
		origins []string
		site    string
	}{
		{"missing-origin", nil, ""},
		{"opaque-origin", []string{"null"}, ""},
		{"foreign-origin", []string{"https://evil.example"}, ""},
		{"duplicate-origin", []string{"http://localhost:43210", "http://localhost:43210"}, ""},
		{"cross-site-fetch", []string{"http://localhost:43210"}, "cross-site"},
		{"same-site-fetch", []string{"http://localhost:43210"}, "same-site"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := authRequest(http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"c1"}`)
			req.AddCookie(authCookie(t, d))
			for _, o := range tc.origins {
				req.Header.Add("Origin", o)
			}
			if tc.site != "" {
				req.Header.Set("Sec-Fetch-Site", tc.site)
			}
			if w := authServe(d, req); w.Code != http.StatusForbidden {
				t.Fatalf("%s status=%d, want 403", tc.name, w.Code)
			}
		})
	}

	// Body validation checks on POST.
	for _, tc := range []struct {
		name, body string
		want       int
	}{
		{"unknown-field", `{"slot_id":"default","credit_id":"c1","extra":1}`, http.StatusBadRequest},
		{"trailing-json", `{"slot_id":"default","credit_id":"c1"} {}`, http.StatusBadRequest},
		{"empty-slot", `{"slot_id":"","credit_id":"c1"}`, http.StatusBadRequest},
		{"empty-credit", `{"slot_id":"default","credit_id":""}`, http.StatusBadRequest},
		{"unknown-slot", `{"slot_id":"missing","credit_id":"c1"}`, http.StatusNotFound},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, tc.body))
			if w.Code != tc.want {
				t.Fatalf("%s status=%d, want %d body=%s", tc.name, w.Code, tc.want, w.Body.String())
			}
		})
	}

	// GET refresh=1 guard: prime cache first, then check untrusted vs trusted refresh.
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default", "")); w.Code != http.StatusOK {
		t.Fatalf("prime GET status=%d", w.Code)
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("expected 1 upstream call on prime, got %d", upstreamCalls.Load())
	}
	// Untrusted refresh=1 without Origin / Sec-Fetch-Site / X-WS-Usage-Refresh stays cached.
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")); w.Code != http.StatusOK {
		t.Fatalf("untrusted refresh status=%d", w.Code)
	}
	if upstreamCalls.Load() != 1 {
		t.Fatalf("untrusted refresh=1 hit upstream: %d", upstreamCalls.Load())
	}
	// Cross-site refresh=1 with X-WS-Usage-Refresh is still refused.
	crossReq := authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")
	crossReq.Header.Set("Sec-Fetch-Site", "cross-site")
	crossReq.Header.Set("X-WS-Usage-Refresh", "1")
	_ = authServe(d, crossReq)
	if upstreamCalls.Load() != 1 {
		t.Fatalf("cross-site refresh=1 hit upstream")
	}
	// Trusted refresh=1 with X-WS-Usage-Refresh: 1 refreshes immediately.
	okReq := authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")
	okReq.Header.Set("X-WS-Usage-Refresh", "1")
	if w := authServe(d, okReq); w.Code != http.StatusOK || upstreamCalls.Load() != 2 {
		t.Fatalf("trusted refresh=1 failed: code=%d calls=%d", w.Code, upstreamCalls.Load())
	}
}

func TestCodexResetDedupeIdempotencyAndIdentityRevalidation(t *testing.T) {
	d, s, _, home := newCodexResetFixture(t)
	writeCodexAuthToken(t, filepath.Join(home, ".codex"), "tok-idemp", "acct-A")

	var getCalls, postCalls atomic.Int32
	var seenReqIDs []string
	var reqMu sync.Mutex
	started := make(chan struct{})
	release := make(chan struct{})
	var failFirstPost atomic.Bool
	failFirstPost.Store(true)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/credits" {
			getCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"available_count": 1,
				"credits":         []map[string]any{{"credit_id": "cred-1", "status": "available"}},
			})
			return
		}
		if r.URL.Path == "/consume" {
			n := postCalls.Add(1)
			var payload struct {
				CreditID        string `json:"credit_id"`
				RedeemRequestID string `json:"redeem_request_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&payload)
			reqMu.Lock()
			seenReqIDs = append(seenReqIDs, payload.RedeemRequestID)
			reqMu.Unlock()
			if n == 1 {
				// First call fails transiently with 503 to verify idempotent UUID reuse on retry.
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, "upstream temporary error")
				return
			}
			if n == 2 {
				close(started)
				<-release
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"outcome": "redeemed"})
			return
		}
		// /usage
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plan_type":  "pro",
			"rate_limit": map[string]any{"primary_window": map[string]any{"used_percent": 0.0, "limit_window_seconds": 18000, "reset_at": 2100000000}},
		})
	}))
	defer srv.Close()
	s.codexResetCreditsURL = srv.URL + "/credits"
	s.codexResetConsumeURL = srv.URL + "/consume"
	s.usageURL = srv.URL + "/usage"

	// 1. POST /consume without prior bound GET must fail closed before upstream.
	wUnbound := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`))
	if wUnbound.Code != http.StatusConflict || !strings.Contains(wUnbound.Body.String(), "reset_credits_not_loaded") || postCalls.Load() != 0 {
		t.Fatalf("unbound consume unexpected: code=%d body=%s posts=%d", wUnbound.Code, wUnbound.Body.String(), postCalls.Load())
	}

	// 2. Prime GET (binds identity & credit membership), then reject unknown credit_id.
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default", "")); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if getCalls.Load() != 1 {
		t.Fatalf("getCalls=%d, want 1", getCalls.Load())
	}
	wMissingCredit := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-unknown"}`))
	if wMissingCredit.Code != http.StatusNotFound || !strings.Contains(wMissingCredit.Body.String(), "credit_not_found") || postCalls.Load() != 0 {
		t.Fatalf("missing credit unexpected: code=%d body=%s posts=%d", wMissingCredit.Code, wMissingCredit.Body.String(), postCalls.Load())
	}

	// 3. Transient 503 failure returns 502 and retains UUIDv4 for retry.
	w1 := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`))
	if w1.Code != http.StatusBadGateway {
		t.Fatalf("transient error status=%d, want 502 body=%s", w1.Code, w1.Body.String())
	}

	// 4. Concurrent retries on same (slot_id, credit_id): 1 hits upstream with same UUIDv4,
	// while all 4 overlapping contenders receive 409 before the in-flight request releases.
	var wgFirst, wgOverlap sync.WaitGroup
	codes := make([]int, 5)
	wgFirst.Add(1)
	go func() {
		defer wgFirst.Done()
		w := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`))
		codes[0] = w.Code
	}()
	<-started
	for i := 1; i < 5; i++ {
		wgOverlap.Add(1)
		go func(idx int) {
			defer wgOverlap.Done()
			w := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`))
			codes[idx] = w.Code
		}(i)
	}
	wgOverlap.Wait()
	close(release)
	wgFirst.Wait()

	if postCalls.Load() != 2 {
		t.Fatalf("concurrent double-submit triggered %d upstream POSTs, want 2 (1 failed + 1 succeeded)", postCalls.Load())
	}
	okCount, conflictCount := 0, 0
	for _, c := range codes {
		switch c {
		case http.StatusOK:
			okCount++
		case http.StatusConflict:
			conflictCount++
		default:
			t.Fatalf("unexpected concurrent consume status: %d", c)
		}
	}
	if okCount != 1 || conflictCount != 4 {
		t.Fatalf("concurrent statuses=%v, want 1x200 and 4x409", codes)
	}
	reqMu.Lock()
	if len(seenReqIDs) != 2 || !uuidV4Pattern.MatchString(seenReqIDs[0]) || seenReqIDs[0] != seenReqIDs[1] {
		t.Fatalf("redeem_request_id not propagated idempotently as UUIDv4: %v", seenReqIDs)
	}
	reqMu.Unlock()

	// 4. Identity binding: read under acct-A, swap auth.json to acct-B + invalidateSlots,
	// and verify consume refuses with 409 credential_changed instead of silently rebinding.
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	writeCodexAuthToken(t, filepath.Join(home, ".codex"), "tok-new", "acct-B")
	s.invalidateSlots()

	postsBeforeSwap := postCalls.Load()
	wSwap := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`))
	if wSwap.Code != http.StatusConflict || !strings.Contains(wSwap.Body.String(), "credential_changed") {
		t.Fatalf("expected 409 credential_changed after auth swap, got %d %s", wSwap.Code, wSwap.Body.String())
	}
	if postCalls.Load() != postsBeforeSwap {
		t.Fatalf("credential_changed still called upstream POST")
	}
	// Refreshing GET rebinds identity to acct-B, allowing consume afterwards.
	reqRefresh := authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")
	reqRefresh.Header.Set("X-WS-Usage-Refresh", "1")
	if w := authServe(d, reqRefresh); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if w := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-1"}`)); w.Code != http.StatusOK {
		t.Fatalf("consume after rebind GET failed: %d %s", w.Code, w.Body.String())
	}
}

func TestCodexResetConsumeBypasses5sDebounceForActiveAndInactiveSlots(t *testing.T) {
	d, s, slots, home := newCodexResetFixture(t)
	workDir := filepath.Join(t.TempDir(), "codex-work")
	writeCodexAuthToken(t, filepath.Join(home, ".codex"), "tok-def", "acct-def")
	writeCodexAuthToken(t, workDir, "tok-work", "acct-work")
	if _, err := slots.AddSlot(wscred.AccountSlot{ID: "work", Harness: "codex", Label: "Work", ConfigDir: workDir}); err != nil {
		t.Fatal(err)
	}
	s.seedSlots()

	now := time.Now()
	resetFuture := now.Add(2 * time.Hour).Unix()
	var defUsagePct, workUsagePct atomic.Int32
	defUsagePct.Store(95)
	workUsagePct.Store(88)
	var usageCalls atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/usage":
			usageCalls.Add(1)
			pct := float64(defUsagePct.Load())
			if r.Header.Get("ChatGPT-Account-Id") == "acct-work" {
				pct = float64(workUsagePct.Load())
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"plan_type": "pro",
				"rate_limit": map[string]any{
					"primary_window": map[string]any{"used_percent": pct, "limit_window_seconds": 18000, "reset_at": resetFuture},
				},
			})
		case "/credits":
			if r.Header.Get("ChatGPT-Account-Id") == "acct-work" {
				_ = json.NewEncoder(w).Encode(map[string]any{"available_count": 1, "credits": []map[string]any{{"credit_id": "c-work", "status": "available"}}})
			} else {
				_ = json.NewEncoder(w).Encode(map[string]any{"available_count": 1, "credits": []map[string]any{{"credit_id": "c-def", "status": "available"}}})
			}
		case "/consume":
			if r.Header.Get("ChatGPT-Account-Id") == "acct-work" {
				workUsagePct.Store(0)
			} else {
				defUsagePct.Store(0)
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"outcome": "redeemed"})
		}
	}))
	defer srv.Close()
	s.usageURL = srv.URL + "/usage"
	s.codexResetCreditsURL = srv.URL + "/credits"
	s.codexResetConsumeURL = srv.URL + "/consume"

	// Populate active "default" at 95% and mark lastQuery = now (inside 5s debounce).
	s.query(context.Background(), true)
	if usageCalls.Load() != 1 {
		t.Fatalf("initial query calls=%d", usageCalls.Load())
	}
	// Verify /rail/usage?refresh=1 is debounced within 5s.
	reqDebounced := authedCodexRequest(t, d, http.MethodGet, "/rail/usage?history=1&refresh=1", "")
	reqDebounced.Header.Set("X-WS-Usage-Refresh", "1")
	_ = authServe(d, reqDebounced)
	s.probes.Wait()
	if usageCalls.Load() != 1 {
		t.Fatalf("expected 5s debounce to block /rail/usage?refresh=1, calls=%d", usageCalls.Load())
	}

	// Prime GET for both slots so consume identity & credit membership are bound.
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default", "")); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	if w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=work", "")); w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}

	// Consume on active "default": MUST bypass 5s debounce and return 0% in usage.
	wActive := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"c-def"}`))
	if wActive.Code != http.StatusOK {
		t.Fatalf("active consume failed: %d %s", wActive.Code, wActive.Body.String())
	}
	if usageCalls.Load() != 2 {
		t.Fatalf("active consume did not bypass 5s debounce: usageCalls=%d", usageCalls.Load())
	}
	var activeOut struct {
		Outcome string `json:"outcome"`
		Usage   struct {
			Entries []planUsageEntry `json:"entries"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(wActive.Body.Bytes(), &activeOut); err != nil {
		t.Fatal(err)
	}
	if activeOut.Outcome != "redeemed" || len(activeOut.Usage.Entries) == 0 || activeOut.Usage.Entries[0].Windows[0].Percent != 0 {
		t.Fatalf("active consume usage not updated to 0%%: %+v", activeOut)
	}

	// Consume on inactive "work": MUST reprobe "work" bypassing 5s debounce and update slotPreviews.
	wWork := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"work","credit_id":"c-work"}`))
	if wWork.Code != http.StatusOK {
		t.Fatalf("inactive consume failed: %d %s", wWork.Code, wWork.Body.String())
	}
	if usageCalls.Load() != 3 {
		t.Fatalf("inactive consume did not reprobe usage: usageCalls=%d", usageCalls.Load())
	}
	var workOut struct {
		Usage struct {
			SlotPreviews map[string]map[string]planUsageSlotPreview `json:"slotPreviews"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(wWork.Body.Bytes(), &workOut); err != nil {
		t.Fatal(err)
	}
	prev, ok := workOut.Usage.SlotPreviews["codex"]["work"]
	if !ok || len(prev.Windows) == 0 || prev.Windows[0].Percent != 0 {
		t.Fatalf("inactive slotPreviews not updated to 0%%: %+v", workOut.Usage.SlotPreviews)
	}
}

func TestCodexResetNoSecretLeakageAndRAMOnlyStorage(t *testing.T) {
	ctx := context.Background()
	d := authFixture(t)
	metaDir := filepath.Join(t.TempDir(), "dashboard")
	home := t.TempDir()
	meta, snap := openMetaForUsageSlotsTest(t, metaDir)
	s, err := newPlanUsageStoreFromMeta(metaDir, home, func(string) string { return "" }, meta, snap)
	if err != nil {
		t.Fatal(err)
	}
	defer s.close(ctx)
	d.dir = metaDir
	d.planUsage = s

	const accessSecret = "tok9"
	const accountSecret = "ac9"
	const refreshSecret = "rf9"
	usageWrite(t, filepath.Join(home, ".codex", "auth.json"), fmt.Sprintf(`{
		"auth_mode":"chatgpt",
		"tokens":{"access_token":%q,"account_id":%q,"refresh_token":%q}
	}`, accessSecret, accountSecret, refreshSecret))

	// Redirect trap must never receive Authorization or ChatGPT-Account-Id.
	var redirectHit atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirectHit.Add(1)
	}))
	defer dest.Close()

	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch mode.Load() {
		case 0:
			// Malicious upstream echoes secrets in fields and unexpected tokens.
			_ = json.NewEncoder(w).Encode(map[string]any{
				"available_count": 1,
				"access_token":    accessSecret,
				"account_id":      accountSecret,
				"credits": []map[string]any{{
					"credit_id":     "cred-" + accountSecret,
					"status":        "available",
					"title":         "Title with " + accessSecret,
					"description":   "Desc with " + accountSecret,
					"reset_type":    "Type " + accessSecret,
					"windows_reset": []string{"five_hour", accessSecret},
				}},
			})
		case 1:
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, "raw-error-"+accessSecret+"-"+accountSecret+"-"+refreshSecret)
		case 2:
			http.Redirect(w, r, dest.URL, http.StatusTemporaryRedirect)
		}
	}))
	defer srv.Close()
	s.codexResetCreditsURL = srv.URL
	s.codexResetConsumeURL = srv.URL

	// 1. Malicious upstream payload redacted and never leaked.
	w := authServe(d, authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default", ""))
	if w.Code != http.StatusOK {
		t.Fatal(w.Code)
	}
	for _, secret := range []string{accessSecret, accountSecret, refreshSecret} {
		if bytes.Contains(w.Body.Bytes(), []byte(secret)) {
			t.Fatalf("secret %q leaked in GET response: %s", secret, w.Body.String())
		}
	}

	// Verify /rail/usage carries optional codex_reset_credits summary from RAM only,
	// and wsmeta / plan-usage.json do NOT persist reset credits.
	wUsage := authServe(d, authedCodexRequest(t, d, http.MethodGet, "/rail/usage", ""))
	if !strings.Contains(wUsage.Body.String(), `"codex_reset_credits"`) {
		t.Fatalf("expected optional codex_reset_credits summary in /rail/usage: %s", wUsage.Body.String())
	}
	afterSnap, err := meta.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range afterSnap.LatestUsage[wsmeta.UsageSourcePlan].Entries {
		if strings.Contains(string(entry.Body), "cred-") || strings.Contains(string(entry.Body), "codex_reset_credits") {
			t.Fatalf("reset credits leaked into wsmeta persistence: %s", entry.Body)
		}
	}
	if _, err := os.Stat(filepath.Join(metaDir, planUsageCache)); !os.IsNotExist(err) {
		t.Fatalf("reset credits unexpectedly wrote plan-usage.json")
	}

	// 2. Non-200 error body containing secrets never leaks in consume or GET.
	// Keep a bound credit first so POST /consume reaches upstream on mode=1.
	mode.Store(1)
	req500 := authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")
	req500.Header.Set("X-WS-Usage-Refresh", "1")
	w500 := authServe(d, req500)
	wConsume500 := authServe(d, authedCodexRequest(t, d, http.MethodPost, codexResetCreditsConsumeRoute, `{"slot_id":"default","credit_id":"cred-[redacted]"}`))
	for _, raw := range [][]byte{w500.Body.Bytes(), wConsume500.Body.Bytes()} {
		for _, secret := range []string{accessSecret, accountSecret, refreshSecret, "raw-error-"} {
			if bytes.Contains(raw, []byte(secret)) {
				t.Fatalf("error secret %q leaked: %s", secret, raw)
			}
		}
	}

	// 3. Redirect never forwards credentials.
	mode.Store(2)
	reqRedir := authedCodexRequest(t, d, http.MethodGet, codexResetCreditsRoute+"?slot_id=default&refresh=1", "")
	reqRedir.Header.Set("X-WS-Usage-Refresh", "1")
	wRedir := authServe(d, reqRedir)
	if redirectHit.Load() != 0 || !strings.Contains(wRedir.Body.String(), `"unavailable"`) {
		t.Fatalf("redirect forwarded credentials or failed to return unavailable: hits=%d body=%s", redirectHit.Load(), wRedir.Body.String())
	}
}

func TestCodexResetConcurrentGetCoalescing(t *testing.T) {
	s := usageTestStore(t)
	defer s.close(context.Background())
	writeCodexAuthToken(t, filepath.Join(s.home, ".codex"), "tok-coal", "acct-coal")

	var calls atomic.Int32
	started := make(chan struct{})
	release := make(chan struct{})
	s.client.Transport = usageRoundTrip(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(`{"available_count":1,"credits":[{"credit_id":"c1","status":"available"}]}`)),
		}, nil
	})

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		_, _ = s.getCodexResetCredits(context.Background(), wscred.DefaultAccountSlotID, false)
	}()
	<-started
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := s.getCodexResetCredits(context.Background(), wscred.DefaultAccountSlotID, false)
			if err != nil || resp.AvailableCount != 1 {
				t.Errorf("coalesced GET failed: %+v %v", resp, err)
			}
		}()
	}
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("expected 1 coalesced upstream GET, got %d", calls.Load())
	}

	// beginClose must guard probes.Add cleanly without panicking or hitting upstream.
	s.beginClose()
	s.waitClose(context.Background())
	closedResp, err := s.getCodexResetCredits(context.Background(), wscred.DefaultAccountSlotID, true)
	if err != nil || closedResp.ErrorCode != "unavailable" || calls.Load() != 1 {
		t.Fatalf("closed getCodexResetCredits unexpected: %+v err=%v calls=%d", closedResp, err, calls.Load())
	}
}
