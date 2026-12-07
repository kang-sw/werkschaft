package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestCompanionVrmVariantsContracts runs the node contracts for the laptop
// direction variants (shuffle bag, swap profiles, working deltas, slide limit).
func TestCompanionVrmVariantsContracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-vrm-variants.test.cjs")
}

// TestCompanionVrmPolish1778Contracts runs the node contracts for the (1778)
// polish: phone_hold off-hand clearance, grounded desk phone, and livelier
// typing/working shoulders + head.
func TestCompanionVrmPolish1778Contracts(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-vrm-polish-1778.test.cjs")
}

// TestCompanionVrmLaptopVariantsBrowser drives the left / center / right laptop
// pull-out dive, heave, and settled working posture on both VRM 0.x and VRM 1.0
// in headless Chromium: each direction's laptop lands on its own side, the
// center stays on the midline, the left/right slides mirror, and the laptop
// stays inside the rail slot. It runs when WS_PLAYWRIGHT_MODULE is set, on the
// synthetic VRMs or on local fixtures via WS_VRM0_SAMPLE / WS_VRM1_SAMPLE.
// Optional WS_COMPANION_VARIANTS_QA_SHOTS (absolute dir) writes the renders
// vrm{0,1}-{dive,heave,working}-{left,center,right}.png and contact-vrm{0,1}.png.
func TestCompanionVrmLaptopVariantsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_COMPANION_VARIANTS_QA_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_VARIANTS_QA_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	home := t.TempDir()
	cfgHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", cfgHome)
	wsdevassets.Revert()

	backend := companionSettingsBackend(t, CompanionConfig{
		Enabled:              false,
		Director:             "rules",
		Pack:                 "default",
		Preset:               "werkschaft-d1",
		AgentCooldownSeconds: 30,
		AgentHourlyCap:       20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stage := func(id, name, srcPath, wantVer string, fallback []byte) string {
		raw := fallback
		if srcPath != "" {
			if raw, err = os.ReadFile(srcPath); err != nil {
				t.Fatalf("read VRM fixture %q: %v", srcPath, err)
			}
		}
		if ver, err := inspectCompanionVRM(raw); err != nil || ver != wantVer {
			t.Fatalf("VRM fixture %q failed inspector: ver=%q want=%q err=%v", id, ver, wantVer, err)
		}
		dir := filepath.Join(paths.packs, id)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "model.vrm"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
		manifest, err := json.Marshal(map[string]any{"schema": "ws-companion-vrm/v1", "id": id, "name": name, "model": "model.vrm"})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "pack.json"), manifest, 0o644); err != nil {
			t.Fatal(err)
		}
		return id
	}
	vrm0ID := stage("vrm0-variants", "VRM 0 Fixture", os.Getenv("WS_VRM0_SAMPLE"), "0.x", buildRenderableSyntheticVRM(false))
	vrm1ID := stage("vrm1-variants", "VRM 1 Fixture", os.Getenv("WS_VRM1_SAMPLE"), "1.0", buildRenderableSyntheticVRM(true))

	wsAlpha := mkDir(t, filepath.Join(t.TempDir(), "alpha-app"))
	wsFile := filepath.Join(cfgHome, "dashboard", "workspaces.json")
	if err := os.MkdirAll(filepath.Dir(wsFile), 0o755); err != nil {
		t.Fatal(err)
	}
	wsDoc, err := json.Marshal(workspacesDoc{Version: workspacesSchemaVersion, Workspaces: []workspaceRecord{{Path: wsAlpha}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(wsFile, wsDoc, 0o644); err != nil {
		t.Fatal(err)
	}
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
		o.WorkspacesFile = wsFile
	})
	now := time.Now()
	for i := 1; i <= 3; i++ {
		rid := fmt.Sprintf("alpha%02d", i)
		reg := Registration{ReplyID: rid, Project: wsAlpha, Harness: "claude", RegisteredAt: stampFor(now.Add(-time.Duration(10-i) * time.Minute)), HeartbeatAt: stampFor(now)}
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, f.dir, rid, &wslive.Snapshot{
			SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
			Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		})
		f.src.setPage(rid, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, "session "+rid+" board")})
	}
	f.d.Index().Refresh()
	waitFor(t, "variant sessions indexed", func() bool {
		_, ok := f.d.Index().Session("alpha03")
		return ok
	})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-vrm-laptop-variants.browser.cjs", f.base, shots, vrm0ID, vrm1ID).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium laptop direction variants verification: %v", err)
	}
}
