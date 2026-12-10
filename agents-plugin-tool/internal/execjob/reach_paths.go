package execjob

import "path/filepath"

// ResolveWorkingDirRoots resolves existing paths canonically inside root or
// an extra root. Extra-root paths must exist.
// With no extra roots it is exactly ResolveWorkingDir.
func ResolveWorkingDirRoots(root string, extra []string, wd string) (string, error) {
	path, err := ResolveWorkingDir(root, wd)
	if err == nil || len(extra) == 0 {
		return path, err
	}
	if !filepath.IsAbs(wd) {
		wd = filepath.Join(root, wd)
	}
	real, resolveErr := filepath.EvalSymlinks(filepath.Clean(wd))
	if resolveErr == nil {
		for _, candidate := range extra {
			if within(canonicalWorkingPath(candidate), real) {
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
		if within(canonicalWorkingPath(candidate), cwd) {
			return true
		}
	}
	return false
}

// canonicalWorkingPath resolves existing aliases on both sides of containment.
// Missing paths keep their lexical behavior; launch admission requires existence.
func canonicalWorkingPath(path string) string {
	path = filepath.Clean(path)
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}
