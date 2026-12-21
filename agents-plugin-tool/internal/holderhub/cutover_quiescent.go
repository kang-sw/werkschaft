package holderhub

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// ErrCutoverNotQuiescent reports that a holder namespace still names a
// live process/socket, an empty-but-live holder, or a dead record left
// pending restart/reclaim after a consented cutover stop.
var ErrCutoverNotQuiescent = errors.New("holder cutover namespace is not quiescent")

// VerifyCutoverQuiescent is the read-only post-stop check run under
// dashboard.lock after StopPriorMinorHolders (or its dead-owner variant)
// succeeds. It refuses while any holder record remains in either root
// (live or legacy) for any kind:
//
//   - an authenticated record names a live process behind a live socket,
//     including an empty holder with no children;
//   - a record whose process is OS-proven dead or reused is pending
//     restart/reclaim and still refuses;
//   - a socket that still answers, an unsupported/unreadable record, or
//     a namespace that changed during the check refuses.
//
// It never attaches children, reclaims records, or mutates anything: the
// census is core.Discover's read-only authentication probe plus the same
// before/after namespace scans the preflight uses. An untouched or
// absent namespace is quiescent.
func VerifyCutoverQuiescent(ctx context.Context, dir string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if dir == "" {
		return errors.New("holderhub: quiescence check requires a dashboard directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return fmt.Errorf("holderhub: resolve dashboard directory: %w", err)
	}
	for _, root := range holderPreflightRoots(abs) {
		for _, kind := range []string{"core", "pty", "shard"} {
			if err := verifyCutoverNamespaceQuiescent(ctx, root.cacheDir, kind); err != nil {
				return fmt.Errorf("holderhub: %s %s namespace: %w", root.name, kind, err)
			}
		}
	}
	return nil
}

func verifyCutoverNamespaceQuiescent(ctx context.Context, cacheDir, kind string) error {
	dir, err := holderPreflightNamespaceDir(cacheDir, kind)
	if err != nil {
		return err
	}
	exists, err := holderPreflightOptionalDir(cacheDir)
	if err != nil || !exists {
		return err
	}
	holdersRoot := filepath.Join(cacheDir, holderPreflightHoldersGoDir)
	rootExists, err := holderPreflightOptionalDir(holdersRoot)
	if err != nil || !rootExists {
		return err
	}
	dirExists, err := holderPreflightOptionalDir(dir)
	if err != nil || !dirExists {
		return err
	}
	before, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	if len(before.json) == 0 {
		after, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return err
		}
		if !sameHolderPreflightScan(before, after) {
			return fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
		}
		return nil
	}

	discoverCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	discovered, err := core.Discover(discoverCtx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir})
	cancel()
	if err != nil {
		return fmt.Errorf("holder discovery failed: %w", err)
	}
	if len(discovered) != len(before.json) {
		return fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
	}
	for _, entry := range discovered {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, ok := before.json[entry.Name]; !ok {
			return fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
		}
		switch {
		case entry.Authenticated:
			return fmt.Errorf("%w: holder record %s still names a live process and socket", ErrCutoverNotQuiescent, entry.Name)
		case entry.Dead:
			return fmt.Errorf("%w: holder record %s remains pending restart or reclaim", ErrCutoverNotQuiescent, entry.Name)
		case entry.Supported:
			// A validated record that neither authenticates nor is
			// proven dead has a live socket or an indeterminate
			// process identity; either way it is not quiescent.
			return fmt.Errorf("%w: holder record %s has an indeterminate process or socket state", ErrCutoverNotQuiescent, entry.Name)
		default:
			if entry.Err != nil {
				return fmt.Errorf("%w: holder record %s is unsupported or unreadable: %w", ErrCutoverNotQuiescent, entry.Name, entry.Err)
			}
			return fmt.Errorf("%w: holder record %s is unsupported or unreadable", ErrCutoverNotQuiescent, entry.Name)
		}
	}
	after, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return err
	}
	if !sameHolderPreflightScan(before, after) {
		return fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
	}
	return nil
}
