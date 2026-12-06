package mcp

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsgit"
)

type panelSourceCandidate struct {
	root  string
	lease worktreeLease
}

// Prepare lineage authority before board mutation takes the session-store mutex.
// The lease itself is checked again while holding the release reservation.
func (s *Server) panelSourceResolver(key, root string) func(string) (string, string, func(), error) {
	ctx := context.Background()
	runner := s.gitRunner()
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	pool, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	var candidates []panelSourceCandidate
	if err == nil {
		entries, listErr := listWorktrees(ctx, runner, root)
		err = listErr
		if err == nil && len(entries) > 0 {
			roots := ownedPoolRoots(pool.Value, entries[0].Path)
			common, commonErr := panelCommonDir(ctx, runner, root)
			err = commonErr
			if err == nil {
				for _, entry := range entries[1:] {
					target := filepath.Clean(entry.Path)
					if !underAnyPool(roots, target) || inPoolTrash(roots, target) {
						continue
					}
					other, e := panelCommonDir(ctx, runner, target)
					if e != nil || other != common {
						continue
					}
					lease, e := readWorktreeLease(ctx, runner, target)
					if e != nil || lease == nil || lease.SchemaVersion != worktreeLeaseSchemaVersion {
						continue
					}
					owned := lease.WorkerKey == key || lease.ParentKey == key
					if !owned && lease.ParentKey != "" {
						owned = s.sessions.isAncestor(key, lease.ParentKey)
					}
					if !owned && lease.WorkerKey != "" {
						owned = s.sessions.isAncestor(key, lease.WorkerKey)
					}
					if owned {
						candidates = append(candidates, panelSourceCandidate{target, *lease})
					}
				}
			}
		}
	}
	return func(src string) (string, string, func(), error) {
		noop := func() {}
		if !filepath.IsAbs(src) || pathUnder(root, filepath.Clean(src)) {
			return root, src, noop, nil
		}
		if err != nil {
			return "", "", nil, fmt.Errorf("resolve pooled panel source: %w", err)
		}
		return resolvePooledPanelSource(ctx, runner, src, candidates)
	}
}

func panelCommonDir(ctx context.Context, runner wsgit.Runner, root string) (string, error) {
	dir, err := wtRun(ctx, runner, root, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(strings.TrimSpace(dir))
}

func resolvePooledPanelSource(ctx context.Context, runner wsgit.Runner, src string, candidates []panelSourceCandidate) (string, string, func(), error) {
	for _, candidate := range candidates {
		rel, err := filepath.Rel(candidate.root, filepath.Clean(src))
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		lock, err := wsgit.WorktreeReleaseLock(ctx, runner, candidate.root)
		if err != nil {
			return "", "", nil, err
		}
		locked, err := lock.TryRLock()
		if err != nil {
			return "", "", nil, err
		}
		if !locked {
			return "", "", nil, fmt.Errorf("panel source worktree is being released")
		}
		release := func() { _ = lock.Unlock() }
		lease, err := readWorktreeLease(ctx, runner, candidate.root)
		if err != nil || lease == nil || *lease != candidate.lease {
			release()
			return "", "", nil, fmt.Errorf("panel source worktree lease changed or was released")
		}
		return candidate.root, rel, release, nil
	}
	return "", "", nil, fmt.Errorf("absolute panel source requires a pooled worktree leased to this session or a descendant in the same clone")
}
