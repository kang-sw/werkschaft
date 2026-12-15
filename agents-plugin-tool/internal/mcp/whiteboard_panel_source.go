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
	"github.com/kang-sw/devenv/internal/wswhiteboard"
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

func (s *Server) boardSourcesNeedPool(commands, root string) bool {
	for _, src := range wswhiteboard.PanelSources(commands) {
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
// held. Config and dirs are captured before mutation; Git discovery is deferred until an external
// chart source is actually requested and cached for this batch.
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
	discovered := false
	return func(src string) (string, string, func(), error) {
		if !discovered {
			discovered = true
			if err == nil {
				candidates, err = discoverPanelSourceCandidates(ctx, runner, key, root, pool.Value, isAncestor)
			}
		}
		if err != nil {
			return "", "", nil, fmt.Errorf("resolve pooled panel source: %w", err)
		}
		return resolvePooledPanelSource(ctx, runner, src, candidates)
	}
}

func discoverPanelSourceCandidates(ctx context.Context, runner wsgit.Runner, key, root, pool string, isAncestor func(string, string) bool) ([]panelSourceCandidate, error) {
	var candidates []panelSourceCandidate
	entries, listErr := listWorktrees(ctx, runner, root)
	err := listErr
	if err == nil && len(entries) > 0 {
		roots := ownedPoolRoots(pool, entries[0].Path)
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
					owned = isAncestor(key, lease.ParentKey)
				}
				if !owned && lease.WorkerKey != "" {
					owned = isAncestor(key, lease.WorkerKey)
				}
				if owned {
					candidates = append(candidates, panelSourceCandidate{target, *lease})
				}
			}
		}
	}
	return candidates, err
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
