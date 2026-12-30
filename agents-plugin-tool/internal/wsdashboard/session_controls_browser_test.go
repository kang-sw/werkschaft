//go:build browser

package wsdashboard

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

// sessionControlsAgents extends the permission UI stub with the in-memory
// session metadata the page reader uses to render shared controls and child
// visibility without starting a harness.
type sessionControlsAgents struct{ permUIStubAgents }

func (*sessionControlsAgents) SessionMeta(replyID string) (AgentSessionMeta, bool) {
	switch replyID {
	case "livesession":
		return AgentSessionMeta{Hosted: true, HasProcess: true, SafeStop: true, WhiteboardOnlyRev: 1, UserMessagePreRouterRev: 1}, true
	case "boardsession":
		return AgentSessionMeta{Hosted: true, IsChild: true, HasProcess: true, SafeStop: true}, true
	}
	return AgentSessionMeta{}, false
}

// TestSessionControlsBrowser verifies the shared Layout B session controls
// console in headless Chromium against an isolated page fixture. The browser
// script answers the session control routes, including the workflow rotation
// and delegation changes, without running a harness or provider.
// WS_SESSION_CONTROLS_SHOTS=<abs dir> saves Korean dark screenshots.
func TestSessionControlsBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	wstestutil.RequirePlaywright(t)
	shots := os.Getenv("WS_SESSION_CONTROLS_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_SESSION_CONTROLS_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if h, err := os.UserHomeDir(); err == nil {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(h, "Library", "Caches", "ms-playwright"))
		}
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
		o.Agents = &sessionControlsAgents{}
		o.Worktrees = permUIWorktrees{}
	})
	now := time.Now()
	liveReg, ok := f.d.Index().Session("livesession")
	if !ok {
		t.Fatal("livesession missing from fixture")
	}
	liveReg.Hosted = true
	if err := WriteRegistration(f.dir, liveReg.Registration); err != nil {
		t.Fatal(err)
	}
	boardReg, ok := f.d.Index().Session("boardsession")
	if !ok {
		t.Fatal("boardsession missing from fixture")
	}
	// Give the child a real gear in a separate folder before the selected workspace.
	boardReg.Project = mkDir(t, filepath.Join(home, "other"))
	boardReg.Hosted = true
	boardReg.ParentReplyID = "livesession"
	if err := WriteRegistration(f.dir, boardReg.Registration); err != nil {
		t.Fatal(err)
	}
	writeSnapshot(t, f.dir, "livesession", liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	writeSnapshot(t, f.dir, "boardsession", liveSnap(now, wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}}))
	f.d.Index().Refresh()
	wstestutil.Wait(t, "the hosted session controls sessions to be indexed", func() (bool, string) {
		live, ok1 := f.d.Index().Session("livesession")
		board, ok2 := f.d.Index().Session("boardsession")
		return ok1 && ok2 && live.Hosted && board.Project == boardReg.Project && board.ParentReplyID == "livesession", ""
	})

	// Each pass launches its own browser, so each gets its own wait budget.
	for _, pass := range []string{"desktop", "phone"} {
		t.Run(pass, func(t *testing.T) {
			ctx, cancel := wstestutil.WaitContext(t)
			defer cancel()
			cmd := exec.CommandContext(ctx, "node", "testdata/session-controls.browser.cjs", f.base, shots, pass)
			cmd.WaitDelay = 5 * time.Second
			out, err := cmd.CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatalf("session controls console in Chromium: %v", err)
			}
			if shots != "" {
				for _, name := range []string{"workflow", "prepare-composer", "prepare-rail"} {
					shot := filepath.Join(shots, name+"-"+pass+"-ko-dark.png")
					if info, err := os.Stat(shot); err != nil || info.Size() == 0 {
						t.Fatalf("missing or empty controls screenshot %s (stat error %v)", shot, err)
					}
					t.Logf("controls screenshot %s", shot)
				}
			}
		})
	}
}
