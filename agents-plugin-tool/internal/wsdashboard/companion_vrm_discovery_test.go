package wsdashboard

import (
	"strings"
	"testing"
)

// TestSettingsScriptLoadsVrmDiscoveryBeforePacks: the Settings concatenation
// defines window.WsVrmDiscovery before the packs fragment that consumes it.
func TestSettingsScriptLoadsVrmDiscoveryBeforePacks(t *testing.T) {
	a, err := loadDashboardAssets()
	if err != nil {
		t.Fatal(err)
	}
	script := string(a.data.SettingsScript)
	helper := strings.Index(script, "window.WsVrmDiscovery = ")
	packs := strings.Index(script, "window.WsSettingsCompanionPacks = ")
	if helper < 0 || packs < 0 {
		t.Fatalf("settings script missing helper (%d) or packs (%d) definition", helper, packs)
	}
	if helper > packs {
		t.Fatalf("window.WsVrmDiscovery defined at %d after packs at %d; the helper must load first", helper, packs)
	}
}
