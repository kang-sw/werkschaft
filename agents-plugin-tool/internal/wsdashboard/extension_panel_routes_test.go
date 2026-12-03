package wsdashboard

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
)

func TestExtensionManifestUIPanelsValidation(t *testing.T) {
	baseTree := func(extra map[string][]byte) *extensionFileTree {
		files := map[string][]byte{
			"adapter.py":    []byte("print('ok')\n"),
			"ui/panel.html": []byte("<!doctype html><p>hi</p>"),
		}
		for k, v := range extra {
			files[k] = v
		}
		return &extensionFileTree{files: files}
	}

	t.Run("valid_manifest_with_ui_panels", func(t *testing.T) {
		raw := []byte(`{
			"id": "panel-demo",
			"name": "Panel Demo",
			"version": "1.0.0",
			"protocol": "ws-ext/v1",
			"runtime": "python",
			"entrypoint": "adapter.py",
			"ui_panels": [
				{
					"id": "status-view",
					"title": "Status View",
					"description": "Read-only diagnostics",
					"entry": "ui/panel.html",
					"height": 320
				}
			]
		}`)
		m, err := validateExtensionManifest(raw, "panel-demo", baseTree(nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(m.UIPanels) != 1 {
			t.Fatalf("UIPanels len = %d, want 1", len(m.UIPanels))
		}
		p := m.UIPanels[0]
		if p.ID != "status-view" || p.Slot != "settings" || p.Height != 320 || p.Entry != "ui/panel.html" {
			t.Fatalf("unexpected parsed panel: %+v", p)
		}
	})

	t.Run("t0_backwards_compat_without_ui_panels", func(t *testing.T) {
		raw := []byte(`{
			"id": "panel-demo",
			"name": "Panel Demo",
			"version": "1.0.0",
			"protocol": "ws-ext/v1",
			"runtime": "python",
			"entrypoint": "adapter.py"
		}`)
		m, err := validateExtensionManifest(raw, "panel-demo", baseTree(nil))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(m.UIPanels) != 0 {
			t.Fatalf("expected empty UIPanels, got %+v", m.UIPanels)
		}
	})

	cases := []struct {
		name   string
		panels string
		want   string
	}{
		{
			name:   "missing_entry_in_tree",
			panels: `[{"id":"p1","title":"P1","entry":"ui/missing.html"}]`,
			want:   "does not exist",
		},
		{
			name:   "traversal_entry",
			panels: `[{"id":"p1","title":"P1","entry":"../outside.html"}]`,
			want:   "clean relative",
		},
		{
			name:   "dotfile_segment",
			panels: `[{"id":"p1","title":"P1","entry":".hidden/panel.html"}]`,
			want:   "disallowed path segment",
		},
		{
			name:   "csp_semicolon_injection_entry",
			panels: `[{"id":"p1","title":"P1","entry":"ui/a;connect-src *;/panel.html"}]`,
			want:   "disallowed character",
		},
		{
			name:   "csp_comma_or_space_entry",
			panels: `[{"id":"p1","title":"P1","entry":"ui/a, b/panel.html"}]`,
			want:   "disallowed character",
		},
		{
			name:   "query_or_hash_entry",
			panels: `[{"id":"p1","title":"P1","entry":"ui/panel?x=1.html"}]`,
			want:   "disallowed character",
		},
		{
			name:   "non_html_entry",
			panels: `[{"id":"p1","title":"P1","entry":"adapter.py"}]`,
			want:   ".html or .htm",
		},
		{
			name:   "duplicate_panel_id",
			panels: `[{"id":"dup","title":"A","entry":"ui/panel.html"},{"id":"dup","title":"B","entry":"ui/panel.html"}]`,
			want:   "duplicate panel id",
		},
		{
			name:   "invalid_panel_id",
			panels: `[{"id":"Bad ID","title":"A","entry":"ui/panel.html"}]`,
			want:   "panel id",
		},
		{
			name:   "unsupported_slot",
			panels: `[{"id":"p1","title":"A","entry":"ui/panel.html","slot":"sidebar"}]`,
			want:   "unsupported slot",
		},
		{
			name:   "height_too_small",
			panels: `[{"id":"p1","title":"A","entry":"ui/panel.html","height":50}]`,
			want:   "height must be between",
		},
		{
			name:   "height_too_large",
			panels: `[{"id":"p1","title":"A","entry":"ui/panel.html","height":1200}]`,
			want:   "height must be between",
		},
		{
			name:   "too_many_panels",
			panels: `[{"id":"p1","title":"1","entry":"ui/panel.html"},{"id":"p2","title":"2","entry":"ui/panel.html"},{"id":"p3","title":"3","entry":"ui/panel.html"},{"id":"p4","title":"4","entry":"ui/panel.html"},{"id":"p5","title":"5","entry":"ui/panel.html"},{"id":"p6","title":"6","entry":"ui/panel.html"},{"id":"p7","title":"7","entry":"ui/panel.html"},{"id":"p8","title":"8","entry":"ui/panel.html"},{"id":"p9","title":"9","entry":"ui/panel.html"}]`,
			want:   "at most 8 ui_panels",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := []byte(`{
				"id": "panel-demo",
				"name": "Panel Demo",
				"version": "1.0.0",
				"protocol": "ws-ext/v1",
				"runtime": "python",
				"entrypoint": "adapter.py",
				"ui_panels": ` + tc.panels + `
			}`)
			_, err := validateExtensionManifest(raw, "panel-demo", baseTree(nil))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestExtensionPanelStoreExpiryAndBoundedCap(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	store := &extensionPanelStore{now: func() time.Time { return now }}

	first, err := store.issue("demo", "p1", "ui/panel.html")
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, ok := store.lookup(first.cap); !ok {
		t.Fatalf("expected active grant")
	}

	// Fill past extensionPanelMaxCaps and confirm oldest is evicted.
	for i := 0; i < extensionPanelMaxCaps+5; i++ {
		now = now.Add(time.Second)
		if _, err := store.issue("demo", "p1", "ui/panel.html"); err != nil {
			t.Fatalf("issue %d: %v", i, err)
		}
	}
	if len(store.grants) > extensionPanelMaxCaps {
		t.Fatalf("grants len = %d, want <= %d", len(store.grants), extensionPanelMaxCaps)
	}
	if _, ok := store.lookup(first.cap); ok {
		t.Fatalf("oldest grant should have been evicted")
	}

	// Expiry check.
	fresh, err := store.issue("demo", "p1", "ui/panel.html")
	if err != nil {
		t.Fatalf("issue fresh: %v", err)
	}
	now = now.Add(extensionPanelCapTTL + time.Second)
	if _, ok := store.lookup(fresh.cap); ok {
		t.Fatalf("expired grant must be refused")
	}
}

func makePanelTestExtensionZip(t *testing.T) []byte {
	t.Helper()
	market := `{
		"schema": "ws-extension-marketplace/v1",
		"name": "Panel Test Market",
		"extensions": [
			{
				"id": "panel-ext",
				"name": "Panel Extension",
				"version": "1.0.0",
				"description": "Extension with a sandboxed UI panel",
				"path": "panel-ext"
			}
		]
	}`
	manifest := `{
		"id": "panel-ext",
		"name": "Panel Extension",
		"version": "1.0.0",
		"protocol": "ws-ext/v1",
		"runtime": "python",
		"entrypoint": "adapter.py",
		"run_mode": "on-demand",
		"webhook_ingress": true,
		"config_schema": {
			"fields": [
				{"key": "endpoint", "type": "external_url", "label": "Endpoint"},
				{"key": "workspace", "type": "string", "label": "Workspace"},
				{"key": "api_key", "type": "secret", "label": "API Key"},
				{"key": "private_pem", "type": "multiline_secret", "label": "Private PEM"}
			]
		},
		"ui_panels": [
			{
				"id": "status",
				"title": "Status Panel",
				"description": "Non-secret panel",
				"entry": "ui/panel.html",
				"height": 280
			}
		]
	}`
	panelHTML := `<!doctype html><html><head><meta charset="utf-8"><script src="panel.js"></script></head><body><h1>Sandboxed Panel</h1></body></html>`
	panelJS := `window.panelLoaded = true;`
	adapterPy := `import sys
for line in sys.stdin:
    pass
`
	return makeTestZip(t, map[string][]byte{
		"marketplace.json":            []byte(market),
		"panel-ext/ws-extension.json": []byte(manifest),
		"panel-ext/adapter.py":        []byte(adapterPy),
		"panel-ext/ui/panel.html":     []byte(panelHTML),
		"panel-ext/ui/panel.js":       []byte(panelJS),
		"panel-ext/ui/secret.py":      []byte("print('blocked')"),
		"panel-ext/ui/.hidden.html":   []byte("<p>hidden</p>"),
	})
}

func TestExtensionPanelSecurityBoundariesAndZeroSecretLeakage(t *testing.T) {
	d, base, cookieVal := startExtensionTestDaemon(t, true, "")
	zipBytes := makePanelTestExtensionZip(t)

	archive, err := openCompanionArchive(zipBytes, newCompanionInflate())
	if err != nil {
		t.Fatalf("openCompanionArchive: %v", err)
	}
	market, err := readExtensionMarketplaceFromArchive(archive)
	if err != nil {
		t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
	}
	res, err := d.extensions.Install(d.companionOptions(), ExtensionInstallPlan{
		Archive: archive,
		Market:  market,
		Origin:  extensionSourceOrigin{Source: "https://example.invalid/panel.zip", SourceKind: "zip"},
	}, ExtensionInstallOptions{IDs: []string{"panel-ext"}, TrustConsent: true})
	if err != nil || len(res.Installed) != 1 {
		t.Fatalf("Install failed: err=%v res=%+v", err, res)
	}
	if _, err := d.extSupervisor.Register(ToExtensionPluginSpec(res.Installed[0]), false); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// Populate non-secret config, static config_secrets, adapter runtime_session, and webhook secret.
	secretAPI := "sk-panel-never-leak-api-secret-999"
	secretPEM := "-----BEGIN PRIVATE KEY-----\nPANEL_NEVER_LEAK_PEM\n-----END PRIVATE KEY-----"
	secretSession := "rt-session-token-never-leak-888"

	credStore := d.extensionCredStore()
	if _, err := credStore.SetExtensionPluginConfigSecret("panel-ext", "api_key", wscred.NewSecret(secretAPI)); err != nil {
		t.Fatalf("set api_key: %v", err)
	}
	if _, err := credStore.SetExtensionPluginConfigSecret("panel-ext", "private_pem", wscred.NewSecret(secretPEM)); err != nil {
		t.Fatalf("set private_pem: %v", err)
	}
	if _, err := credStore.SaveExtensionPluginRuntimeSession("panel-ext", map[string]any{"access_token": secretSession}); err != nil {
		t.Fatalf("set runtime_session: %v", err)
	}
	whSec, _, err := credStore.EnsureExtensionPluginWebhookSecret("panel-ext")
	if err != nil {
		t.Fatalf("ensure webhook secret: %v", err)
	}
	secretWebhook := whSec.Reveal()

	if _, err := d.extSupervisor.SetConfig("panel-ext", map[string]any{
		"endpoint":  "https://status.example.org",
		"workspace": "ws-panel",
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}

	// 1. Disabled extension must refuse panel session creation (403).
	resp, _ := doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/panels/status/session", base, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("disabled panel session status = %d, want 403", resp.StatusCode)
	}

	// Enable (on-demand: zero subprocess spawned, but extension is enabled).
	resp, body := doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/enable", base, cookieVal, map[string]any{"enabled": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("enable status = %d: %s", resp.StatusCode, body)
	}

	// 2. Open panel session and verify ZERO secret leakage in payload.
	resp, body = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/panels/status/session", base, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("panel session status = %d: %s", resp.StatusCode, body)
	}
	rawSession := string(body)
	for _, secret := range []string{secretAPI, secretPEM, "PANEL_NEVER_LEAK_PEM", secretSession, secretWebhook, "config_secrets", "runtime_session", "webhook_secret", "oauth_callback_url"} {
		if strings.Contains(rawSession, secret) {
			t.Fatalf("panel session response leaked sensitive data %q: %s", secret, rawSession)
		}
	}
	var sess struct {
		Cap      string                `json:"cap"`
		Channel  string                `json:"channel"`
		FrameURL string                `json:"frame_url"`
		Panel    ExtensionUIPanel      `json:"panel"`
		Context  extensionPanelContext `json:"context"`
	}
	if err := json.Unmarshal(body, &sess); err != nil {
		t.Fatalf("unmarshal session: %v", err)
	}
	if sess.Cap == "" || sess.Channel == "" || !strings.HasPrefix(sess.FrameURL, extensionPanelFramePrefix) {
		t.Fatalf("unexpected session envelope: %+v", sess)
	}
	if sess.Context.Config["endpoint"] != "https://status.example.org" || sess.Context.Config["workspace"] != "ws-panel" {
		t.Fatalf("non-secret config missing: %+v", sess.Context.Config)
	}
	if _, leaked := sess.Context.Config["api_key"]; leaked {
		t.Fatalf("secret key api_key present in panel context config")
	}

	// 3. Fetch the panel HTML without cookie (simulating sandboxed opaque-origin frame) and check strict CSP/headers.
	req, _ := http.NewRequest(http.MethodGet, base+sess.FrameURL, nil)
	req.Header.Set("Sec-Fetch-Dest", "iframe")
	frameResp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET frame_url: %v", err)
	}
	frameBody, _ := io.ReadAll(frameResp.Body)
	frameResp.Body.Close()
	if frameResp.StatusCode != http.StatusOK {
		t.Fatalf("GET frame_url status = %d, want 200", frameResp.StatusCode)
	}
	if !strings.Contains(string(frameBody), "Sandboxed Panel") {
		t.Fatalf("unexpected frame HTML body: %s", frameBody)
	}
	csp := frameResp.Header.Get("Content-Security-Policy")
	wantDirectives := []string{
		"sandbox allow-scripts",
		"default-src 'none'",
		"connect-src 'none'",
		"object-src 'none'",
		"base-uri 'none'",
		"form-action 'none'",
		"frame-ancestors 'self'",
		"script-src " + base + extensionPanelFramePrefix + sess.Cap + "/ 'unsafe-inline'",
	}
	for _, dir := range wantDirectives {
		if !strings.Contains(csp, dir) {
			t.Errorf("CSP %q missing required directive %q", csp, dir)
		}
	}
	if frameResp.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q, want nosniff", frameResp.Header.Get("X-Content-Type-Options"))
	}
	if frameResp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
		t.Errorf("X-Frame-Options = %q, want SAMEORIGIN", frameResp.Header.Get("X-Frame-Options"))
	}
	if frameResp.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer", frameResp.Header.Get("Referrer-Policy"))
	}

	// 4. Relative subresource load from opaque origin (Origin: null, Sec-Fetch-Dest: script) succeeds with ACAO: null.
	subURL := base + extensionPanelFramePrefix + sess.Cap + "/ui/panel.js"
	subReq, _ := http.NewRequest(http.MethodGet, subURL, nil)
	subReq.Header.Set("Origin", "null")
	subReq.Header.Set("Sec-Fetch-Dest", "script")
	subResp, err := http.DefaultClient.Do(subReq)
	if err != nil {
		t.Fatalf("GET panel.js: %v", err)
	}
	subBody, _ := io.ReadAll(subResp.Body)
	subResp.Body.Close()
	if subResp.StatusCode != http.StatusOK || !strings.Contains(string(subBody), "panelLoaded") {
		t.Fatalf("panel.js status=%d body=%s", subResp.StatusCode, subBody)
	}
	if subResp.Header.Get("Access-Control-Allow-Origin") != "null" {
		t.Fatalf("ACAO = %q, want null", subResp.Header.Get("Access-Control-Allow-Origin"))
	}

	// 5. Fetch metadata & cross-origin & non-loopback refusals.
	fetchReq, _ := http.NewRequest(http.MethodGet, base+sess.FrameURL, nil)
	fetchReq.Header.Set("Sec-Fetch-Dest", "empty")
	fetchResp, err := http.DefaultClient.Do(fetchReq)
	if err != nil {
		t.Fatalf("fetch probe: %v", err)
	}
	fetchResp.Body.Close()
	if fetchResp.StatusCode != http.StatusNotFound {
		t.Fatalf("Sec-Fetch-Dest: empty status = %d, want 404", fetchResp.StatusCode)
	}

	crossReq, _ := http.NewRequest(http.MethodGet, base+sess.FrameURL, nil)
	crossReq.Header.Set("Origin", "https://evil.example")
	crossResp, err := http.DefaultClient.Do(crossReq)
	if err != nil {
		t.Fatalf("cross-origin probe: %v", err)
	}
	crossResp.Body.Close()
	if crossResp.StatusCode != http.StatusNotFound {
		t.Fatalf("cross-origin status = %d, want 404", crossResp.StatusCode)
	}

	// Non-loopback peer in LAN mode must receive 404 (not served to LAN).
	lanReq := httptest.NewRequest(http.MethodGet, base+sess.FrameURL, nil)
	lanReq.RemoteAddr = "192.0.2.99:54321"
	lanRec := httptest.NewRecorder()
	d.handleExtensionPanelFrame(lanRec, lanReq)
	if lanRec.Code != http.StatusNotFound {
		t.Fatalf("non-loopback panel frame status = %d, want 404", lanRec.Code)
	}

	// 6. Path confinement, denylisted files, and non-web extensions must all return 404.
	blockedPaths := []string{
		"ws-extension.json",
		".ws-install.json",
		"adapter.py",
		"ui/secret.py",
		"ui/.hidden.html",
		"ui/../adapter.py",
		"ui/../ws-extension.json",
	}
	for _, rel := range blockedPaths {
		bReq, _ := http.NewRequest(http.MethodGet, base+extensionPanelFramePrefix+sess.Cap+"/"+rel, nil)
		bResp, err := http.DefaultClient.Do(bReq)
		if err != nil {
			t.Fatalf("blocked %s: %v", rel, err)
		}
		bResp.Body.Close()
		if bResp.StatusCode != http.StatusNotFound {
			t.Errorf("blocked path %q returned %d, want 404", rel, bResp.StatusCode)
		}
	}

	// Symlink escape inside ui/ must be refused by pinned openCompanionPackEntry.
	outsideFile := filepath.Join(t.TempDir(), "secret.html")
	if err := os.WriteFile(outsideFile, []byte("<p>escaped</p>"), 0o600); err == nil {
		symPath := filepath.Join(res.Installed[0].Dir, "ui", "escape.html")
		if err := os.Symlink(outsideFile, symPath); err == nil {
			sReq, _ := http.NewRequest(http.MethodGet, base+extensionPanelFramePrefix+sess.Cap+"/ui/escape.html", nil)
			sResp, err := http.DefaultClient.Do(sReq)
			if err != nil {
				t.Fatalf("symlink probe: %v", err)
			}
			sResp.Body.Close()
			if sResp.StatusCode != http.StatusNotFound {
				t.Errorf("symlink escape returned %d, want 404", sResp.StatusCode)
			}
		}
	}

	// 7. Explicit revoke invalidates the capability immediately.
	resp, _ = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/panels/status/revoke", base, cookieVal, map[string]any{"cap": sess.Cap})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("revoke status = %d, want 200", resp.StatusCode)
	}
	afterRevoke, err := http.Get(base + sess.FrameURL)
	if err != nil {
		t.Fatalf("after revoke GET: %v", err)
	}
	afterRevoke.Body.Close()
	if afterRevoke.StatusCode != http.StatusNotFound {
		t.Fatalf("after revoke status = %d, want 404", afterRevoke.StatusCode)
	}

	// 8. Disabling the extension revokes any active panel capabilities.
	resp, body = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/panels/status/session", base, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("second session status = %d: %s", resp.StatusCode, body)
	}
	var sess2 struct {
		FrameURL string `json:"frame_url"`
	}
	_ = json.Unmarshal(body, &sess2)
	resp, _ = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/enable", base, cookieVal, map[string]any{"enabled": false})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("disable status = %d", resp.StatusCode)
	}
	afterDisable, err := http.Get(base + sess2.FrameURL)
	if err != nil {
		t.Fatalf("after disable GET: %v", err)
	}
	afterDisable.Body.Close()
	if afterDisable.StatusCode != http.StatusNotFound {
		t.Fatalf("after disable status = %d, want 404", afterDisable.StatusCode)
	}

	// 9. Uninstalling the extension revokes active panel capabilities.
	resp, _ = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/enable", base, cookieVal, map[string]any{"enabled": true})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("re-enable status = %d", resp.StatusCode)
	}
	resp, body = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/panels/status/session", base, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("third session status = %d: %s", resp.StatusCode, body)
	}
	var sess3 struct {
		FrameURL string `json:"frame_url"`
	}
	_ = json.Unmarshal(body, &sess3)
	resp, body = doAuthJSON(t, http.MethodPost, base+"/api/extensions/panel-ext/uninstall", base, cookieVal, map[string]any{})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("uninstall status = %d: %s", resp.StatusCode, body)
	}
	afterUninstall, err := http.Get(base + sess3.FrameURL)
	if err != nil {
		t.Fatalf("after uninstall GET: %v", err)
	}
	afterUninstall.Body.Close()
	if afterUninstall.StatusCode != http.StatusNotFound {
		t.Fatalf("after uninstall status = %d, want 404", afterUninstall.StatusCode)
	}
}

