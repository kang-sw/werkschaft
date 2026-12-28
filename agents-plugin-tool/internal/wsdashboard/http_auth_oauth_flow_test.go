package wsdashboard

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wshttpauth"
	"github.com/kang-sw/devenv/internal/wsi18n"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// httpAuthOAuthForgeCall is one request the fake forge received.
type httpAuthOAuthForgeCall struct {
	method, host, path, contentType string
	authorization                   string
	form                            url.Values
}

// httpAuthOAuthForge is a fake GitHub/GitLab behind the guarded curl network.
type httpAuthOAuthForge struct {
	mu        sync.Mutex
	calls     []httpAuthOAuthForgeCall
	intervals []time.Duration
	reply     func(c httpAuthOAuthForgeCall, n int) (int, string)
}

func (p *httpAuthOAuthForge) network() curlNetwork {
	return curlFakeNetwork(func(r *http.Request) (*http.Response, error) {
		var raw []byte
		if r.Body != nil {
			raw, _ = io.ReadAll(r.Body)
		}
		form, _ := url.ParseQuery(string(raw))
		c := httpAuthOAuthForgeCall{method: r.Method, host: r.URL.Host, path: r.URL.Path, contentType: r.Header.Get("Content-Type"),
			authorization: r.Header.Get("Authorization"), form: form}
		p.mu.Lock()
		p.calls = append(p.calls, c)
		n, reply := len(p.calls), p.reply
		p.mu.Unlock()
		status, body := http.StatusInternalServerError, `{}`
		if reply != nil {
			status, body = reply(c, n)
		}
		return curlTestResponse(status, body), nil
	})
}

func (p *httpAuthOAuthForge) setReply(reply func(c httpAuthOAuthForgeCall, n int) (int, string)) {
	p.mu.Lock()
	p.reply = reply
	p.mu.Unlock()
}

func (p *httpAuthOAuthForge) snapshot() ([]httpAuthOAuthForgeCall, []time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.calls), slices.Clone(p.intervals)
}

type httpAuthOAuthFixture struct {
	*httpAuthRouteFixture
	forge *httpAuthOAuthForge
	clock *httpAuthClock
}

// newHTTPAuthOAuthFixture injects the built-in GitHub client ID (never the
// shipped value), a fake forge, a fake clock, and a device poll wait that
// records the interval and returns at once.
func newHTTPAuthOAuthFixture(t *testing.T, builtinClientID string) *httpAuthOAuthFixture {
	t.Helper()
	f := &httpAuthOAuthFixture{httpAuthRouteFixture: newHTTPAuthRouteFixture(t), forge: &httpAuthOAuthForge{}, clock: newHTTPAuthClock()}
	f.d.httpAuth.network = f.forge.network()
	m := &f.d.httpAuthOAuth
	m.now = f.clock.now
	m.clientID = func() string { return builtinClientID }
	m.wait = func(ctx context.Context, d time.Duration) error {
		f.forge.mu.Lock()
		f.forge.intervals = append(f.forge.intervals, d)
		f.forge.mu.Unlock()
		return ctx.Err()
	}
	return f
}

func (f *httpAuthOAuthFixture) start(t *testing.T, kind string, body map[string]any) httpAuthOAuthView {
	t.Helper()
	slotID, _ := body["slot_id"].(string)
	body["nonce"] = f.register(t, "", slotID).Nonce
	status, out := f.call(t, http.MethodPost, "oauth/"+kind+"/start", body)
	if status != http.StatusOK {
		t.Fatalf("%s start: %d %s", kind, status, httpAuthRouteCode(out))
	}
	return httpAuthOAuthDecodeView(t, out)
}

func (f *httpAuthOAuthFixture) startError(t *testing.T, kind string, body map[string]any, status int, code string) {
	t.Helper()
	slotID, _ := body["slot_id"].(string)
	body["nonce"] = f.register(t, "", slotID).Nonce
	f.expectError(t, "oauth/"+kind+"/start", body, status, code)
}

