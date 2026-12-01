package wsdashboard

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Opt-in real WebGL acceptance. A clean no-Node checkout keeps ordinary Go
// tests usable; WS_VRM1_SAMPLE selects a local avatar without committing it.
func TestCompanionColosseumSceneBrowser(t *testing.T) {
	testCompanionSceneBrowser(t, "colosseum")
}

func TestCompanionMoraineSceneBrowser(t *testing.T) {
	testCompanionSceneBrowser(t, "moraine")
}

func testCompanionSceneBrowser(t *testing.T, scene string) {
	t.Helper()
	if testing.Short() || os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run the scene Chromium smoke")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("Node is absent")
	}
	for _, name := range []string{"companion-scene-engine.mjs", "companion-scene-" + scene + ".mjs"} {
		raw, err := generatedAssetFrom(nil, name)
		if err != nil || len(raw) == 0 {
			t.Skipf("build the TypeScript frontend for %s: %v", name, err)
		}
	}
	ensurePlaywrightBrowsersPath(t)
	shots := os.Getenv("WS_SCENE_CAPTURE_DIR")
	if shots == "" {
		shots, err = os.MkdirTemp("", "ws-"+scene+"-captures-")
		if err != nil {
			t.Fatal(err)
		}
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
	SetDevAssets(nil)
	t.Cleanup(func() { SetDevAssets(nil) })
	backend := companionSettingsBackend(t, CompanionConfig{
		Level: "avatar", Director: "rules", Pack: "scene-vrm1", StageScene: scene,
		StageSceneTod: "golden", StageSceneQuality: "balanced", AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stageCompanionVrmPack(t, paths.packs, "scene-vrm1", "Scene VRM 1", os.Getenv("WS_VRM1_SAMPLE"), "1.0", buildRenderableSyntheticVRM(true))
	f := startCompanionRailFixture(t, backend, false, true)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 3*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, node, "testdata/companion-scene.browser.cjs", f.base, shots, scene).CombinedOutput()
	t.Log(string(out))
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 77 {
		t.Skip("cached Chromium is absent")
	}
	if err != nil {
		t.Fatalf("Chromium %s scene: %v", scene, err)
	}
	t.Logf("%s captures and network log: %s", scene, shots)
}
