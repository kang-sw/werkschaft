//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslockview"
)

// TestCompanionVrmBadgeUnit runs the headless Node contracts for the lapel pin:
// geometry/disposal, raycast placement and fallback, VRM 0.x/1.0 orientation,
// and calibration offset/toggle/reset.
func TestCompanionVrmBadgeUnit(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-vrm-badge.test.cjs")
}

// TestCompanionVrmBadgeCalibrationAdditive pins the T0 contract of the Rig
// Studio lapel-pin calibration: `calibration.badge` is an additive key that the
// calibration route validator and the manifest catalog accept unchanged (they
// only constrain `props`), so packs saved by a new Studio stay loadable by an
// older daemon and an older dashboard simply ignores it.
func TestCompanionVrmBadgeCalibrationAdditive(t *testing.T) {
	badge := `{"badge":{"enabled":false,"offset":[0.012,-0.01,0.004],"scale":1.2},"props":{"mug":{"scale":1.2}}}`
	if err := validateCompanionCalibration([]byte(badge)); err != nil {
		t.Fatalf("calibration.badge must pass the route validator: %v", err)
	}
	cat, warnings := companionTestCatalog(t, companionTestVRMManifest("studio", "model.vrm", `,"calibration":`+badge))
	if len(warnings) != 0 || !cat.hasCalibration {
		t.Fatalf("calibration.badge must load without warnings: %v %+v", warnings, cat)
	}
}

// TestCompanionVrmBadgeBrowser verifies the Werkschaft CI 3D lapel pin on real
// VRM 0.x and 1.0 avatars: one-time upperChest/chest surface raycast fit on the
// wearer's left lapel facing front in the live dashboard overlay, bone-rigid
// parenting, and the Rig Studio calibration section (toggle, offset/scale
// sliders, Reset to Auto-Raycast, save -> dashboard overlay re-fit).
// Optional WS_COMPANION_BADGE_QA_SHOTS (absolute dir) writes close-up lapel,
// oblique, profile, half-body, dashboard idle/typing and Studio UI PNGs.
func TestCompanionVrmBadgeBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	shots := os.Getenv("WS_COMPANION_BADGE_QA_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_BADGE_QA_SHOTS must be absolute")
	}
	fx := startCompanionVrmBrowserFixture(t, "badge")
	// The dashboard shell reads the lock projection on load; without a bound
	// lock service /api/locks answers 503.
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		fx.d.SetLockService(nil)
		if err := projection.Close(); err != nil {
			t.Error(err)
		}
	})
	fx.d.SetLockService(wakeLockService{projection})
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-vrm-badge.browser.cjs", fx.base, shots, fx.vrm0ID, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium VRM CI lapel pin verification: %v", err)
	}
}
