package wsreview

import (
	"context"
	"errors"
	"os/exec"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// ResolveCommitLocal resolves a commit using local objects only, without prompts or locks.
func ResolveCommitLocal(ctx context.Context, runner wsgit.Runner, root, ref string) (string, error) {
	out, err := localOnlyGitRunner(runner).RunGit(ctx, root, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// IsAncestorLocal resolves both commits locally and distinguishes unrelated
// history (exit 1) from inspection failures. It never fetches objects.
func IsAncestorLocal(ctx context.Context, runner wsgit.Runner, root, a, b string) (bool, error) {
	a, err := ResolveCommitLocal(ctx, runner, root, a)
	if err != nil {
		return false, err
	}
	b, err = ResolveCommitLocal(ctx, runner, root, b)
	if err != nil {
		return false, err
	}
	_, err = localOnlyGitRunner(runner).RunGit(ctx, root, "merge-base", "--is-ancestor", a, b)
	if err == nil {
		return true, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}