func httpAuthOAuthDecodeView(t *testing.T, out map[string]json.RawMessage) httpAuthOAuthView {
	t.Helper()
	raw, _ := json.Marshal(out)
	var v httpAuthOAuthView
	if err := json.Unmarshal(raw, &v); err != nil || !strings.HasPrefix(v.FlowID, "oaf_") {
		t.Fatalf("flow view = %s %v", raw, err)
	}
	return v
}

func (f *httpAuthOAuthFixture) flow(t *testing.T, id string) httpAuthOAuthView {
	t.Helper()
	status, out := f.call(t, http.MethodGet, "oauth/flows/"+id, nil)
	if status != http.StatusOK {
		t.Fatalf("flow %s: %d %s", id, status, httpAuthRouteCode(out))
	}
	return httpAuthOAuthDecodeView(t, out)
}

func (f *httpAuthOAuthFixture) waitStatus(t *testing.T, id, want string) httpAuthOAuthView {
	t.Helper()
	var v httpAuthOAuthView
	wstestutil.Wait(t, "flow "+want, func() (bool, string) {
		v = f.flow(t, id)
		return v.Status == want, v.Status
	})
	return v
}

// local serves a dashboard-local request without the JSON checks.
func (f *httpAuthOAuthFixture) local(method, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "http://"+httpAuthRouteHostPort+path, nil)
	req.RemoteAddr, req.Host = "127.0.0.1:50123", httpAuthRouteHostPort
	w := httptest.NewRecorder()
	f.d.handleHTTPAuth(w, req)
	return w
}

// authorize follows a pending PKCE flow's authorize redirect and returns the
// provider sign-in URL's query.
func (f *httpAuthOAuthFixture) authorize(t *testing.T, v httpAuthOAuthView) url.Values {
	t.Helper()
	w := f.local(http.MethodGet, v.AuthorizePath)
	if w.Code != http.StatusSeeOther || w.Header().Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("authorize: %d %v", w.Code, w.Header())
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil || loc.Scheme != "https" || loc.Host != v.GitHost || loc.Path != "/oauth/authorize" {
		t.Fatalf("authorize location = %v %v", loc, err)
	}
	return loc.Query()
}

// guarded sends a cookie-less request through the daemon's real listener and
// access guard.
func (f *httpAuthOAuthFixture) guarded(t *testing.T, method, pathQuery string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, strings.TrimSuffix(f.base, "/")+pathQuery, nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	return resp, string(body)
}

func httpAuthOAuthCallbackQuery(state, code string) string {
	return httpAuthOAuthCallbackPath + "?" + url.Values{"state": {state}, "code": {code}}.Encode()
}

