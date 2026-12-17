package wslockremote

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SyncPlan contains controller-local inputs and negotiated remote facts. The
// worker supplies RemoteWorkdir when known; drivers never infer it using the
// controller's filesystem rules. Deadline is an optional driver deadline,
// independent of the payload. StallTimeout bounds an individual transfer.
// Profile.SSHArgs is the SSH argv source.
type SyncPlan struct {
	LocalRoot, RemoteWorkdir           string
	Dirs, Excludes                     []string
	RemoteLinkRoots                    []string
	SymlinkPolicy, SyncMode            string
	Deadline                           time.Time
	StallTimeout                       time.Duration
	Profile                            Profile
	Env                                []string // same controller/job environment as the control SSH process
	SSHProgram, SftpProgram, BridgeExe string
	LocalRsync                         string
	Hello                              Control
	Transport                          ControlTransport
	Tuner                              TransferTuner
	now                                func() time.Time // nil uses time.Now
	forceContentCheck                  bool
}

func (p SyncPlan) linkRoots() ([]string, error) {
	if len(p.RemoteLinkRoots) > 0 {
		out := make([]string, 0, len(p.RemoteLinkRoots))
		seen := make(map[string]bool, len(p.RemoteLinkRoots))
		for _, r := range p.RemoteLinkRoots {
			clean, err := ValidateRelPath(r)
			if err != nil {
				return nil, fmt.Errorf("remote_links key %q: %w", r, err)
			}
			if !seen[clean] {
				seen[clean] = true
				out = append(out, clean)
			}
		}
		return out, nil
	}
	if len(p.Profile.RemoteLinks) > 0 {
		for k := range p.Profile.RemoteLinks {
			if _, err := ValidateRelPath(k); err != nil {
				return nil, fmt.Errorf("remote_links key %q: %w", k, err)
			}
		}
		return RemoteLinkRoots(p.Profile.RemoteLinks), nil
	}
	return nil, nil
}

type SyncDriver interface {
	Name() string
	Push(context.Context, SyncPlan) error
}

type muxSyncDriver string

func (d muxSyncDriver) Name() string { return string(d) }
func (d muxSyncDriver) Push(ctx context.Context, p SyncPlan) error {
	if err := validateExcludes(p.Excludes); err != nil {
		return err
	}
	linkRoots, err := p.linkRoots()
	if err != nil {
		return err
	}
	root, err := canonicalRoot(p.LocalRoot)
	if err != nil {
		return err
	}
	for _, dir := range p.Dirs {
		dir, err := ValidateSyncRoot(dir)
		if err != nil {
			return err
		}
		linkExcludes, err := RemoteLinkExcludesForSync(linkRoots, dir)
		if err != nil {
			return err
		}
		_, info, err := syncRootInfo(root, dir)
		if err != nil {
			return err
		}
		if err := validateSyncSource(info, dir, combineExcludes(p.Excludes, linkExcludes)); err != nil {
			return err
		}
		if err := requireSyncFile(p, dir, info); err != nil {
			return err
		}
	}
	return PushSync(ctx, p.Transport, SyncOptions{Env: p.Env, LocalRoot: p.LocalRoot, Dirs: p.Dirs,
		Excludes: p.Excludes, RemoteLinkRoots: linkRoots, Transport: d.Name(), BridgeExe: p.BridgeExe,
		Rsync: p.LocalRsync, SymlinkPolicy: p.SymlinkPolicy,
		ContentCheck: p.forceContentCheck || (HasFeature(p.Hello.Features, FeatureSyncV2) && !HasFeature(p.Hello.Features, FeatureTarLazyHash)),
		LazyHash:     !p.forceContentCheck && HasFeature(p.Hello.Features, FeatureTarLazyHash),
		Features:     p.Hello.Features, Tuner: p.Tuner, now: p.now})
}

type noneSyncDriver struct{}

func (noneSyncDriver) Name() string                         { return SyncDriverNone }
func (noneSyncDriver) Push(context.Context, SyncPlan) error { return nil }

