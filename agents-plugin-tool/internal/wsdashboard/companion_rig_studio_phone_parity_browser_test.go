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

// TestCompanionRigStudioPhoneParityBrowser scrubs std:motion/phone_check in Rig
// Studio and checks the palm-fitted phone plus the desk laptop. Optional
// WS_PHONE_PARITY_QA_SHOTS (absolute dir) saves real-VRM PNGs and requires
// WS_VRM0_SAMPLE and WS_VRM1_SAMPLE.
func TestCompanionRigStudioPhoneParityBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_PHONE_PARITY_QA_SHOTS")
	if shots != "" && (!filepath.IsAbs(shots) || os.Getenv("WS_VRM0_SAMPLE") == "" || os.Getenv("WS_VRM1_SAMPLE") == "") {
		t.Fatal("WS_PHONE_PARITY_QA_SHOTS requires an absolute directory and both real VRM fixtures")
	}
	fx := startCompanionVrmBrowserFixture(t, "phone-parity")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-rig-studio-phone-parity.browser.cjs", fx.base, shots, fx.vrm0ID, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Rig Studio phone parity browser verification: %v", err)
	}
}
