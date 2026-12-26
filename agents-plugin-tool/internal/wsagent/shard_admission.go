package wsagent

import (
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wscred"
	"github.com/kang-sw/devenv/internal/wsharnessenv"
	"github.com/kang-sw/devenv/internal/wsholder"
)

const (
	shardWakeJitterMin = 10 * time.Millisecond
	shardWakeJitterMax = 50 * time.Millisecond
	maxShardSlotGates  = 1024

	shardRoleLead   = "lead"
	shardRoleWorker = "worker"
)

// shardRole classifies a shared-host launch as lead only when StartSpec.Lead is
// set; any unclassified launch defaults to worker so accidental authority fails
// closed.
func shardRole(spec StartSpec) string {
	if spec.Lead != nil {
		return shardRoleLead
	}
	return shardRoleWorker
}

// shardRoleEnv strips any case-variant worker marker and appends
// WS_MCP_WORKER=1 for non-lead shards. Call after the host's scrub and before
// hashing the shard profile so lead shards never inherit the marker.
func shardRoleEnv(env []string, role string) []string {
	out := make([]string, 0, len(env)+1)
	for _, kv := range env {
		name, _, _ := strings.Cut(kv, "=")
		if strings.EqualFold(name, wsharnessenv.WorkerMarker) {
			continue
		}
		out = append(out, kv)
	}
	if role != shardRoleLead {
		out = append(out, wsharnessenv.WorkerMarker+"=1")
	}
	return out
}

type shardGateEntry struct {
	sem  chan struct{}
	refs int
}

type shardSlotGates struct {
	mu    sync.Mutex
	slots map[string]*shardGateEntry
}

// leadEnvOnlyStandard reports whether Lead.Env contains at most an optional
// subset of the exact standard hosted-session identity keys.
func leadEnvOnlyStandard(env map[string]string) bool {
	for name := range env {
		switch name {
		case EnvHostedSession, EnvHostedSessionKey, EnvHostedSessionRow:
		default:
			return false
		}
	}
	return true
}

type shardProfileDrainer interface {
	DrainShardProfile(harness, slot, profile string)
}

// Track only enabled launches. The root scopes change detection, never
// sharing. An always-off repo must not recycle another repo's pool.
type shardProfiles struct {
	mu     sync.Mutex
	active map[[32]byte]string
}

func (p *shardProfiles) observe(host wsholder.ShardHost, root, harness, slot, profile string) {
	if p == nil {
		return
	}
	k := sha256.Sum256([]byte(harness + "\x00" + slot + "\x00" + root))
	p.mu.Lock()
	previous := p.active[k]
	if profile == "" {
		delete(p.active, k)
	} else if profile != previous {
		if p.active == nil {
			p.active = make(map[[32]byte]string)
		}
		// An evicted observation can delay explicit drain until idle.
		// The profile in the actual admission key still prevents reuse.
		if previous == "" && len(p.active) >= maxShardSlotGates {
			for victim := range p.active {
				delete(p.active, victim)
				break
			}
		}
		p.active[k] = profile
	}
	p.mu.Unlock()
	if previous != "" && previous != profile {
		// Another root may already be using the replacement in this slot.
		if d, ok := host.(shardProfileDrainer); ok {
			d.DrainShardProfile(harness, slot, previous)
		} else {
			host.DrainShards(harness, slot, 0)
		}
	}
}

func shardProfile(argv []string, slotHome string, env []string) string {
	envMap := make(map[string]string, len(env))
	for _, kv := range env {
		name, val, ok := strings.Cut(kv, "=")
		if !ok || name == "" {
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
	writeLen := func(n int) {
		var buf [4]byte
		binary.LittleEndian.PutUint32(buf[:], uint32(n))
		h.Write(buf[:])
	}
	writeLenString := func(s string) {
		writeLen(len(s))
		h.Write([]byte(s))
	}
	writeLenStringSlice := func(items []string) {
		writeLen(len(items))
		for _, item := range items {
			writeLenString(item)
		}
	}

	writeLenStringSlice(argv)
	writeLenString(slotHome)
	writeLenStringSlice(sortedEnv)

	var sum [32]byte
	h.Sum(sum[:0])
	return hex.EncodeToString(sum[:])
}

// acquire serializes sharded launches per normalized account slot
// through session open without holding any lock across unrelated slots or I/O.
// Callers that queue behind an active open wait a short context-aware jitter
// before proceeding to avoid a thundering herd on session/resume.
func (g *shardSlotGates) acquire(ctx context.Context, slot string) (func(), error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	slot = wscred.NormalizeAccountSlotID(slot)

	g.mu.Lock()
	if g.slots == nil {
		g.slots = make(map[string]*shardGateEntry)
	}
	entry := g.slots[slot]
	if entry == nil {
		if len(g.slots) >= maxShardSlotGates {
			g.mu.Unlock()
			return nil, errors.New("shard slot gate limit exceeded")
		}
		entry = &shardGateEntry{sem: make(chan struct{}, 1)}
		entry.sem <- struct{}{}
		g.slots[slot] = entry
	}
	entry.refs++
	g.mu.Unlock()

	queued := false
	select {
	case <-entry.sem:
		if err := ctx.Err(); err != nil {
			entry.sem <- struct{}{}
			g.releaseRef(slot, entry)
			return nil, err
		}
	default:
		queued = true
		select {
		case <-entry.sem:
			if err := ctx.Err(); err != nil {
				entry.sem <- struct{}{}
				g.releaseRef(slot, entry)
				return nil, err
			}
		case <-ctx.Done():
			g.releaseRef(slot, entry)
			return nil, ctx.Err()
		}
	}

	var once sync.Once
	release := func() {
		once.Do(func() {
			entry.sem <- struct{}{}
			g.releaseRef(slot, entry)
		})
	}

	if queued {
		if err := waitShardWakeJitter(ctx); err != nil {
			release()
			return nil, err
		}
	}
	return release, nil
}

func (g *shardSlotGates) releaseRef(slot string, entry *shardGateEntry) {
	g.mu.Lock()
	entry.refs--
	if entry.refs == 0 && g.slots[slot] == entry {
		delete(g.slots, slot)
		if len(g.slots) == 0 {
			g.slots = nil
		}
	}
	g.mu.Unlock()
}

func waitShardWakeJitter(ctx context.Context) error {
	delay := shardWakeJitterMin + time.Duration(rand.Int64N(int64(shardWakeJitterMax-shardWakeJitterMin)+1))
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
