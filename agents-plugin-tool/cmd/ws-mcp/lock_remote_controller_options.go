package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
	"github.com/kang-sw/devenv/internal/wsstate"
)

type lockRemoteOptions struct {
	FetchDest                              string
	SCPProgram                             string
	SFTPProgram                            string
	Platform                               lockPlatformHint
	Profile, Project, Worktree, SSHProgram string
	Binary                                 string
	Shell                                  bool
	Hold                                   bool
	Probe                                  bool
	SyncMode                               string
	Sync, Fetch                            []string
	SyncExcludes                           []string
	EnvJSON                                string
	Env                                    map[string]string
	TimeoutSet                             bool
	CancelAddress                          string
	CancelToken                            string
	Cancel                                 <-chan struct{}
}

type lockPathFlags []string

func (s *lockPathFlags) String() string     { return strings.Join(*s, ",") }
func (s *lockPathFlags) Set(v string) error { *s = append(*s, v); return nil }

// resolveLockRemoteBinary preserves explicit target-native overrides.
func resolveLockRemoteBinary(p wslockremote.Profile) (string, error) {
	if p.RemoteBinPath != "" {
		return p.RemoteBinPath, nil
	}
	if !lockPublishedVersion(version) {
		return "", errors.New("unreleased controller build: set remote_bin_path in the remote profile to a target-native ws-mcp")
	}
	return lockCachePathForPlatform(lockPlatformHint{OS: p.OSHint}), nil
}

