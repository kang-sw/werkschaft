package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsext"
)

func TestExtensionWebhookAndOAuthIngressGuardsAndRouting(t *testing.T) {
	requirePython3InDashboardTest(t)

	zipBytes := makePhase3MarketplaceZip(t)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer tlsSrv.Close()

	d, baseURL, cookieVal := startExtensionTestDaemon(t, false, "")
	d.extFetch.http = &companionFetcher{
		refuse: func(netip.Addr) bool { return false },
		tls:    tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig,
	}
	sourceURL := tlsSrv.URL + "/market.zip"
	writeGlobalExtensionSources(t, d.companionOptions(), sourceURL)

	// Install hook-ext, nohook-ext, and hook-ext-2 with trust_consent: true.
	resp, raw := doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/sources/install", baseURL, cookieVal, map[string]any{
		"source":        sourceURL,
		"ids":           []string{"hook-ext", "nohook-ext", "hook-ext-2"},
		"trust_consent": true,
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("install status = %d, body = %s", resp.StatusCode, string(raw))
	}

	// Mint webhook secret for hook-ext (initially disabled).
	resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/webhook-secret", baseURL, cookieVal, map[string]any{
		"action": "ensure",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("webhook-secret ensure status = %d, body = %s", resp.StatusCode, string(raw))
	}
	var secretResp struct {
		Secret     string `json:"secret"`
		WebhookURL string `json:"webhook_url"`
	}
	if err := json.Unmarshal(raw, &secretResp); err != nil || len(secretResp.Secret) != 64 {
		t.Fatalf("unexpected webhook-secret response: %s", string(raw))
	}

	// Verify GET /api/extensions NEVER leaks the raw webhook secret.
	resp, ovRaw := doAuthJSON(t, http.MethodGet, baseURL+"/api/extensions", "", cookieVal, nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d", resp.StatusCode)
	}
	if strings.Contains(string(ovRaw), secretResp.Secret) {
		t.Fatalf("GET /api/extensions leaked raw webhook secret")
	}

	// Disabled plugin must refuse webhook and OAuth callback.
	hookEndpoint := baseURL + "/api/ext/hook-ext/webhook/" + secretResp.Secret + "/events/push?src=test"
	req, _ := http.NewRequest(http.MethodPost, hookEndpoint, strings.NewReader("hello"))
	wResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("disabled webhook post: %v", err)
	}
	wResp.Body.Close()
	if wResp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled plugin webhook status = %d, want 403", wResp.StatusCode)
	}

	oauthEndpoint := baseURL + "/api/ext/hook-ext/oauth/callback?code=good-code&state=st-99"
	oResp, err := http.Get(oauthEndpoint)
	if err != nil {
		t.Fatalf("disabled oauth callback: %v", err)
	}
	oResp.Body.Close()
	if oResp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled plugin oauth callback status = %d, want 403", oResp.StatusCode)
	}

	// Enable plugins.
	for _, id := range []string{"hook-ext", "nohook-ext", "hook-ext-2"} {
		resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/"+id+"/enable", baseURL, cookieVal, map[string]any{"enabled": true})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("enable %s status = %d, body = %s", id, resp.StatusCode, string(raw))
		}
	}

	// 1. Valid UTF-8 POST arrives byte-identical as body_text, strips Cookie header, strips Set-Cookie response.
	utf8Payload := "line1\n  exact-bytes-\u2603-\xed\x95\x9c\xea\xb8\x80  \r\n"
	req, _ = http.NewRequest(http.MethodPost, hookEndpoint, strings.NewReader(utf8Payload))
	req.Header.Set("Content-Type", "text/plain; charset=utf-8")
	req.Header.Set("X-Hook-Sig", "sha256=abc")
	req.AddCookie(&http.Cookie{Name: localhostCookieName, Value: cookieVal})
	wResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("utf8 webhook post: %v", err)
	}
	wBody, _ := io.ReadAll(wResp.Body)
	wResp.Body.Close()
	if wResp.StatusCode != http.StatusCreated {
		t.Fatalf("utf8 webhook status = %d, body = %s", wResp.StatusCode, string(wBody))
	}
	if wResp.Header.Get("Set-Cookie") != "" {
		t.Fatalf("Set-Cookie header was not stripped from webhook response")
	}
	if !strings.Contains(wResp.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("webhook response missing sandbox CSP: %q", wResp.Header.Get("Content-Security-Policy"))
	}
	if wResp.Header.Get("X-Adapter-Echo") != "ok" {
		t.Fatalf("X-Adapter-Echo = %q, want ok", wResp.Header.Get("X-Adapter-Echo"))
	}
	var echo struct {
		Method          string  `json:"method"`
		Path            string  `json:"path"`
		Query           string  `json:"query"`
		HasBodyText     bool    `json:"has_body_text"`
		BodyText        *string `json:"body_text"`
		BodyBlobID      string  `json:"body_blob_id"`
		HasCookieHeader bool    `json:"has_cookie_header"`
		XSig            string  `json:"x_sig"`
	}
	if err := json.Unmarshal(wBody, &echo); err != nil {
		t.Fatalf("decode echo: %v (body=%s)", err, string(wBody))
	}
	if echo.Method != "POST" || echo.Path != "/events/push" || echo.Query != "src=test" || !echo.HasBodyText || echo.BodyText == nil || *echo.BodyText != utf8Payload || echo.BodyBlobID != "" || echo.HasCookieHeader || echo.XSig != "sha256=abc" {
		t.Fatalf("unexpected UTF-8 webhook echo: %+v", echo)
	}

	// 2. Valid non-UTF-8 binary PUT is staged as Type 5 body_blob_id (no inline base64).
	binPayload := []byte{0xff, 0xfe, 0x00, 0x80, 0x81, 0x82, 0xc3, 0x28}
	req, _ = http.NewRequest(http.MethodPut, hookEndpoint, bytes.NewReader(binPayload))
	req.Header.Set("Content-Type", "application/octet-stream")
	wResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("binary webhook put: %v", err)
	}
	wBody, _ = io.ReadAll(wResp.Body)
	wResp.Body.Close()
	if wResp.StatusCode != http.StatusCreated {
		t.Fatalf("binary webhook status = %d, body = %s", wResp.StatusCode, string(wBody))
	}
	echo = struct {
		Method          string  `json:"method"`
		Path            string  `json:"path"`
		Query           string  `json:"query"`
		HasBodyText     bool    `json:"has_body_text"`
		BodyText        *string `json:"body_text"`
		BodyBlobID      string  `json:"body_blob_id"`
		HasCookieHeader bool    `json:"has_cookie_header"`
		XSig            string  `json:"x_sig"`
	}{}
	if err := json.Unmarshal(wBody, &echo); err != nil {
		t.Fatalf("decode binary echo: %v", err)
	}
	if echo.Method != "PUT" || echo.HasBodyText || wsext.ValidateBlobID(echo.BodyBlobID) != nil {
		t.Fatalf("binary webhook should arrive via valid opaque body_blob_id, got %+v", echo)
	}
	// Transient binary webhook input blob must be cleaned up after ext/http_request returns.
	if _, _, err := d.ExtBlobs().OpenBlob(context.Background(), "hook-ext", echo.BodyBlobID); err == nil {
		t.Fatalf("transient binary webhook blob %s was not cleaned up after request completion", echo.BodyBlobID)
	}

	// 3. GET and DELETE are refused with 405.
	for _, m := range []string{http.MethodGet, http.MethodDelete} {
		req, _ = http.NewRequest(m, hookEndpoint, nil)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s webhook: %v", m, err)
		}
		r.Body.Close()
		if r.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("%s webhook status = %d, want 405", m, r.StatusCode)
		}
	}

	// 4. Exact 1 MiB body succeeds (201); 1 MiB + 1 byte is refused with 413.
	exactMax := bytes.Repeat([]byte("b"), 1<<20)
	req, _ = http.NewRequest(http.MethodPost, hookEndpoint, bytes.NewReader(exactMax))
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("exact 1 MiB webhook: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("exact 1 MiB webhook status = %d, want 201", r.StatusCode)
	}

	oversize := bytes.Repeat([]byte("a"), (1<<20)+1)
	req, _ = http.NewRequest(http.MethodPost, hookEndpoint, bytes.NewReader(oversize))
	r, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("oversize webhook: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversize webhook status = %d, want 413", r.StatusCode)
	}

	// 5. Wrong secret is refused with 403.
	wrongURL := baseURL + "/api/ext/hook-ext/webhook/" + strings.Repeat("0", 64) + "/events"
	r, err = http.Post(wrongURL, "text/plain", strings.NewReader("hi"))
	if err != nil {
		t.Fatalf("wrong secret: %v", err)
	}
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("wrong secret status = %d, want 403", r.StatusCode)
	}

	// 6. Secret rotation invalidates old secret and activates new secret.
	resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext/webhook-secret", baseURL, cookieVal, map[string]any{
		"action": "rotate",
	})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rotate status = %d, body = %s", resp.StatusCode, string(raw))
	}
	var rotated struct {
		Secret string `json:"secret"`
	}
	_ = json.Unmarshal(raw, &rotated)
	if rotated.Secret == "" || rotated.Secret == secretResp.Secret {
		t.Fatalf("rotated secret did not change")
	}
	r, _ = http.Post(hookEndpoint, "text/plain", strings.NewReader("old"))
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("old rotated-out secret status = %d, want 403", r.StatusCode)
	}
	newHookEndpoint := baseURL + "/api/ext/hook-ext/webhook/" + rotated.Secret + "/ok"
	r, _ = http.Post(newHookEndpoint, "text/plain", strings.NewReader("new"))
	r.Body.Close()
	if r.StatusCode != http.StatusCreated {
		t.Fatalf("new rotated secret status = %d, want 201", r.StatusCode)
	}

	// 7. Plugin without webhook_ingress: true is refused (both secret endpoint and webhook route).
	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/nohook-ext/webhook-secret", baseURL, cookieVal, map[string]any{"action": "ensure"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("nohook-ext webhook-secret status = %d, want 403", resp.StatusCode)
	}
	nohookURL := baseURL + "/api/ext/nohook-ext/webhook/" + rotated.Secret + "/events"
	r, _ = http.Post(nohookURL, "text/plain", strings.NewReader("hi"))
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("nohook-ext webhook status = %d, want 403", r.StatusCode)
	}

	// 7b. Cross-plugin secret isolation: hook-ext's secret must NOT authenticate hook-ext-2 (even though hook-ext-2 also declares webhook_ingress: true).
	resp, _ = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/hook-ext-2/webhook-secret", baseURL, cookieVal, map[string]any{"action": "ensure"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("hook-ext-2 webhook-secret status = %d, want 200", resp.StatusCode)
	}
	crossPluginURL := baseURL + "/api/ext/hook-ext-2/webhook/" + rotated.Secret + "/events"
	r, _ = http.Post(crossPluginURL, "text/plain", strings.NewReader("cross"))
	r.Body.Close()
	if r.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-plugin webhook secret status = %d, want 403", r.StatusCode)
	}

	// 8. Non-loopback requests return 404 in BOTH loopback mode and LAN mode!
	h := d.Handler()
	for _, path := range []string{
		"/api/ext/hook-ext/webhook/" + rotated.Secret + "/events",
		"/api/ext/hook-ext/oauth/callback?code=good-code&state=st-99",
	} {
		// Non-loopback Host in loopback mode -> 404 (not 403).
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "http://evil.example.com"+path, strings.NewReader("x"))
		if strings.Contains(path, "oauth") {
			req.Method = http.MethodGet
		}
		req.RemoteAddr = "127.0.0.1:54321"
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("loopback mode non-loopback Host %s status = %d, want 404", path, rec.Code)
		}

		// Non-loopback RemoteAddr -> 404.
		rec = httptest.NewRecorder()
		req = httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8080"+path, strings.NewReader("x"))
		if strings.Contains(path, "oauth") {
			req.Method = http.MethodGet
		}
		req.RemoteAddr = "192.168.1.55:54321"
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("loopback mode non-loopback RemoteAddr %s status = %d, want 404", path, rec.Code)
		}
	}

	// Also verify a LAN-mode daemon returns 404 (not 401) to EVERY non-loopback ingress combination!
	lanDaemon, _, _ := startExtensionTestDaemon(t, true, "")
	lanHandler := lanDaemon.Handler()
	for _, tc := range []struct{ method, host, remote, path string }{
		{http.MethodPost, "192.168.1.10:8080", "192.168.1.99:40000", "/api/ext/hook-ext/webhook/deadbeef/events"},
		{http.MethodPost, "192.168.1.10:8080", "127.0.0.1:40000", "/api/ext/hook-ext/webhook/deadbeef/events"},
		{http.MethodPost, "127.0.0.1:8080", "192.168.1.99:40000", "/api/ext/hook-ext/webhook/deadbeef/events"},
		{http.MethodGet, "192.168.1.10:8080", "192.168.1.99:40000", "/api/ext/hook-ext/oauth/callback?code=abc"},
		{http.MethodGet, "192.168.1.10:8080", "127.0.0.1:40000", "/api/ext/hook-ext/oauth/callback?code=abc"},
		{http.MethodGet, "127.0.0.1:8080", "192.168.1.99:40000", "/api/ext/hook-ext/oauth/callback?code=abc"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, strings.NewReader("x"))
		req.RemoteAddr = tc.remote
		lanHandler.ServeHTTP(rec, req)
		if rec.Code != http.StatusNotFound {
			t.Fatalf("LAN mode non-loopback host=%s remote=%s %s %s status = %d, want 404", tc.host, tc.remote, tc.method, tc.path, rec.Code)
		}
	}

	// 9. Loopback OAuth callback routes to hook-ext only and updates auth state.
	// Put both plugins into reauth_required first so we prove ONLY hook-ext
	// transitions back to authenticated on hook-ext's OAuth callback.
	for _, id := range []string{"hook-ext", "nohook-ext"} {
		resp, raw = doAuthJSON(t, http.MethodPost, baseURL+"/api/extensions/"+id+"/test-connection", baseURL, cookieVal, map[string]any{})
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("test-connection %s status = %d, body = %s", id, resp.StatusCode, string(raw))
		}
	}
	req, _ = http.NewRequest(http.MethodGet, oauthEndpoint, nil)
	req.Header.Set("Accept", "application/json")
	oResp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("oauth callback: %v", err)
	}
	oBody, _ := io.ReadAll(oResp.Body)
	oResp.Body.Close()
	if oResp.StatusCode != http.StatusOK {
		t.Fatalf("oauth callback status = %d, body = %s", oResp.StatusCode, string(oBody))
	}
	var authRes wsext.AuthChallengeResult
	if err := json.Unmarshal(oBody, &authRes); err != nil || authRes.Status != wsext.AuthStatusAuthenticated {
		t.Fatalf("oauth callback result = %s, want authenticated", string(oBody))
	}
	hookSnap, _ := d.ExtSupervisor().Snapshot("hook-ext")
	nohookSnap, _ := d.ExtSupervisor().Snapshot("nohook-ext")
	if hookSnap.AuthState != wsext.AuthStateAuthenticated {
		t.Fatalf("hook-ext auth_state = %q, want authenticated", hookSnap.AuthState)
	}
	if nohookSnap.AuthState != wsext.AuthStateReauthRequired {
		t.Fatalf("nohook-ext auth_state = %q, want reauth_required (must not receive hook-ext OAuth callback)", nohookSnap.AuthState)
	}
}
