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

func TestCompanionDogfoodFixesNodeSuite(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	runNodeTestSuite(t, "testdata/companion-dogfood-fixes.test.cjs")
}

// TestCompactThinkingSpinnerBrowser mounts /s/<rid>?frame=1&compact=1 (the
// Companion chat) during a thinking turn: the Extra Motion overlay must keep a
// non-zero box over the feed and its canvas must paint aligned with .activity.
func TestCompactThinkingSpinnerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	ensurePlaywrightBrowsersPath(t)
	t.Setenv("WS_MCP_DASHBOARD_DEV_SOURCE", "")
	dir := t.TempDir()
	project := t.TempDir()
	now := time.Now()
	register(t, dir, "livesession", project, now)
	src := newPageFake()
	src.setPage("livesession", PageContent{HasBoard: true, Seq: 3, Board: boardRegions(t, "live board text")})
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(dir, "livesession")), []wslive.RingEntry{
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "think about it"},
	}); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "codex",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   3600000,
		Lead: wslive.Lead{
			Activity:      wslive.Activity{Phase: wslive.PhaseThinking, PhaseStartedAt: now.Add(-6 * time.Second).UnixMilli()},
			TurnStartedAt: now.Add(-6 * time.Second).UnixMilli(),
		},
	})
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) {
		o.noGitBadge = true
		o.Config, _ = workflowModeTestBackend(t)
	})
	waitFor(t, "livesession indexed", func() bool {
		_, ok := d.Index().Session("livesession")
		return d.Index().Loaded() && ok
	})
	shots := os.Getenv("WS_COMPACT_SPINNER_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_COMPACT_SPINNER_SHOTS must be absolute")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/compact-thinking-spinner.browser.cjs", endpointURL(d.Endpoint(), ""), shots).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("compact thinking spinner browser: %v", err)
	}
}