func prepareLockRemote(opts *lockControllerOptions) (wslockremote.Profile, wslockremote.Control, error) {
	var s wslockremote.Control
	if err := wslockremote.ValidateFetchDest(opts.Remote.Profile, opts.Remote.Fetch, opts.Remote.FetchDest); err != nil {
		return wslockremote.Profile{}, s, err
	}
	opts.Remote.FetchDest = wslockremote.NormalizeFetchDest(opts.Remote.FetchDest)
	overrides, err := wsconfig.GlobalOverrides(opts.lockRuntime().configOptions())
	if err != nil {
		return wslockremote.Profile{}, s, err
	}
	raw, ok := overrides[wslockremote.ProfilesConfigKey]
	if !ok {
		return wslockremote.Profile{}, s, fmt.Errorf("unknown remote profile %q", opts.Remote.Profile)
	}
	profiles, err := wslockremote.ParseProfiles(raw)
	if err != nil {
		return wslockremote.Profile{}, s, err
	}
	p, ok := profiles[opts.Remote.Profile]
	if !ok {
		return p, s, fmt.Errorf("unknown remote profile %q", opts.Remote.Profile)
	}
	var diskGuard *wslockremote.DiskGuard
	if raw, configured := overrides[wslockremote.DiskGuardsConfigKey]; configured {
		guards, err := wslockremote.ParseDiskGuards(raw)
		if err != nil {
			return p, s, err
		}
		if policy, ok := guards[opts.Remote.Profile]; ok {
			diskGuard = &policy
		}
	}
	if opts.Remote.Hold && (len(opts.Remote.Sync) > 0 || len(opts.Remote.SyncExcludes) > 0 || len(opts.Remote.Fetch) > 0 || opts.Remote.SyncMode != "" || opts.JobBreakaway) {
		return p, s, errors.New("hold rejects sync, fetch, sync_mode, and job_breakaway")
	}
	if opts.Remote.Probe && (opts.Remote.Hold || len(opts.Remote.Sync) > 0 || len(opts.Remote.SyncExcludes) > 0 || len(opts.Remote.Fetch) > 0 || opts.Remote.SyncMode != "" || opts.JobBreakaway || opts.Exclusive || opts.Priority == wslock.PriorityUser) {
		return p, s, errors.New("probe rejects hold, sync, fetch, sync_mode, job_breakaway, exclusive, and priority=user")
	}
	if !opts.Remote.Hold && !opts.Remote.Probe {
		if _, err := wslockremote.CheckSyncSelection(opts.Remote.SyncMode, opts.Remote.Sync); err != nil {
			return p, s, err
		}
	}
	// Probe claims no slot, so a held remote domain cannot deadlock it.
	if !opts.Remote.Probe {
		if err = checkLockHoldNesting(*opts, p); err != nil {
			return p, s, err
		}
	}
	if err = lockRemoteTimeout(opts.Timeout, opts.Remote.Probe); err != nil {
		return p, s, err
	}
	timeoutSec := lockTimeoutSeconds(opts.Timeout)
	if opts.Remote.Probe {
		if err = wslockremote.ValidateProbeTimeoutSec(int64(timeoutSec)); err != nil {
			return p, s, err
		}
	} else if !opts.Remote.TimeoutSet {
		timeoutSec = p.EffectiveTimeoutSec(timeoutSec)
	}
	opts.Timeout = time.Duration(timeoutSec) * time.Second
	if _, err = resolveLockRemoteBinary(p); err != nil {
		return p, s, err
	}
	if strings.TrimSpace(opts.Remote.Project) == "" {
		worktree := opts.Remote.Worktree
		if worktree == "" {
			worktree = "."
		}
		abs, e := opts.lockRuntime().abs(worktree)
		if e != nil {
			return p, s, e
		}
		opts.Remote.Project = defaultLockRemoteProject(abs, opts.lockRuntime())
	}
	project := wslockremote.SafeSegment(opts.Remote.Project)
	if project == "" {
		return p, s, errors.New("--project must contain a safe nonempty project name")
	}
	if err = wslock.ValidateLane(project); err != nil {
		return p, s, err
	}
	if opts.Remote.Worktree == "" {
		opts.Remote.Worktree = "."
	}
	opts.Remote.Worktree, err = opts.lockRuntime().abs(opts.Remote.Worktree)
	if err != nil {
		return p, s, err
	}
	opts.Remote.Worktree = filepath.Clean(opts.Remote.Worktree)
	info, err := os.Stat(opts.Remote.Worktree)
	if err != nil {
		return p, s, err
	}
	if !info.IsDir() {
		return p, s, errors.New("--worktree must be a directory")
	}
	opts.Lane, err = wslock.NormalizeLane(opts.Lane)
	if err != nil {
		return p, s, err
	}
	opts.Priority, err = normalizeLockPriority(opts.Priority)
	if err != nil {
		return p, s, err
	}
	if opts.Domain == "" {
		opts.Domain = uuid.NewString()
	}
	id, err := uuid.Parse(opts.Domain)
	if err != nil || id.String() != opts.Domain {
		return p, s, errors.New("domain must be a canonical UUID")
	}
	if opts.ETA != "" {
		if _, err = time.ParseDuration(opts.ETA); err != nil {
			return p, s, fmt.Errorf("invalid eta %q: expected a Go duration like \"15m\" or \"1h30m\" (%w)", opts.ETA, err)
		}
	}
	if len(opts.Payload) == 0 || opts.Payload[0] == "" {
		return p, s, errors.New("missing PROGRAM after --")
	}
	for _, arg := range opts.Payload {
		if strings.ContainsRune(arg, 0) {
			return p, s, errors.New("NUL in payload")
		}
	}
	if opts.Remote.Shell && len(opts.Payload) != 1 {
		return p, s, errors.New("--shell requires exactly one payload element")
	}
	if p.RemoteRoot == "" || strings.ContainsRune(p.RemoteRoot, 0) {
		return p, s, errors.New("remote_root must be nonempty without NUL")
	}
	// Do not apply local filepath rules to the other operating system's root.
	if opts.Cwd != "" {
		opts.Cwd, err = wslockremote.ValidateRelPath(opts.Cwd)
		if err != nil {
			return p, s, err
		}
	}
	for group, paths := range [][]string{opts.Remote.Sync, opts.Remote.Fetch} {
		for i, path := range paths {
			validate := wslockremote.ValidateRelPath
			if group == 0 {
				validate = wslockremote.ValidateSyncRoot
			}
			paths[i], err = validate(path)
			if err != nil {
				return p, s, err
			}
		}
	}
	for _, path := range opts.Remote.Sync {
		info, err := os.Stat(filepath.Join(opts.Remote.Worktree, filepath.FromSlash(path)))
		if err != nil {
			return p, s, err
		}
		if info.IsDir() {
			continue
		}
		if info.Mode().IsRegular() {
			linkInfo, err := os.Lstat(filepath.Join(opts.Remote.Worktree, filepath.FromSlash(path)))
			if err != nil {
				return p, s, err
			}
			if linkInfo.Mode()&os.ModeSymlink != 0 {
				return p, s, fmt.Errorf("sync path %q must be a directory or regular file", path)
			}
			if p.EffectiveSyncDriver() == wslockremote.SyncDriverExternal {
				return p, s, fmt.Errorf("external sync driver accepts directories only; sync path %q is a regular file", path)
			}
			continue
		}
		return p, s, fmt.Errorf("sync path %q must be a directory or regular file", path)
	}

	if err := wslockremote.ValidateExcludes(opts.Remote.SyncExcludes); err != nil {
		return p, s, fmt.Errorf("sync_excludes: %w", err)
	}
	excludes := p.SyncExcludes
	if !opts.Remote.Probe && !opts.Remote.Hold {
		root := opts.Remote.Worktree
		for dir := root; ; dir = filepath.Dir(dir) {
			if _, e := os.Stat(filepath.Join(dir, ".git")); e == nil {
				root = dir
				break
			}
			if filepath.Dir(dir) == dir {
				break
			}
		}
		excludes, err = wsconfig.LockSyncExcludes(func() wsconfig.Options {
			o := opts.lockRuntime().configOptions()
			o.RepoRoot = root
			o.ProjectRoot = root
			return o
		}(), p.SyncExcludes)
		if err != nil {
			return p, s, err
		}
	}
	excludes = append(append([]string(nil), excludes...), opts.Remote.SyncExcludes...)
	slices.Sort(excludes)
	excludes = slices.Compact(excludes)
	if err := wslockremote.ValidateExcludes(excludes); err != nil {
		return p, s, fmt.Errorf("sync_excludes: %w", err)
	}
	env, err := parseLockRemoteEnv(opts.Remote.EnvJSON, opts.Remote.Env)
	if err != nil {
		return p, s, err
	}
	if !opts.Remote.Hold {
		env = mergeLockRemoteEnv(p.RemoteEnv, env, p.OSHint == "windows")
	}
	s = wslockremote.Control{Type: wslockremote.ControlStart, Lane: opts.Lane, Domain: opts.Domain, ETA: opts.ETA,
		Priority: opts.Priority, Owner: opts.Owner, Exclusive: opts.Exclusive, JobBreakaway: opts.JobBreakaway,
		Project: project, WorktreeKey: wslockremote.WorktreeKey(opts.Remote.Worktree), RemoteRoot: p.RemoteRoot,
		KeepaliveSec: int(p.Keepalive() / time.Second), TimeoutSec: int(opts.Timeout / time.Second), Env: env, Cwd: opts.Cwd, Sync: opts.Remote.Sync, Fetch: opts.Remote.Fetch,
		PruneTTLHours: p.EffectivePruneTTLHours(), PruneMaxBytes: p.PruneMaxBytes,
		Excludes: excludes, SyncDriver: p.EffectiveSyncDriver(), SymlinkPolicy: p.EffectiveSymlinkPolicy(), StdinOpen: opts.Stdin != nil}
	if !opts.Remote.Probe {
		environ := opts.Env
		if environ == nil {
			environ = opts.lockRuntime().Env
		}
		raw := ""
		for _, v := range environ {
			k, value, _ := strings.Cut(v, "=")
			if strings.EqualFold(k, wslockremote.HoldContextEnv) {
				raw = value
			}
		}
		entries, err := wslockremote.ParseHoldContext(raw)
		if err != nil {
			return p, s, err
		}
		for _, e := range entries {
			if e.Host == p.Host && e.RemoteRoot == p.RemoteRoot {
				s.HoldEntries = append(s.HoldEntries, e)
			}
		}
	}
	s.GuardProcesses = append([]string(nil), p.GuardProcesses...)
	s.GuardProcessGlobs = append([]string(nil), p.GuardProcessGlobs...)
	s.GuardOverrideFile = p.GuardOverrideFile
	if !opts.Remote.Hold {
		s.MaxCPUCount = p.MaxCPUCount
	}
	if !opts.Remote.Probe && !opts.Remote.Hold {
		s.RemoteLinks, err = wslockremote.ValidateRemoteLinks(p.RemoteLinks)
		if err != nil {
			return p, s, err
		}
		if p.EffectiveSyncDriver() != wslockremote.SyncDriverNone {
			for _, dir := range opts.Remote.Sync {
				if _, err := wslockremote.RemoteLinkExcludesForSync(wslockremote.RemoteLinkRoots(s.RemoteLinks), dir); err != nil {
					return p, s, err
				}
			}
		}
	}

	s.PruneGocacheMaxBytes = p.EffectivePruneGocacheMaxBytes()
	s.PruneGocacheProtectHours = p.EffectivePruneGocacheProtectHours()
	// Storage limits travel on every mode: warn_free_bytes is checked at worker
	// entry for run/hold/probe, and the prune fields ride the detached sweep.
	s.DiskGuard = diskGuard
	s.PruneMinFreeBytes = p.PruneMinFreeBytes
	s.WarnFreeBytes = p.WarnFreeBytes
	s.PruneCacheSubpaths = append([]string(nil), p.PruneCacheSubpaths...)
	s.PruneCacheMaxBytes = p.PruneCacheMaxBytes
	s.SyncMode = opts.Remote.SyncMode
	if opts.Remote.Probe {
		s.Mode = wslockremote.ModeProbe
		s.SyncDriver, s.Excludes = wslockremote.SyncDriverNone, nil
		s.ProbeCPUPercent, s.ProbeCPUWindowSec = p.EffectiveProbeCPU()
	}
	if opts.Remote.Hold {
		s.Mode = wslockremote.ModeHold
		s.Excludes = nil // Hold has no sync; profile filters do not constrain it.
	} else if opts.Remote.Shell {
		s.Shell = opts.Payload[0]
	} else {
		s.Argv = opts.Payload
	}
	probe := s
	if probe.Transport == "" {
		probe.Transport = "rsync"
	}
	if err = validateLockRemoteStartFrame(probe); err != nil {
		return p, s, err
	}
	return p, s, nil
}

