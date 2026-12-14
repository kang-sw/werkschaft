//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Uses the existing isolated mixer fixture to exercise actual simulator ownership.
func TestCompanionRigStudioOnionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	ensurePlaywrightBrowsersPath(t)
	fx := startCompanionVrmBrowserFixture(t, "onion", func(c *CompanionConfig) { c.Enabled = true; c.Pack = "auto" })
	seedStudioMixerPack(t, filepath.Join(fx.packs, fx.vrm1ID))
	fx.d.companionPacks.reload(fx.d.companionOptions())
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 4*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-rig-studio-onion.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("Playwright or cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("onion browser: %v", err)
	}
}
