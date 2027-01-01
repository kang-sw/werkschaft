package wslockremote

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wslock"
)

// ValidateStart canonicalizes lane, relative paths and Windows drive separators.
// Root components must already be clean on the target OS.
func ValidateStart(s *Control) error {
	if s.DiskGuard != nil {
		if err := validateDiskGuard(*s.DiskGuard, runtime.GOOS); err != nil {
			return fmt.Errorf("%s disk_guard: %w", DiskGuardsConfigKey, err)
		}
	}
	if strings.ContainsRune(s.Owner, 0) {
		return fmt.Errorf("owner contains NUL")
	}
	var err error
	s.Lane, err = wslock.NormalizeLane(s.Lane)
	if err != nil {
		return err
	}
	id, err := uuid.Parse(s.Domain)
	if err != nil || id.String() != s.Domain {
		return fmt.Errorf("domain must be a canonical UUID")
	}
	for _, token := range []string{s.Project, s.WorktreeKey} {
		if err := wslock.ValidateLane(token); err != nil {
			return fmt.Errorf("unsafe workspace segment: %w", err)
		}
	}
	s.RemoteRoot, err = normalizeStartRoot(s.RemoteRoot, runtime.GOOS)
	if err != nil {
		return err
	}
	if !filepath.IsAbs(s.RemoteRoot) || filepath.Clean(s.RemoteRoot) != s.RemoteRoot ||
		strings.ContainsRune(s.RemoteRoot, 0) {
		return fmt.Errorf("remote_root must be an absolute clean path")
	}
	for _, part := range strings.FieldsFunc(s.RemoteRoot, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == ".." {
			return fmt.Errorf("remote_root contains traversal")
		}
	}
	if s.DiskGuard != nil {
		for i, budget := range s.DiskGuard.SharedCacheBudgets {
			if err := ValidateSharedCacheRoot(budget.Path, s.RemoteRoot, ""); err != nil {
				return fmt.Errorf("%s shared_cache_budgets[%d]: %w", DiskGuardsConfigKey, i, err)
			}
		}
	}
	switch s.Mode {
	case "", ModeRun:
	case ModeProbe:
		if len(s.Sync) > 0 || len(s.Fetch) > 0 || s.SyncMode != "" || s.JobBreakaway || s.Exclusive || s.Priority == wslock.PriorityUser {
			return fmt.Errorf("probe rejects sync, fetch, sync_mode, job_breakaway, exclusive, and priority=user")
		}
		if err := ValidateProbeTimeoutSec(int64(s.TimeoutSec)); err != nil {
			return err
		}
		if s.ProbeCPUPercent < 0 || s.ProbeCPUWindowSec < 0 {
			return fmt.Errorf("invalid probe CPU budget")
		}
	case ModeHold:
		if len(s.Sync) > 0 || len(s.Fetch) > 0 || s.SyncMode != "" || s.JobBreakaway {
			return fmt.Errorf("hold rejects sync, fetch, sync_mode, and job_breakaway")
		}
	default:
		return fmt.Errorf("unsupported start mode %q", s.Mode)
	}
	if s.Mode != ModeHold && (len(s.Argv) > 0) == (s.Shell != "") {
		return fmt.Errorf("exactly one of argv or shell is required")
	}
	for _, arg := range s.Argv {
		if strings.ContainsRune(arg, 0) {
			return fmt.Errorf("NUL in argv")
		}
	}
	if len(s.Argv) > 0 && s.Argv[0] == "" {
		return fmt.Errorf("empty executable")
	}
	if strings.ContainsRune(s.Shell, 0) {
		return fmt.Errorf("NUL in shell")
	}
	if s.ETA != "" {
		if _, err := time.ParseDuration(s.ETA); err != nil {
			return fmt.Errorf("invalid eta: %w", err)
		}
	}
	switch s.Priority {
	case "", wslock.PriorityNormal:
		s.Priority = wslock.PriorityNormal
	case wslock.PriorityUser:
	default:
		return fmt.Errorf("invalid priority %q: must be %q or %q", s.Priority, wslock.PriorityNormal, wslock.PriorityUser)
	}
	if err := wslock.ValidateTimeoutSec(int64(s.TimeoutSec)); s.Mode != ModeProbe && err != nil {
		return err
	}
	if s.PruneTTLHours < 0 || s.PruneTTLHours > 87600 || s.PruneMaxBytes < 0 {
		return fmt.Errorf("invalid prune limits")
	}
	// Negative PruneGocacheMaxBytes is the disable sentinel.
	if s.PruneGocacheProtectHours < 0 || s.PruneGocacheProtectHours > 87600 {
		return fmt.Errorf("invalid prune gocache limits")
	}
	if err := ValidatePruneStorageLimits(s.PruneMinFreeBytes, s.WarnFreeBytes, s.PruneCacheMaxBytes); err != nil {
		return err
	}
	if s.PruneCacheSubpaths, err = ValidatePruneCacheSubpaths(s.PruneCacheSubpaths); err != nil {
		return err
	}
	if s.KeepaliveSec < 0 || s.KeepaliveSec > 86400 {
		return fmt.Errorf("invalid keepalive_sec")
	}
	if s.Cwd != "" {
		s.Cwd, err = ValidateRelPath(s.Cwd)
		if err != nil {
			return err
		}
	}
	if _, err := symlinkPolicy([]string{s.SymlinkPolicy}); err != nil {
		return err
	}
	for group, paths := range [][]string{s.Sync, s.Fetch} {
		for i, p := range paths {
			validate := ValidateRelPath
			if group == 0 {
				validate = ValidateSyncRoot
			}
			paths[i], err = validate(p)
			if err != nil {
				return err
			}
		}
	}
	for key, value := range s.Env {
		if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
			return fmt.Errorf("invalid environment override")
		}
	}
	if s.MaxCPUCount < 0 {
		return fmt.Errorf("invalid max_cpu_count")
	}
	if len(s.RemoteLinks) > 0 {
		normalized, err := ValidateRemoteLinks(s.RemoteLinks)
		if err != nil {
			return err
		}
		s.RemoteLinks = normalized
	}
	if err := ValidateProcessGuards(s.GuardProcesses, s.GuardProcessGlobs); err != nil {
		return err
	}
	if err := ValidateGuardOverrideFile(s.GuardOverrideFile); err != nil {
		return err
	}
	return validateExcludes(s.Excludes)
}

// RemoteHasRsync keeps Windows off rsync even when an MSYS2 rsync is on PATH:
// that receiver cannot create a link before its target exists.
func RemoteHasRsync(goos string, look func() string) bool {
	return goos != "windows" && look() != ""
}

// normalizeStartRoot changes separators only; cleaning would hide unsafe input.
func normalizeStartRoot(root, goos string) (string, error) {
	if goos != "windows" || len(root) < 3 || root[1] != ':' || !((root[0] >= 'A' && root[0] <= 'Z') || (root[0] >= 'a' && root[0] <= 'z')) || (root[2] != '/' && root[2] != '\\') {
		return root, nil
	}
	root = strings.ReplaceAll(root, "/", `\`)
	if len(root) > 3 {
		for _, part := range strings.Split(root[3:], `\`) {
			if part == "" || part == "." || part == ".." {
				return "", fmt.Errorf("remote_root must be an absolute clean path")
			}
		}
	}
	return root, nil
}