func TestHTTPAuthOAuthEmptyBuiltinClientDisablesOnlyGitHubDevice(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "")
	block := make(chan struct{})
	f.d.httpAuthOAuth.wait = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-block:
			return nil
		}
	}
	defer close(block)

	status, out := f.call(t, http.MethodGet, "oauth/config", nil)
	var device bool
	var reason, callback string
	_ = json.Unmarshal(out["github_com_device"], &device)
	_ = json.Unmarshal(out["github_com_device_reason"], &reason)
	_ = json.Unmarshal(out["callback_url"], &callback)
	if status != http.StatusOK || device || reason != "github_oauth_app_unconfigured" || callback != "http://127.0.0.1:1"+httpAuthOAuthCallbackPath {
		t.Fatalf("config: %d %v %q %q", status, device, reason, callback)
	}

	f.startError(t, "device", map[string]any{"git_host": "github.com"}, http.StatusConflict, "github_oauth_app_unconfigured")
	f.startError(t, "device", map[string]any{"git_host": "github.com", "client_id": "owner-app"}, http.StatusBadRequest, "client_id_not_allowed")
	f.startError(t, "device", map[string]any{"git_host": "ghe.example.test"}, http.StatusBadRequest, "client_id_required")
	f.startError(t, "device", map[string]any{"git_host": "ghe.example.test", "client_id": "ghe-app", "scopes": []string{"admin:org"}}, http.StatusBadRequest, "invalid_scope")
	f.startError(t, "device", map[string]any{"git_host": "https://ghe.example.test/x", "client_id": "ghe-app"}, http.StatusBadRequest, "invalid_git_host")
	if calls, _ := f.forge.snapshot(); len(calls) != 0 {
		t.Fatalf("refused starts reached the forge: %+v", calls)
	}

	// GitHub Enterprise with an owner-supplied client ID stays available.
	deviceCode := f.secret(t)
	f.forge.setReply(func(c httpAuthOAuthForgeCall, _ int) (int, string) {
		return http.StatusOK, `{"device_code":"` + deviceCode + `","user_code":"WDJB-MJHT","verification_uri":"https://evil.example.test/","expires_in":900,"interval":7}`
	})
	v := f.start(t, "device", map[string]any{"git_host": "ghe.example.test", "client_id": "ghe-app"})
	if v.Status != httpAuthOAuthPending || v.Method != wshttpauth.Device || v.Provider != wshttpauth.ForgeGitHub ||
		v.UserCode != "WDJB-MJHT" || v.VerificationURI != "https://ghe.example.test/login/device" || v.Interval != 7 || v.AuthorizePath != "" {
		t.Fatalf("GHE view = %+v", v)
	}
	calls, _ := f.forge.snapshot()
	if len(calls) != 1 || calls[0].method != http.MethodPost || calls[0].host != "ghe.example.test" || calls[0].path != "/login/device/code" ||
		calls[0].form.Get("client_id") != "ghe-app" || calls[0].form.Get("scope") != "repo read:org" ||
		calls[0].contentType != "application/x-www-form-urlencoded" {
		t.Fatalf("device code request = %+v", calls)
	}

	// Cancel ends the pending flow and its poller before any token poll.
	status, out = f.call(t, http.MethodPost, "oauth/cancel", map[string]string{"flow_id": v.FlowID})
	if status != http.StatusOK || httpAuthOAuthDecodeView(t, out).Status != httpAuthOAuthCancelled {
		t.Fatalf("cancel: %d %s", status, out["status"])
	}
	f.d.httpAuthOAuth.close()
	if calls, _ := f.forge.snapshot(); len(calls) != 1 {
		t.Fatalf("cancelled flow polled: %+v", calls)
	}
	f.expectError(t, "oauth/cancel", map[string]string{"flow_id": "oaf_missing"}, http.StatusNotFound, "flow_not_found")
}

