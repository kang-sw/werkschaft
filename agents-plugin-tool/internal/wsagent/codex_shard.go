package wsagent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/kang-sw/devenv/internal/wsconfig"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wsstate"
)

var codexShardGates shardSlotGates
var directCodexVersions shardVersionCache

// configureShard runs only at fresh holder starts. An empty key deliberately
// skips session overrides while retaining the runner's project and repo roots.
func (CodexBackend) configureShard(c *conv, spec StartSpec) {
	h := spec.Holder
	resolver := c.rolloutResolver(c.rec)
	enabled, _, err := resolver.GetBool("", wsconfig.ItemCodexAppServerMultiplexer)
	if err != nil {
		fmt.Fprintf(c.r.opts.Log, "agent %s: %s: %v\n", c.rec.ReplyID, wsconfig.ItemCodexAppServerMultiplexer, err)
	}
	h.shardEnabled = enabled
	h.shardProfiles = &c.r.shardProfiles
	h.shardLog = c.r.opts.Log
	h.shardVersions = &c.r.shardVersions
	if !enabled {
		if host, ok := h.host.(wsholder.ShardHost); ok {
			h.shardProfiles.clearRoles(host, spec.Root, BackendCodex, wscred.NormalizeAccountSlotID(spec.AccountSlotID))
		}
	}
}

func codexShardEligible(spec StartSpec, env []string) bool {
	h := spec.Holder
	if h == nil || h.id != "" || !h.shardEnabled || h.http2Capture != nil ||
		spec.Ephemeral || spec.WebResearchOnly || boardExplorerSpec(spec) || spec.MCPSession == nil {
		return false
	}
	if lead := spec.Lead; lead != nil && (lead.RigStudio || lead.FrameTrace != "" || !leadEnvOnlyStandard(lead.Env)) {
		return false
	}
	if _, ok := h.host.(wsholder.ShardHost); !ok {
		return false
	}
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		if strings.EqualFold(name, "GODEBUG") && strings.Contains(strings.ToLower(value), "http2debug") ||
			strings.EqualFold(name, "RUST_LOG") && strings.Contains(strings.ToLower(value), "trace") {
			return false
		}
	}
	return true
}

// Materialize one environment for the version probe, profile and host.
// Normalize the home before changing cwd. Relative homes need the dedicated
// launch's working directory and cannot be shared safely.
func codexShardEnv(env []string) ([]string, string) {
	shared := make([]string, 0, len(env)+1)
	var home, userHome string
	for _, pair := range env {
		name, value, ok := strings.Cut(pair, "=")
		if !ok || name == "" {
			continue
		}
		upper := strings.ToUpper(name)
		if strings.HasPrefix(upper, "WS_MCP_") || strings.HasPrefix(upper, "WS_HOSTED_") ||
			strings.HasPrefix(upper, "WS_MAILBOX") || upper == "PWD" || upper == "OLDPWD" {
			continue
		}
		if name == "CODEX_HOME" || runtime.GOOS == "windows" && upper == "CODEX_HOME" {
			home = strings.TrimSpace(value)
			continue
		}
		if runtime.GOOS == "windows" && upper == "USERPROFILE" || runtime.GOOS != "windows" && name == "HOME" {
			userHome = value
		}
		shared = append(shared, pair)
	}
	home = wscred.ResolveHarnessHome(wscred.HarnessHomeOptions{
		Harness: BackendCodex, SlotConfigDir: home, ExplicitHome: userHome,
		Getenv: func(string) string { return "" },
	})
	if home == "" {
		return nil, ""
	}
	home = normalizeCodexHomeKey(home)
	return append(shared, "CODEX_HOME="+home), home
}

func codexProbeWorkDir(workDir string) string {
	dir, _ := os.UserHomeDir()
	dir = wscred.StripWindowsExtendedPrefix(dir)
	if !filepath.IsAbs(dir) || filepath.Clean(dir) == filepath.Clean(workDir) {
		dir = wscred.StripWindowsExtendedPrefix(os.TempDir())
	}
	return dir
}

