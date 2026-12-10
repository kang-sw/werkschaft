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
)

// TestCompanionBodyClickMessengerKnockBrowser verifies the (1826)=a body-click
// contract on a rich scrollable rail with real or synthetic VRM 0.x and VRM
// 1.0 packs:
//   - #companion-chat-btn is gone; the docked body is the messenger trigger
//   - a silhouette click knocks (POST /api/companion/knock) and opens the
//     messenger, a second click knocks and closes it with no double toggle,
//     and three rapid clicks escalate to annoyed_tap
//   - a click on the empty slot beside the silhouette activates the .rlist row
//     underneath, and a touch tap on the silhouette toggles too
//   - the unread badge sits in the dock's bottom-left corner and on the
//     narrow entry
//   - the narrow entry shows and toggles the messenger at <1600px, with the
//     rail collapsed, and at full width with no VRM docked.
//
// Runs when WS_PLAYWRIGHT_MODULE is set; optional WS_COMPANION_BODY_CLICK_QA_SHOTS
// (absolute dir) saves the visual QA PNGs. WS_VRM0_SAMPLE / WS_VRM1_SAMPLE pick
// real models; otherwise synthetic ones stand in.
func TestCompanionBodyClickMessengerKnockBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_COMPANION_BODY_CLICK_QA_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPANION_BODY_CLICK_QA_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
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
	vrm0ID := stageCompanionVrmPack(t, paths.packs, "vrm0-body-click-qa", "VRM 0 Fixture", os.Getenv("WS_VRM0_SAMPLE"), "0.x", buildRenderableSyntheticVRM(false))
	vrm1ID := stageCompanionVrmPack(t, paths.packs, "vrm1-body-click-qa", "VRM 1 Fixture", os.Getenv("WS_VRM1_SAMPLE"), "1.0", buildRenderableSyntheticVRM(true))
	rich := startCompanionRailFixture(t, backend, false, false)

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(
		ctx,
		"node",
		"testdata/companion-body-click.browser.cjs",
		rich.base,
		shots,
		vrm0ID,
		vrm1ID,
	).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium companion body-click verification: %v", err)
	}
}
