package execjob

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ResolveWorkingDirRoots resolves existing paths canonically inside root or
// an extra root. Extra roots must be canonical paths fixed at grant creation;
// never resolve them again, since a later link must not widen the grant.
// With no extra roots it is exactly ResolveWorkingDir.
func ResolveWorkingDirRoots(root string, extra []string, wd string) (string, error) {
	path, err := ResolveWorkingDir(root, wd)
	if err == nil || len(extra) == 0 {
		return path, err
	}
	if !filepath.IsAbs(wd) {
		wd = filepath.Join(root, wd)
	}
	real, resolveErr := resolvePath(filepath.Clean(wd))
	if resolveErr == nil {
		for _, candidate := range extra {
			if within(candidate, real) {
				return real, nil
			}
		}
	}
	return "", WrapExternalCwd(err, root, wd)
}

// ExternalCwdGuidance names both bases of a local external-cwd refusal and
// its one-turn recovery: respawn a Git checkout root with worktree (no cwd),
// or use a cwd inside the session root or a granted root, asking the
// spawning session for agent.grant extra_paths otherwise. A read grant
// admits a local exec cwd even for a writable shell (write authority is a
// separate grant), so the hint stays the read-grant one on every exec path.
func ExternalCwdGuidance(root, cwd string) string {
	root = canonicalWorkingPath(root)
	if !filepath.IsAbs(cwd) {
		cwd = filepath.Join(root, cwd)
	}
	cwd = canonicalWorkingPath(cwd)
	return fmt.Sprintf("session root: %s; cwd: %s: a cwd outside the session root does not change the session root or grant exec access; if %s is a Git checkout root, respawn with worktree: %s (without cwd); otherwise use a cwd inside the session root or a granted root, or ask the spawning session for agent.grant extra_paths", root, cwd, cwd, cwd)
}

// WrapExternalCwd appends ExternalCwdGuidance to err once: an error that
// already carries it (added by ResolveWorkingDirRoots when grant roots were
// consulted) is returned unchanged, so callers never duplicate the hint.
func WrapExternalCwd(err error, root, cwd string) error {
	if err == nil || strings.Contains(err.Error(), "session root: ") {
		return err
	}
	return fmt.Errorf("%w; %s", err, ExternalCwdGuidance(root, cwd))
}

// withinLaunchRoots checks canonical places after hosted admission resolves cwd.
func withinLaunchRoots(root, cwd string, extra []string) bool {
	if within(root, cwd) {
		return true
	}
	for _, candidate := range extra {
		if within(candidate, cwd) {
			return true
		}
	}
	return false
}

// canonicalWorkingPath uses the same directory identity as hosted admission,
// including Windows junctions. Missing leaves retain their names beneath the
// resolved existing ancestor so an outward alias cannot hide behind a missing child.
func canonicalWorkingPath(path string) string {
	path = filepath.Clean(path)
	real, err := resolvePath(path)
	if err == nil {
		return real
	}
	if os.IsNotExist(err) {
		parent := filepath.Dir(path)
		if parent != path {
			return filepath.Join(canonicalWorkingPath(parent), filepath.Base(path))
		}
	}
	return path
}
