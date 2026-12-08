package wsdashboard

import "testing"

func TestFrontendSettingsBundle(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-bundle.test.js")
}

func TestTierRoutingModel(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-model.test.cjs")
}

func TestTierRoutingUI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-ui.test.cjs")
}

func TestTierRoutingScopeUI(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-scope-ui.test.cjs")
}

func TestSettingsTransferHooks(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/settings-transfer-hooks.test.cjs")
}

func TestFrontendSettingsNav(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-nav.test.js")
}

func TestFrontendSettingsSearch(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "frontend-settings-search.test.js")
}

func TestOpenSettingsAllowsEverySidebarSection(t *testing.T) {
	for _, name := range []string{"workflow", "prompts", "tiers", "tier_routing", "agents", "execution", "review", "hosted", "extensions", "profiles", "account", "voice",
		"appearance", "scenery", "companion", "companion_avatars", "companion_soul", "compaction", "adapters"} {
		if !allowedUISettingsSection[name] {
			t.Errorf("open_settings section %q is not allowlisted", name)
		}
	}
}

func TestTierRoutingBundleOps(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/tier-routing-bundle-ops.test.cjs")
}
