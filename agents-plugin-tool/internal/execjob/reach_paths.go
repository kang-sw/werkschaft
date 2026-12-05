package execjob

import "path/filepath"

// ResolveWorkingDirRoots preserves lexical paths inside root. Outside root it
// returns the canonical existing path only when an extra canonical root admits it.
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
