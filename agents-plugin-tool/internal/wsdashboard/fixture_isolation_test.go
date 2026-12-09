package wsdashboard

import (
	"os"
	"testing"
)

func TestDashboardFixtureIsolation(t *testing.T) {
	for _, key := range []string{"WS_DASHBOARD_PORT", "WS_SESSION_KEY", "WS_RELAY_URL", "WERKSCHAFT_RELAY_URL"} {
		t.Setenv(key, "host-value")
	}
	f := startPageFixture(t)
	for _, key := range []string{"WS_DASHBOARD_PORT", "WS_SESSION_KEY", "WS_RELAY_URL", "WERKSCHAFT_RELAY_URL"} {
		if got := os.Getenv(key); got != "" {
			t.Errorf("inherited %s = %q", key, got)
		}
	}
	// Startup is synchronous: an absent manager and join channel prove no
	// pricing goroutine was launched, without a network observation window.
	if f.d.planUsage == nil || f.d.planUsage.pricing != nil || f.d.planUsage.pricingDone != nil {
		t.Fatal("fixture started an external pricing refresh")
	}
	if f.d.Endpoint().Port == 0 {
		t.Fatal("fixture did not publish its bound port")
	}
}

func TestDashboardFixtureExplicitEnvOverride(t *testing.T) {
	t.Setenv("WS_FIXTURE_OVERRIDE", "host")
	d := startIndexedDaemon(t, t.TempDir(), newFakeSource(), 0, func(*DaemonOptions) {
		t.Setenv("WS_FIXTURE_OVERRIDE", "fixture")
	})
	if os.Getenv("WS_FIXTURE_OVERRIDE") != "fixture" {
		t.Fatal("explicit fixture override was cleared")
	}
	if d.planUsage.pricing != nil {
		t.Fatal("fixture pricing enabled")
	}
}
