package wsagent

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
)

const (
	agyHostedSessionEnvPrefix = "WS_HOSTED_SESSION"
	agyPWDEnvName             = "PWD"
)

var agyShardGates shardSlotGates

// agyShardUserMCPServerAliasPattern matches the deterministic ws_<8hex>
// alias namespace the shared AGY host derives per conversation. A user MCP
// server in that namespace would collide with a derived alias on a shared
// host, so such profiles keep the dedicated 1:1 launch (which preserves the
// canonical "ws" name); the stored name itself stays valid everywhere.
var agyShardUserMCPServerAliasPattern = regexp.MustCompile(`^ws_[0-9a-f]{8}$`)

// agyShardEligible reports whether spec and its resolved environment may run
// through the opt-in AGY ACP single-process shard pool (fresh non-ephemeral
// workers, subagents, and hosted leads carrying at most standard hosted-session
// overrides, without tracing or incompatible per-session overrides).
func agyShardEligible(spec StartSpec, env []string) bool {
	if spec.Ephemeral || spec.Holder == nil || spec.Holder.id != "" {
		return false
	}
	if !spec.Holder.shardEnabled || spec.Holder.http2Capture != nil {
		return false
	}
	if spec.Lead != nil {
		if spec.Lead.FrameTrace != "" || !leadEnvOnlyStandard(spec.Lead.Env) {
			return false
		}
	}
	if _, ok := spec.Holder.host.(wsholder.ShardHost); !ok {
		return false
	}
	for name := range spec.Profile.MCPServers {
		if agyShardUserMCPServerAliasPattern.MatchString(name) {
			return false
		}
	}
	return !agyEnvHasHTTP2Debug(env)
}

func agyEnvHasHTTP2Debug(env []string) bool {
	for _, kv := range env {
		key, val, ok := strings.Cut(kv, "=")
		if !ok || !strings.EqualFold(key, "GODEBUG") {
			continue
		}
		for _, part := range strings.Split(val, ",") {
			part = strings.TrimSpace(part)
			if strings.EqualFold(part, "http2debug") ||
				(len(part) > len("http2debug=") && strings.EqualFold(part[:len("http2debug=")], "http2debug=")) {
				return true
			}
		}
	}
	return false
}

// agyShardLaunchArgs builds the shared `agy acp` arguments without
// `--process-per-session`, preserving resolver prefix args and slot bindings.
func agyShardLaunchArgs(pre []string, slotHome string) []string {
	args := append(slices.Clone(pre), "acp")
	return append(args, agySlotArgs(slotHome)...)
}

// agyScrubHostedSessionEnv removes any WS_HOSTED_SESSION* and PWD environment
// variables case-insensitively before hashing a shard profile or spawning a
// shared host.
func agyScrubHostedSessionEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if agyIsScrubbedShardEnvKey(name) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

func agyIsScrubbedShardEnvKey(name string) bool {
	if strings.EqualFold(name, agyPWDEnvName) {
		return true
	}
	return len(name) >= len(agyHostedSessionEnvPrefix) &&
		strings.EqualFold(name[:len(agyHostedSessionEnvPrefix)], agyHostedSessionEnvPrefix)
}

// agyShardNeutralDir returns a permanent, absolute, non-worktree directory for
// the shared OS process cwd. The shard adapter replaces this with its own
// configured neutral directory while ACP session requests keep spec.workDir().
func agyShardNeutralDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		home = wscred.StripWindowsExtendedPrefix(strings.TrimSpace(home))
		if home != "" && filepath.IsAbs(home) && !strings.ContainsRune(home, 0) {
			return filepath.Clean(home)
		}
	}
	if tmp := wscred.StripWindowsExtendedPrefix(strings.TrimSpace(os.TempDir())); tmp != "" && filepath.IsAbs(tmp) && !strings.ContainsRune(tmp, 0) {
		return filepath.Clean(tmp)
	}
	if abs, err := filepath.Abs("."); err == nil {
		return filepath.Clean(abs)
	}
	return string(filepath.Separator)
}

// agyShardEnv is the environment of a shared host of role: scrubbed of
// per-session state and carrying the worker marker unless role is lead.
func agyShardEnv(env []string, role string) []string {
	return shardRoleEnv(agyScrubHostedSessionEnv(env), role)
}

func agyShardProfile(role string, argv []string, slotHome string, env []string) string {
	return shardProfile(role, argv, normalizeAgySlotHome(slotHome), agyShardEnv(env, role))
}

func agyBuildShardKey(spec StartSpec, resolvedArgv []string, slotHome string, env []string) wsholder.ShardKey {
	var credGen uint64
	if spec.Holder != nil {
		credGen = spec.Holder.credGen
	}
	return wsholder.ShardKey{
		Harness: BackendAgy,
		Slot:    wscred.NormalizeAccountSlotID(spec.AccountSlotID),
		Profile: agyShardProfile(shardRole(spec), resolvedArgv, slotHome, env),
		CredGen: credGen,
	}
}

func agyAcquireShardSlot(ctx context.Context, slot string) (func(), error) {
	return agyShardGates.acquire(ctx, slot)
}
