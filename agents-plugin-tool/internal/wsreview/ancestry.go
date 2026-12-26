package wsreview

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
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

// CountCommitsLocal counts commits reachable from include but not from
// exclude (all of include's history when exclude is empty), using local
// objects only. Both arguments are expected to be resolved commit ids; an
// option-looking argument is refused rather than passed to Git.
func CountCommitsLocal(ctx context.Context, runner wsgit.Runner, root, exclude, include string) (int, error) {
	if include == "" || strings.HasPrefix(include, "-") || strings.HasPrefix(exclude, "-") {
		return 0, fmt.Errorf("count commits: invalid range %q..%q", exclude, include)
	}
	spec := include
	if exclude != "" {
		spec = exclude + ".." + include
	}
	out, err := localOnlyGitRunner(runner).RunGit(ctx, root, "rev-list", "--count", spec)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("count commits %s: parse %q: %w", spec, strings.TrimSpace(string(out)), err)
	}
	return n, nil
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
