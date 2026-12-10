//go:build browser

package wsdashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Compare the shared header and explorer-only frame using real page consumers.
func TestWorktreePageFileCardStyleBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	f, root, _ := worktreePageFixture(t)
	for i := 0; i < 55; i++ {
		dir := filepath.Join(root, fmt.Sprintf("folder-%02d", i))
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "child.txt"), []byte("style fixture\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("file-%02d.txt", i)), []byte("style fixture\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/worktree-filecard-style.browser.cjs", f.base, worktreePagePath(root))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("worktree file-card style acceptance: %v", err)
	}
}

func TestExplorerCardFramelessTabWrapBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	f, root, _ := worktreePageFixture(t)
	// Tabs are labelled by their folder; a long name makes 12 tabs overflow one row.
	if err := os.Mkdir(filepath.Join(root, "devenv-explorer-workspace"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/explorer-tab-wrap.browser.cjs", f.base, worktreePagePath(root))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("explorer frameless tab-wrap acceptance: %v", err)
	}
}

func TestExplorerNarrowTreeHomeAndPanelWidthBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	f, root, _ := worktreePageFixture(t)
	nested := filepath.Join(root, "alpha", "beta")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "deep.txt"), []byte("deep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/explorer-narrow-home.browser.cjs", f.base, worktreePagePath(root))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("explorer narrow tree, home and panel width acceptance: %v", err)
	}
}

func TestExplorerTabRowAndFloatWidthBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	f, root, _ := worktreePageFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/explorer-tabrow-float.browser.cjs", f.base, worktreePagePath(root))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("explorer tab row and floating width acceptance: %v", err)
	}
}

// This is also the visual acceptance fixture: only disposable directories,
// holder processes and ports are used. Screenshots stay outside the repository.
func TestWorktreePageBrowser(t *testing.T) {
	if testing.Short() {
		t.Skip("heavy fixture: subprocess, browser, build, or coordination wait")
	}

	if os.Getenv("WS_PLAYWRIGHT_MODULE") == "" {
		t.Skip("set WS_PLAYWRIGHT_MODULE to run Chromium acceptance")
	}
	dir, _ := termHoldersDir(t)
	manager := newTermGoHub(t, dir, 0)
	f, root, linked := worktreePageFixture(t, withHolders(manager), func(o *DaemonOptions) { o.terminalShell = termTestShell })
	paths, _ := json.Marshal([]string{root, linked})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", "testdata/worktree-page.browser.cjs", f.base, string(paths))
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatalf("worktree Chromium acceptance: %v", err)
	}
}
