//go:build browser

package wsdashboard

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/kang-sw/devenv/internal/wsdevassets"
	"github.com/kang-sw/devenv/internal/wslive"
)

// TestIdeShellPhase1Browser runs the Phase 1 Variant D shell Playwright checks
// across 1200x800, 1440x900, and 1920x1080 in Dark and Light themes:
// outer chrome & inset stage well, 0px overflow, splitter 220<->360 + collapse/expand,
// live frame --rail-w sync & Band 4 coexistence, 0px companion vertical jitter,
// active tonal+left-bar rail row, and scrolled index/worktree well clip.
// Set WS_IDE_SHELL_SHOTS (absolute dir) to retain visual captures.
func TestIdeShellPhase1Browser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_IDE_SHELL_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_IDE_SHELL_SHOTS must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(home, "Library", "Caches", "ms-playwright"))
		}
	}
	mockup, err := filepath.Abs(filepath.Join("..", "..", "..", "ai-docs", "assets", "mockups", "261127", "dashboard-shell-d-layout", "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mockup); err != nil {
		mockup = ""
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	t.Setenv("WS_CACHE_HOME", t.TempDir())
	t.Setenv("WS_CONFIG_HOME", t.TempDir())
	wsdevassets.Revert()

	f, root, _ := worktreePageFixture(t, func(o *DaemonOptions) {
		o.Port = 0
		o.LAN = false
		o.bindHost = "127.0.0.1"
	})
	now := time.Now()
	// Populate enough files in the worktree so the worktree page scrolls vertically.
	for i := 0; i < 48; i++ {
		name := fmt.Sprintf("scroll-file-%02d.txt", i)
		if err := os.WriteFile(filepath.Join(root, name), []byte("line\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// Populate enough sessions so the index page and #rlist both scroll vertically,
	// plus unregistered workspaces for details.rws-unreg jitter checks.
	for i := 0; i < 18; i++ {
		id := fmt.Sprintf("sess%02d", i)
		reg := register(t, f.dir, id, root, now.Add(-time.Duration(i)*time.Minute))
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
		writeSnapshot(t, f.dir, id, &wslive.Snapshot{
			SchemaVersion: 1,
			Adapter:       "claude",
			UpdatedAt:     now.UnixMilli(),
			HeartbeatMs:   30000,
			Lead:          wslive.Lead{Activity: wslive.Activity{Phase: wslive.PhaseIdle}},
		})
		f.src.setPage(id, PageContent{HasBoard: true, Seq: 1, Board: boardRegions(t, id)})
	}
	for i := 0; i < 4; i++ {
		unregDir := filepath.Join(t.TempDir(), fmt.Sprintf("unreg-ws-%02d", i))
		if err := os.MkdirAll(unregDir, 0o755); err != nil {
			t.Fatal(err)
		}
		id := fmt.Sprintf("unreg%02d", i)
		reg := register(t, f.dir, id, unregDir, now.Add(-time.Duration(i+1)*time.Minute))
		if err := WriteRegistration(f.dir, reg); err != nil {
			t.Fatal(err)
		}
	}
	f.d.Index().Refresh()
	waitFor(t, "sess00 indexed", func() bool { _, ok := f.d.Index().Session("sess00"); return ok })

	wtRoute := worktreePagePath(root)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, "node", "testdata/ide-shell-phase1.browser.cjs", f.base, wtRoute, shots, mockup).CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("Chromium Phase 1 IDE shell check: %v", err)
	}
}
