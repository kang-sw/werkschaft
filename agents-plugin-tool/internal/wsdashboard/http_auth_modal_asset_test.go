package wsdashboard

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wsi18n"
)

// TestReadWithWordNavServesHTTPAuthModal verifies that the shared HTTP auth
// modal resolves from the generated assets only: a dev root missing the build
// never falls back to a static read, and a built dev root serves the
// compiled classic script.
func TestReadWithWordNavServesHTTPAuthModal(t *testing.T) {
	src := t.TempDir()
	for _, dir := range wsdevassets.AssetDirs {
		if err := os.MkdirAll(filepath.Join(src, dir), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gen := filepath.Join(src, devAssetDir, generatedAssetDir)
	if err := os.MkdirAll(gen, 0o755); err != nil {
		t.Fatal(err)
	}
	root, err := wsdevassets.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	read := func(revision uint64) ([]byte, error) {
		snap := &wsdevassets.Snapshot{Root: root, Revision: revision}
		return readWithWordNavFor(snap, func(name string) ([]byte, error) {
			t.Fatalf("generated module reached static reader: %s", name)
			return nil, nil
		})(httpAuthModalModule)
	}

	raw, err := read(0)
	assertMissingOptionalModuleRead(t, httpAuthModalModule, raw, err)

	const script = "var WsHTTPAuthModal = (() => ({}))();\n"
	if err := os.WriteFile(filepath.Join(gen, httpAuthModalModule), []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	if raw, err := read(1); err != nil || string(raw) != script {
		t.Fatalf("live module = %q, %v", raw, err)
	}
}

// TestHTTPAuthModalShipsInDashboardAndSettings verifies that both owner
// surfaces that open the modal (the dashboard frame for lead request cards
// and Forge, and the Settings page) carry the classic build and its styles.
func TestHTTPAuthModalShipsInDashboardAndSettings(t *testing.T) {
	if !slices.Contains(dashboardScriptFiles, httpAuthModalModule) || !slices.Contains(dashboardSettingsScriptFiles, httpAuthModalModule) {
		t.Fatal("http auth modal must be listed in both the dashboard and settings script bundles")
	}
	if !slices.Contains(dashboardStyleFiles, "dashboard-http-auth-modal.css") {
		t.Fatal("dashboard style bundle missing dashboard-http-auth-modal.css")
	}
	raw, err := embeddedDashboardAsset(httpAuthModalModule)
	if err != nil {
		t.Fatal(err)
	}
	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.SettingsCSS), ".d-ha-scrim") || !strings.Contains(string(assets.data.CSS), ".d-ha-scrim") {
		t.Fatal("dashboard or settings CSS missing the http auth modal styles")
	}
	if generatedModuleOptional(httpAuthModalModule) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		if len(raw) != 0 {
			t.Fatal("expected empty http auth modal fragment without a frontend build")
		}
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + httpAuthModalModule)
	}
	if !bytes.Contains(raw, []byte("WsHTTPAuthModal =")) {
		t.Fatalf("%s missing classic global export WsHTTPAuthModal", httpAuthModalModule)
	}
	for name, script := range map[string]string{"Script": string(assets.data.Script), "SettingsScript": string(assets.data.SettingsScript)} {
		if !strings.Contains(script, string(raw)) {
			t.Fatalf("%s missing the http auth modal classic build", name)
		}
	}

	// The generic OAuth2 form ships in the same build: its field IDs, its start
	// request, and strings that every Settings language table carries.
	for _, token := range []string{`"method-"`, `"authorize-endpoint"`, `"extra-authorize-params"`, `"generic_client_secret"`,
		`"/oauth/pkce/start"`, "authorize_endpoint", "extra_authorize_params"} {
		if !bytes.Contains(raw, []byte(token)) {
			t.Errorf("%s missing generic sign-in token %s", httpAuthModalModule, token)
		}
	}
	keys := map[string]bool{"js.http_auth.modal.method.generic": true}
	for _, m := range regexp.MustCompile(`"(js\.http_auth\.modal\.generic\.[a-z_]+)"`).FindAllSubmatch(raw, -1) {
		keys[string(m[1])] = true
	}
	if len(keys) == 1 {
		t.Errorf("%s names no generic sign-in strings", httpAuthModalModule)
	}
	for _, lang := range wsi18n.Languages() {
		table := settingsClientTable(t, assets, lang.Code)
		for key := range keys {
			if table[key] == "" || table[key] == key {
				t.Errorf("%s: Settings table missing %s", lang.Code, key)
			}
		}
	}
}
