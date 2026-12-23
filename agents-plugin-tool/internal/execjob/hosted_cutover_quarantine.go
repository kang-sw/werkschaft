package execjob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// PlanHostedCutoverQuarantine rechecks the hosted exec store under dir via
// PlanHostedCutover and classifies it for cutover quarantine-aside:
//
//   - healthy (planning succeeds — including a store with running rows, and
//     a cleanly missing store): returns (nil, nil). The caller preserves the
//     store untouched and stages/reconciles it normally afterwards.
//   - deterministic corrupt or orphaned (the plan error wraps
//     ErrHostedCutoverCorrupt): returns every existing member of the store
//     set — exec-jobs.db plus ALL of its -wal/-shm/-journal companions that
//     exist — in that fixed order, so the caller can move the coordinated
//     set as ONE verified batch group. A set with only orphaned sidecars
//     returns just the sidecars.
//   - uncertain: returns the error and no paths. Cancellation, SQLITE_BUSY/
//     LOCKED (temporary locks), a source changed while reading (a possible
//     live writer), transient IO failures, and any unclassified error are
//     all uncertain — the caller must not quarantine anything for them.
//
// The classification never creates or modifies the database or its
// sidecars. It is safe to rerun after an interruption: once the group has
// moved, the store is cleanly missing and the next call returns (nil, nil);
// a crash mid-group leaves the remaining members behind and the next call
// classifies that remainder again.
func PlanHostedCutoverQuarantine(ctx context.Context, dir string) ([]string, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dir == "" {
		return nil, errors.New("execjob: hosted cutover quarantine plan requires a dashboard directory")
	}
	if _, err := PlanHostedCutover(ctx, dir); err == nil {
		return nil, nil
	} else {
		// Precedence matters: a busy/locked or cancelled read can surface
		// underneath an "unreadable" wrap that also carries the corrupt
		// sentinel, and a live writer manifests as a changed source. Those
		// are never quarantine cases.
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
			return nil, err
		case hostedSQLiteBusy(err):
			return nil, fmt.Errorf("%w: %w", ErrHostedCutoverUncertain, err)
		case errors.Is(err, ErrHostedCutoverUncertain):
			return nil, err
		case !errors.Is(err, ErrHostedCutoverCorrupt):
			// Unclassified failures default to uncertain: quarantine is
			// opt-in per proven-corrupt class, never a catch-all.
			return nil, fmt.Errorf("%w: %w", ErrHostedCutoverUncertain, err)
		}
	}
	paths, err := hostedCutoverQuarantinePaths(ctx, dir)
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("%w: hosted exec store classified corrupt but no store files exist", ErrHostedCutoverUncertain)
	}
	return paths, nil
}

// hostedCutoverQuarantinePaths enumerates the existing members of the
// hosted store set under dir (database first, then -wal, -shm, -journal)
// without following symlinks. The enumeration is stamped twice; any change
// between the two stamps, or an unreadable member path, is uncertain and
// aborts the plan before the caller moves anything.
func hostedCutoverQuarantinePaths(ctx context.Context, dir string) ([]string, error) {
	dbPath := filepath.Join(dir, hostedPreflightDBName)
	candidates := []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"}
	stamp := func() (map[string]os.FileInfo, error) {
		stamps := make(map[string]os.FileInfo, len(candidates))
		for _, path := range candidates {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			info, err := os.Lstat(path)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, fmt.Errorf("%w: execjob: hosted exec store path is unreadable: %w", ErrHostedCutoverUncertain, err)
			}
			stamps[path] = info
		}
		return stamps, nil
	}
	before, err := stamp()
	if err != nil {
		return nil, err
	}
	after, err := stamp()
	if err != nil {
		return nil, err
	}
	if len(before) != len(after) {
		return nil, fmt.Errorf("%w: hosted exec store changed while classifying for quarantine", ErrHostedCutoverUncertain)
	}
	paths := make([]string, 0, len(before))
	for _, path := range candidates {
		b, ok := before[path]
		if !ok {
			continue
		}
		a, ok := after[path]
		if !ok || !os.SameFile(b, a) || b.Size() != a.Size() || !b.ModTime().Equal(a.ModTime()) || b.Mode() != a.Mode() {
			return nil, fmt.Errorf("%w: hosted exec store changed while classifying for quarantine", ErrHostedCutoverUncertain)
		}
		paths = append(paths, path)
	}
	return paths, nil
}
