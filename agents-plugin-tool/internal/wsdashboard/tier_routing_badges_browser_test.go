//go:build browser

package wsdashboard_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestTierRoutingBadgesBrowser drives the Global bundle badge editor in
// headless Chromium against the production settings backend: stage, save,
// reload, rename, Project-scope display, the lead tier picker, and delete.
// WS_TIER_ROUTING_SHOTS=<abs dir> saves the captures. Needs
// Playwright.
func TestTierRoutingBadgesBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_TIER_ROUTING_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_TIER_ROUTING_SHOTS must be absolute")
	}
	f := startTierRoutingFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/tier-routing-badges.browser.cjs", f.login, shots, f.ws1ID, f.wt1ID)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("tier routing badges in Chromium: %v", err)
	}
}
