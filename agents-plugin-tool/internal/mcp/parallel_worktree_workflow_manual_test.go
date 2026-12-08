package mcp

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsstate"
)

func TestWorkflowManualParallelWorktreeMode(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	useLeadProfile(t)
	root := t.TempDir()
	initGit(t, root)
	cache := filepath.Join(t.TempDir(), "cache")
	t.Setenv("WS_CACHE_HOME", cache)
	t.Setenv("WS_CONFIG_HOME", filepath.Join(t.TempDir(), "config"))
	t.Setenv("WS_RSRC_ROOT", filepath.Join("..", "..", "..", "agents-plugin-wsflow", "rsrc"))

	s := NewServer(root, "test")

	// Default OFF: directive absent on both FRESH and CONTINUE.
	freshOff := callToolWithKey(t, s, 1, freshBootstrapKey, "workflow_manual", map[string]any{"root": root})
	if strings.Contains(freshOff, wsagent.ParallelWorktreeDirective) || strings.Contains(freshOff, "#### Parallel mode") {
		t.Fatalf("workflow_manual FRESH unexpectedly included parallel directive when disabled: %s", freshOff)
	}
	key, _ := parseLoginResponse(t, callLogin(t, s, 2, root, nil))
	contOff := callToolWithKey(t, s, 3, key, "workflow_manual", nil)
	if strings.Contains(contOff, wsagent.ParallelWorktreeDirective) || strings.Contains(contOff, "#### Parallel mode") {
		t.Fatalf("workflow_manual CONTINUE unexpectedly included parallel directive when disabled: %s", contOff)
	}

	// Enable per-worktree parallel mode: both FRESH and CONTINUE carry the directive.
	mgr := wsstate.NewManager(wsstate.Options{CacheHome: cache})
	if err := mgr.SetParallelWorktreeMode(root, true); err != nil {
		t.Fatalf("SetParallelWorktreeMode(true): %v", err)
	}
	freshOn := callToolWithKey(t, s, 4, freshBootstrapKey, "workflow_manual", map[string]any{"root": root})
	if !strings.Contains(freshOn, wsagent.ParallelWorktreeDirective) || !strings.Contains(freshOn, "#### Parallel mode") {
		t.Fatalf("workflow_manual FRESH missing parallel directive when enabled: %s", freshOn)
	}
	contOn := callToolWithKey(t, s, 5, key, "workflow_manual", nil)
	if !strings.Contains(contOn, wsagent.ParallelWorktreeDirective) || !strings.Contains(contOn, "#### Parallel mode") {
		t.Fatalf("workflow_manual CONTINUE missing parallel directive when enabled: %s", contOn)
	}

	// Disable again: removed on both FRESH and CONTINUE.
	if err := mgr.SetParallelWorktreeMode(root, false); err != nil {
		t.Fatalf("SetParallelWorktreeMode(false): %v", err)
	}
	freshOffAgain := callToolWithKey(t, s, 6, freshBootstrapKey, "workflow_manual", map[string]any{"root": root})
	if strings.Contains(freshOffAgain, wsagent.ParallelWorktreeDirective) || strings.Contains(freshOffAgain, "#### Parallel mode") {
		t.Fatalf("workflow_manual FRESH kept parallel directive after disable: %s", freshOffAgain)
	}
	contOffAgain := callToolWithKey(t, s, 7, key, "workflow_manual", nil)
	if strings.Contains(contOffAgain, wsagent.ParallelWorktreeDirective) || strings.Contains(contOffAgain, "#### Parallel mode") {
		t.Fatalf("workflow_manual CONTINUE kept parallel directive after disable: %s", contOffAgain)
	}

	// Plain folder never receives the directive.
	plain := t.TempDir()
	sPlain := NewServer(plain, "test")
	if err := mgr.SetParallelWorktreeMode(plain, true); err != wsstate.ErrNotGitWorktree {
		t.Fatal(err)
	}
	plainResp := callToolWithKey(t, sPlain, 8, freshBootstrapKey, "workflow_manual", map[string]any{"root": plain})
	if strings.Contains(plainResp, wsagent.ParallelWorktreeDirective) || strings.Contains(plainResp, "#### Parallel mode") {
		t.Fatalf("workflow_manual on plain folder unexpectedly included parallel directive: %s", plainResp)
	}
}
