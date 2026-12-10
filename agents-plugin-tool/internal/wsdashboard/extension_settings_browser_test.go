//go:build browser

package wsdashboard

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsdevassets"
)

func extensionSettingsBackend(t *testing.T) *ConfigBackend {
	t.Helper()
	catalog, err := wsconfigservice.NewCatalog([]wsconfigservice.Rule{
		{Key: ExtensionSourcesKey, Type: "string", Default: "", GlobalOnly: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	cfgHome := filepath.Join(t.TempDir(), "global")
	cacheHome := filepath.Join(t.TempDir(), "cache")
	if err := os.MkdirAll(cfgHome, 0o700); err != nil {
		t.Fatal(err)
	}
	return &ConfigBackend{
		Catalog: catalog,
		Options: wsconfig.Options{CacheHome: cacheHome, ConfigHome: cfgHome},
		Session: func(Registration) (wsconfigservice.SessionLayer, wsconfig.SessionWriter, string, bool) {
			return wsconfigservice.SessionLayer{}, nil, "", true
		},
	}
}

// TestExtensionSettingsBrowser verifies the Phase 3 Item 4 Settings -> Extensions
// UI end-to-end in real headless Chromium against a live wsdashboard.Daemon and
// live Python 3 ws-ext/v1 adapter:
//   - empty marketplace source prompt (no embedded official catalog)
//   - adding a source, browsing, installing with explicit trust consent
//   - enable/disable (process count follows: 0 -> running PID -> 0)
//   - run_mode toggle (background <-> on-demand)
//   - declarative config_schema save with masked secrets never returned to the page
//   - status badges (reauth_required / connected) and multi-step interactive re-auth
//     prompt rendering a committed challenge_asset_blob_id PNG image + submitting auth
func TestExtensionSettingsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	requirePython3InDashboardTest(t)
	ensurePlaywrightBrowsersPath(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	zipBytes := makePhase3MarketplaceZip(t)
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/zip")
		_, _ = w.Write(zipBytes)
	}))
	defer tlsSrv.Close()

	backend := extensionSettingsBackend(t)
	credStore := wscred.NewStore(filepath.Join(t.TempDir(), "credentials.json"))

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
		o.Credentials = credStore
	})
	f.d.extFetch.http = &companionFetcher{
		refuse: func(netip.Addr) bool { return false },
		tls:    tlsSrv.Client().Transport.(*http.Transport).TLSClientConfig,
	}
	cookieVal, err := f.d.localhostCookieValue()
	if err != nil {
		t.Fatalf("localhostCookieValue: %v", err)
	}
	sourceURL := tlsSrv.URL + "/market.zip"

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(
		ctx,
		"node",
		"testdata/extension-settings.browser.cjs",
		f.base,
		cookieVal,
		sourceURL,
	).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium extension settings test: %v", err)
	}
}

