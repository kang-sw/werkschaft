package mcp

import (
	"context"
	"fmt"
	"strings"

	"github.com/kang-sw/devenv/internal/wsgit"
)

// inspectLinearDocs inspects every commit, so add-then-revert cannot hide
// non-document changes. --no-renames exposes both ends of cross-boundary moves.
// Git objects are type-5 blobs; only the requested mutation path writes objects.
func inspectLinearDocs(ctx context.Context, root string, runner wsgit.Runner, target, source string) (string, error) {
	run := func(args ...string) (string, error) { b, e := runner.RunGit(ctx, root, args...); return string(b), e }
	commits, err := run("rev-list", "--parents", target+".."+source)
	if err != nil {
		return "", fmt.Errorf("linear_docs commit inspection: %w", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(commits), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return "", fmt.Errorf("linear_docs requires single-parent commits")
		}
		raw, err := run("diff-tree", "-r", "--no-commit-id", "--raw", "-z", "--no-renames", fields[1], fields[0], "--")
		if err != nil {
			return "", fmt.Errorf("linear_docs path inspection: %w", err)
		}
		parts := strings.Split(raw, "\x00")
		for i := 0; i < len(parts)-1; i += 2 {
			if i+1 >= len(parts) {
				return "", fmt.Errorf("linear_docs malformed path inspection")
			}
			meta := strings.Fields(parts[i])
			path := parts[i+1]
			if len(meta) != 5 || !strings.HasPrefix(path, "ai-docs/") || path == "ai-docs/" {
				return "", fmt.Errorf("linear_docs rejects path %q", path)
			}
			for _, mode := range []string{strings.TrimPrefix(meta[0], ":"), meta[1]} {
				if mode != "000000" && mode != "100644" && mode != "100755" {
					return "", fmt.Errorf("linear_docs rejects special file %q", path)
				}
			}
		}
	}
	net, err := run("diff", "--name-only", "-z", target, source, "--")
	if err != nil {
		return "", fmt.Errorf("linear_docs net diff inspection: %w", err)
	}
	if net == "" {
		return "", fmt.Errorf("linear_docs rejects empty net diff")
	}
	tree, err := run("-c", "merge.directoryRenames=false", "merge-tree", "--write-tree", target, source)
	if err != nil {
		return "", fmt.Errorf("linear_docs merge tree conflict or inspection failure: %s: %w", strings.TrimSpace(tree), err)
	}
	tree = strings.TrimSpace(tree)
	if !validMergeOID(tree) {
		return "", fmt.Errorf("linear_docs invalid merge tree")
	}
	// Divergent histories can differ while their three-way result equals target.
	old, err := run("rev-parse", target+"^{tree}")
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(old) == tree {
		return "", fmt.Errorf("linear_docs rejects empty merged diff")
	}
	return tree, nil
}