func codexDedicatedStaticHeaders(ctx context.Context, spec StartSpec, cmd *exec.Cmd, pre []string, selected string) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	log := codexVersionLogFor(spec)
	argv := append([]string{cmd.Path}, pre...)
	if cmd.Err != nil || !filepath.IsAbs(cmd.Path) || len(pre) > 1 || (len(pre) == 1 && !filepath.IsAbs(pre[0])) {
		logCodexStaticHeaderFallback(log, argv, "command path is not absolute")
		return false, nil
	}
	env, home := codexShardEnv(cmd.Env)
	if len(env) == 0 || !filepath.IsAbs(home) {
		logCodexStaticHeaderFallback(log, argv, "unresolved CODEX_HOME")
		return false, nil
	}
	dir := codexProbeWorkDir(spec.workDir())
	if !filepath.IsAbs(dir) {
		logCodexStaticHeaderFallback(log, argv, "unresolved neutral working directory")
		return false, nil
	}
	identity, valid := codexShardIdentity(argv, selected)
	return codexVersionCacheFor(spec).supportsCodexStaticHeaders(ctx, argv, env, dir, identity, valid, log)
}

func prepareCodexShard(ctx context.Context, spec StartSpec, cmd *exec.Cmd, selected string) (func(), error) {
	release, _, err := prepareCodexShardWithProbe(ctx, spec, cmd, selected)
	return release, err
}

func prepareCodexShardWithProbe(ctx context.Context, spec StartSpec, cmd *exec.Cmd, selected string) (func(), bool, error) {
	if !codexShardEligible(spec, cmd.Env) || cmd.Err != nil || !filepath.IsAbs(cmd.Path) {
		return nil, false, nil
	}
	// Only the resolver's optional absolute shim script can precede app-server.
	if (len(cmd.Args) != 2 && (len(cmd.Args) != 3 || !filepath.IsAbs(cmd.Args[1]))) || cmd.Args[len(cmd.Args)-1] != "app-server" {
		return nil, false, nil
	}
	dir := codexProbeWorkDir(spec.workDir())
	env, home := codexShardEnv(cmd.Env)
	if !filepath.IsAbs(home) || !filepath.IsAbs(dir) || filepath.Clean(dir) == filepath.Clean(spec.workDir()) {
		return nil, false, nil
	}

	h := spec.Holder
	host := h.host.(wsholder.ShardHost)
	slot := wscred.NormalizeAccountSlotID(spec.AccountSlotID)
	release, err := codexShardGates.acquire(ctx, slot)
	if err != nil {
		return nil, false, err
	}
	argv := append([]string{cmd.Path}, cmd.Args[1:len(cmd.Args)-1]...)
	identity, valid := codexShardIdentity(argv, selected)
	versions := codexVersionCacheFor(spec)
	supported, err := versions.supportsCodexStaticHeaders(ctx, argv, env, dir, identity, valid, codexVersionLogFor(spec))
	if err != nil || !supported {
		if err == nil {
			h.shardProfiles.clearRoles(host, spec.Root, BackendCodex, slot)
		}
		release()
		return nil, true, err
	}

	// Mark after the version probe, which serves both roles, and before the
	// profile hashes the environment.
	role := shardRole(spec)
	env = shardRoleEnv(env, role)

	// The app-server reads account config at startup. Sample metadata at
	// admission only, so replacement creates a fresh generation even when
	// the pathname and command remain unchanged.
	config, _ := wsstate.StatPath(filepath.Join(home, "config.toml"))
	cmd.Dir, cmd.Env = dir, env
	cmd.Args = append(cmd.Args, "-c", "thread_unload_delay_secs=0")
	inputs := append([]string{cmd.Path}, cmd.Args[1:]...)
	inputs = append(inputs, identity, fmt.Sprintf("%d:%d:%d:%d", config.ID.Volume, config.ID.Index, config.Size, config.ModTime.UnixNano()))
	key := wsholder.ShardKey{Harness: BackendCodex, Slot: slot, Profile: shardProfile(role, inputs, home, env), CredGen: h.credGen}
	h.shardProfiles.observe(host, spec.Root, key.Harness, key.Slot, role, key.Profile)
	h.shardKey = &key
	h.shardStartErr = ctx.Err
	return release, true, nil
}
