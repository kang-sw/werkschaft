package holderhub

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"

	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// Remnant classes recorded in CutoverHolderRemnant.Reason.
const (
	// CutoverRemnantDeadPending is a validated record whose process is
	// OS-proven dead or reused (core.Discover's Dead proof).
	CutoverRemnantDeadPending = "dead-pending"
	// CutoverRemnantCorrupt is a record core.Discover could not support:
	// malformed, truncated, future-schema or otherwise unreadable JSON that
	// no holder can be authenticated from.
	CutoverRemnantCorrupt = "unsupported-or-unreadable"
)

// CutoverHolderRemnant is one movable post-stop holder remnant: a single
// holder record file the caller may move intact into its quarantine batch.
// Only records that are OS-proven dead-pending or proven corrupt are ever
// planned; a live authenticated holder, or a validated record whose process
// or socket state is indeterminate, fails the whole plan instead.
type CutoverHolderRemnant struct {
	Path   string
	Root   string // holderPreflightRoots name: "live" or "legacy"
	Kind   string // "core", "pty" or "shard"
	Reason string // CutoverRemnantDeadPending or CutoverRemnantCorrupt
}

// PlanCutoverHolderRemnants is the read-only planning half of
// VerifyCutoverQuiescent's census, for a caller that has ALREADY verified
// zero live prior-minor processes under dashboard.lock (the post-floor
// quarantine step): it runs the same namespace scans and core.Discover
// authentication probes in both roots (live and legacy) for all three kinds
// (core, pty, shard), but instead of refusing dead-pending and
// unsupported/unreadable records it returns them as movable remnants,
// sorted by path. VerifyCutoverQuiescent itself stays strict for every
// caller that has no such proof and refuses all of them.
//
// The plan fails closed — returning no remnants — when any record is live
// (authenticated), indeterminate (validated but neither authenticated nor
// proven dead: a live socket or unproven process identity), when a
// namespace changes while reading, on cancellation, or on any discovery or
// scan error (transient IO included). Planning never mutates anything, so
// rerunning it after a partial quarantine converges: moved records are
// simply absent.
func PlanCutoverHolderRemnants(ctx context.Context, dir string) ([]CutoverHolderRemnant, error) {
	return planCutoverHolderRemnants(ctx, dir, core.Discover)
}

// cutoverDiscoverFunc is the per-call discovery seam used by the remnant
// planner. Production passes core.Discover; holderhub tests pass a
// synthetic function returning canned Discovered rows, so dead-pending,
// live and indeterminate classification is exercised without any real
// PID/socket probe. It is threaded explicitly per call — no package-level
// state is ever mutated.
type cutoverDiscoverFunc func(context.Context, core.DiscoveryOptions) ([]core.Discovered, error)

func planCutoverHolderRemnants(ctx context.Context, dir string, discover cutoverDiscoverFunc) ([]CutoverHolderRemnant, error) {
	if discover == nil {
		return nil, fmt.Errorf("holderhub: holder remnant plan requires a discovery function")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, fmt.Errorf("holderhub: holder remnant plan requires a dashboard directory")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("holderhub: resolve dashboard directory: %w", err)
	}
	var remnants []CutoverHolderRemnant
	for _, root := range holderPreflightRoots(abs) {
		for _, kind := range []string{"core", "pty", "shard"} {
			planned, err := planCutoverNamespaceRemnants(ctx, root.name, root.cacheDir, kind, discover)
			if err != nil {
				return nil, fmt.Errorf("holderhub: %s %s namespace: %w", root.name, kind, err)
			}
			remnants = append(remnants, planned...)
		}
	}
	sort.Slice(remnants, func(i, j int) bool { return remnants[i].Path < remnants[j].Path })
	return remnants, nil
}

func planCutoverNamespaceRemnants(ctx context.Context, rootName, cacheDir, kind string, discover cutoverDiscoverFunc) ([]CutoverHolderRemnant, error) {
	dir, err := holderPreflightNamespaceDir(cacheDir, kind)
	if err != nil {
		return nil, err
	}
	exists, err := holderPreflightOptionalDir(cacheDir)
	if err != nil || !exists {
		return nil, err
	}
	holdersRoot := filepath.Join(cacheDir, holderPreflightHoldersGoDir)
	rootExists, err := holderPreflightOptionalDir(holdersRoot)
	if err != nil || !rootExists {
		return nil, err
	}
	dirExists, err := holderPreflightOptionalDir(dir)
	if err != nil || !dirExists {
		return nil, err
	}
	before, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return nil, err
	}
	if len(before.json) == 0 {
		after, err := scanHolderPreflightNamespace(ctx, dir, kind)
		if err != nil {
			return nil, err
		}
		if !sameHolderPreflightScan(before, after) {
			return nil, fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
		}
		return nil, nil
	}

	discoverCtx, cancel := context.WithTimeout(ctx, holderPreflightRPCTimeout)
	discovered, err := discover(discoverCtx, core.DiscoveryOptions{Kind: kind, CacheDir: cacheDir})
	cancel()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return nil, ctxErr
		}
		return nil, fmt.Errorf("holder discovery failed: %w", err)
	}
	if len(discovered) != len(before.json) {
		return nil, fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
	}
	var remnants []CutoverHolderRemnant
	for _, entry := range discovered {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if _, ok := before.json[entry.Name]; !ok {
			return nil, fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
		}
		remnant := CutoverHolderRemnant{
			Path: filepath.Join(dir, entry.Name),
			Root: rootName,
			Kind: kind,
		}
		switch {
		case entry.Authenticated:
			return nil, fmt.Errorf("%w: holder record %s still names a live process and socket", ErrCutoverNotQuiescent, entry.Name)
		case entry.Dead:
			remnant.Reason = CutoverRemnantDeadPending
		case !entry.Supported:
			remnant.Reason = CutoverRemnantCorrupt
		default:
			// A validated record that neither authenticates nor is proven
			// dead has a live socket or an indeterminate process identity;
			// it is never movable.
			return nil, fmt.Errorf("%w: holder record %s has an indeterminate process or socket state", ErrCutoverNotQuiescent, entry.Name)
		}
		remnants = append(remnants, remnant)
	}
	after, err := scanHolderPreflightNamespace(ctx, dir, kind)
	if err != nil {
		return nil, err
	}
	if !sameHolderPreflightScan(before, after) {
		return nil, fmt.Errorf("%w: holder namespace changed while reading", ErrCutoverNotQuiescent)
	}
	return remnants, nil
}
