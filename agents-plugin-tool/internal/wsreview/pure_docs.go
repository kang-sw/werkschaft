package wsreview

import (
	"context"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// PureDocsRange reports whether the changes on head since the merge-base with
// baseBranch touch only internal documentation (ai-docs/ and the configured
// Checkpoint Nudge exclude pathspecs). Git itself filters both rename sides
// through the pathspecs, so a rename between docs and code still leaves a
// nonempty diff. All Git inspection is local-only: the base branch is resolved
// as an explicit local refs/heads/ ref and head is pinned to one commit before
// the merge-base and diff run. Any unresolved base, merge-base, or diff error
// returns false with an error so callers treat unknown cases as code-bearing.
func PureDocsRange(ctx context.Context, runner wsgit.Runner, root, baseBranch, head string) (bool, error) {
	baseBranch = strings.TrimSpace(baseBranch)
	head = strings.TrimSpace(head)
	if baseBranch == "" {
		return false, fmt.Errorf("pure-docs: base branch is required")
	}
	if head == "" {
		return false, fmt.Errorf("pure-docs: head is required")
	}
	localRunner := localOnlyGitRunner(runner)
	pinnedHead, err := ResolveCommitLocal(ctx, localRunner, root, head)
	if err != nil {
		return false, fmt.Errorf("pure-docs: resolve head %q: %w", head, err)
	}
	baseCommit, err := ResolveCommitLocal(ctx, localRunner, root, "refs/heads/"+baseBranch)
	if err != nil {
		return false, fmt.Errorf("pure-docs: resolve base branch refs/heads/%s: %w", baseBranch, err)
	}
	mergeBaseOut, err := localRunner.RunGit(ctx, root, "merge-base", baseCommit, pinnedHead)
	if err != nil {
		return false, fmt.Errorf("pure-docs: merge-base refs/heads/%s with %s: %w", baseBranch, pinnedHead, err)
	}
	mergeBase := strings.TrimSpace(string(mergeBaseOut))
	if mergeBase == "" {
		return false, fmt.Errorf("pure-docs: no merge-base for refs/heads/%s and %s", baseBranch, pinnedHead)
	}
	mergeBase, err = ResolveCommitLocal(ctx, localRunner, root, mergeBase)
	if err != nil {
		return false, fmt.Errorf("pure-docs: resolve merge-base %q: %w", mergeBase, err)
	}
	pathspecs := reviewPathspecs(readCheckpointConfig(root).excludes)
	args := make([]string, 0, 9+len(pathspecs))
	args = append(args,
		"diff",
		"--name-status",
		"-z",
		"-M",
		"--no-ext-diff",
		"--no-textconv",
		mergeBase,
		pinnedHead,
		"--",
	)
	args = append(args, pathspecs...)
	out, err := localRunner.RunGit(ctx, root, args...)
	if err != nil {
		return false, fmt.Errorf("pure-docs: diff %s..%s: %w", mergeBase, pinnedHead, err)
	}
	return len(out) == 0, nil
}
