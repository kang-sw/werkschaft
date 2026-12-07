package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wslock"
	"github.com/kang-sw/devenv/internal/wslockremote"
)

type lockRemoteOptions struct {
	SCPProgram                             string
	Platform                               lockPlatformHint
	Profile, Project, Worktree, SSHProgram string
	Binary                                 string
	Shell                                  bool
	Sync, Fetch                            []string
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
	return lockCachePath(p.OSHint), nil
}

func prepareLockRemote(opts *lockControllerOptions) (wslockremote.Profile, wslockremote.Control, error) {
	var s wslockremote.Control
	raw, ok := wsconfig.GlobalOverride(wsconfig.Options{}, wslockremote.ProfilesConfigKey)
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
	opts.Timeout = time.Duration(p.EffectiveTimeoutSec(int((opts.Timeout+time.Second-1)/time.Second))) * time.Second
	if _, err = resolveLockRemoteBinary(p); err != nil {
		return p, s, err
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
	opts.Remote.Worktree, err = filepath.Abs(opts.Remote.Worktree)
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
	if opts.Domain == "" {
		opts.Domain = uuid.NewString()
	}
	id, err := uuid.Parse(opts.Domain)
	if err != nil || id.String() != opts.Domain {
		return p, s, errors.New("domain must be a canonical UUID")
	}
	if opts.ETA != "" {
		if _, err = time.ParseDuration(opts.ETA); err != nil {
			return p, s, fmt.Errorf("invalid eta: %w", err)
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
	for _, paths := range [][]string{opts.Remote.Sync, opts.Remote.Fetch} {
		for i, path := range paths {
			paths[i], err = wslockremote.ValidateRelPath(path)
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
		if !info.IsDir() {
			return p, s, fmt.Errorf("sync path %q must be a directory", path)
		}
	}
	s = wslockremote.Control{Type: wslockremote.ControlStart, Lane: opts.Lane, Domain: opts.Domain, ETA: opts.ETA,
		Project: project, WorktreeKey: wslockremote.WorktreeKey(opts.Remote.Worktree), RemoteRoot: p.RemoteRoot,
		KeepaliveSec: int(p.Keepalive() / time.Second), TimeoutSec: int(opts.Timeout / time.Second), Cwd: opts.Cwd, Sync: opts.Remote.Sync, Fetch: opts.Remote.Fetch,
		Excludes: p.SyncExcludes, StdinOpen: opts.Stdin != nil}
	if opts.Remote.Shell {
		s.Shell = opts.Payload[0]
	} else {
		s.Argv = opts.Payload
	}
	return p, s, nil
}
