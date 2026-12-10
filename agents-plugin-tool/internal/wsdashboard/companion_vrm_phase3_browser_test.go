//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// TestCompanionVrmPhase3MotionBrowser verifies Phase 3 organic animation,
// Soul 5-axis mood ambient bridge, live bleed/roam metafiction choreography,
// all 5 interruption guards (narrow <1600px, rail collapse, [data-fdim] modal,
// document.hidden, session switch), zero ghost pixels outside active scissor,
// zero .shell-bottom overlap, and seamless rail overlay preservation across
// Dark & Light themes on real VRM 0.x and VRM 1.0 avatars.
// Optional WS_COMPANION_PHASE3_QA_SHOTS (absolute dir) writes the Phase 3
// Dark/Light x VRM 0.x/1.0 bleed/roam contact sheets.
func TestCompanionVrmPhase3MotionBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	shots := os.Getenv("WS_COMPANION_PHASE3_QA_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_PHASE3_QA_SHOTS must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "phase3")
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-vrm-phase3-motion.browser.cjs", fx.base, shots, fx.vrm0ID, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium VRM Phase 3 motion/metafiction verification: %v", err)
	}
}