// The registry is package-owned: adding a driver does not change orchestration
// or the public Push contract. Capability and preference ordering live below.
var syncDriverRegistry = map[string]SyncDriver{
	SyncDriverTar:      muxSyncDriver(SyncDriverTar),
	SyncDriverRsync:    directRsyncDriver{},
	SyncDriverSftp:     sftpSyncDriver{},
	SyncDriverNone:     noneSyncDriver{},
	SyncDriverExternal: externalSyncDriver{},
}

// SelectSyncDriver returns ordered candidates using configured auto compression.
func SelectSyncDriver(profileDriver string, hello Control, localRsync string) ([]SyncDriver, error) {
	return SelectSyncDriverWithCompression(profileDriver, hello, localRsync, CompressionAuto)
}

// SelectSyncDriverWithCompression prefers tar for auto selection when the peer
// supports sync v2, zstd, bulk windows and tar lazy hashing and configured
// compression is enabled. Adaptive TierOff retains this route to keep sampling.
// Otherwise auto keeps the legacy mux choice or direct rsync, sftp, tar order.
// Explicit driver preferences are unchanged.
func SelectSyncDriverWithCompression(profileDriver string, hello Control, localRsync, compression string) ([]SyncDriver, error) {
	v2 := HasFeature(hello.Features, FeatureSyncV2) && HasFeature(hello.Features, FeatureSyncSftp)
	if profileDriver == "" || profileDriver == SyncDriverAuto {
		if v2 && compression != CompressionOff && HasFeature(hello.Features, FeatureTransferZstd) &&
			HasFeature(hello.Features, FeatureBulkMuxWindow) && HasFeature(hello.Features, FeatureTarLazyHash) {
			return []SyncDriver{muxSyncDriver(SyncDriverTar)}, nil
		}
		if !v2 {
			return []SyncDriver{muxSyncDriver(ChooseTransport(localRsync, hello.HasRsync))}, nil
		}
		if localRsync != "" && hello.HasRsync {
			return []SyncDriver{directRsyncDriver{}, sftpSyncDriver{}, muxSyncDriver(SyncDriverTar)}, nil
		}
		return []SyncDriver{sftpSyncDriver{}, muxSyncDriver(SyncDriverTar)}, nil
	}
	switch profileDriver {
	case SyncDriverRsync:
		if localRsync == "" || !hello.HasRsync {
			return nil, fmt.Errorf("rsync sync driver requires rsync with -s (--protect-args) support locally and remotely; install a compatible rsync or select sftp")
		}
		if !v2 {
			return []SyncDriver{muxSyncDriver(SyncDriverRsync)}, nil
		}
	case SyncDriverSftp:
		if !v2 {
			return nil, fmt.Errorf("sftp sync driver requires sync_v2 and sync_sftp; upgrade remote_bin_path")
		}
	}
	d, ok := syncDriverRegistry[profileDriver]
	if !ok {
		return nil, fmt.Errorf("unknown sync driver %q", profileDriver)
	}
	return []SyncDriver{d}, nil
}

// PushSyncDrivers retries only classified pre-mutation transport fallbacks.
// Unacknowledged failures and failures after workspace mutation remain fatal.
// Explicit driver selection never falls back.
func PushSyncDrivers(ctx context.Context, drivers []SyncDriver, p SyncPlan) error {
	for i, d := range drivers {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := d.Push(ctx, p)
		if err == nil {
			return nil
		}
		var rsyncRetry *rsyncFallbackError
		var sftpRetry *sftpFallbackError
		if ctx.Err() != nil || i == len(drivers)-1 || (!errors.As(err, &rsyncRetry) && !errors.As(err, &sftpRetry)) {
			return err
		}
		if sftpRetry != nil {
			p.forceContentCheck = true
		}
	}
	return fmt.Errorf("no sync driver selected")
}

// SyncNeedsV2 identifies schema additions that Wave 1/2a ValidateStart rejects.
func SyncNeedsV2(dirs, excludes []string) bool {
	for _, dir := range dirs {
		if clean, err := ValidateSyncRoot(dir); err == nil && clean == "." {
			return true
		}
	}
	for _, pattern := range excludes {
		if strings.Contains(pattern, "**") {
			return true
		}
		// Older workers accept slashes only on literal anchored paths.
		q := strings.TrimSuffix(pattern, "/")
		if strings.Contains(q, "/") && (!strings.HasPrefix(q, "/") || strings.ContainsAny(q, "*?")) {
			return true
		}
	}
	return false
}

