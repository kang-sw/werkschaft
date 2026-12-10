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

// The Auto choice, the folded escalation card, and their old-daemon and
// unsupported cases against the dashboard's own scripts in a fake DOM.
func TestAutoPermissionControls(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/auto-permission-controls.test.cjs")
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("auto permission controls: %v\n%s", err, out)
	}
}

// Auto in the creation popover and the session menu, the native
// classifier's refusal as a conversation notice, and a folded child
// escalation card with its countdown, nonce, late answer and expiry, on a
// real page in headless Chromium. The daemon is the isolated page fixture
// with one permission_denied ring entry; the script answers
// /support/choices and the hosted session's /agents routes, so no harness
// runs. WS_AUTO_PERMISSION_SHOTS=<abs dir> saves a capture of each failed
// step. Needs WS_PLAYWRIGHT_MODULE.
func TestAutoPermissionUIBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()
	f := startPageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
		o.Agents = &permUIStubAgents{}
		o.Worktrees = permUIWorktrees{}
	})
	repo := filepath.Join(t.TempDir(), "devenv")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	register(t, f.dir, "reposession", repo, time.Now())
	liveReg, ok := f.d.Index().Session("livesession")
	if !ok {
		t.Fatal("livesession missing from fixture")
	}
	liveReg.Hosted = true
	if err := WriteRegistration(f.dir, liveReg.Registration); err != nil {
		t.Fatal(err)
	}
	if err := wslive.AppendRing(wslive.RingDir(SessionDir(f.dir, "livesession")), []wslive.RingEntry{{
		Kind: wslive.RingPermissionDenied,
		PermissionDenial: &wslive.PermissionDenial{
			Tool: "Bash", ToolUseID: "toolu_denied", Command: "rm -rf build/cache",
			ReasonType: "classifier", Reason: "Deletes files outside the task",
			ChildID: "child-7", ChildLabel: "cleanup worker",
		},
	}}); err != nil {
		t.Fatal(err)
	}
	f.d.Index().Refresh()
	waitFor(t, "the repository and hosted sessions to be indexed", func() bool {
		_, okRepo := f.d.Index().Session("reposession")
		s, okLive := f.d.Index().Session("livesession")
		return okRepo && okLive && s.Hosted
	})
	now := time.Now().UnixMilli()
	f.d.snapshots.SetLive(f.dir, "livesession", wslive.Snapshot{SchemaVersion: 1, Adapter: "claude", UpdatedAt: now, HeartbeatMs: 30000,
		Lead: wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}})
	f.d.broker.wake(liveDep("livesession"))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/auto-permission-ui.browser.cjs", f.base, os.Getenv("WS_AUTO_PERMISSION_SHOTS"))
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("auto permission UI in Chromium: %v", err)
	}
}
