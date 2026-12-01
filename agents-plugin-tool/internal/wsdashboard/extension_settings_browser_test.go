package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsconfigservice"
	"github.com/kang-sw/devenv/internal/wscred"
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
	SetDevAssets(nil)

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
