package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"runtime"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

const remotePayloadSharedCachesEnv = "WS_LOCK_REMOTE_SHARED_CACHES"
const remoteSharedCacheMaxRoots = wslockremote.MaxSharedCacheRoots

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

// acquireRemoteSharedCaches protects only this profile's declared budgets.
// Every profile using the same root must declare its own per-profile budget so
// native workers, transfers and payloads hold leases throughout use. Undeclared,
// detached/breakaway or external consumers make a root unsafe and ineligible.
func acquireRemoteSharedCaches(s wslockremote.Control, lockRoot string, enroll bool, notice func(string)) (_ *remoteSharedCacheSet, result error) {
	caches := &remoteSharedCacheSet{}
	if s.DiskGuard == nil || len(s.DiskGuard.SharedCacheBudgets) == 0 {
		return caches, nil
	}
	if len(s.DiskGuard.SharedCacheBudgets) > remoteSharedCacheMaxRoots {
		return nil, fmt.Errorf("shared_cache_budgets exceeds %d roots", remoteSharedCacheMaxRoots)
	}
	defer func() {
		if result != nil {
			_ = caches.Release()
		}
	}()
	for _, budget := range s.DiskGuard.SharedCacheBudgets {
		lease, err := acquireRemoteSharedCache(s, lockRoot, budget.Path, enroll, false)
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
	if len(wire.Roots) == 0 {
		return nil, errors.New("invalid managed cache payload root count")
	}
	if len(wire.Roots) > remoteSharedCacheMaxRoots {
		return nil, fmt.Errorf("shared_cache_budgets exceeds %d roots in managed cache payload", remoteSharedCacheMaxRoots)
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
