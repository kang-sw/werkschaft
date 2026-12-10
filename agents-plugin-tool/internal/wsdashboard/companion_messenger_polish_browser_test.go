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
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestCompanionMessengerPolishBrowser drives the real shell in Chromium with
// the Brain frame mounted in the Companion Messenger: the context ring stays
// fully inside the composer footer from 320px up, the tracker drawer never
// mounts in the compact frame (while a normal session keeps it), the feed and
// composer keep tight margins, and the popup resizes by pointer drag (with the
// frame present), clamps to the viewport, persists, and resets on double click.
// WS_MESSENGER_POLISH_SHOTS (absolute) keeps the captures.
func TestCompanionMessengerPolishBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_MESSENGER_POLISH_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_MESSENGER_POLISH_SHOTS must be absolute")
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
		Enabled: true, Director: "rules", Pack: "", AgentCooldownSeconds: 30, AgentHourlyCap: 20,
	})
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Config = backend
	})
	f.d.SetCompanionBrain(func() (CompanionBrainInfo, error) {
		return CompanionBrainInfo{ReplyID: "livesession", PersonaName: "Aria", Ready: true}, nil
	})
	// The Brain session reports a context window so the composer draws its ring.
	tokens := int64(104_000)
	f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{
		SchemaVersion: 1, Adapter: "claude", UpdatedAt: time.Now().UnixMilli(), HeartbeatMs: 30000,
		Lead:  wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "streamed reply"}},
		Usage: &wslive.Usage{Context: &wslive.UsageContext{Tokens: &tokens, Window: 272_000}},
	})
	f.d.broker.wake(liveDep("livesession"))
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/companion-messenger-polish.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium companion messenger polish: %v", err)
	}
}
