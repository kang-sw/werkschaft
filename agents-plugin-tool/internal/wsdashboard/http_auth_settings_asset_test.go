package wsdashboard

import (
	"bytes"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestHTTPAuthStoreAndRequestCardsShip verifies that the Settings HTTP Auth
// Store panel ships in the settings bundle ahead of its section wiring, the
// lead secret request cards ship in the dashboard bundle after the shared
// modal, both surfaces carry their styles, and the shared classic model
// (window.WsHTTPAuthModel) rides along in both bundles.
func TestHTTPAuthStoreAndRequestCardsShip(t *testing.T) {
	idx := func(list []string, name string) int {
		i := slices.Index(list, name)
		if i < 0 {
			t.Fatalf("bundle missing %s", name)
		}
		return i
	}
	if idx(dashboardSettingsScriptFiles, httpAuthRequestsModelModule) > idx(dashboardSettingsScriptFiles, "dashboard-settings-http-auth.js") ||
		idx(dashboardSettingsScriptFiles, "dashboard-settings-http-auth.js") > idx(dashboardSettingsScriptFiles, "dashboard-settings.js") {
		t.Fatal("settings bundle must load the model, then the HTTP auth panel, before dashboard-settings.js")
	}
	if idx(dashboardScriptFiles, httpAuthModalModule) > idx(dashboardScriptFiles, httpAuthRequestsModelModule) ||
		idx(dashboardScriptFiles, httpAuthRequestsModelModule) > idx(dashboardScriptFiles, "dashboard-http-auth-requests.js") ||
		idx(dashboardScriptFiles, "dashboard-session-hire.js") > idx(dashboardScriptFiles, "dashboard-http-auth-requests.js") {
		t.Fatal("dashboard bundle must load the modal and model before the request cards, after session hire")
	}
	idx(dashboardStyleFiles, "dashboard-http-auth-requests.css")

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(assets.data.SettingsCSS), ".hs-store") {
		t.Fatal("settings CSS missing the HTTP Auth Store styles")
	}
	if !strings.Contains(string(assets.data.CSS), ".d-hq-card") {
		t.Fatal("dashboard CSS missing the request card styles")
	}
	if !strings.Contains(string(assets.data.SettingsScript), "WsSettingsHTTPAuth") || !strings.Contains(string(assets.data.Script), "WsHTTPAuthRequests") {
		t.Fatal("settings or dashboard script missing the HTTP auth surfaces")
	}

	raw, err := embeddedDashboardAsset(httpAuthRequestsModelModule)
	if err != nil {
		t.Fatal(err)
	}
	if generatedModuleOptional(httpAuthRequestsModelModule) && os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "1" {
		if len(raw) != 0 {
			t.Fatal("expected empty http auth model fragment without a frontend build")
		}
		t.Skip("frontend build has not run; node frontend/build.mjs emits " + httpAuthRequestsModelModule)
	}
	if !bytes.Contains(raw, []byte("WsHTTPAuthModel =")) {
		t.Fatalf("%s missing classic global export WsHTTPAuthModel", httpAuthRequestsModelModule)
	}
	for name, script := range map[string]string{"Script": string(assets.data.Script), "SettingsScript": string(assets.data.SettingsScript)} {
		if !strings.Contains(script, string(raw)) {
			t.Fatalf("%s missing the http auth model classic build", name)
		}
	}
}