// TestExtensionSandboxedPanelBrowser verifies Phase 4 sandboxed extension UI
// panels in real headless Chromium against a live wsdashboard.Daemon:
//   - iframe sandbox="allow-scripts" (opaque "null" origin, no parent DOM, no cookies)
//   - CSP connect-src 'none' blocks fetch() to both relative and daemon origin URLs
//   - host-mediated postMessage capabilities (ready/init, get_context, set_height,
//     notify, non-secret save_config) work while rejecting secret keys and unknown ops
//   - zero wscred secrets / runtime_session / webhook secrets ever reach the iframe
//   - switching sections tears down the iframe cleanly and revokes its capability URL
func TestExtensionSandboxedPanelBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	ensurePlaywrightBrowsersPath(t)

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	backend := extensionSettingsBackend(t)
	credStore := wscred.NewStore(filepath.Join(t.TempDir(), "credentials.json"))

	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
		o.Credentials = credStore
	})

	secretAPI := "sk-chromium-panel-secret-must-not-leak"
	secretPEM := "CHROMIUM_PEM_SECRET_DO_NOT_LEAK"
	secretSession := "rt-chromium-session-secret-do-not-leak"

	panelHTML := `<!doctype html>
<html>
<head><meta charset="utf-8"><script src="panel.js"></script></head>
<body><pre id="probe-out">pending</pre></body>
</html>`
	panelJS := `(function () {
  var channel = null;
  var seq = 0;
  var pending = new Map();
  var loadCount = 1;

  function callHost(type, extra) {
    return new Promise(function (resolve) {
      var id = "r" + (++seq);
      pending.set(id, resolve);
      window.parent.postMessage(Object.assign({wsExtPanel: "v1", channel: channel, id: id, type: type}, extra || {}), "*");
    });
  }

  function step(s) {
    var el = document.getElementById("probe-out");
    if (el) el.textContent = "step:" + s;
  }

  async function runProbes(initMsg) {
    step("init_received");
    channel = initMsg.channel;
    var res = {
      origin: window.origin,
      cookieBlocked: false,
      loadCount: loadCount,
      parentDocBlocked: false,
      fetchRelBlocked: false,
      fetchAbsBlocked: false,
      initRaw: JSON.stringify(initMsg),
      initConfig: initMsg.context && initMsg.context.config
    };
    try {
      void document.cookie;
      res.cookieBlocked = false;
    } catch (_e) {
      res.cookieBlocked = true;
    }
    try {
      void window.parent.document.cookie;
      res.parentDocBlocked = false;
    } catch (_e) {
      res.parentDocBlocked = true;
    }
    step("before_fetch_rel");
    try {
      await fetch("/api/extensions");
      res.fetchRelBlocked = false;
    } catch (_e) {
      res.fetchRelBlocked = true;
    }
    step("before_fetch_abs");
    try {
      await fetch("` + f.base + `/api/extensions");
      res.fetchAbsBlocked = false;
    } catch (_e) {
      res.fetchAbsBlocked = true;
    }

    step("before_get_context");
    var ctxReply = await callHost("get_context");
    res.ctxRaw = JSON.stringify(ctxReply);

    step("before_secret_save");
    res.secretSave = await callHost("save_config", {config: {api_key: "stolen"}});
    step("before_unknown");
    res.unknownCap = await callHost("get_secrets");
    step("before_nonsecret_save");
    res.nonSecretSave = await callHost("save_config", {config: {workspace: "ws-from-panel"}});
    step("before_height");
    res.heightReply = await callHost("set_height", {height: 410});
    res.heightClamp = await callHost("set_height", {height: 9999});
    step("before_notify");
    res.notifyReply = await callHost("notify", {level: "ok", message: "Panel probe ok"});

    var out = document.getElementById("probe-out");
    out.textContent = JSON.stringify(res);
    out.setAttribute("data-done", "1");
  }

  window.addEventListener("message", function (ev) {
    var msg = ev.data;
    if (!msg || typeof msg !== "object" || msg.wsExtPanel !== "v1") return;
    if (msg.type === "init" && !channel) {
      runProbes(msg).catch(function (e) { step("err:" + (e && e.message)); });
      return;
    }
    if (msg.id && pending.has(msg.id)) {
      var resolve = pending.get(msg.id);
      pending.delete(msg.id);
      resolve(msg);
    }
  });

  window.addEventListener("DOMContentLoaded", function () {
    step("dom_loaded");
    window.parent.postMessage({wsExtPanel: "v1", type: "ready"}, "*");
  });
})();`

	zipBytes := makeTestZip(t, map[string][]byte{
		"marketplace.json": []byte(`{
			"schema": "ws-extension-marketplace/v1",
			"name": "Browser Panel Market",
			"extensions": [
				{
					"id": "panel-ext",
					"name": "Panel Extension",
					"version": "1.0.0",
					"description": "Extension with sandboxed UI panel",
					"path": "panel-ext"
				}
			]
		}`),
		"panel-ext/ws-extension.json": []byte(`{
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
					"description": "Sandboxed panel",
					"entry": "ui/panel.html",
					"height": 280
				}
			]
		}`),
		"panel-ext/adapter.py":    []byte("import sys\nfor _ in sys.stdin:\n    pass\n"),
		"panel-ext/ui/panel.html": []byte(panelHTML),
		"panel-ext/ui/panel.js":   []byte(panelJS),
	})

	archive, err := openCompanionArchive(zipBytes, newCompanionInflate())
	if err != nil {
		t.Fatalf("openCompanionArchive: %v", err)
	}
	market, err := readExtensionMarketplaceFromArchive(archive)
	if err != nil {
		t.Fatalf("readExtensionMarketplaceFromArchive: %v", err)
	}
	instRes, err := f.d.extensions.Install(f.d.companionOptions(), ExtensionInstallPlan{
		Archive: archive,
		Market:  market,
		Origin:  extensionSourceOrigin{Source: "https://example.invalid/panel.zip", SourceKind: "zip"},
	}, ExtensionInstallOptions{IDs: []string{"panel-ext"}, TrustConsent: true})
	if err != nil || len(instRes.Installed) != 1 {
		t.Fatalf("Install: err=%v res=%+v", err, instRes)
	}
	if _, err := f.d.extSupervisor.Register(ToExtensionPluginSpec(instRes.Installed[0]), false); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if _, err := f.d.extSupervisor.SetEnabled(context.Background(), "panel-ext", true); err != nil {
		t.Fatalf("SetEnabled: %v", err)
	}
	if _, err := f.d.extSupervisor.SetConfig("panel-ext", map[string]any{
		"endpoint":  "https://api.example.org",
		"workspace": "ws-alpha",
	}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	if _, err := credStore.SetExtensionPluginConfigSecret("panel-ext", "api_key", wscred.NewSecret(secretAPI)); err != nil {
		t.Fatalf("SetExtensionPluginConfigSecret api_key: %v", err)
	}
	if _, err := credStore.SetExtensionPluginConfigSecret("panel-ext", "private_pem", wscred.NewSecret(secretPEM)); err != nil {
		t.Fatalf("SetExtensionPluginConfigSecret private_pem: %v", err)
	}
	if _, err := credStore.SaveExtensionPluginRuntimeSession("panel-ext", map[string]any{"token": secretSession}); err != nil {
		t.Fatalf("SaveExtensionPluginRuntimeSession: %v", err)
	}
	whSec, _, err := credStore.EnsureExtensionPluginWebhookSecret("panel-ext")
	if err != nil {
		t.Fatalf("EnsureExtensionPluginWebhookSecret: %v", err)
	}

	cookieVal, err := f.d.localhostCookieValue()
	if err != nil {
		t.Fatalf("localhostCookieValue: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(
		ctx,
		"node",
		"testdata/extension-sandboxed-panel.browser.cjs",
		f.base,
		cookieVal,
		secretAPI,
		secretPEM,
		secretSession,
		whSec.Reveal(),
	).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium sandboxed panel test: %v", err)
	}
}

