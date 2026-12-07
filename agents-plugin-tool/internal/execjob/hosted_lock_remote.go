package execjob

import (
	"fmt"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"path/filepath"
)

// Only launch-time fields live here; the durable row already has LockProfile.
// A reattached controller refreshes its remote details with its next wake.
func prepareRemoteLock(req *HostedLaunch, spec *LockSpec) error {
	rel, err := filepath.Rel(req.Root, req.Cwd)
	if err != nil {
		return err
	}
	if rel == "." {
		rel = ""
	}
	if rel != "" {
		rel, err = wslockremote.ValidateRelPath(filepath.ToSlash(rel))
		if err != nil {
			return fmt.Errorf("exec.locked: remote cwd must be inside session root: %w", err)
		}
	}
	spec.RemoteCwd = rel
	spec.Worktree = req.Root
	for _, target := range []*[]string{&spec.Sync, &spec.Fetch} {
		paths := append([]string(nil), (*target)...)
		for i, path := range paths {
			paths[i], err = wslockremote.ValidateRelPath(path)
			if err != nil {
				return err
			}
		}
		*target = paths
	}
	return nil
}
