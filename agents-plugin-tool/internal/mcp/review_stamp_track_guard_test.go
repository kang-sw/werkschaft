package mcp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsagent"
)

func reviewStampTestRepo(t *testing.T, branch string) string {
	t.Helper()
	root := t.TempDir()
	initGit(t, root)
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# AGENTS.md\n\n## Workflow\n\n### Review Policy\nreview-track: develop\n"), 0o644); err != nil {
		t.Fatalf("write AGENTS.md: %v", err)
	}
	if err := os.WriteFile(filepath.Join(root, "seed.txt"), []byte("seed\n"), 0o644); err != nil {
		t.Fatalf("write seed: %v", err)
	}
	runGit(t, root, "add", "AGENTS.md", "seed.txt")
	runGit(t, root, "commit", "-m", "seed review stamp repo")
	runGit(t, root, "branch", "-M", branch)
	return root
}

func reviewStampTestServer(t *testing.T, root string) (*Server, string) {
	t.Helper()
	env := append(os.Environ(),
		envAllowedTools+"="+strings.Join(wsagent.AgentWSTools, ","),
		wsagent.EnvPermissionLevel+"="+string(wsagent.PermissionWorkdirWrite),
	)
	s := NewServerWithOptions(ServerOptions{Root: root, Version: "test", Env: env})
	key, err := s.sessions.mint(root, roleDelegate, "")
	if err != nil {
		s.Close()
		t.Fatalf("mint review stamp test key: %v", err)
	}
	return s, key
}

func reviewStampTestArgs() map[string]any {
	return map[string]any{"base": "abcdef0", "head": "abcdef1", "verdict": "pass"}
}

func TestReviewStampRefusesNonTrackBranchWithoutLedgerWrite(t *testing.T) {
	t.Parallel()

	root := reviewStampTestRepo(t, "impl/develop/review-stamp-test")
	ledger := filepath.Join(root, "ai-docs", ".review-ledger.md")
	if err := os.MkdirAll(filepath.Dir(ledger), 0o755); err != nil {
		t.Fatalf("create ledger directory: %v", err)
	}
	const before = "sentinel ledger\n"
	if err := os.WriteFile(ledger, []byte(before), 0o644); err != nil {
		t.Fatalf("seed ledger: %v", err)
	}

	s, key := reviewStampTestServer(t, root)
	defer s.Close()
	out := callToolWithKey(t, s, 1, key, "review.stamp", reviewStampTestArgs())
	if !strings.Contains(out, "current branch \"impl/develop/review-stamp-test\"") || !strings.Contains(out, "configured review track \"develop\"") {
		t.Fatalf("non-track review.stamp error = %q", out)
	}
	got, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("read ledger after refused stamp: %v", err)
	}
	if string(got) != before {
		t.Fatalf("refused stamp modified ledger: got %q, want %q", got, before)
	}
}

func TestReviewStampRefusesDetachedHeadWithoutLedgerWrite(t *testing.T) {
	t.Parallel()

	root := reviewStampTestRepo(t, "develop")
	runGit(t, root, "checkout", "--detach", "HEAD")
	ledger := filepath.Join(root, "ai-docs", ".review-ledger.md")

	s, key := reviewStampTestServer(t, root)
	defer s.Close()
	out := callToolWithKey(t, s, 1, key, "review.stamp", reviewStampTestArgs())
	if !strings.Contains(out, "HEAD is detached") || !strings.Contains(out, "configured review track \"develop\"") {
		t.Fatalf("detached review.stamp error = %q", out)
	}
	if _, err := os.Stat(ledger); !os.IsNotExist(err) {
		t.Fatalf("detached stamp touched ledger: stat err = %v", err)
	}
}

func TestReviewStampSucceedsOnConfiguredReviewTrack(t *testing.T) {
	t.Parallel()

	root := reviewStampTestRepo(t, "develop")
	s, key := reviewStampTestServer(t, root)
	defer s.Close()

	head := strings.TrimSpace(string(runGitOutput(t, root, "rev-parse", "HEAD")))
	out := callToolWithKey(t, s, 1, key, "review.stamp", map[string]any{"base": head, "head": head, "verdict": "pass"})
	if !strings.Contains(out, "stamped review ledger: "+head+".."+head+": pass") {
		t.Fatalf("configured-track review.stamp = %q", out)
	}
	ledger := filepath.Join(root, "ai-docs", ".review-ledger.md")
	content, err := os.ReadFile(ledger)
	if err != nil {
		t.Fatalf("read successful review ledger: %v", err)
	}
	if !strings.Contains(string(content), head+".."+head+": pass") {
		t.Fatalf("successful stamp ledger = %q", content)
	}
}
