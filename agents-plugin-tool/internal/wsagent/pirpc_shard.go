package wsagent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wspiruntime"
	"github.com/kang-sw/devenv/internal/wsstate"
)

// Only the runner's standard identity overrides are safe to discard when
// sharing a process. Even a differently cased key selects a dedicated lead.
func (PiRPCBackend) requiresShard(spec StartSpec) bool {
	if spec.Ephemeral || spec.Holder == nil || spec.Holder.id != "" {
		return false
	}
	if spec.Lead != nil {
		for key := range spec.Lead.Env {
			switch key {
			case EnvHostedSession, EnvHostedSessionKey, EnvHostedSessionRow:
			default:
				return false
			}
		}
	}
	return true
}

const pirpcSettingsLimit = 1 << 20

// Pi configures one HTTP dispatcher per host. Sample the fixed slot only
// for fresh shared launches, before the holder can reuse a host. The SDK
// still owns settings validation and environment proxy precedence.
func pirpcSlotHTTPDigest(home string) string {
	path := filepath.Join(home, "settings.json")
	// Avoid opening pipes and devices. If we cannot identify the settings,
	// isolate this admission without rejecting it or logging file contents.
	info, err := wsstate.Stat(path)
	if os.IsNotExist(err) {
		return ""
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > pirpcSettingsLimit {
		return uuid.NewString()
	}
	file, err := wsstate.OpenReadShared(path)
	if err != nil {
		return uuid.NewString()
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, pirpcSettingsLimit+1))
	if err != nil || len(data) > pirpcSettingsLimit {
		return uuid.NewString()
	}
	// Match Pi's BOM handling and case-sensitive JSON keys. Re-encode just
	// the two values so formatting and other settings do not split a shard.
	var settings map[string]any
	if json.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &settings) != nil {
		return uuid.NewString()
	}
	proxy, idle := settings["httpProxy"], settings["httpIdleTimeoutMs"]
	if proxy == nil && idle == nil {
		return ""
	}
	values, _ := json.Marshal([2]any{proxy, idle})
	digest := sha256.Sum256(values)
	return hex.EncodeToString(digest[:])
}

// The entry's absolute path includes the bundle digest. The final environment
// includes the absolute account home. Neither the conversation cwd nor the
// private open line belongs to the shared process or its fingerprint.
func pirpcShardProfile(role string, cmd *exec.Cmd, home string) string {
	env := slices.Clone(cmd.Env)
	slices.Sort(env)
	// The role is an explicit digest input, so lead and worker shards stay
	// apart even if their argv and environment were ever equal.
	profile := normalizeShardRole(role) + "\x00\x00" + strings.Join(cmd.Args, "\x00") + "\x00\x00" + strings.Join(env, "\x00")
	if digest := pirpcSlotHTTPDigest(home); digest != "" {
		profile += "\x00\x00" + digest
	}
	sum := sha256.Sum256([]byte(profile))
	return hex.EncodeToString(sum[:])
}

// The shared host takes its role as the argument after --mux.
func pirpcHostArgs(st wspiruntime.RuntimeStatus, mode string, extra ...string) []string {
	args := append([]string{mode}, extra...)
	if st.EntryPath == "" { // A Go stand-in implements the host directly.
		return args
	}
	return append([]string{st.EntryPath}, args...)
}

func (b PiRPCBackend) launchCommand(ctx context.Context, spec StartSpec, cwd string) (*exec.Cmd, error) {
	shared := b.requiresShard(spec)
	mode := "--stdio"
	role := shardRole(spec)
	var hostExtra []string
	if shared {
		if _, ok := spec.Holder.host.(wsholder.ShardHost); !ok {
			return nil, errors.New("pi-rpc backend: shared sessions require a shard holder")
		}
		mode = "--mux"
		hostExtra = []string{role}
	}
	st, err := b.resolveRuntime()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(st.BinaryPath, pirpcHostArgs(st, mode, hostExtra...)...)
	cmd.Dir = cwd
	cmd.Env = st.Env(pirpcEnv(spec))
	if shared {
		// The adapter replaces this neutral cwd with its shard directory.
		cmd.Dir, err = filepath.Abs(os.TempDir())
		if err != nil {
			return nil, err
		}
		cmd.Env = slices.DeleteFunc(cmd.Env, func(kv string) bool {
			name, _, _ := strings.Cut(kv, "=")
			return strings.EqualFold(name, "PWD") || strings.EqualFold(name, "OLDPWD")
		})
		spec.Holder.shardKey = &wsholder.ShardKey{
			Harness: BackendPiRPC,
			Slot:    wscred.NormalizeAccountSlotID(spec.AccountSlotID),
			Profile: pirpcShardProfile(role, cmd, spec.AccountConfigDir),
			CredGen: spec.Holder.credGen,
		}
		spec.Holder.shardStartErr = ctx.Err
	}
	return cmd, ctx.Err()
}
