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
	"github.com/kang-sw/devenv/internal/wslockview"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// companionSMStageTestScript is deliberately legacy: its intents must be
// replaced by the embedded update conductor on the live stage.
const companionSMStageTestScript = `export function onEvent(event, ctx) {
  if (event.kind === "lead:state_change" && event.payload && event.payload.phase === "replying") {
    return { id: "sm_test_reply", priority: 30, durationMs: 4000, expression: "happy" };
  }
  return null;
}
export function tick(dtMs, ctx) { return null; }
`

// bindCompanionStateMachineLockService isolates the fixture daemon's lock
// projection: the shell polls /api/locks on these pages, which otherwise
// answers 503 and trips the browser-error guard for an unrelated reason
// (same wiring as companion_messenger_level_browser_test.go).
func bindCompanionStateMachineLockService(t *testing.T, d *Daemon) {
	t.Helper()
	projection, err := wslockview.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = projection.Close() })
	d.SetLockService(&wakeLockService{projection})
}

// TestCompanionStateMachineStageBrowser covers legacy and missing scripts,
// built-in preference, and reversible runtime fallback on the live VRM stage.
func TestCompanionStateMachineStageBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy browser fixture")
	}
	wstestutil.RequirePlaywright(t)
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
	bindCompanionStateMachineLockService(t, fx.d)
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
	// A declared script with no file must retain the pack's inherited clips
	// while the host runs the default conductor.
	missing, err := json.Marshal(map[string]any{
		"schema": "ws-companion-vrm/v1", "id": fx.vrm0ID, "name": "Missing Script Fixture", "model": "model.vrm",
		"stateMachine": companionStateMachineFile,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(fx.packs, fx.vrm0ID, "pack.json"), missing, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-state-machine-stage.browser.cjs", fx.base, fx.vrm1ID, fx.vrm0ID).CombinedOutput()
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
	wstestutil.RequirePlaywright(t)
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
	bindCompanionStateMachineLockService(t, fx.d)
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
