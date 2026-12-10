package execjob

import (
	"os"
	"path/filepath"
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
	return "", err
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