func TestHTTPAuthOAuthGitHubDeviceFlowSave(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "Iv1.injected")
	status, out := f.call(t, http.MethodGet, "oauth/config", nil)
	var device bool
	_ = json.Unmarshal(out["github_com_device"], &device)
	if _, hasReason := out["github_com_device_reason"]; status != http.StatusOK || !device || hasReason {
		t.Fatalf("config: %d %v", status, out)
	}

	deviceCode, access := f.secret(t), f.secret(t)
	f.forge.setReply(func(c httpAuthOAuthForgeCall, n int) (int, string) {
		switch {
		case c.path == "/login/device/code":
			return http.StatusOK, `{"device_code":"` + deviceCode + `","user_code":"ABCD-1234","verification_uri":"https://evil.example.test/","expires_in":900,"interval":5}`
		case n == 2:
			return http.StatusOK, `{"error":"authorization_pending","error_description":"provider text"}`
		case n == 3:
			return http.StatusBadRequest, `{"error":"slow_down"}`
		}
		return http.StatusOK, `{"access_token":"` + access + `","token_type":"bearer","scope":"repo,read:org"}`
	})
	v := f.start(t, "device", map[string]any{"git_host": "github.com"})
	if v.UserCode != "ABCD-1234" || v.VerificationURI != "https://github.com/login/device" || v.Interval != 5 || v.Error != "" {
		t.Fatalf("device view = %+v", v)
	}
	got := f.waitStatus(t, v.FlowID, httpAuthOAuthAuthorized)
	if got.UserCode != "" || got.VerificationURI != "" {
		t.Fatalf("authorized view still shows the challenge: %+v", got)
	}
	calls, intervals := f.forge.snapshot()
	if len(calls) != 4 || !slices.Equal(intervals, []time.Duration{5 * time.Second, 5 * time.Second, 10 * time.Second}) {
		t.Fatalf("polls = %d intervals %v", len(calls), intervals)
	}
	for _, c := range calls[1:] {
		if c.host != "github.com" || c.path != "/login/oauth/access_token" || c.form.Get("client_id") != "Iv1.injected" ||
			c.form.Get("device_code") != deviceCode || c.form.Get("grant_type") != httpAuthOAuthDeviceGrant {
			t.Fatalf("token poll = %+v", c)
		}
	}

	// A save naming no secret, no request, and a fresh Settings nonce writes
	// the slot from the daemon-held grant.
	saved := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": v.FlowID,
		"profile": wshttpauth.Slot{Name: "github", Visibility: wshttpauth.ExplicitGrant}})
	s := saved.Slot
	if s.Method != wshttpauth.Device || s.GitHost != "github.com" || s.ClientID != "Iv1.injected" || s.Name != "github" ||
		s.TokenEndpoint != "https://github.com/login/oauth/access_token" || !s.ExpiresAt.IsZero() || saved.Granted != nil {
		t.Fatalf("saved slot = %+v", saved)
	}
	slot, mat, _, err := f.store.Lookup(s.ID)
	if err != nil || slot.Method != wshttpauth.Device || mat.AccessToken.Reveal() != access || !mat.RefreshToken.IsZero() {
		t.Fatalf("stored slot = %+v %v", slot, err)
	}
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthSaved {
		t.Fatalf("flow after save = %+v", got)
	}
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": v.FlowID,
		"profile": wshttpauth.Slot{Name: "github2"}}, http.StatusConflict, "flow_not_authorized")
}

func TestHTTPAuthOAuthGitHubDeviceDeniedAndExpired(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "Iv1.injected")
	for _, tc := range []struct{ answer, status, code string }{
		{"access_denied", httpAuthOAuthDenied, "access_denied"},
		{"expired_token", httpAuthOAuthExpired, ""},
		{"unsupported_grant_type", httpAuthOAuthFailed, "provider_refused"},
	} {
		deviceCode := f.secret(t)
		f.forge.setReply(func(c httpAuthOAuthForgeCall, _ int) (int, string) {
			if c.path == "/login/device/code" {
				return http.StatusOK, `{"device_code":"` + deviceCode + `","user_code":"ABCD-1234","expires_in":900}`
			}
			return http.StatusBadRequest, `{"error":"` + tc.answer + `","error_description":"secret provider text"}`
		})
		v := f.start(t, "device", map[string]any{"git_host": "github.com", "scopes": []string{"workflow", "repo"}})
		if !slices.Equal(v.Scopes, []string{"repo", "workflow"}) {
			t.Fatalf("scopes = %v", v.Scopes)
		}
		got := f.waitStatus(t, v.FlowID, tc.status)
		if got.Error != tc.code {
			t.Fatalf("%s: %+v", tc.answer, got)
		}
		f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": v.FlowID,
			"profile": wshttpauth.Slot{Name: "gh"}}, http.StatusConflict, "flow_not_authorized")
	}

	// A device code the clock outlives expires the flow.
	block := make(chan struct{})
	defer close(block)
	f.d.httpAuthOAuth.wait = func(ctx context.Context, _ time.Duration) error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-block:
			return nil
		}
	}
	deviceCode := f.secret(t)
	f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
		return http.StatusOK, `{"device_code":"` + deviceCode + `","user_code":"ABCD-1234","expires_in":900}`
	})
	v := f.start(t, "device", map[string]any{"git_host": "github.com"})
	f.clock.advance(httpAuthOAuthDeviceMaxLife)
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthExpired || got.UserCode != "" {
		t.Fatalf("expired device flow = %+v", got)
	}
}

