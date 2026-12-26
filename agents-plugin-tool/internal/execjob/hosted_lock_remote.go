package execjob

import (
	"fmt"
	"maps"
	"path/filepath"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

// Only launch-time fields live here; the durable row already has LockProfile.
// A reattached controller refreshes its remote details with its next wake.
func prepareRemoteLock(req *HostedLaunch, spec *LockSpec) error {
	if err := wslockremote.ValidateFetchDest(spec.Profile, spec.Fetch, spec.FetchDest); err != nil {
		return err
	}
	spec.FetchDest = wslockremote.NormalizeFetchDest(spec.FetchDest)
	if err := wslockremote.ValidateExcludes(spec.SyncExcludes); err != nil {
		return fmt.Errorf("sync_excludes: %w", err)
	}
	if len(spec.SyncExcludes) > 0 && (spec.Mode == wslockremote.ModeHold || spec.Mode == wslockremote.ModeProbe) {
		return fmt.Errorf("sync_excludes is not permitted in %s mode", spec.Mode)
	}
	spec.SyncExcludes = append([]string(nil), spec.SyncExcludes...)
	rel, err := filepath.Rel(canonicalWorkingPath(req.Root), canonicalWorkingPath(req.Cwd))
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
	if !spec.TimeoutSet {
		if spec.TimeoutSec == 0 {
			raw, _ := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
			if raw != "" {
				profiles, err := wslockremote.ParseProfiles(raw)
				if err != nil {
					return err
				}
				spec.TimeoutSec = profiles[spec.Profile].EffectiveTimeoutSec(0, false)
			}
		}
		spec.TimeoutSet = true
	}
	if len(req.Env) > 0 {
		spec.Env = maps.Clone(req.Env)
	} else if len(spec.Env) > 0 {
		spec.Env = maps.Clone(spec.Env)
	} else {
		spec.Env = nil
	}
	for key, value := range spec.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return fmt.Errorf("exec.locked: invalid environment override %q", key)
		}
	}
	if wsharnessenv.IsWorker(req.Environ) {
		// These overrides go to the target, or in hold mode over the
		// controller's scrubbed environment. A worker may neither send its
		// credentials there nor blank the identity here. Hold mode and
		// Windows targets match names in any case.
		maps.DeleteFunc(spec.Env, func(name, _ string) bool {
			return strings.EqualFold(name, wsharnessenv.WorkerToken) ||
				strings.EqualFold(name, wsharnessenv.WorkerEndpoint) ||
				strings.EqualFold(name, wsharnessenv.WorkerMarker)
		})
	}
	spec.RemoteCwd = rel
	spec.Worktree = req.Root
	if spec.Mode == wslockremote.ModeHold {
		return nil
	}
	for group, target := range []*[]string{&spec.Sync, &spec.Fetch} {
		paths := append([]string(nil), (*target)...)
		for i, path := range paths {
			validate := wslockremote.ValidateRelPath
			if group == 0 {
				validate = wslockremote.ValidateSyncRoot
			}
			paths[i], err = validate(path)
			if err != nil {
				return err
			}
		}
		*target = paths
	}
	return nil
}
