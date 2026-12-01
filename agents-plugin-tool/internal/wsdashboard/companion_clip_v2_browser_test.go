package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCompanionClipV2Browser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	shots := os.Getenv("WS_CLIP_V2_QA_SHOTS")
	if shots != "" && (!filepath.IsAbs(shots) || os.Getenv("WS_VRM0_SAMPLE") == "" || os.Getenv("WS_VRM1_SAMPLE") == "") {
		t.Fatal("WS_CLIP_V2_QA_SHOTS requires an absolute directory and both real VRM fixtures")
	}
	fx := startCompanionVrmBrowserFixture(t, "clip-v2")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-clip-v2.browser.cjs", fx.base, shots, fx.vrm0ID, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Companion clip v2 browser verification: %v", err)
	}
}
