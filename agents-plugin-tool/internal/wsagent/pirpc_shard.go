package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
	"github.com/kang-sw/devenv/internal/wspiruntime"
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

// The entry's absolute path includes the bundle digest. The final environment
// includes the absolute account home. Neither the conversation cwd nor the
// private open line belongs to the shared process or its fingerprint.
func pirpcShardProfile(cmd *exec.Cmd) string {
	env := slices.Clone(cmd.Env)
	slices.Sort(env)
	sum := sha256.Sum256([]byte(strings.Join(cmd.Args, "\x00") + "\x00\x00" + strings.Join(env, "\x00")))
	return hex.EncodeToString(sum[:])
}

func pirpcHostArgs(st wspiruntime.RuntimeStatus, mode string) []string {
	if st.EntryPath == "" { // A Go stand-in implements the host directly.
		return []string{mode}
	}
	return []string{st.EntryPath, mode}
}

func (b PiRPCBackend) launchCommand(ctx context.Context, spec StartSpec, cwd string) (*exec.Cmd, error) {
	shared := b.requiresShard(spec)
	mode := "--stdio"
	if shared {
		if _, ok := spec.Holder.host.(wsholder.ShardHost); !ok {
			return nil, errors.New("pi-rpc backend: shared sessions require a shard holder")
		}
		mode = "--mux"
	}
	st, err := b.resolveRuntime()
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(st.BinaryPath, pirpcHostArgs(st, mode)...)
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
			Profile: pirpcShardProfile(cmd),
			CredGen: spec.Holder.credGen,
		}
		spec.Holder.shardStartErr = ctx.Err
	}
	return cmd, ctx.Err()
}