type externalSyncDriver struct{}

func (externalSyncDriver) Name() string { return SyncDriverExternal }

// external runs Profile.SyncExternalCmd LOCALLY, with cwd=LocalRoot, through
// /bin/sh -c (cmd.exe /d /s /c on Windows). WS_SYNC_DIRS and WS_SYNC_EXCLUDES
// are JSON arrays; WS_SYNC_LOCAL_ROOT, WS_SYNC_REMOTE_HOST, WS_SYNC_REMOTE_ROOT,
// WS_SYNC_REMOTE_WORKDIR (empty until reported), WS_SYNC_SYMLINK_POLICY and
// WS_SYNC_MODE are strings. The hook owns movement and policy enforcement;
// a nonzero status fails sync. No credentials or mounts are managed here.
func (externalSyncDriver) Push(ctx context.Context, p SyncPlan) error {
	if p.Profile.SyncExternalCmd == "" {
		return fmt.Errorf("external sync driver requires sync_external_cmd")
	}
	if !p.Deadline.IsZero() {
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, p.Deadline)
		defer cancel()
	}
	root, err := canonicalRoot(p.LocalRoot)
	if err != nil {
		return err
	}
	linkRoots, err := p.linkRoots()
	if err != nil {
		return err
	}
	rootLinkExcludes, err := RemoteLinkExcludesForSync(linkRoots, ".")
	if err != nil {
		return err
	}
	// The hook contract stays directory-only: refuse an existing non-directory
	// before the hook runs, and leave every other check to the hook as before.
	for _, dir := range p.Dirs {
		dir, err := ValidateSyncRoot(dir)
		if err != nil {
			return err
		}
		if _, err := RemoteLinkExcludesForSync(linkRoots, dir); err != nil {
			return err
		}
		if info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dir))); err == nil && !info.IsDir() {
			return fmt.Errorf("external sync driver accepts directories only; sync path %q is not a directory", dir)
		}
	}
	cmd := externalSyncCommand(ctx, p.Profile.SyncExternalCmd, root, p.Env)
	cmd.Dir = root
	array := func(v []string) string { b, _ := json.Marshal(append([]string{}, v...)); return string(b) }
	policy := p.SymlinkPolicy
	if policy == "" {
		policy = SymlinkPreserve
	}
	mode := p.SyncMode
	if mode == "" {
		mode = SyncModeIncremental
	}
	values := map[string]string{"WS_SYNC_LOCAL_ROOT": root, "WS_SYNC_DIRS": array(p.Dirs),
		"WS_SYNC_EXCLUDES": array(combineExcludes(p.Excludes, rootLinkExcludes)), "WS_SYNC_REMOTE_HOST": p.Profile.Host,
		"WS_SYNC_REMOTE_ROOT": p.Profile.RemoteRoot, "WS_SYNC_REMOTE_WORKDIR": p.RemoteWorkdir,
		"WS_SYNC_SYMLINK_POLICY": policy, "WS_SYNC_MODE": mode}
	environ := p.Env
	if environ == nil {
		environ = os.Environ()
	}
	for _, env := range environ {
		key, _, _ := strings.Cut(env, "=")
		if _, override := values[strings.ToUpper(key)]; !override {
			cmd.Env = append(cmd.Env, env)
		}
	}
	for key, value := range values {
		cmd.Env = append(cmd.Env, key+"="+value)
	}
	var output diagnosticBuffer
	cmd.Stdout, cmd.Stderr = &output, &output
	// Bound inherited pipe handles even if a hook leaves descendants behind.
	cmd.WaitDelay = time.Second
	stop, err := startExternalSync(cmd)
	if err != nil {
		return fmt.Errorf("external sync: %w", err)
	}
	waitErr := cmd.Wait()
	// A successful shell exit does not release ownership of its descendants.
	if err := errors.Join(waitErr, stop()); err != nil {
		return fmt.Errorf("external sync: %w: %s", err, output.String())
	}
	return nil
}

// cmd.exe /s strips these outer quotes; the command's inner quotes must reach
// CMD verbatim rather than being escaped with the C argv rules.
func externalSyncWindowsCmdLine(rawCmd string) string {
	return `cmd.exe /d /s /c "` + rawCmd + `"`
}