// TestExtensionLocalDevSettingsBrowser exercises live consent drift and safe
// unregister against an in-place developer directory.
func TestExtensionLocalDevSettingsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	requirePython3InDashboardTest(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	backend := extensionSettingsBackend(t)
	credStore := wscred.NewStore(filepath.Join(t.TempDir(), "credentials.json"))
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
		o.Credentials = credStore
	})
	localDir := filepath.Join(t.TempDir(), "local-dev-ext")
	manifest := `{"id":"local-dev-ext","name":"Local Dev Extension","version":"1.0.0","protocol":"ws-ext/v1","runtime":"python","entrypoint":"adapter_v1.py","run_mode":"background","config_schema":{"fields":[{"key":"workspace","type":"string","label":"Workspace"},{"key":"api_key","type":"secret","label":"API Key"}]}}`
	adapter := `import json
import sys
for line in sys.stdin:
    msg = json.loads(line)
    method = msg.get("method")
    if "id" not in msg:
        continue
    result = {"ok": True}
    if method == "ext/initialize":
        result = {"protocol": "ws-ext/v1", "name": "Local Dev Adapter", "version": "1.0.0", "capabilities": []}
    elif method == "ext/test_connection":
        result = {"status": "connected"}
    print(json.dumps({"jsonrpc": "2.0", "id": msg["id"], "result": result}), flush=True)
    if method == "ext/shutdown":
        break
`
	files := map[string][]byte{
		"ws-extension.json": []byte(manifest),
		"adapter_v1.py":     []byte(adapter),
		"adapter_v2.py":     []byte("# second entrypoint\n" + adapter),
		"README.md":         []byte("Developer working tree; preserve these bytes.\n"),
		".git/HEAD":         []byte("ref: refs/heads/local-development\n"),
	}
	for name, content := range files {
		path := filepath.Join(localDir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// The browser replaces only the entrypoint token, preserving all other bytes.
	files["ws-extension.json"] = []byte(strings.Replace(manifest, "adapter_v1.py", "adapter_v2.py", 1))
	cookieVal, err := f.d.localhostCookieValue()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/extension-local-dev.browser.cjs", f.base, cookieVal, localDir).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium local development settings test: %v", err)
	}
	for name, want := range files {
		got, err := os.ReadFile(filepath.Join(localDir, name))
		if err != nil {
			t.Fatalf("developer file %s: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("developer file %s changed during unregister", name)
		}
	}
	if snapshot, found := f.d.extSupervisor.Snapshot("local-dev-ext"); found {
		t.Errorf("unregistered extension remains in supervisor: %+v", snapshot)
	}
	raw, err := os.ReadFile(filepath.Join(backend.Options.ConfigHome, "extensions-local.json"))
	if err != nil {
		t.Fatal(err)
	}
	var registry struct {
		Extensions map[string]json.RawMessage `json:"extensions"`
	}
	if err := json.Unmarshal(raw, &registry); err != nil {
		t.Fatal(err)
	}
	if _, found := registry.Extensions["local-dev-ext"]; found {
		t.Error("unregistered extension remains in registry")
	}
}
