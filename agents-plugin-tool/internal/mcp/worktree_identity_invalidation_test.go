package mcp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
	"github.com/kang-sw/devenv/internal/wstestutil"
)

func TestWorktreeMutationInvalidatesIdentityAndParallelAliases(t *testing.T) {
	t.Parallel()

	// Run EnableGitIdentityWindow in a dedicated subprocess so process-global
	// identity window state never leaks into subsequent mcp tests under -shuffle.
	if os.Getenv("GO_WANT_WORKTREE_IDENTITY_CHILD") != "1" {
		ctx, cancel := wstestutil.WaitContext(t)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestWorktreeMutationInvalidatesIdentityAndParallelAliases$")
		cmd.Env = append(os.Environ(), "GO_WANT_WORKTREE_IDENTITY_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	wsstate.EnableGitIdentityWindow()
	wsstate.ClearParallelWorktreeModeCache()
	t.Cleanup(wsstate.ClearParallelWorktreeModeCache)
	s, _, base, lead := worktreeListServer(t)
	mgr := wsstate.NewManager(s.stateOptions())
	acquired := acquireForTest(t, s, 1, lead, base, "impl/test/identity-first")
	prime := func() wsstate.Layout {
		t.Helper()
		if err := mgr.SetParallelWorktreeMode(acquired.Path, true); err != nil {
			t.Fatal(err)
		}
		if !mgr.ParallelWorktreeMode(acquired.Path) {
			t.Fatal("alias did not warm")
		}
		layout, _, _, err := mgr.Resolve(acquired.Path)
		if err != nil {
			t.Fatal(err)
		}
		// A foreign metadata write remains hidden until the mutation evicts aliases.
		if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"parallel_worktree_mode":false}`), 0o644); err != nil {
			t.Fatal(err)
		}
		return layout
	}
	prime()
	if r := callToolOnce(t, s, 2, "worktree.release", map[string]any{"session_key": lead, "path": acquired.Path}); toolIsError(t, r) {
		t.Fatalf("release: %s", r)
	}
	if mgr.ParallelWorktreeMode(acquired.Path) {
		t.Fatal("release retained alias")
	}
	prime()
	reused := acquireForTest(t, s, 3, lead, base, "impl/test/identity-second")
	if !reused.Reused || reused.Path != acquired.Path {
		t.Fatalf("did not reuse checkout: %+v", reused)
	}
	if mgr.ParallelWorktreeMode(acquired.Path) {
		t.Fatal("acquire retained alias")
	}
	if r := callToolOnce(t, s, 4, "worktree.release", map[string]any{"session_key": lead, "path": reused.Path}); toolIsError(t, r) {
		t.Fatalf("release reused: %s", r)
	}
	prime()
	if r := callToolOnce(t, s, 5, "worktree.remove", map[string]any{"session_key": lead, "path": reused.Path}); toolIsError(t, r) {
		t.Fatalf("remove: %s", r)
	}
	if mgr.ParallelWorktreeMode(reused.Path) {
		t.Fatal("remove retained alias")
	}
	if _, _, _, err := mgr.Resolve(reused.Path); err == nil {
		t.Fatal("remove retained Git identity")
	}
}

// A provisioner can return an error after Git registered a checkout. Eviction
// belongs at add completion, rather than the later mint callback alone.
func TestWorktreeAddFailureInvalidatesBeforeMint(t *testing.T) {
	wsstate.ClearParallelWorktreeModeCache()
	t.Cleanup(wsstate.ClearParallelWorktreeModeCache)
	s, root, base, lead := worktreeListServer(t)
	mgr := wsstate.NewManager(s.stateOptions())
	acquired := acquireForTest(t, s, 1, lead, base, "impl/test/add-failure")
	if err := mgr.SetParallelWorktreeMode(acquired.Path, true); err != nil {
		t.Fatal(err)
	}
	if !mgr.ParallelWorktreeMode(acquired.Path) {
		t.Fatal("alias did not warm")
	}
	layout, _, _, err := mgr.Resolve(acquired.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.WorktreeMeta, []byte(`{"parallel_worktree_mode":false}`), 0o644); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("injected add completion failure")
	// Leave the warm alias in memory across an external removal, then
	// exercise a real add followed by a failed result.
	runGit(t, root, "worktree", "remove", "--force", acquired.Path)
	runner := worktreeIdentityRunner(wsgit.ExecRunner{Output: func(ctx context.Context, cmd *exec.Cmd, args []string) ([]byte, error) {
		if _, err := (wsgit.ExecRunner{}).RunGit(ctx, root, args...); err != nil {
			t.Fatal(err)
		}
		return nil, failure
	}}, mgr)
	_, err = runner.RunGit(context.Background(), root, noSubmoduleRecurse("worktree", "add", "--detach", acquired.Path, base)...)
	if !errors.Is(err, failure) {
		t.Fatalf("error=%v", err)
	}
	if mgr.ParallelWorktreeMode(acquired.Path) {
		t.Fatal("failed add did not evict before mint")
	}
}
