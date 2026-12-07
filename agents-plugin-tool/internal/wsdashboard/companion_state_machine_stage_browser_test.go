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
)

// companionSMStageTestScript answers a replying lead with its own beat and
// has no opinion on anything else, so every other reaction stays classic.
const companionSMStageTestScript = `export function onEvent(event, ctx) {
  if (event.kind === "lead:state_change" && event.payload && event.payload.phase === "replying") {
    return { id: "sm_test_reply", priority: 30, durationMs: 4000, expression: "happy" };
  }
  return null;
}
export function tick(dtMs, ctx) { return null; }
`

// TestCompanionStateMachineStageBrowser runs a local VRM pack with a
// state-machine.js on the live docked stage in headless Chromium: the stage
// attaches the sandbox and a replying lead plays the script's beat, an urgent
// ask.open still plays the classic attention_point, the Settings pack row shows
// the script badge, and the per-pack "Use built-in engine" toggle detaches the
// script across tabs and persists across a reload.
func TestCompanionStateMachineStageBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the state-machine stage")
		}
		t.Skip("frontend build has not run")
	}
	// The avatar level runs the scripted pack, as when the owner dogfoods it;
	// Settings dims (inerts) the pack controls of a level that is off.
	fx := startCompanionVrmBrowserFixture(t, "sm-stage", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "sm-stage-vrm1"
		c.Preset = ""
	})
	dir := filepath.Join(fx.packs, fx.vrm1ID)
	if err := os.WriteFile(filepath.Join(dir, companionStateMachineFile), []byte(companionSMStageTestScript), 0o644); err != nil {
		t.Fatal(err)
	}
	manifest, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm1ID, "name": "VRM 1 Fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-state-machine-stage.browser.cjs", fx.base, fx.vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion state-machine stage browser verification: %v", err)
	}
}

// TestCompanionStateMachineDefaultPackAuthorityBrowser exercises the embedded
// update-contract pack on the live stage, including cold clip transitions.
func TestCompanionStateMachineDefaultPackAuthorityBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	wsdevassets.Revert()
	if name, _ := companionStateMachineAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") == "1" {
			t.Fatal("build the frontend before testing the default state-machine pack")
		}
		t.Skip("frontend build has not run")
	}
	// This v1 manifest has no local script: the fixture serves the embedded
	// default pack, catalog and clips through the normal base-pack override.
	fx := startCompanionVrmBrowserFixture(t, "sm-default-pack", func(c *CompanionConfig) {
		c.Enabled = true
		c.Pack = "sm-default-pack-vrm1"
		c.Preset = ""
	})
	// startPageFixture also registers a replying livesession. Its working
	// rail row promotes an idle viewed session to tool, defeating the idle
	// doze regression setup. Keep only the VRM fixture's idle alpha sessions.
	for _, rid := range []string{"livesession", "boardsession"} {
		if err := RemoveRegistration(fx.page.dir, rid); err != nil {
			t.Fatal(err)
		}
	}
	fx.d.Index().Refresh()
	waitFor(t, "default-pack fixture has no inherited working session", func() bool {
		_, exists := fx.d.Index().Session("livesession")
		return !exists
	})
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/companion-state-machine-default-pack.browser.cjs", fx.base, fx.vrm1ID)
	// Inherit WS_DIZZY_CAPTURE_DIR as well as the cached Playwright environment.
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("companion default-pack authority browser verification: %v", err)
	}
}