func validateLockRemoteStartFrame(s wslockremote.Control) error {
	return wslockremote.ValidateStartFrame(s)
}

// defaultLockRemoteProject derives the implicit remote project the same way
// ws/exec.locked does: the git common-root basename, so linked worktrees of a
// repository share its remote cache. A folder Git does not recognize as a
// repository falls back to the worktree's own basename.
func defaultLockRemoteProject(absWorktree string, rts ...*lockRuntime) string {
	rt := selectLockRuntime(rts...)
	if _, project, _, err := wsstate.NewManager(wsstate.Options{Env: rt.Env, CacheHome: rt.cacheHome()}).Resolve(absWorktree); err == nil && project.RepoBasename != "" {
		return project.RepoBasename
	}
	return filepath.Base(absWorktree)
}

func parseLockRemoteEnv(envJSON string, base map[string]string) (map[string]string, error) {
	var out map[string]string
	if len(base) > 0 {
		out = make(map[string]string, len(base))
		for k, v := range base {
			if err := validateLockRemoteEnvEntry(k, v); err != nil {
				return nil, err
			}
			out[k] = v
		}
	}
	if envJSON == "" {
		return out, nil
	}
	dec := json.NewDecoder(strings.NewReader(envJSON))
	var raw map[string]json.RawMessage
	if err := dec.Decode(&raw); err != nil || raw == nil {
		return nil, errors.New("invalid --env-json: expected a JSON object of string values")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("invalid --env-json: unexpected trailing JSON data")
	}
	if len(raw) == 0 {
		return out, nil
	}
	if out == nil {
		out = make(map[string]string, len(raw))
	}
	for k, rawVal := range raw {
		if bytes.Equal(bytes.TrimSpace(rawVal), []byte("null")) {
			return nil, fmt.Errorf("invalid --env-json value for %q: null is not allowed", k)
		}
		var v string
		if err := json.Unmarshal(rawVal, &v); err != nil {
			return nil, fmt.Errorf("invalid --env-json value for %q: expected string", k)
		}
		if err := validateLockRemoteEnvEntry(k, v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

func validateLockRemoteEnvEntry(key, value string) error {
	if key == "" || strings.ContainsAny(key, "=\x00") || strings.ContainsRune(value, 0) {
		return errors.New("invalid environment override")
	}
	return nil
}

// lockTimeoutSeconds rounds up without overflowing duration arithmetic.
// At the duration limit use the largest representable whole second so the
// wire value can safely convert back to a duration.
func lockTimeoutSeconds(d time.Duration) int {
	sec := d / time.Second
	if d%time.Second != 0 && int64(sec) < math.MaxInt64/int64(time.Second) {
		sec++
	}
	return int(sec)
}
func lockRemoteTimeout(d time.Duration, probe bool) error {
	if !probe {
		return lockTimeout(d)
	}
	if d < 0 {
		return errors.New("probe timeout must be non-negative")
	}
	return nil
}
