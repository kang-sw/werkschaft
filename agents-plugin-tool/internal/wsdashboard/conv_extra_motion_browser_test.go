//go:build browser

package wsdashboard

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestConvExtraMotionEmbeddedAndUnitHarness(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	assets, err := loadDashboardAssets()
	if err != nil {
		t.Fatalf("loadDashboardAssets: %v", err)
	}
	if !strings.Contains(string(assets.data.Script), "WsConvMotion") {
		t.Fatalf("embedded dashboard script missing WsConvMotion")
	}
	if !strings.Contains(string(assets.data.CSS), "d-conv-motion-canvas") {
		t.Fatalf("embedded dashboard CSS missing d-conv-motion-canvas")
	}
	runNode(t, "conv-extra-motion unit harness", `
		const cp = require("node:child_process");
		const res = cp.spawnSync(process.execPath, ["--test", "./testdata/conv-extra-motion.test.cjs", "./testdata/conv-sumi-behavior.test.cjs"], { encoding: "utf8" });
		if (res.status !== 0) {
			throw new Error((res.stdout || "") + "\n" + (res.stderr || ""));
		}
	`)
}

func TestConvExtraMotionBrowser(t *testing.T) {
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
		{Kind: wslive.RingUser, Origin: wslive.OriginTerminal, Text: "Run verification suite and check motion"},
	}); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, dir, "livesession", &wslive.Snapshot{
		SchemaVersion: 1,
		Adapter:       "codex",
		UpdatedAt:     now.UnixMilli(),
		HeartbeatMs:   3600000,
		Lead: wslive.Lead{
			Activity: wslive.Activity{
				Phase:          wslive.PhaseTool,
				PhaseStartedAt: now.Add(-2 * time.Second).UnixMilli(),
				Done:           3,
				Failed:         0,
				Batches: []wslive.BatchView{
					{
						ToolNames: []string{"ws/exec.shell"},
						CallCount: 3,
						StartedAt: now.Add(-6 * time.Second).UnixMilli(),
						EndedAt:   now.Add(-3 * time.Second).UnixMilli(),
					},
					{
						StartedAt: now.Add(-2 * time.Second).UnixMilli(),
						Running: &wslive.RunningView{
							ToolName:    "ws/exec.shell",
							ArgsPreview: "go test ./internal/wsdashboard/...",
							StartedAt:   now.Add(-2 * time.Second).UnixMilli(),
						},
					},
				},
			},
			TurnStartedAt:   now.Add(-7 * time.Second).UnixMilli(),
			TurnAddedTokens: 1440,
			ToolGap: &wslive.ToolSummary{
				Calls:   1,
				Batches: []wslive.ToolBatch{{Names: []string{"ws/exec.shell"}, Calls: 1, CallArgs: []wslive.ToolCallArgs{{ID: "motion-running", Name: "ws/exec.shell", ArgsPreview: "go test ./internal/wsdashboard/..."}}}},
			},
		},
	})
	d := startIndexedDaemon(t, dir, src, time.Hour, func(o *DaemonOptions) { o.noGitBadge = true })
	wstestutil.Wait(t, "livesession indexed", func() (bool, string) {
		_, ok := d.Index().Session("livesession")
		return d.Index().Loaded() && ok, "waiting for indexed live session"
	})
	base := endpointURL(d.Endpoint(), "")
	mockupPath, _ := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261125", "whiteboard-chat-view", "mockup.html"))
	cmd := exec.Command("node", "testdata/conv-extra-motion.browser.cjs", base, mockupPath)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Conv Extra Motion browser: %v", err)
	}
}
