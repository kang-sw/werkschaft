package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remotePayloadSharedCachesEnv = "WS_LOCK_REMOTE_SHARED_CACHES"
const remoteSharedCacheMaxRoots = 64

type remoteSharedCacheSet struct {
	leases []*remoteSharedCacheLease
}

func (c *remoteSharedCacheSet) Release() error {
	if c == nil {
		return nil
	}
	var result error
	for _, lease := range c.leases {
		result = errors.Join(result, lease.Release())
	}
	c.leases = nil
	return result
}

func (c *remoteSharedCacheSet) Recheck() error {
	if c == nil {
		return nil
	}
	for _, lease := range c.leases {
		if err := lease.Recheck(); err != nil {
			return err
		}
	}
	return nil
}

func (c *remoteSharedCacheSet) CheckBreakaway(breakaway bool) error {
	if runtime.GOOS == "windows" && breakaway && c != nil && len(c.leases) > 0 {
		return errors.New("managed cache access requires a no-breakaway Job; job_breakaway is ineligible for .ws-managed-cache roots")
	}
	return nil
}

// acquireRemoteSharedCaches protects configured roots AND managed roots visible
// in effective environment paths / remote_links, including another profile's
// ancestor cache. Arbitrary paths hidden inside shell text or detached programs
// cannot be discovered and are outside the marker's native-use eligibility.
func acquireRemoteSharedCaches(s wslockremote.Control, lockRoot string, enroll bool, notice func(string)) (_ *remoteSharedCacheSet, result error) {
	caches := &remoteSharedCacheSet{}
	defer func() {
		if result != nil {
			_ = caches.Release()
		}
	}()
	paths := make([]string, 0)
	add := func(path string) error {
		for _, known := range paths {
			if sameRemoteLinkTarget(known, path) {
				return nil
			}
		}
		if len(paths) == remoteSharedCacheMaxRoots {
			return errors.New("too many managed cache roots")
		}
		paths = append(paths, path)
		return nil
	}
	if s.DiskGuard != nil {
		for _, budget := range s.DiskGuard.SharedCacheBudgets {
			if err := add(budget.Path); err != nil {
				return nil, err
			}
		}
	}
	// An observed use under an already managed ancestor must join that ancestor
	// even when this profile did not opt into a budget. Enrollment never follows
	// a link in an observed path, nor recursively creates its parents.
	seen := make(map[string]bool)
	observe := func(path string) error {
		if !filepath.IsAbs(path) {
			return nil
		}
		// Resolve an existing prefix as well, so observable link aliases cannot
		// bypass a managed ancestor belonging to another profile.
		for prefix := filepath.Clean(path); ; prefix = filepath.Dir(prefix) {
			if _, err := os.Lstat(prefix); err == nil {
				if resolved, err := filepath.EvalSymlinks(prefix); err == nil {
					path = resolved
				}
				break
			}
			if filepath.Dir(prefix) == prefix {
				break
			}
		}
		for cur, depth := filepath.Clean(path), 0; ; cur, depth = filepath.Dir(cur), depth+1 {
			if depth == remoteSharedCacheMaxDepth {
				return errors.New("observed cache ancestry too deep")
			}
			if seen[cur] {
				return nil
			}
			if len(seen) == 4096 {
				return errors.New("managed cache discovery limit exceeded")
			}
			seen[cur] = true
			info, err := os.Lstat(cur)
			if err == nil && info.IsDir() {
				_, err := os.Lstat(filepath.Join(cur, remoteSharedCacheMarker))
				if err == nil {
					return add(cur)
				}
			}
			if filepath.Dir(cur) == cur {
				return nil
			}
		}
	}
	for _, path := range s.RemoteLinks {
		if err := observe(path); err != nil {
			return nil, err
		}
	}
	// Bound discovery to existing env input; no filesystem tree scan or registry.
	env := remoteEnv(os.Environ(), s.Env, s.RemoteRoot, "", "")
	for _, pair := range env {
		key, value, _ := strings.Cut(pair, "=")
		// Most cache variables are single absolute paths; search-path variables
		// also expose roots used by subprocesses.
		if filepath.IsAbs(value) {
			if err := observe(value); err != nil {
				return nil, err
			}
		}
		if strings.EqualFold(key, "PATH") || strings.HasSuffix(strings.ToUpper(key), "_PATH") {
			for _, path := range filepath.SplitList(value) {
				if err := observe(path); err != nil {
					return nil, err
				}
			}
		}
	}
	for _, path := range paths {
		lease, err := acquireRemoteSharedCache(s, lockRoot, path, enroll, false)
		if errors.Is(err, errRemoteSharedCacheUnmanaged) {
			if notice != nil {
				notice(err.Error())
			}
			continue // Remains unmanaged, without marking existing nonempty data.
		}
		if err != nil {
			return nil, err
		} // Busy trim: immediate fail-closed admission.
		caches.leases = append(caches.leases, lease)
	}
	return caches, nil
}

type remoteSharedCachePayload struct {
	RemoteRoot string   `json:"remote_root"`
	LockRoot   string   `json:"lock_root"`
	Roots      []string `json:"roots"`
}

// Only worker-generated gate overrides may carry these paths; remoteEnv and
// the payload adapter strip caller-supplied copies of this private variable.
func (c *remoteSharedCacheSet) PayloadEnv(remoteRoot, lockRoot string) (string, error) {
	if c == nil || len(c.leases) == 0 {
		return "", nil
	}
	wire := remoteSharedCachePayload{RemoteRoot: remoteRoot, LockRoot: lockRoot}
	for _, lease := range c.leases {
		wire.Roots = append(wire.Roots, lease.root)
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return "", err
	}
	if len(encoded) > 30000 {
		return "", errors.New("managed cache payload environment exceeds bound")
	}
	return string(encoded), nil
}

func remoteSharedCachePayloadLeases(raw string) (*remoteSharedCacheSet, error) {
	caches := &remoteSharedCacheSet{}
	if raw == "" {
		return caches, nil
	}
	if len(raw) > 30000 {
		return nil, errors.New("managed cache payload environment exceeds bound")
	}
	var wire remoteSharedCachePayload
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, err
	}
	if len(wire.Roots) == 0 || len(wire.Roots) > remoteSharedCacheMaxRoots {
		return nil, errors.New("invalid managed cache payload root count")
	}
	for _, root := range wire.Roots {
		lease, err := acquireRemoteSharedCache(wslockremote.Control{RemoteRoot: wire.RemoteRoot}, wire.LockRoot, root, false, false)
		if err != nil {
			_ = caches.Release()
			return nil, fmt.Errorf("payload cache lease: %w", err)
		}
		caches.leases = append(caches.leases, lease)
	}
	return caches, nil
}
