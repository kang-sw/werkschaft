package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestDashboardFixtureIsolation(t *testing.T) {
	// Use a fresh test process so these really are inherited startup values,
	// rather than intentional in-test overrides.
	if os.Getenv("DASHBOARD_ISOLATION_CHILD") != "1" {
		ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 30*time.Second))
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestDashboardFixtureIsolation$")
		cmd.Env = append(os.Environ(), "DASHBOARD_ISOLATION_CHILD=1", "WS_DASHBOARD_PORT=29417", "WS_SESSION_KEY=host-key", "WS_RELAY_URL=host-relay", "WERKSCHAFT_RELAY_URL=host-relay", "WS_RSRC_DEV_CHECKOUT=/host/checkout", "WS_CACHE_HOME=/host/cache", "WS_CONFIG_HOME=/host/config", "WS_PI_LOGIN_PROVIDER=host-provider")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("isolated test process: %v\n%s", err, out)
		}
		return
	}
	f := startPageFixture(t)
	for _, key := range []string{"WS_DASHBOARD_PORT", "WS_SESSION_KEY", "WS_RELAY_URL", "WERKSCHAFT_RELAY_URL", "WS_RSRC_DEV_CHECKOUT", "WS_CACHE_HOME", "WS_CONFIG_HOME", "WS_PI_LOGIN_PROVIDER"} {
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
	t.Setenv("WS_FIXTURE_OVERRIDE", "fixture")
	t.Setenv("WERKSCHAFT_FIXTURE_OVERRIDE", "fixture")
	d := startIndexedDaemon(t, t.TempDir(), newFakeSource(), 0)
	if os.Getenv("WS_FIXTURE_OVERRIDE") != "fixture" || os.Getenv("WERKSCHAFT_FIXTURE_OVERRIDE") != "fixture" {
		t.Fatal("explicit fixture override was cleared")
	}
	if d.planUsage.pricing != nil {
		t.Fatal("fixture pricing enabled")
	}
}
