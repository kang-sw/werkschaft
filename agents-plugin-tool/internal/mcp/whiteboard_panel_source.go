package mcp

import (
	"context"
	"fmt"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsfs"
	"github.com/kang-sw/devenv/internal/wsgit"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type panelSourceCandidate struct {
	root  string
	lease worktreeLease
}

// Conservative preflight covers raw panels and change patches. Apply remains
// the parser and authority is still checked for each actual source read.
var boardChartOpening = regexp.MustCompile(`(?i)<v:chart\b(?:[^>"']|"[^"]*"|'[^']*')*>`)
var boardSourceMention = regexp.MustCompile(`(?i)src`)
var boardSourceAttribute = regexp.MustCompile(`(?i)\b(?:data-)?src\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)

func (s *Server) boardSourcesNeedPool(commands, root string, panels []string) bool {
	for _, src := range panels {
		if filepath.IsAbs(src) && !pathUnder(root, filepath.Clean(src)) {
			return true
		}
	}
	for _, opening := range boardChartOpening.FindAllString(commands, -1) {
		for _, match := range boardSourceAttribute.FindAllStringSubmatch(opening, -1) {
			src := ""
			for _, value := range match[1:] {
				if value != "" {
					src = html.UnescapeString(value)
					break
				}
			}
			clean := filepath.Clean(filepath.FromSlash(src))
			if !filepath.IsAbs(clean) || pathUnder(root, clean) {
				continue
			}
			if s.fileWrites != nil {
				if _, ok := wsstate.ScratchRootReplyIDOf(s.fileWrites.Scratch.CacheRoot, clean); ok {
					continue
				}
			}
			return true
		}
	}
	return false
}

func (s *Server) chartSourceResolver(root string, pooled func(string) (string, string, func(), error)) func(string) (string, string, func(), error) {
	return func(src string) (string, string, func(), error) {
		clean := filepath.Clean(filepath.FromSlash(src))
		if !filepath.IsAbs(clean) {
			clean = filepath.Join(root, clean)
			// Relative paths stay workspace-confined, even when an escape
			// lands in the caller's otherwise authorized scratchpad.
			if !pathUnder(root, clean) {
				return "", "", nil, fmt.Errorf("relative chart source must stay within the workspace")
			}
		}
		if s.fileWrites != nil {
			scratch := s.fileWrites.Scratch
			if id, ok := wsstate.ScratchRootReplyIDOf(scratch.CacheRoot, clean); ok {
				if !scratch.Enabled() || id != scratch.RootReplyID {
					return "", "", nil, fmt.Errorf("chart source requires the caller's session scratchpad")
				}
				rel, err := filepath.Rel(scratch.CacheRoot, clean)
				if err != nil {
					return "", "", nil, err
				}
				if err := wsfs.CheckScratchBoundary(scratch.CacheRoot, filepath.Dir(clean)); err != nil {
					return "", "", nil, err
				}
				// Anchor below cache so the reader checks scratch and session ID
				// components too, including its post-open and handle checks.
				return scratch.CacheRoot, rel, func() {}, nil
			}
		}
		if !filepath.IsAbs(src) || pathUnder(root, clean) {
			return root, src, func() {}, nil
		}
		if pooled != nil {
			return pooled(src)
		}
		return "", "", nil, fmt.Errorf("chart source requires the workspace, caller's scratchpad, or an owned pooled worktree")
	}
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
		candidates, err = discoverPanelSourceCandidates(ctx, runner, key, root, pool.Value, s.sessions.isAncestor)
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

// The returned fallback is called only by Apply with the session-store mutex
// held. Capture config and dirs before mutation. Discover and cache worktrees
// for this batch only when a chart actually requests an external source.
func (s *Server) lazyPanelSourceResolver(key, root string) func(string) (string, string, func(), error) {
	key = strings.TrimSpace(key)
	resolver := s.sessionResolver(key, builtinConfigDefaults())
	pool, err := resolver.Get(key, wsconfig.ItemWorktreePool)
	d, dirsErr := s.sessions.dirs()
	isAncestor := func(key, descendant string) bool {
		key, descendant = strings.TrimSpace(key), strings.TrimSpace(descendant)
		return dirsErr == nil && key != "" && descendant != "" && slices.Contains(s.sessions.lineageKeysLocked(d, descendant), key)
	}
	ctx := context.Background()
	runner := s.gitRunner()
	var candidates []panelSourceCandidate
	var targets []string
	var common string
	discovered := false
	probed := make(map[string]bool)
	return func(src string) (string, string, func(), error) {
		if !discovered {
			discovered = true
			if err == nil {
				targets, common, err = listPanelSourceRoots(ctx, runner, root, pool.Value)
			}
		}
		if err != nil {
			return "", "", nil, fmt.Errorf("resolve pooled panel source: %w", err)
		}
		for _, target := range targets {
			// Containment must precede all per-worktree probes under Apply's locks.
			if !pathUnder(target, filepath.Clean(src)) || probed[target] {
				continue
			}
			probed[target] = true
			if candidate := authorizePanelSourceRoot(ctx, runner, key, target, common, isAncestor); candidate != nil {
				candidates = append(candidates, *candidate)
			}
		}
		return resolvePooledPanelSource(ctx, runner, src, candidates)
	}
}

func listPanelSourceRoots(ctx context.Context, runner wsgit.Runner, root, pool string) ([]string, string, error) {
	entries, err := listWorktrees(ctx, runner, root)
	if err != nil || len(entries) == 0 {
		return nil, "", err
	}
	roots := ownedPoolRoots(pool, entries[0].Path)
	common, err := panelCommonDir(ctx, runner, root)
	if err != nil {
		return nil, "", err
	}
	var targets []string
	for _, entry := range entries[1:] {
		target := filepath.Clean(entry.Path)
		if underAnyPool(roots, target) && !inPoolTrash(roots, target) {
			targets = append(targets, target)
		}
	}
	return targets, common, nil
}

func authorizePanelSourceRoot(ctx context.Context, runner wsgit.Runner, key, target, common string, isAncestor func(string, string) bool) *panelSourceCandidate {
	other, err := panelCommonDir(ctx, runner, target)
	if err != nil || other != common {
		return nil
	}
	lease, err := readWorktreeLease(ctx, runner, target)
	if err != nil || lease == nil || lease.SchemaVersion != worktreeLeaseSchemaVersion {
		return nil
	}
	owned := lease.WorkerKey == key || lease.ParentKey == key
	if !owned && lease.ParentKey != "" {
		owned = isAncestor(key, lease.ParentKey)
	}
	if !owned && lease.WorkerKey != "" {
		owned = isAncestor(key, lease.WorkerKey)
	}
	if owned {
		return &panelSourceCandidate{target, *lease}
	}
	return nil
}

func discoverPanelSourceCandidates(ctx context.Context, runner wsgit.Runner, key, root, pool string, isAncestor func(string, string) bool) ([]panelSourceCandidate, error) {
	targets, common, err := listPanelSourceRoots(ctx, runner, root, pool)
	if err != nil {
		return nil, err
	}
	var candidates []panelSourceCandidate
	for _, target := range targets {
		if candidate := authorizePanelSourceRoot(ctx, runner, key, target, common, isAncestor); candidate != nil {
			candidates = append(candidates, *candidate)
		}
	}
	return candidates, nil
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
