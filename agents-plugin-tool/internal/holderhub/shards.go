package holderhub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"sync"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

var _ wsholder.ShardHost = (*Hub)(nil)

const shardBootHexLen = 16

var errCoreShardsRequired = errors.New("shard holder requires Core shards")

type shardSlotKey struct {
	harness, slot string
}

type shardInstance struct {
	ensureMu   sync.Mutex
	key        wsholder.ShardKey
	instanceID string
	manager    *core.Manager
	draining   bool
	dead       bool
	adopted    bool
	drainSent  bool
}

type shardBucket struct {
	key        wsholder.ShardKey
	instances  []*shardInstance
	prev, next *shardBucket
}

func newShardBootNonce() string {
	var raw [shardBootHexLen / 2]byte
	if _, err := rand.Read(raw[:]); err == nil {
		return hex.EncodeToString(raw[:])
	}
	var fallback [16]byte
	binary.LittleEndian.PutUint64(fallback[:8], uint64(time.Now().UnixNano()))
	binary.LittleEndian.PutUint64(fallback[8:], uint64(os.Getpid()))
	sum := sha256.Sum256(fallback[:])
	return hex.EncodeToString(sum[:shardBootHexLen/2])
}

func (h *Hub) ownsShard(id string) bool {
	h.mu.Lock()
	inst := h.shardByID[id]
	owned := inst != nil && h.shardInstanceEligibleLocked(inst)
	h.mu.Unlock()
	return owned
}

func (h *Hub) ensureShardBootLocked() string {
	if h.shardBoot == "" {
		h.shardBoot = newShardBootNonce()
	}
	return h.shardBoot
}

func (h *Hub) shardInstanceEligibleLocked(inst *shardInstance) bool {
	if inst == nil || inst.dead || inst.draining {
		return false
	}
	if inst.adopted {
		g := h.generations[inst.instanceID]
		if g == nil || g.retiring {
			return false
		}
	}
	return true
}

// LaunchShard reserves through Core's tenant registry without a standalone
// fallback. Production Hubs require Core shards; a misconfigured Hub without
// that requirement fails closed instead of selecting legacy standalone shards.
func (h *Hub) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	if !h.opts.RequireCoreShards {
		return "", errCoreShardsRequired
	}
	return h.CoreShardHost().LaunchShard(spec, key)
}

// DrainShards raises the credential-generation watermark for (harness, slot)
// (or force-drains all current shards when credGen == 0) on Core generations.
// A misconfigured Hub without Core shard hosting ignores drains rather than
// selecting the legacy standalone drain path.
func (h *Hub) DrainShards(harness, slot string, credGen uint64) {
	if !h.opts.RequireCoreShards {
		return
	}
	h.CoreShardHost().DrainShards(harness, slot, credGen)
}

// DrainShardProfile retires only the superseded profile on reload, leaving
// the slot's credential watermark and other profiles unchanged.
func (h *Hub) DrainShardProfile(harness, slot, profile string) {
	if !h.opts.RequireCoreShards {
		return
	}
	h.CoreShardHost().DrainShardProfile(harness, slot, profile)
}

func (h *Hub) closeShards() {
	h.mu.Lock()
	managers := make([]*core.Manager, 0, len(h.shardByID))
	seen := make(map[*core.Manager]bool, len(h.shardByID))
	for _, inst := range h.shardByID {
		if inst.manager != nil && !seen[inst.manager] {
			seen[inst.manager] = true
			managers = append(managers, inst.manager)
		}
	}
	h.shards = nil
	h.shardSlots = nil
	h.shardByID = nil
	h.shardFloor = nil
	h.shardLRUHead = nil
	h.shardLRUTail = nil
	h.mu.Unlock()
	for _, m := range managers {
		_ = m.Close()
	}
}
