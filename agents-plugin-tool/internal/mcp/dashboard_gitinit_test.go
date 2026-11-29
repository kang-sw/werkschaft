package mcp

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wstestutil"
)

// Both production adapters must accept a freshly initialized repository:
// listing its root in the rail, and admitting it as a hosted lead's root.
// No harness is started and no session key is minted by this check.
func TestDashboardGitInitUnbornRailAndSpawnEligibility(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	root := wstestutil.CanonicalTempDir(t)
	keys := NewAgentKeyStore()
	// A plain folder is a lead root too (it resolves by its canonical path), and
	// `git init` leaves that root unchanged.
	if got, err := keys.LeadRoot(root); err != nil || got != root {
		t.Fatalf("plain folder lead root = %q (%v), want %q", got, err, root)
	}
	runGit(t, root, "init")
	branch := strings.TrimSpace(string(runGitOutput(t, root, "symbolic-ref", "--short", "HEAD")))
	listed, err := NewDashboardSessionSource().ReadRepoWorktrees(root, nil)
	if err != nil || len(listed.Worktrees) != 1 {
		t.Fatalf("unborn worktrees = %+v (%v)", listed, err)
	}
	wt := listed.Worktrees[0]
	if wt.Path != root || wt.Branch != branch || wt.Detached || wt.Prunable {
		t.Fatalf("unborn root = %+v, want branch %s", wt, branch)
	}
	if got, err := keys.LeadRoot(root); err != nil || got != root {
		t.Fatalf("unborn spawn eligibility = %q (%v)", got, err)
	}
	if err := exec.Command("git", "-C", root, "rev-parse", "--verify", "HEAD").Run(); err == nil {
		t.Fatal("eligibility check created a commit")
	}
}