func TestHTTPAuthOAuthGitLabPKCECallbackAndSave(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "")
	v := f.start(t, "pkce", map[string]any{"git_host": "gitlab.com", "client_id": "gl-app", "scopes": []string{"read_repository", "api"}})
	callback := "http://127.0.0.1:1" + httpAuthOAuthCallbackPath
	if v.Method != wshttpauth.PKCE || v.Provider != wshttpauth.ForgeGitLab || v.AuthorizePath != httpAuthRoutePrefix+"/oauth/authorize/"+v.FlowID ||
		v.CallbackURL != callback || v.UserCode != "" || !slices.Equal(v.Scopes, []string{"api", "read_repository"}) {
		t.Fatalf("PKCE view = %+v", v)
	}
	if calls, _ := f.forge.snapshot(); len(calls) != 0 {
		t.Fatalf("PKCE start reached the forge: %+v", calls)
	}
	if w := f.local(http.MethodPost, v.AuthorizePath); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST authorize = %d", w.Code)
	}
	q := f.authorize(t, v)
	state, challenge := q.Get("state"), q.Get("code_challenge")
	if q.Get("client_id") != "gl-app" || q.Get("redirect_uri") != callback || q.Get("response_type") != "code" ||
		q.Get("scope") != "api read_repository" || q.Get("code_challenge_method") != "S256" || len(state) != 64 || len(challenge) != 43 {
		t.Fatalf("authorize query = %v", q)
	}
	f.secrets = append(f.secrets, state)
	code := f.secret(t)

	// The callback is reachable without the dashboard cookie, and only GET
	// with the matching state consumes it.
	if resp, _ := f.guarded(t, http.MethodHead, httpAuthOAuthCallbackQuery(state, code)); resp.StatusCode == http.StatusOK {
		t.Fatalf("guarded HEAD = %d", resp.StatusCode)
	}
	if w := f.local(http.MethodHead, httpAuthOAuthCallbackQuery(state, code)); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("HEAD callback = %d", w.Code)
	}
	if w := f.local(http.MethodPost, httpAuthOAuthCallbackQuery(state, code)); w.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST callback = %d", w.Code)
	}
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthPending {
		t.Fatalf("non-GET consumed the state: %+v", got)
	}
	resp, body := f.guarded(t, http.MethodGet, httpAuthOAuthCallbackQuery(strings.Repeat("0", 64), code))
	if resp.StatusCode != http.StatusNotFound || strings.Contains(body, code) {
		t.Fatalf("invalid state = %d %q", resp.StatusCode, body)
	}
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthPending {
		t.Fatalf("invalid state changed the flow: %+v", got)
	}
	resp, body = f.guarded(t, http.MethodGet, httpAuthOAuthCallbackQuery(state, code))
	h := resp.Header
	if resp.StatusCode != http.StatusOK || strings.Contains(body, code) || strings.Contains(body, state) ||
		!strings.HasPrefix(h.Get("Content-Type"), "text/html") || h.Get("Referrer-Policy") != "no-referrer" ||
		h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" ||
		!strings.Contains(h.Get("Content-Security-Policy"), "script-src 'sha256-") ||
		!strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") ||
		!strings.Contains(body, httpAuthOAuthCallbackScript) {
		t.Fatalf("callback = %d %v %q", resp.StatusCode, h, body)
	}
	if resp, _ := f.guarded(t, http.MethodGet, httpAuthOAuthCallbackQuery(state, code)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("replayed callback = %d", resp.StatusCode)
	}
	// The exemption is the callback path alone.
	if resp, _ := f.guarded(t, http.MethodGet, httpAuthRoutePrefix+"/oauth/flows/"+v.FlowID); resp.StatusCode == http.StatusOK {
		t.Fatalf("cookie-less flow read = %d", resp.StatusCode)
	}
	got := f.flow(t, v.FlowID)
	if got.Status != httpAuthOAuthAuthorized || got.AuthorizePath != "" || got.CallbackURL != "" {
		t.Fatalf("after callback = %+v", got)
	}
	if calls, _ := f.forge.snapshot(); len(calls) != 0 {
		t.Fatalf("callback reached the forge: %+v", calls)
	}

	// Save exchanges the code once, with the verifier behind the challenge.
	access, refresh := f.secret(t), f.secret(t)
	var verifier string
	f.forge.setReply(func(c httpAuthOAuthForgeCall, _ int) (int, string) {
		verifier = c.form.Get("code_verifier")
		sum := sha256.Sum256([]byte(verifier))
		if c.host != "gitlab.com" || c.path != "/oauth/token" || c.form.Get("grant_type") != "authorization_code" ||
			c.form.Get("code") != code || c.form.Get("redirect_uri") != callback || c.form.Get("client_id") != "gl-app" ||
			base64.RawURLEncoding.EncodeToString(sum[:]) != challenge {
			return http.StatusBadRequest, `{"error":"invalid_grant"}`
		}
		return http.StatusOK, `{"access_token":"` + access + `","refresh_token":"` + refresh + `","token_type":"Bearer","expires_in":7200}`
	})
	saved := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": v.FlowID,
		"profile": wshttpauth.Slot{Name: "gitlab", Alias: "gl", Visibility: wshttpauth.ExplicitGrant}})
	s := saved.Slot
	if s.Method != wshttpauth.PKCE || s.GitHost != "gitlab.com" || s.ClientID != "gl-app" || s.TokenEndpoint != "https://gitlab.com/oauth/token" ||
		s.Alias != "gl" || !s.ExpiresAt.Equal(f.clock.now().Add(2*time.Hour)) || !slices.Equal(s.Scopes, []string{"api", "read_repository"}) {
		t.Fatalf("saved slot = %+v", s)
	}
	slot, mat, _, err := f.store.Lookup(s.ID)
	if err != nil || slot.Method != wshttpauth.PKCE || mat.AccessToken.Reveal() != access || mat.RefreshToken.Reveal() != refresh {
		t.Fatalf("stored slot = %+v %v", slot, err)
	}
	if calls, _ := f.forge.snapshot(); len(calls) != 1 || verifier == "" {
		t.Fatalf("token exchanges = %d", len(calls))
	}
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthSaved {
		t.Fatalf("flow after save = %+v", got)
	}
}

