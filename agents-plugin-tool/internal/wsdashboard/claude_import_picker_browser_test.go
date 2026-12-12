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

// TestClaudeImportPickerBrowser exercises the Claude native session import
// picker modal end-to-end in headless Chromium against a real isolated page
// fixture with mocked /api/claude-import/* routes: New Session trigger,
// paginated session list + large-transcript badge, lazy A-variant tail preview
// with truncation notice, debounced search, empty state + manual path fallback,
// 15-field launch job submission + 4-step progress polling + completion handoff
// + session navigation, and job cancellation via DELETE.
//
// Optional env vars:
//   - WS_CLAUDE_IMPORT_SHOTS=<abs dir>: saves production screenshots (<state>-prod.png)
//   - WS_CLAUDE_IMPORT_MOCKUP=<abs html>: also saves mockup screenshots (<state>-mock.png)
func TestClaudeImportPickerBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}
	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to use cached Chromium")
	}
	shots := os.Getenv("WS_CLAUDE_IMPORT_SHOTS")
	if shots != "" && !filepath.IsAbs(shots) {
		t.Fatal("WS_CLAUDE_IMPORT_SHOTS must be absolute")
	}
	mockup := os.Getenv("WS_CLAUDE_IMPORT_MOCKUP")
	if mockup != "" && !filepath.IsAbs(mockup) {
		t.Fatal("WS_CLAUDE_IMPORT_MOCKUP must be absolute")
	}
	if os.Getenv("PLAYWRIGHT_BROWSERS_PATH") == "" {
		if h, err := os.UserHomeDir(); err == nil {
			t.Setenv("PLAYWRIGHT_BROWSERS_PATH", filepath.Join(h, "Library", "Caches", "ms-playwright"))
		}
	}
	wsdevassets.Revert()
	if name, _ := claudeImportPickerAsset(); name == "" {
		if os.Getenv("WS_REQUIRE_FRONTEND_BUILD") != "" {
			t.Fatal("frontend bundle claude-import-picker.mjs missing; run node frontend/build.mjs")
		}
		t.Skip("frontend bundle claude-import-picker.mjs not built; run node frontend/build.mjs")
	}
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
		o.Agents = &permUIStubAgents{}
		o.Worktrees = permUIWorktrees{}
	})
	repo := filepath.Join(t.TempDir(), "devenv")
	if err := os.MkdirAll(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	register(t, f.dir, "reposession", repo, time.Now())
	f.d.Index().Refresh()
	waitFor(t, "the repository session to be indexed", func() bool {
		_, ok := f.d.Index().Session("reposession")
		return ok
	})

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/claude-import-picker.browser.cjs", f.base, shots, mockup)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("claude import picker in Chromium: %v", err)
	}
}
