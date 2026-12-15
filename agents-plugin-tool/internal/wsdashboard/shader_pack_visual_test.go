//go:build browser

package wsdashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Captures are type-5 artifacts, written only in this opt-in acceptance lane.
func TestShaderPackVisual(t *testing.T) {
	if os.Getenv("WS_SHADER_VISUAL_DIR") == "" {
		t.Skip("set WS_SHADER_VISUAL_DIR for pixel acceptance")
	}
	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	backend := companionSettingsBackend(t, CompanionConfig{
		Level: "avatar", Director: "rules", Pack: "stage-fixture", StageScene: "off",
		AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	paths, err := companionPaths(backend.Options)
	if err != nil {
		t.Fatal(err)
	}
	stageSyntheticVrmPack(t, paths.packs, "stage-fixture", "Visual fixture", true)
	if err := os.WriteFile(filepath.Join(paths.packs, "stage-fixture", "model.vrm"), buildSyntheticRig(true, true), 0o644); err != nil {
		t.Fatal(err)
	}
	f := startCompanionRailFixture(t, backend, false, true)
	// FileServer only reads the approved reference; it never rewrites its modules.
	ref := httptest.NewServer(http.FileServer(http.Dir("../../../ai-docs/assets/mockups/261206/midwater-breach")))
	defer ref.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/shader-pack-visual.cjs", f.base, ref.URL).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("ShaderPack pixel acceptance: %v", err)
	}
}
