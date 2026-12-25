//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDaemonScreenshotTierBCredentialScopingIsolationAndRevocation(t *testing.T) {
	t.Setenv(DaemonScreenshotPlaywrightModuleEnv, "")
	// A fixture home whose ~/.ssh holds a protected file: the local owner
	// mints a capability for it, which the Tier B render context must not
	// redeem even without its cookie.
	home := filepath.Join(wstestutil.CanonicalTempDir(t), "home")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	const protectedBody = "TIERB-PROTECTED-CAPABILITY"
	protectedFile := filepath.Join(home, ".ssh", "shot.png")
	writeFile(t, protectedFile, protectedBody)
	f := startPageFixture(t)
	s := f.d.daemonBridge.newStream("tab-browser", true, true)
	defer s.close()
	s.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-browser","visible":true,"focused":true,"last_focused_at":1000,"active_route":"/","capabilities":{"confirm_banner":true,"native_capture":false}}`)

	// Verify WS_PLAYWRIGHT_MODULE (test-only) is NEVER read for Tier B.
	t.Setenv("WS_PLAYWRIGHT_MODULE", "/nonexistent/test-only-playwright")
	if mod := f.d.configuredScreenshotPlaywrightModule(); mod != "" {
		t.Fatalf("test-only WS_PLAYWRIGHT_MODULE leaked into Tier B config: %q", mod)
	}

	// Verify short-lived screenshot cookie rules directly on the daemon handler:
	// loopback GET/HEAD on normal routes allowed; POST, WS upgrade, forbidden
	// paths, non-loopback peer/host, LAN access, expiry, and revocation all denied.
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	f.d.screenshotAuth.now = func() time.Time { return now }
	tok, revoke, err := f.d.screenshotAuth.mint(30 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	makeReq := func(method, target, remote, host string, ws bool) *http.Request {
		r := httptest.NewRequest(method, "http://"+host+target, nil)
		r.RemoteAddr = remote
		r.Host = host
		r.AddCookie(&http.Cookie{Name: daemonScreenshotCookieName, Value: tok})
		if ws {
			r.Header.Set("Connection", "Upgrade")
			r.Header.Set("Upgrade", "websocket")
		}
		return r
	}
	localhost := "127.0.0.1:49015"
	if !f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, "/s/abc", "127.0.0.1:1234", localhost, false)) {
		t.Fatal("valid loopback GET should authenticate with screenshot cookie")
	}
	if !f.d.screenshotRenderAuthenticated(makeReq(http.MethodHead, "/", "127.0.0.1:1234", localhost, false)) {
		t.Fatal("valid loopback HEAD should authenticate with screenshot cookie")
	}
	if f.d.screenshotRenderAuthenticated(makeReq(http.MethodPost, "/api/daemon/bridge-reply", "127.0.0.1:1234", localhost, false)) {
		t.Fatal("POST must never authenticate with screenshot cookie")
	}
	if f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, "/rail/events", "127.0.0.1:1234", localhost, true)) {
		t.Fatal("WebSocket upgrade must never authenticate with screenshot cookie")
	}
	for _, forbidden := range []string{"/settings", "/auth/status", "/auth/cookie", "/shutdown", "/api/daemon/bridge-reply", "/mcp", "/meta/agent-record"} {
		if f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, forbidden, "127.0.0.1:1234", localhost, false)) {
			t.Fatalf("forbidden path %q unexpectedly authenticated with screenshot cookie", forbidden)
		}
	}
	if f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, "/", "192.168.1.50:1234", localhost, false)) {
		t.Fatal("non-loopback peer must never authenticate with screenshot cookie")
	}
	if f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, "/", "127.0.0.1:1234", "evil.example:49015", false)) {
		t.Fatal("non-loopback Host must never authenticate with screenshot cookie")
	}
	// Even if LAN mode is on, a screenshot-only request must never see LAN tokens.
	f.d.lan = true
	if acc := f.d.lanAccessFor(makeReq(http.MethodGet, "/", "127.0.0.1:1234", localhost, false)); acc != nil {
		t.Fatalf("lanAccessFor returned %+v for screenshot-only request", acc)
	}
	f.d.lan = false

	// Webcard reverse proxy must also strip the screenshot render cookie.
	proxyHeaders := http.Header{"Cookie": []string{"app=1; " + daemonScreenshotCookieName + "=" + tok + "; other=2"}}
	stripDashboardCookies(proxyHeaders)
	if got := proxyHeaders.Get("Cookie"); got != "app=1; other=2" {
		t.Fatalf("stripDashboardCookies left %q, want %q", got, "app=1; other=2")
	}

	// Expiry invalidates the token automatically.
	now = now.Add(31 * time.Second)
	if f.d.screenshotRenderAuthenticated(makeReq(http.MethodGet, "/", "127.0.0.1:1234", localhost, false)) {
		t.Fatal("expired screenshot cookie must be rejected")
	}
	revoke()
	f.d.screenshotAuth.now = nil

	// The local owner mints a capability for the protected fixture file.
	owner := viewer{name: "local", peer: "127.0.0.1:50000", host: "127.0.0.1:" + strconv.Itoa(f.d.Endpoint().Port), localCookie: true}
	mintBody, _ := json.Marshal(fsOutsideRequest{Path: protectedFile})
	mintRec := serve(f.d, owner, http.MethodPost, "/s/livesession/fs/outside", string(mintBody))
	var minted fsOutsideAnswer
	if mintRec.Code != http.StatusOK {
		t.Fatalf("owner mint of protected fixture = %d %s", mintRec.Code, mintRec.Body.String())
	}
	if err := json.Unmarshal(mintRec.Body.Bytes(), &minted); err != nil || minted.Src == "" {
		t.Fatalf("owner mint of protected fixture: %v %s", err, mintRec.Body.String())
	}

	// Now exercise the real Tier B Node runner with a fake Playwright module
	// that probes live HTTP isolation, records the minted cookie, and writes a real PNG.
	// It also redeems the protected capability over real HTTP with exactly the
	// extraHTTPHeaders the production render script gave its context and no
	// cookie, as a sandboxed load does, beside a plain cookie-free control.
	modDir := t.TempDir()
	probeOut := filepath.Join(modDir, "probe.json")
	samplePNG := makeTestPNG(t, 37, 21)
	pngHexPath := filepath.Join(modDir, "sample.png")
	if err := os.WriteFile(pngHexPath, samplePNG, 0o600); err != nil {
		t.Fatal(err)
	}
	fakeModPath := filepath.Join(modDir, "fake-playwright.cjs")
	fakeMod := `
const fs = require('node:fs');
const samplePNG = fs.readFileSync(` + jsonStringLiteral(pngHexPath) + `);
const probeOut = ` + jsonStringLiteral(probeOut) + `;
module.exports = {
  chromium: {
    async launch() {
      let cookies = [];
      let routeHandler = null;
      return {
        async newContext(opts) {
          return {
            async addCookies(list) { cookies = list; },
            async route(_pat, fn) { routeHandler = fn; },
            async newPage() {
              return {
                async goto(targetUrl) {
                  const c = cookies[0];
                  const headers = { Cookie: c.name + '=' + c.value };
                  const okRes = await fetch(targetUrl, { headers });
                  const settingsRes = await fetch(new URL('/settings', targetUrl), { headers });
                  const postRes = await fetch(new URL('/api/daemon/bridge-reply', targetUrl), {
                    method: 'POST',
                    headers: { ...headers, 'Content-Type': 'application/json', Origin: new URL(targetUrl).origin },
                    body: '{}'
                  });
                  const capURL = new URL(` + jsonStringLiteral(minted.Src) + `, targetUrl);
                  const renderHeaders = { ...((opts && opts.extraHTTPHeaders) || {}) };
                  const renderCapRes = await fetch(capURL, { headers: renderHeaders });
                  const renderCapBody = await renderCapRes.text();
                  const ownerCapRes = await fetch(capURL);
                  const ownerCapBody = await ownerCapRes.text();
                  let crossOriginAborted = false;
                  if (routeHandler) {
                    await routeHandler({
                      request: () => ({ url: () => 'https://example.invalid/leak' }),
                      abort: () => { crossOriginAborted = true; },
                      continue: () => {}
                    });
                  }
                  fs.writeFileSync(probeOut, JSON.stringify({
                    argvHasCookie: process.argv.join(' ').includes(c.value),
                    envHasCookie: JSON.stringify(process.env).includes(c.value),
                    serviceWorkers: opts.serviceWorkers,
                    cookieName: c.name,
                    cookieValue: c.value,
                    cookieHttpOnly: c.httpOnly,
                    cookieSameSite: c.sameSite,
                    okStatus: okRes.status,
                    settingsStatus: settingsRes.status,
                    postStatus: postRes.status,
                    renderHeaders,
                    renderCapStatus: renderCapRes.status,
                    renderCapBody,
                    ownerCapStatus: ownerCapRes.status,
                    ownerCapBody,
                    crossOriginAborted
                  }));
                },
                async waitForLoadState() {},
                locator() { return { count: async () => 0 }; },
                async screenshot({ path: outPath }) {
                  fs.writeFileSync(outPath, samplePNG);
                }
              };
            },
            async close() {}
          };
        },
        async close() {}
      };
    }
  }
};
`
	if err := os.WriteFile(fakeModPath, []byte(fakeMod), 0o600); err != nil {
		t.Fatal(err)
	}
	f.d.SetScreenshotPlaywrightModule(fakeModPath)
	defer f.d.SetScreenshotPlaywrightModule("")

	const sessionID = "sesstierb"
	resp, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{
		TabID:     "tab-browser",
		SessionID: sessionID,
	})
	if err != nil {
		t.Fatalf("DaemonScreenshot Tier B error: %v", err)
	}
	if resp.Mode != "route_render" || resp.Live != false || resp.TabID != "tab-browser" || resp.Route != "/" || resp.Width != 37 || resp.Height != 21 || resp.Bytes != len(samplePNG) {
		t.Fatalf("unexpected Tier B response: %+v", resp)
	}
	wantDir := filepath.Join(SessionDir(f.d.dir, sessionID), "screenshots")
	if filepath.Dir(resp.Path) != wantDir {
		t.Fatalf("Tier B PNG path %q not under %q", resp.Path, wantDir)
	}
	// Serialized JSON must explicitly include "live":false.
	rawJSON, _ := json.Marshal(resp)
	if !strings.Contains(string(rawJSON), `"live":false`) {
		t.Fatalf("Tier B JSON missing explicit live:false: %s", rawJSON)
	}

	var probe struct {
		ArgvHasCookie      bool              `json:"argvHasCookie"`
		EnvHasCookie       bool              `json:"envHasCookie"`
		ServiceWorkers     string            `json:"serviceWorkers"`
		CookieName         string            `json:"cookieName"`
		CookieValue        string            `json:"cookieValue"`
		CookieHttpOnly     bool              `json:"cookieHttpOnly"`
		CookieSameSite     string            `json:"cookieSameSite"`
		OKStatus           int               `json:"okStatus"`
		SettingsStatus     int               `json:"settingsStatus"`
		PostStatus         int               `json:"postStatus"`
		RenderHeaders      map[string]string `json:"renderHeaders"`
		RenderCapStatus    int               `json:"renderCapStatus"`
		RenderCapBody      string            `json:"renderCapBody"`
		OwnerCapStatus     int               `json:"ownerCapStatus"`
		OwnerCapBody       string            `json:"ownerCapBody"`
		CrossOriginAborted bool              `json:"crossOriginAborted"`
	}
	probeRaw, err := os.ReadFile(probeOut)
	if err != nil {
		t.Fatalf("read probe output: %v", err)
	}
	if err := json.Unmarshal(probeRaw, &probe); err != nil {
		t.Fatal(err)
	}
	if probe.ArgvHasCookie || probe.EnvHasCookie {
		t.Fatalf("short-lived cookie leaked to argv/env: %+v", probe)
	}
	if probe.ServiceWorkers != "block" || !probe.CookieHttpOnly || probe.CookieSameSite != "Strict" || !probe.CrossOriginAborted {
		t.Fatalf("browser context isolation weak: %+v", probe)
	}
	if probe.OKStatus != http.StatusOK {
		t.Fatalf("GET / with screenshot cookie returned %d, want 200", probe.OKStatus)
	}
	if probe.SettingsStatus == http.StatusOK || probe.PostStatus == http.StatusOK {
		t.Fatalf("restricted routes unexpectedly succeeded with screenshot cookie: settings=%d post=%d", probe.SettingsStatus, probe.PostStatus)
	}
	// The render context's own headers, without any cookie, must not redeem
	// the owner's protected capability; the same plain cookie-free load is the
	// local owner and succeeds, so only the render context's headers differ.
	if probe.RenderCapStatus != http.StatusNotFound || strings.Contains(probe.RenderCapBody, protectedBody) {
		t.Fatalf("Tier B render context leaked protected file capability: status=%d (want 404) body=%.200q extraHTTPHeaders=%v", probe.RenderCapStatus, probe.RenderCapBody, probe.RenderHeaders)
	}
	if probe.OwnerCapStatus != http.StatusOK || probe.OwnerCapBody != protectedBody {
		t.Fatalf("cookie-free local owner load of the same capability = %d %.200q, want 200 %q", probe.OwnerCapStatus, probe.OwnerCapBody, protectedBody)
	}
	// After DaemonScreenshot returns, the short-lived cookie MUST be revoked immediately.
	postRevokeReq, _ := http.NewRequest(http.MethodGet, f.base+"/", nil)
	postRevokeReq.AddCookie(&http.Cookie{Name: probe.CookieName, Value: probe.CookieValue})
	postRevokeRes, err := (&http.Client{}).Do(postRevokeReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = postRevokeRes.Body.Close()
	if postRevokeRes.StatusCode == http.StatusOK {
		t.Fatal("screenshot cookie remained valid after DaemonScreenshot returned")
	}
}

