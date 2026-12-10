//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// TestCompanionWindowModesBrowser drives the four rail window modes in real
// Chromium: bay placement, layering, pass-through clicks, scroll elevation,
// context reuse across mode switches, split bay/crown resizing and theme
// surfaces. WS_WINDOW_MODES_CAPTURE=<dir> additionally writes per-mode
// screenshots, mockup references and a scroll/resize/mode-switch trace report.
func TestCompanionWindowModesBrowser(t *testing.T) {
	runCompanionWindowModesBrowser(t)
}

func TestCompanionCharacterHideBrowser(t *testing.T) {
	t.Setenv("WS_COMPANION_HIDE_ONLY", "1")
	runCompanionWindowModesBrowser(t)
}

func runCompanionWindowModesBrowser(t *testing.T) {
	t.Helper()
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	if _, err := generatedAssetFrom(nil, companionStageModule); err != nil {
		t.Fatalf("build the TypeScript frontend before running this browser test: %v", err)
	}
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
	stageSyntheticVrmPack(t, paths.packs, "stage-fixture", "Rail Stage Fixture", true)
	if err := os.WriteFile(filepath.Join(paths.packs, "stage-fixture", "model.vrm"),
		buildSyntheticRig(true, true), 0o644); err != nil {
		t.Fatal(err)
	}
	f := startCompanionRailFixture(t, backend, false, true)
	ctx, cancel := context.WithDeadline(context.Background(), wstestutil.Deadline(t, 8*time.Minute))
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-window-modes.browser.cjs", f.base).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium companion window modes: %v", err)
	}
}
