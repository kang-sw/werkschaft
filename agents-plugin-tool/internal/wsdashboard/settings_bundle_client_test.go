package wsdashboard

import (
	"testing"
)

func TestOpenSettingsAllowsEverySidebarSection(t *testing.T) {
	for _, name := range []string{"workflow", "prompts", "tiers", "tier_routing", "agents", "execution", "review", "hosted", "extensions", "profiles", "account", "voice",
		"appearance", "scenery", "companion", "companion_avatars", "companion_soul", "compaction", "adapters", "about", "http_auth"} {
		if !allowedUISettingsSection[name] {
			t.Errorf("open_settings section %q is not allowlisted", name)
		}
	}
}
