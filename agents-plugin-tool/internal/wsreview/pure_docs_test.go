package wsreview

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kang-sw/devenv/internal/wsgit"
)

func pureDocsBranchRepo(t *testing.T, branch string) string {
	t.Helper()
	root := t.TempDir()
	reviewTestInitRepoOnBranch(t, root, "develop")
	if branch != "develop" {
		reviewTestRunGit(t, root, "checkout", "-b", branch)
	}
	return root
}

func TestPureDocsRangeRealGit(t *testing.T) {
	ctx := context.Background()
	runner := wsgit.ExecRunner{}

	t.Run("docs-only", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/docs-only")
		head := checkpointTestCommitFiles(t, root, "docs", map[string][]byte{"ai-docs/notes.md": []byte("doc\n")})
		pure, err := PureDocsRange(ctx, runner, root, "develop", head)
		if err != nil || !pure {
			t.Fatalf("PureDocsRange docs-only = %v, %v; want true, nil", pure, err)
		}
	})

	t.Run("code-change", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/code-change")
		head := checkpointTestCommitFiles(t, root, "code", map[string][]byte{"app/main.go": []byte("package app\n")})
		pure, err := PureDocsRange(ctx, runner, root, "develop", head)
		if err != nil || pure {
			t.Fatalf("PureDocsRange code = %v, %v; want false, nil", pure, err)
		}
	})

	for _, tc := range []struct {
		name     string
		from, to string
	}{
		{"rename-docs-to-code", "ai-docs/guide.md", "app/guide.go"},
		{"rename-code-to-docs", "app/guide.go", "ai-docs/guide.md"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			reviewTestInitRepoOnBranch(t, root, "develop")
			checkpointTestCommitFiles(t, root, "seed path", map[string][]byte{tc.from: []byte("body\n")})
			reviewTestRunGit(t, root, "checkout", "-b", "impl/develop/rename")
			if err := os.MkdirAll(filepath.Dir(filepath.Join(root, filepath.FromSlash(tc.to))), 0o755); err != nil {
				t.Fatalf("mkdir rename destination: %v", err)
			}
			reviewTestRunGit(t, root, "mv", tc.from, tc.to)
			reviewTestRunGit(t, root, "commit", "-m", "rename")
			head := strings.TrimSpace(string(reviewTestRunGitOutput(t, root, "rev-parse", "HEAD")))
			pure, err := PureDocsRange(ctx, runner, root, "develop", head)
			if err != nil || pure {
				t.Fatalf("PureDocsRange %s = %v, %v; want false, nil (both rename sides are code-bearing)", tc.name, pure, err)
			}
		})
	}

	t.Run("configured-exclude", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/exclude")
		mustWriteReviewLocalConfig(t, root, "## Checkpoint Nudge\nexclude: generated/**\n")
		gen := checkpointTestCommitFiles(t, root, "generated", map[string][]byte{"generated/out.go": []byte("package generated\n")})
		if pure, err := PureDocsRange(ctx, runner, root, "develop", gen); err != nil || !pure {
			t.Fatalf("PureDocsRange excluded path = %v, %v; want true, nil", pure, err)
		}
		code := checkpointTestCommitFiles(t, root, "code", map[string][]byte{"app/main.go": []byte("package app\n")})
		if pure, err := PureDocsRange(ctx, runner, root, "develop", code); err != nil || pure {
			t.Fatalf("PureDocsRange excluded plus code = %v, %v; want false, nil", pure, err)
		}
	})

	t.Run("unknown-base", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/unknown-base")
		head := checkpointTestCommitFiles(t, root, "docs", map[string][]byte{"ai-docs/notes.md": []byte("doc\n")})
		pure, err := PureDocsRange(ctx, runner, root, "missing-base", head)
		if err == nil || pure || !strings.Contains(err.Error(), "resolve base branch refs/heads/missing-base") {
			t.Fatalf("PureDocsRange unknown base = %v, %v; want conservative error naming the base ref", pure, err)
		}
	})

	t.Run("unknown-head", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/unknown-head")
		pure, err := PureDocsRange(ctx, runner, root, "develop", "missing-head")
		if err == nil || pure || !strings.Contains(err.Error(), "resolve head") {
			t.Fatalf("PureDocsRange unknown head = %v, %v; want conservative error naming head", pure, err)
		}
	})

	t.Run("unrelated-history-merge-base", func(t *testing.T) {
		root := t.TempDir()
		reviewTestInitRepoOnBranch(t, root, "develop")
		reviewTestRunGit(t, root, "checkout", "--orphan", "orphan")
		reviewTestRunGit(t, root, "rm", "-rf", ".")
		head := checkpointTestCommitFiles(t, root, "orphan", map[string][]byte{"ai-docs/notes.md": []byte("doc\n")})
		pure, err := PureDocsRange(ctx, runner, root, "develop", head)
		if err == nil || pure || !strings.Contains(err.Error(), "merge-base") {
			t.Fatalf("PureDocsRange unrelated history = %v, %v; want conservative merge-base error", pure, err)
		}
	})

	t.Run("diff-failure", func(t *testing.T) {
		root := pureDocsBranchRepo(t, "impl/develop/diff-failure")
		head := checkpointTestCommitFiles(t, root, "docs", map[string][]byte{"ai-docs/notes.md": []byte("doc\n")})
		sentinel := errors.New("injected diff failure")
		pure, err := PureDocsRange(ctx, pureDocsDiffFailureRunner{inner: runner, err: sentinel}, root, "develop", head)
		if !errors.Is(err, sentinel) || pure || !strings.Contains(err.Error(), "pure-docs: diff") {
			t.Fatalf("PureDocsRange diff failure = %v, %v; want conservative wrapped diff error", pure, err)
		}
	})
}

type pureDocsDiffFailureRunner struct {
	inner wsgit.Runner
	err   error
}

func (r pureDocsDiffFailureRunner) RunGit(ctx context.Context, root string, args ...string) ([]byte, error) {
	if len(args) > 0 && args[0] == "diff" {
		return nil, r.err
	}
	return r.inner.RunGit(ctx, root, args...)
}
