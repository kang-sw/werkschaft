//go:build browser

package wsdashboard

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// The session telemetry modal inside the shell's session iframe raises the
// frame above the outer rail (data-fdim) and releases it on Escape or
// backdrop close, at 1440, 1920 and narrow 420. Set WS_SESSION_USAGE_SHOTS
// (absolute dir) to keep the captures.
func TestShellUsageModalDimBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("Chromium fixture")
	}
	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_SESSION_USAGE_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_SESSION_USAGE_SHOTS must be absolute")
	}
	ensurePlaywrightBrowsersPath(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	now := time.Now()
	writeSnapshot(t, f.dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1, Adapter: "claude", UpdatedAt: now.UnixMilli(), HeartbeatMs: 30000,
		Lead:  wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseReplying}, Reply: &wslive.Reply{Text: "Session telemetry reply"}},
		Usage: ctxMorphUsage(60000),
	})
	seedCtxMorphRing(t, f.dir, "livesession", 60000)
	f.d.snapshots.Invalidate(f.dir, "livesession")
	f.src.set("livesession", SessionData{HasBoard: true, Fingerprint: "ssu-dim", SnapshotUpdatedAt: now})
	f.d.RecordHarnessTokenUsage(HarnessTokenUsageDelta{
		ProjectRoot: f.project, AtMs: now.Add(-time.Minute).UnixMilli(), Harness: "claude", AccountKey: "acct",
		Model: "claude-opus-4-5", Input: 1000, Output: 2000, Turns: 1,
		EventID: "ssu-dim", ReplyID: "livesession", RootReplyID: "livesession",
	})
	f.d.Index().Refresh()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/shell-usage-modal-dim.browser.cjs", f.base, shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("shell usage modal dim: %v", err)
	}
}
