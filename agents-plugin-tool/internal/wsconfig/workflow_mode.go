package wsconfig

import (
	"errors"
	"fmt"
)

// FreshWorkflowMode resolves workflow.mode once from the files on disk,
// walking the same project > repo > global > builtin precedence as
// Resolver.Get. Unlike Get it reads each consulted file fresh
// (readConfigFresh) and registers no config-snapshot directory watch, so a
// one-shot capture stays off the live snapshot machinery: a direct file
// edit is visible to the next FreshWorkflowMode call, and no watcher
// goroutine is armed for paths nobody else watches. The first malformed
// file in precedence order fails the whole read, exactly as Get fails on
// its first bad layer, and a layer that holds the key ends the walk, so
// malformed lower layers stay invisible behind a winning upper layer.
func FreshWorkflowMode(opts Options, builtin string) (ResolvedValue, error) {
	// Project scope, including legacy migration. No anchor means no
	// project layer, mirroring Load's builtin-snapshot fallback.
	projectPath, err := projectConfigFile(opts)
	switch {
	case errors.Is(err, ErrNoProjectAnchor):
	case err != nil:
		return ResolvedValue{}, fmt.Errorf("resolver: load project config: %w", err)
	default:
		cfg, err := readConfigFresh(projectPath)
		if err != nil {
			return ResolvedValue{}, fmt.Errorf("resolver: load project config: %w", err)
		}
		if v, ok := cfg.Overrides[ItemWorkflowMode]; ok {
			return ResolvedValue{Value: v, Scope: ScopeProject}, nil
		}
	}

	// Repo scope.
	if repoPath, ok := RepoPath(opts); ok {
		cfg, err := readConfigFresh(repoPath)
		if err != nil {
			return ResolvedValue{}, fmt.Errorf("resolver: load repo config: %w", err)
		}
		if v, ok := cfg.Overrides[ItemWorkflowMode]; ok {
			return ResolvedValue{Value: v, Scope: ScopeRepo}, nil
		}
	}

	// Global scope. reconcileGlobal mirrors loadGlobalConfig so registered
	// legacy-key reconciles see the same in-memory overrides; the fresh
	// config is owned by this call, so reconciling it in place is safe.
	globalPath, err := GlobalPath(opts)
	if err != nil {
		return ResolvedValue{}, fmt.Errorf("resolver: load global config: %w", err)
	}
	globalCfg, err := readConfigFresh(globalPath)
	if err != nil {
		return ResolvedValue{}, fmt.Errorf("resolver: load global config: %w", err)
	}
	globalCfg = reconcileGlobal(globalCfg)
	if v, ok := globalCfg.Overrides[ItemWorkflowMode]; ok {
		return ResolvedValue{Value: v, Scope: ScopeGlobal}, nil
	}

	return ResolvedValue{Value: builtin, Scope: ScopeBuiltin}, nil
}
