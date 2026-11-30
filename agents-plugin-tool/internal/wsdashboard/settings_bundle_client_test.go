package wsdashboard

import "testing"

func TestFrontendSettingsBundle(t *testing.T) {
	runNodeTestSuite(t, "frontend-settings-bundle.test.js")
}

func TestTierRoutingModel(t *testing.T) {
	runNodeTestSuite(t, "testdata/tier-routing-model.test.cjs")
}

func TestTierRoutingUI(t *testing.T) {
	runNodeTestSuite(t, "testdata/tier-routing-ui.test.cjs")
}

func TestFrontendSettingsNav(t *testing.T) {
	runNodeTestSuite(t, "frontend-settings-nav.test.js")
}

func TestOpenSettingsAllowsEverySidebarSection(t *testing.T) {
	for _, name := range []string{"workflow", "prompts", "agents", "tier_routing", "profiles", "account", "voice",
		"companion", "companion_avatars", "companion_soul", "compaction", "adapters"} {
		if !allowedUISettingsSection[name] {
			t.Errorf("open_settings section %q is not allowlisted", name)
		}
	}
}