// The callback page follows the dashboard language, holds only escaped fixed
// texts, and never echoes the query, the cookie, or the language header.
func TestHTTPAuthOAuthCallbackPageLanguage(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "")
	callback := func(cookie, accept, query string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://"+httpAuthRouteHostPort+query, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:50123", httpAuthRouteHostPort
		if cookie != "" {
			req.AddCookie(&http.Cookie{Name: wsi18n.CookieName, Value: cookie})
		}
		if accept != "" {
			req.Header.Set("Accept-Language", accept)
		}
		w := httptest.NewRecorder()
		f.d.handleHTTPAuth(w, req)
		return w
	}
	check := func(w *httptest.ResponseRecorder, lang string, status int, key string) {
		t.Helper()
		// The whole body is pinned to the table's texts, so nothing else, a
		// request value included, can be in it.
		want := `<!doctype html><html lang="` + lang + `"><meta charset="utf-8"><title>` +
			html.EscapeString(wsi18n.T(lang, "http_auth.callback.title")) + `</title><script>` +
			httpAuthOAuthCallbackScript + `</script><p>` + html.EscapeString(wsi18n.T(lang, key)) + `</p><p>` +
			html.EscapeString(wsi18n.T(lang, "http_auth.callback.close")) + `</p>`
		if w.Code != status || w.Body.String() != want {
			t.Errorf("%s callback = %d %q, want %d %q", lang, w.Code, w.Body, status, want)
		}
		sum := sha256.Sum256([]byte(httpAuthOAuthCallbackScript))
		csp := w.Header().Get("Content-Security-Policy")
		if !strings.Contains(csp, "default-src 'none'") ||
			!strings.Contains(csp, "script-src 'sha256-"+base64.StdEncoding.EncodeToString(sum[:])+"'") ||
			w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer" {
			t.Errorf("%s callback headers = %v", lang, w.Header())
		}
	}
	const received, inactive = "http_auth.callback.received", "http_auth.callback.inactive"
	stale := httpAuthOAuthCallbackQuery(strings.Repeat("0", 64), "code")
	for _, lang := range wsi18n.Languages() {
		v := f.start(t, "pkce", map[string]any{"git_host": "gitlab.com", "client_id": "gl-app"})
		state := f.authorize(t, v).Get("state")
		f.secrets = append(f.secrets, state)
		check(callback(lang.Code, "", httpAuthOAuthCallbackQuery(state, f.secret(t))), lang.Code, http.StatusOK, received)
		check(callback("", lang.Code, stale), lang.Code, http.StatusNotFound, inactive)
	}
	// The cookie choice beats the header; an unknown one falls through to
	// English and is not reflected.
	check(callback("ko", "ja", stale), "ko", http.StatusNotFound, inactive)
	check(callback("x-evil", `"><script>alert(1)</script>`, stale), wsi18n.Default, http.StatusNotFound, inactive)
}

