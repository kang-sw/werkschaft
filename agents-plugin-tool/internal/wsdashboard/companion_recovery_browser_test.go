//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// companionRecoveryStageScript speaks the update contract cleanly so a healthy
// mount runs the primary pack conductor directly without pre-caching the
// default conductor script.
const companionRecoveryStageScript = `export function update(dtMs, events, ctx) {
  return {
    base: { clip: "idle", loop: true, seq: 1 },
    expression: "happy"
  };
}
`

// TestCompanionRecoveryBrowser verifies the Phase 2 stage recovery pill
// visibility matrix, slot-width geometry (220/230/231/240px), floating roam
// placement, hidden/restore and fdim guards, current-tab keyboard retry
// settlement, Settings retry channel revival, and opt-in contact sheet capture.
func TestCompanionRecoveryBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	wstestutil.RequirePlaywright(t)
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the companion recovery UI")
		}
		t.Skip("frontend build has not run")
	}
	fx := startCompanionVrmBrowserFixture(t, "recovery", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "recovery-vrm1"
		c.Preset = ""
	})
	bindCompanionStateMachineLockService(t, fx.d)
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	if err := os.WriteFile(filepath.Join(dir, companionStateMachineFile), []byte(companionRecoveryStageScript), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "VRM 1 Recovery Fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	mockupPath, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261222", "companion-recovery-pill", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("WS_COMPANION_RECOVERY_CAPTURE") != "" {
		if _, err := os.Stat(mockupPath); err != nil {
			t.Fatalf("approved Variant A mockup missing at %s: %v", mockupPath, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-recovery.browser.cjs", fx.base, fx.vrm1ID, mockupPath)
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion recovery browser verification: %v", err)
	}
}
