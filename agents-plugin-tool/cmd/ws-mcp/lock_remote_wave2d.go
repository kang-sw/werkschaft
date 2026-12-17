package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kang-sw/devenv/internal/wslockremote"
)

func remoteWorkerFeatures(goos string) []string {
	features := []string{wslockremote.FeatureLaneFallback, wslockremote.FeatureDeadline, wslockremote.FeatureFetchAlways, wslockremote.FeatureWave2aOptions, wslockremote.FeatureHold, wslockremote.FeatureSyncV2, wslockremote.FeatureSyncSftp, wslockremote.FeatureProbe, wslockremote.FeaturePrune, wslockremote.FeatureSyncLazyHash, wslockremote.FeatureSyncFile, wslockremote.FeatureRemoteLinks, wslockremote.FeatureGuard, wslockremote.FeatureGuardWildcards, wslockremote.FeatureFetchFilter, wslockremote.FeatureTransferZstd, wslockremote.FeatureBulkMuxWindow, wslockremote.FeatureTarLazyHash}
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
