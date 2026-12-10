//go:build browser

package wsdashboard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Opt-in real WebGL acceptance. Avatars and captures remain outside Git.
func TestCompanionSceneBrowser(t *testing.T) {
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" ||
		os.Getenv("WS_VRM0_SAMPLE") == "" || os.Getenv("WS_VRM1_SAMPLE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE, WS_VRM0_SAMPLE and WS_VRM1_SAMPLE for real scene acceptance")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	for _, name := range []string{"companion-scene-engine.mjs", "companion-scene-colosseum.mjs", "companion-scene-moraine.mjs"} {
		raw, err := generatedAssetFrom(nil, name)
		if err != nil || len(raw) == 0 {
			t.Skipf("build the TypeScript frontend for %s: %v", name, err)
		}
	}
	ensurePlaywrightBrowsersPath(t)
	shots := os.Getenv("WS_SCENE_CAPTURE_DIR")
	if shots == "" {
		shots = filepath.Join(os.TempDir(), "ws-scene-qa")
	}
	if !filepath.IsAbs(shots) {
		t.Fatal("WS_SCENE_CAPTURE_DIR must be absolute")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	t.Cleanup(func() { wsdevassets.Revert() })
	backend := companionSettingsBackend(t, CompanionConfig{
		Level: "avatar", Director: "rules", Pack: "scene-vrm1", StageScene: "off",
		StageSceneTod: "golden", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stageCompanionVrmPack(t, paths.packs, "scene-vrm0", "Scene VRM 0", os.Getenv("WS_VRM0_SAMPLE"), "0.x", nil)
	stageCompanionVrmPack(t, paths.packs, "scene-vrm1", "Scene VRM 1", os.Getenv("WS_VRM1_SAMPLE"), "1.0", nil)
	// A small looping authored sentinel gives both avatars a known clip/v2
	// workload throughout scene switches, instead of depending on random gestures.
	for _, id := range []string{"scene-vrm0", "scene-vrm1"} {
		dir := filepath.Join(paths.packs, id)
		if err := os.MkdirAll(filepath.Join(dir, "clips-v2"), 0o755); err != nil {
			t.Fatal(err)
		}
		manifest := `{"schema":"ws-companion-vrm/v1","id":"` + id + `","name":"Scene QA","model":"model.vrm","clips_v2":{"sentinels":{"idle":{}}}}`
		clip := `{"schema":"ws-companion-clip/v2","key":"idle","mask":"touched","dur":2,"loop":true,"steps":[["at",0],["pose",{"head":[0,["osc",2,0.5],0]},{"dur":0.1}]]}`
		for file, raw := range map[string]string{"pack.json": manifest, "clips-v2/idle.clip2.json": clip} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(raw), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	f := startCompanionRailFixture(t, backend, false, true)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 12*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-scene.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("Playwright or cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("Chromium scene acceptance: %v", err)
	}
	t.Logf("captures, composites and summary: %s", shots)
}