func TestDaemonScreenshotTierCFallbackAndDegradationAndErrors(t *testing.T) {
	t.Setenv(DaemonScreenshotPlaywrightModuleEnv, "")
	f := startPageFixture(t)

	// 1. No active tab -> no_active_tab.
	if _, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{}); err == nil {
		t.Fatal("expected no_active_tab error")
	} else if dce, ok := IsDaemonControlError(err); !ok || dce.Code != "no_active_tab" {
		t.Fatalf("err = %v, want no_active_tab", err)
	}

	// 2. Standard browser tab with Tier B unconfigured -> honest Tier C dom_fallback.
	s := f.d.daemonBridge.newStream("tab-c", true, true)
	defer s.close()
	s.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-c","visible":true,"focused":true,"last_focused_at":1000,"active_route":"/s/demo","capabilities":{"confirm_banner":true,"native_capture":false}}`)

	answerDOM := func(tabStream *daemonBridgeStream) {
		go func() {
			push := <-tabStream.pushCh
			var reqMsg struct {
				RequestID string `json:"request_id"`
				Nonce     string `json:"nonce"`
				TabID     string `json:"tab_id"`
				Op        string `json:"op"`
			}
			_ = json.Unmarshal(push.Data, &reqMsg)
			if reqMsg.Op != "dom.snapshot" {
				return
			}
			body, _ := json.Marshal(map[string]any{
				"request_id": reqMsg.RequestID,
				"nonce":      reqMsg.Nonce,
				"tab_id":     reqMsg.TabID,
				"payload": map[string]any{
					"tab_id":     reqMsg.TabID,
					"generation": 1,
					"route":      "/s/demo?token=secret123",
					"title":      "Demo",
					"nodes": []map[string]any{
						{"scope": "shell", "tag": "button", "role": "button", "ref": "g1-r1", "name": "Run"},
					},
					"node_count": 1,
				},
			})
			req, _ := http.NewRequest(http.MethodPost, f.base+DaemonBridgeReplyPath, bytes.NewReader(body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Origin", f.base)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			req.AddCookie(localhostTestCookie(t, f.d))
			res, err := (&http.Client{}).Do(req)
			if err == nil {
				_ = res.Body.Close()
			}
		}()
	}

	answerDOM(s)
	respC, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{TabID: "tab-c"})
	if err != nil {
		t.Fatalf("Tier C failed: %v", err)
	}
	if respC.Mode != "dom_fallback" || respC.Live != false || respC.Reason != "screenshot_unavailable" || respC.DOM == nil || len(respC.DOM.Nodes) != 1 {
		t.Fatalf("unexpected Tier C response: %+v", respC)
	}
	rawC, _ := json.Marshal(respC)
	if !strings.Contains(string(rawC), `"live":false`) {
		t.Fatalf("Tier C JSON missing explicit live:false: %s", rawC)
	}
	if strings.Contains(string(rawC), "secret123") {
		t.Fatalf("Tier C DOM leaked query secret: %s", rawC)
	}

	// 3. Broken Tier B module degrades cleanly to Tier C (not an error).
	f.d.SetScreenshotPlaywrightModule(filepath.Join(t.TempDir(), "does-not-exist.cjs"))
	defer f.d.SetScreenshotPlaywrightModule("")
	answerDOM(s)
	respDegraded, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{TabID: "tab-c"})
	if err != nil {
		t.Fatalf("Tier B degradation returned error instead of Tier C: %v", err)
	}
	if respDegraded.Mode != "dom_fallback" || respDegraded.Reason != "screenshot_unavailable" || respDegraded.DOM == nil {
		t.Fatalf("unexpected degraded response: %+v", respDegraded)
	}

	// 4. Forbidden route (/settings) refuses Tier B and degrades cleanly to Tier C.
	s.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-c","visible":true,"focused":true,"last_focused_at":1001,"active_route":"/settings","capabilities":{"confirm_banner":true,"native_capture":false}}`)
	answerDOM(s)
	respForbiddenRoute, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{TabID: "tab-c"})
	if err != nil {
		t.Fatalf("forbidden route degradation failed: %v", err)
	}
	if respForbiddenRoute.Mode != "dom_fallback" {
		t.Fatalf("expected dom_fallback for forbidden route, got %+v", respForbiddenRoute)
	}

	// 5. Native tab disconnecting mid-capture yields tab_gone.
	sGone := f.d.daemonBridge.newStream("tab-gone", true, true)
	sGone.handleFrame(`{"event":"tab-heartbeat","tab_id":"tab-gone","visible":true,"focused":true,"last_focused_at":2000,"active_route":"/","capabilities":{"confirm_banner":true,"native_capture":true}}`)
	go func() {
		<-sGone.pushCh
		sGone.close()
	}()
	if _, err := f.d.DaemonScreenshot(context.Background(), DaemonScreenshotRequest{TabID: "tab-gone"}); err == nil {
		t.Fatal("expected tab_gone error")
	} else if dce, ok := IsDaemonControlError(err); !ok || dce.Code != "tab_gone" {
		t.Fatalf("err = %v, want tab_gone", err)
	}
}

func jsonStringLiteral(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}