func TestExtensionLocalDevReadPanelFilePinnedAndAuthoritative(t *testing.T) {
	opts, home := extensionTestOpts(t)
	dir, _ := localRegistryFixture(t, "local-panel")
	localRegistryWrite(t, filepath.Join(dir, "ui", "index.html"), []byte("local panel"))
	localRegistryWrite(t, filepath.Join(dir, "ui", "only-local.js"), []byte("local only"))
	s := &ExtensionStore{}
	ext := registerLocalDevFixture(t, s, opts, dir)
	wantDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	if ext.Dir != wantDir {
		t.Fatalf("registered dir %q, want canonical %q", ext.Dir, wantDir)
	}
	var opened []string
	s.open = func(parent companionPackFile, name string, directory bool) (companionPackFile, error) {
		opened = append(opened, name)
		if name == "ui" && parent == nil {
			t.Fatal("panel traversal lost root pin")
		}
		if name == "index.html" && parent == nil {
			t.Fatal("file read lost directory pin")
		}
		return openCompanionPackEntry(parent, name, directory)
	}
	got, err := s.ReadPanelFile(opts, "local-panel", "ui/index.html", 100)
	if err != nil || string(got) != "local panel" {
		t.Fatalf("local read %q: %v", got, err)
	}
	if len(opened) < 3 || opened[len(opened)-3] != ext.Dir || opened[len(opened)-2] != "ui" || opened[len(opened)-1] != "index.html" {
		t.Fatalf("unexpected pins: %v (want suffix [%s ui index.html])", opened, ext.Dir)
	}
	for _, rel := range []string{"", "/ui/index.html", "ui//index.html", "ui/./index.html", "ui/../index.html", `ui\index.html`, "ui/a:b.html"} {
		if _, err := s.ReadPanelFile(opts, "local-panel", rel, 100); err == nil {
			t.Errorf("accepted unsafe path %q", rel)
		}
	}
	if _, err := s.ReadPanelFile(opts, "local-panel", "ui/index.html", 2); err == nil {
		t.Fatal("ignored read limit")
	}
	outside := t.TempDir()
	localRegistryWrite(t, filepath.Join(outside, "outside.html"), []byte("outside"))
	for _, tc := range []struct{ target, link, rel string }{
		{filepath.Join(outside, "outside.html"), filepath.Join(dir, "ui", "escape.html"), "ui/escape.html"},
		{outside, filepath.Join(dir, "escape"), "escape/outside.html"},
	} {
		if err := os.Symlink(tc.target, tc.link); err != nil {
			t.Logf("symlink unavailable: %v", err)
			continue
		}
		if _, err := s.ReadPanelFile(opts, "local-panel", tc.rel, 100); err == nil {
			t.Fatalf("symlink escape: %s", tc.rel)
		}
	}
	// Case-folded managed paths remain authoritative, even when malformed or missing an asset.
	managed := filepath.Join(home, extensionDirName, "LOCAL-PANEL")
	localRegistryWrite(t, filepath.Join(managed, "ui", "index.html"), []byte("marketplace panel"))
	got, err = s.ReadPanelFile(opts, "local-panel", "ui/index.html", 100)
	if err != nil || string(got) != "marketplace panel" {
		t.Fatalf("authority %q: %v", got, err)
	}
	if _, err := s.ReadPanelFile(opts, "local-panel", "ui/only-local.js", 100); err == nil {
		t.Fatal("missing marketplace asset fell back to source_dir")
	}
}
