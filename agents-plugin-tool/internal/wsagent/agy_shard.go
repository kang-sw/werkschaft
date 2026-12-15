package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsholder"
)

const (
	agyHostedSessionEnvPrefix = "WS_HOSTED_SESSION"
	agyPWDEnvName             = "PWD"
	agyShardWakeJitterMin     = 10 * time.Millisecond
	agyShardWakeJitterMax     = 50 * time.Millisecond
	maxAgyShardSlotGates      = 1024
)

type agyShardGateEntry struct {
	sem  chan struct{}
	refs int
}

var agyShardGates struct {
	mu    sync.Mutex
	slots map[string]*agyShardGateEntry
}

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
		if spec.Lead.FrameTrace != "" || !agyLeadEnvOnlyStandard(spec.Lead.Env) {
			return false
		}
	}
	if _, ok := spec.Holder.host.(wsholder.ShardHost); !ok {
		return false
	}
	return !agyEnvHasHTTP2Debug(env)
}

// agyLeadEnvOnlyStandard reports whether Lead.Env contains at most an optional
// subset of the exact standard hosted-session identity keys.
func agyLeadEnvOnlyStandard(env map[string]string) bool {
	for name := range env {
		switch name {
		case EnvHostedSession, EnvHostedSessionKey, EnvHostedSessionRow:
		default:
			return false
		}
	}
	return true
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

func agyShardProfile(argv []string, slotHome string, env []string) string {
	slotHome = normalizeAgySlotHome(slotHome)
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || name == "" || agyIsScrubbedShardEnvKey(name) {
			continue
		}
		if runtime.GOOS == "windows" {
			name = strings.ToUpper(name)
		}
		envMap[name] = val
	}
	sortedEnv := make([]string, 0, len(envMap))
	for name, val := range envMap {
		sortedEnv = append(sortedEnv, name+"="+val)
	}
	slices.Sort(sortedEnv)

	h := sha256.New()
	writeLenStringSlice := func(items []string) {
		var lenBuf [4]byte
		binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(items)))
		h.Write(lenBuf[:])
		for _, item := range items {
			binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(item)))
			h.Write(lenBuf[:])
			h.Write([]byte(item))
		}
	}
	writeLenString := func(s string) {
		var lenBuf [4]byte
		binary.LittleEndian.PutUint32(lenBuf[:], uint32(len(s)))
		h.Write(lenBuf[:])
		h.Write([]byte(s))
	}

	writeLenStringSlice(argv)
	writeLenString(slotHome)
	writeLenStringSlice(sortedEnv)

	var sum [32]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
}

func agyBuildShardKey(spec StartSpec, resolvedArgv []string, slotHome string, env []string) wsholder.ShardKey {
	var credGen uint64
	if spec.Holder != nil {
		credGen = spec.Holder.credGen
	}
	return wsholder.ShardKey{
		Harness: BackendAgy,
		Slot:    wscred.NormalizeAccountSlotID(spec.AccountSlotID),
		Profile: agyShardProfile(resolvedArgv, slotHome, env),
		CredGen: credGen,
	}
}

// agyAcquireShardSlot serializes sharded launches per normalized account slot
// through session open without holding any lock across unrelated slots or I/O.
// Callers that queue behind an active open wait a short context-aware jitter
// before proceeding to avoid a thundering herd on session/resume.
func agyAcquireShardSlot(ctx context.Context, slot string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slot = wscred.NormalizeAccountSlotID(slot)

	agyShardGates.mu.Lock()
	if agyShardGates.slots == nil {
		agyShardGates.slots = make(map[string]*agyShardGateEntry)
	}
	entry := agyShardGates.slots[slot]
	if entry == nil {
		if len(agyShardGates.slots) >= maxAgyShardSlotGates {
			agyShardGates.mu.Unlock()
			return nil, errors.New("shard slot gate limit exceeded")
		}
		entry = &agyShardGateEntry{sem: make(chan struct{}, 1)}
		entry.sem <- struct{}{}
		agyShardGates.slots[slot] = entry
	}
	entry.refs++
	agyShardGates.mu.Unlock()

	queued := false
	select {
	case <-entry.sem:
		if err := ctx.Err(); err != nil {
			entry.sem <- struct{}{}
			agyReleaseShardSlotRef(slot, entry)
			return nil, err
		}
	default:
		queued = true
		select {
		case <-entry.sem:
			if err := ctx.Err(); err != nil {
				entry.sem <- struct{}{}
				agyReleaseShardSlotRef(slot, entry)
				return nil, err
			}
		case <-ctx.Done():
			agyReleaseShardSlotRef(slot, entry)
			return nil, ctx.Err()
		}
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			entry.sem <- struct{}{}
			agyReleaseShardSlotRef(slot, entry)
		})
	}

	if queued {
		if err := agyWaitShardWakeJitter(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func agyReleaseShardSlotRef(slot string, entry *agyShardGateEntry) {
	agyShardGates.mu.Lock()
	entry.refs--
	if entry.refs == 0 && agyShardGates.slots[slot] == entry {
		delete(agyShardGates.slots, slot)
		if len(agyShardGates.slots) == 0 {
			agyShardGates.slots = nil
		}
	}
	agyShardGates.mu.Unlock()
}

func agyWaitShardWakeJitter(ctx context.Context) error {
	delay := agyShardWakeJitterMin + time.Duration(rand.Int64N(int64(agyShardWakeJitterMax-agyShardWakeJitterMin)+1))
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