func TestHTTPAuthOAuthSaveRefusals(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "")
	pending := f.start(t, "pkce", map[string]any{"git_host": "gitlab.example.test", "client_id": "gl-app"})
	profile := wshttpauth.Slot{Name: "gitlab"}
	save := func() map[string]any {
		return map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": pending.FlowID, "profile": profile}
	}

	f.expectError(t, "save", save(), http.StatusConflict, "flow_not_authorized")
	body := save()
	body["oauth_flow_id"] = "oaf_missing"
	f.expectError(t, "save", body, http.StatusNotFound, "flow_not_found")
	body = save()
	body["secret"] = map[string]string{"value": f.secret(t)}
	f.expectError(t, "save", body, http.StatusBadRequest, "secret_conflict")
	body = save()
	body["keep_secret"] = true
	f.expectError(t, "save", body, http.StatusBadRequest, "secret_conflict")

	// Lead requests never sign in: neither the start nor the save takes a
	// request-bound nonce.
	id := requestHTTPAuth(t, f.d, httpAuthTestRecipe())
	f.expectError(t, "oauth/pkce/start", map[string]any{"nonce": f.register(t, id, "").Nonce, "git_host": "gitlab.com", "client_id": "gl-app"},
		http.StatusForbidden, "invalid_nonce")
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, id, "").Nonce, "request_id": id, "oauth_flow_id": pending.FlowID, "profile": profile},
		http.StatusBadRequest, "interactive_oauth_unsupported")
	f.expectError(t, "oauth/pkce/start", map[string]any{"nonce": "00", "git_host": "gitlab.com", "client_id": "gl-app"},
		http.StatusForbidden, "invalid_nonce")

	// An authorized flow for a new slot cannot overwrite an existing one.
	existing := f.save(t, map[string]any{"nonce": f.register(t, "", "").Nonce, "profile": httpAuthRouteProfile("api", "https://api.example.test/v1"),
		"secret": map[string]string{"value": f.secret(t)}}).Slot
	state := f.authorize(t, pending).Get("state")
	f.secrets = append(f.secrets, state)
	if !f.d.httpAuthOAuth.callback(state, f.secret(t), "") {
		t.Fatal("callback did not match")
	}
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", existing.ID).Nonce, "slot_id": existing.ID, "oauth_flow_id": pending.FlowID, "profile": profile},
		http.StatusBadRequest, "slot_mismatch")
	// A locked field is refused without a slot write; the exchanged grant
	// stays held for a corrected Save.
	access := f.secret(t)
	f.forge.setReply(func(httpAuthOAuthForgeCall, int) (int, string) {
		return http.StatusOK, `{"access_token":"` + access + `","token_type":"bearer"}`
	})
	f.expectError(t, "save", map[string]any{"nonce": f.register(t, "", "").Nonce, "oauth_flow_id": pending.FlowID,
		"profile": wshttpauth.Slot{Name: "gitlab", TargetURL: "https://evil.example.test/api/v4"}}, http.StatusBadRequest, "locked_field")
	if got := f.flow(t, pending.FlowID); got.Status != httpAuthOAuthAuthorized {
		t.Fatalf("locked-field refusal ended the flow: %+v", got)
	}
	slots, err := f.store.List()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range slots {
		if s.Method == wshttpauth.PKCE {
			t.Fatalf("a refused save wrote %+v", s)
		}
	}
	// The authorized hold expires.
	f.clock.advance(httpAuthOAuthHold)
	if got := f.flow(t, pending.FlowID); got.Status != httpAuthOAuthExpired {
		t.Fatalf("held flow = %+v", got)
	}
	f.expectError(t, "save", save(), http.StatusConflict, "flow_not_authorized")
}

