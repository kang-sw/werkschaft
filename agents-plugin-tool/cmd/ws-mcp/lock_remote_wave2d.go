package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remoteWorkerFeatures(goos string) []string {
	features := []string{wslockremote.FeatureLaneFallback, wslockremote.FeatureDeadline, wslockremote.FeatureFetchAlways, wslockremote.FeatureWave2aOptions, wslockremote.FeatureHold, wslockremote.FeatureSyncV2, wslockremote.FeatureSyncSftp, wslockremote.FeatureProbe, wslockremote.FeaturePrune, wslockremote.FeatureSyncLazyHash, wslockremote.FeatureSyncFile, wslockremote.FeatureRemoteLinks, wslockremote.FeatureGuard, wslockremote.FeatureGuardWildcards, wslockremote.FeatureFetchFilter, wslockremote.FeatureTransferZstd, wslockremote.FeatureBulkMuxWindow, wslockremote.FeatureTarLazyHash, wslockremote.FeatureDiskGuard}
	if goos == "windows" {
		features = append(features, wslockremote.FeatureMaxCPU)
	}
	return features
}

func checkWave2dRemoteFeatures(hello wslockremote.Control, profile wslockremote.Profile, start wslockremote.Control) error {
	if len(start.RemoteLinks) > 0 {
		if err := requireRemoteFeature(hello.Features, wslockremote.FeatureRemoteLinks); err != nil {
			return err
		}
	}
	if start.MaxCPUCount > 0 && !wslockremote.HasFeature(hello.Features, wslockremote.FeatureMaxCPU) {
		if hello.OS != "windows" {
			return fmt.Errorf("max_cpu_count is enforced only on Windows remote workers (target reported %q lacks %s support; remove max_cpu_count or upgrade remote_bin_path on a Windows target)", hello.OS, wslockremote.FeatureMaxCPU)
		}
		return requireRemoteFeature(hello.Features, wslockremote.FeatureMaxCPU)
	}
	if len(start.GuardProcesses) > 0 || len(start.GuardProcessGlobs) > 0 {
		if err := requireRemoteFeature(hello.Features, wslockremote.FeatureGuard); err != nil {
			return err
		}
	}
	if len(start.GuardProcessGlobs) > 0 {
		if err := requireRemoteFeature(hello.Features, wslockremote.FeatureGuardWildcards); err != nil {
			return err
		}
	}
	if start.Mode != wslockremote.ModeHold && start.Mode != wslockremote.ModeProbe && (len(profile.FetchExcludes) > 0 || len(profile.FetchIncludes) > 0) {
		return requireRemoteFeature(hello.Features, wslockremote.FeatureFetchFilter)
	}
	return nil
}

func mergeLockRemoteEnv(profileEnv, callerEnv map[string]string, caseInsensitive bool) map[string]string {
	var merged map[string]string
	for _, source := range []map[string]string{profileEnv, callerEnv} {
		keys := make([]string, 0, len(source))
		for key := range source {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			if merged == nil {
				merged = make(map[string]string)
			}
			if caseInsensitive {
				for existing := range merged {
					if strings.EqualFold(existing, key) {
						delete(merged, existing)
					}
				}
			}
			merged[key] = source[key]
		}
	}
	return merged
}

// Legacy workers ignore optional policy fields. Warn visibly and omit the
// policy unless this profile explicitly requires guard support.
func negotiateRemoteDiskGuard(features []string, start *wslockremote.Control) (string, error) {
	policy := start.DiskGuard
	if policy == nil || wslockremote.HasFeature(features, wslockremote.FeatureDiskGuard) {
		return "", nil
	}
	if policy.RequireGuard {
		return "", fmt.Errorf("disk guard require_guard is enabled: %w", requireRemoteFeature(features, wslockremote.FeatureDiskGuard))
	}
	start.DiskGuard = nil
	if policy.MinFreeBytes == nil && len(policy.BackingMounts) == 0 && !policy.PostFetchCleanup && len(policy.SharedCacheBudgets) == 0 {
		return "", nil
	}
	return "disk guard configured but unsupported/not enforced by legacy remote worker (missing disk_guard); upgrade remote_bin_path to enforce this policy", nil
}