func TestHTTPAuthOAuthPKCEExpiryAndBound(t *testing.T) {
	f := newHTTPAuthOAuthFixture(t, "")
	v := f.start(t, "pkce", map[string]any{"git_host": "gitlab.com", "client_id": "gl-app"})
	state := f.authorize(t, v).Get("state")
	f.clock.advance(httpAuthOAuthPKCELife)
	if got := f.flow(t, v.FlowID); got.Status != httpAuthOAuthExpired || got.AuthorizePath != "" {
		t.Fatalf("expired PKCE flow = %+v", got)
	}
	if w := f.local(http.MethodGet, v.AuthorizePath); w.Code != http.StatusNotFound {
		t.Fatalf("expired authorize = %d", w.Code)
	}
	if w := f.local(http.MethodGet, httpAuthOAuthCallbackQuery(state, "code")); w.Code != http.StatusNotFound {
		t.Fatalf("expired callback = %d", w.Code)
	}
	// A finished flow stays readable only for the retention window.
	f.clock.advance(httpAuthOAuthRetain)
	if status, out := f.call(t, http.MethodGet, "oauth/flows/"+v.FlowID, nil); status != http.StatusNotFound || httpAuthRouteCode(out) != "flow_not_found" {
		t.Fatalf("retained flow = %d %v", status, out)
	}

	// The set holds at most httpAuthOAuthMaxFlows; the oldest is evicted.
	var ids []string
	for range httpAuthOAuthMaxFlows + 1 {
		ids = append(ids, f.start(t, "pkce", map[string]any{"git_host": "gitlab.com", "client_id": "gl-app"}).FlowID)
	}
	f.d.httpAuthOAuth.mu.Lock()
	n := len(f.d.httpAuthOAuth.flows)
	f.d.httpAuthOAuth.mu.Unlock()
	if n != httpAuthOAuthMaxFlows {
		t.Fatalf("flows = %d", n)
	}
	if status, _ := f.call(t, http.MethodGet, "oauth/flows/"+ids[0], nil); status != http.StatusNotFound {
		t.Fatalf("evicted flow = %d", status)
	}
	f.flow(t, ids[len(ids)-1])
}
