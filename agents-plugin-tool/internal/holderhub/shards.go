package holderhub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

var _ wsholder.ShardHost = (*Hub)(nil)

const (
	shardBootHexLen       = 16
	maxShardsPerKey       = 8
	maxShardBuckets       = 128
	maxFreshShardAttempts = 2
)

type shardSlotKey struct {
	harness, slot string
}

type shardInstance struct {
	key        wsholder.ShardKey
	instanceID string
	manager    *core.Manager
	draining   bool
	dead       bool
	adopted    bool
	drainSent  bool
	inflight   int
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

func isLowerHex32(s string) bool {
	if len(s) != 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (h *Hub) ownsShard(id string) bool {
	h.mu.Lock()
	boot := h.shardBoot
	h.mu.Unlock()
	return boot != "" && isLowerHex32(id) && strings.HasPrefix(id, boot)
}

func (h *Hub) ensureShardBootLocked() string {
	if h.shardBoot == "" {
		h.shardBoot = newShardBootNonce()
	}
	return h.shardBoot
}

func (h *Hub) newShardInstanceIDLocked() (string, error) {
	boot := h.ensureShardBootLocked()
	var suffix [16 - shardBootHexLen/2]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return "", err
	}
	return boot + hex.EncodeToString(suffix[:]), nil
}

func (h *Hub) initShardMapsLocked() {
	if h.shards == nil {
		h.shards = map[wsholder.ShardKey]*shardBucket{}
	}
	if h.shardSlots == nil {
		h.shardSlots = map[shardSlotKey]map[*shardInstance]struct{}{}
	}
	if h.shardFloor == nil {
		h.shardFloor = map[shardSlotKey]uint64{}
	}
}

func (h *Hub) touchShardBucketLocked(b *shardBucket) {
	if b == nil || h.shardLRUHead == b {
		return
	}
	h.unlinkShardBucketLocked(b)
	b.prev = nil
	b.next = h.shardLRUHead
	if h.shardLRUHead != nil {
		h.shardLRUHead.prev = b
	}
	h.shardLRUHead = b
	if h.shardLRUTail == nil {
		h.shardLRUTail = b
	}
}

func (h *Hub) unlinkShardBucketLocked(b *shardBucket) {
	if b == nil {
		return
	}
	if b.prev != nil {
		b.prev.next = b.next
	} else if h.shardLRUHead == b {
		h.shardLRUHead = b.next
	}
	if b.next != nil {
		b.next.prev = b.prev
	} else if h.shardLRUTail == b {
		h.shardLRUTail = b.prev
	}
	b.prev = nil
	b.next = nil
}

func (h *Hub) evictShardBucketTailLocked() {
	for len(h.shards) > maxShardBuckets && h.shardLRUTail != nil {
		tail := h.shardLRUTail
		h.unlinkShardBucketLocked(tail)
		delete(h.shards, tail.key)
		sk := shardSlotKey{harness: tail.key.Harness, slot: tail.key.Slot}
		if slotSet := h.shardSlots[sk]; slotSet != nil {
			for _, inst := range tail.instances {
				if inst.inflight == 0 && (!inst.adopted || h.generations[inst.instanceID] == nil) {
					delete(slotSet, inst)
				}
			}
			if len(slotSet) == 0 {
				delete(h.shardSlots, sk)
			}
		}
	}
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

func (h *Hub) removeShardSlotLocked(inst *shardInstance) {
	sk := shardSlotKey{harness: inst.key.Harness, slot: inst.key.Slot}
	slotSet := h.shardSlots[sk]
	if slotSet == nil {
		return
	}
	delete(slotSet, inst)
	if len(slotSet) == 0 {
		delete(h.shardSlots, sk)
	}
}

func (h *Hub) removeShardFromBucketLocked(b *shardBucket, target *shardInstance) {
	if b == nil {
		return
	}
	for i, inst := range b.instances {
		if inst == target {
			b.instances = append(b.instances[:i], b.instances[i+1:]...)
			break
		}
	}
	if len(b.instances) == 0 {
		h.unlinkShardBucketLocked(b)
		delete(h.shards, b.key)
	}
}

func (h *Hub) pruneShardBucketLocked(b *shardBucket) {
	if b == nil {
		return
	}
	kept := b.instances[:0]
	for _, inst := range b.instances {
		if h.shardInstanceEligibleLocked(inst) {
			kept = append(kept, inst)
			continue
		}
		if inst.inflight == 0 && (!inst.adopted || h.generations[inst.instanceID] == nil) {
			h.removeShardSlotLocked(inst)
		}
	}
	for i := len(kept); i < len(b.instances); i++ {
		b.instances[i] = nil
	}
	b.instances = kept
	if len(b.instances) == 0 {
		h.unlinkShardBucketLocked(b)
		delete(h.shards, b.key)
	}
}

func moveShardToFrontLocked(b *shardBucket, target *shardInstance) {
	for i, inst := range b.instances {
		if inst == target {
			if i == 0 {
				return
			}
			copy(b.instances[1:i+1], b.instances[:i])
			b.instances[0] = target
			return
		}
	}
}

func moveShardToBackLocked(b *shardBucket, target *shardInstance) {
	n := len(b.instances)
	for i, inst := range b.instances {
		if inst == target {
			if i == n-1 {
				return
			}
			copy(b.instances[i:n-1], b.instances[i+1:n])
			b.instances[n-1] = target
			return
		}
	}
}

func (h *Hub) shardCredStaleLocked(key wsholder.ShardKey) (bool, uint64) {
	floor := h.shardFloor[shardSlotKey{harness: key.Harness, slot: key.Slot}]
	return floor > 0 && key.CredGen < floor, floor
}

func errShardCredStale(key wsholder.ShardKey, floor uint64) error {
	return fmt.Errorf("shard credentials stale for %s/%s: generation %d below watermark %d", key.Harness, key.Slot, key.CredGen, floor)
}

func isShardExitedCode(err error) bool {
	var wire *core.Error
	return errors.As(err, &wire) && wire.Code == "shard_exited"
}

func isRetryableShardAdmissionError(err error) (retryable, drainedOrDead bool) {
	var draining *core.ErrHolderDraining
	if errors.As(err, &draining) {
		return true, true
	}
	var wire *core.Error
	if errors.As(err, &wire) && wire.PreAdmission && !wire.Uncertain {
		switch wire.Code {
		case "draining", "shard_exited":
			return true, true
		case "capacity":
			return true, false
		}
	}
	return false, false
}

func (h *Hub) abortReservedEntry(id string) {
	h.mu.Lock()
	if e := h.entries[id]; e != nil && e.status.State == "reserved" {
		h.retireEntryLocked(e)
	}
	h.mu.Unlock()
}

func (h *Hub) drainShardInstance(inst *shardInstance) {
	h.mu.Lock()
	if h.closed || inst.drainSent {
		h.mu.Unlock()
		return
	}
	var c *core.Client
	if g := h.generations[inst.instanceID]; g != nil {
		c = g.liveClientLocked()
	}
	if c == nil {
		h.mu.Unlock()
		return
	}
	inst.drainSent = true
	h.mu.Unlock()
	ctx, cancel := h.callContext()
	defer cancel()
	_ = c.Drain(ctx)
}

// LaunchShard reserves a virtual child inside a shard holder matching key,
// overflowing up to a bounded per-key capacity on pre-admission capacity or
// draining refusals while never retrying ambiguous Reserve errors.
func (h *Hub) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	if len(spec.Session) > 16<<10 {
		return "", errors.New("session exceeds 16 KiB")
	}
	coreMgr := h.opts.Core
	if coreMgr == nil {
		return "", errors.New("shard holder manager is unavailable")
	}

	h.mu.Lock()
	if h.stopping || h.closed {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	h.initShardMapsLocked()
	if stale, floor := h.shardCredStaleLocked(key); stale {
		h.mu.Unlock()
		return "", errShardCredStale(key, floor)
	}
	h.selecting++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.selecting--
		h.drained.Broadcast()
		h.mu.Unlock()
	}()

	tried := make(map[*shardInstance]bool, maxShardsPerKey)
	freshAttempts := 0
	var lastErr error

	for {
		h.mu.Lock()
		if h.stopping || h.closed {
			h.mu.Unlock()
			return "", wsholder.ErrStopping
		}
		if stale, floor := h.shardCredStaleLocked(key); stale {
			h.mu.Unlock()
			return "", errShardCredStale(key, floor)
		}
		b := h.shards[key]
		if b != nil {
			h.touchShardBucketLocked(b)
			h.pruneShardBucketLocked(b)
			if h.shards[key] == nil {
				b = nil
			}
		}
		var inst *shardInstance
		if b != nil {
			for _, candidate := range b.instances {
				if !tried[candidate] {
					inst = candidate
					break
				}
			}
		}
		createdHere := false
		if inst == nil {
			if b != nil && len(b.instances) >= maxShardsPerKey {
				h.mu.Unlock()
				if lastErr == nil {
					lastErr = errors.New("shard slot overflow capacity reached")
				}
				return "", lastErr
			}
			if freshAttempts >= maxFreshShardAttempts {
				h.mu.Unlock()
				if lastErr == nil {
					lastErr = errors.New("shard launch attempts exhausted")
				}
				return "", lastErr
			}
			instanceID, err := h.newShardInstanceIDLocked()
			h.mu.Unlock()
			if err != nil {
				return "", err
			}
			mgr, err := coreMgr.ShardManager(instanceID)
			if err != nil {
				return "", err
			}
			h.mu.Lock()
			if h.stopping || h.closed {
				h.mu.Unlock()
				return "", wsholder.ErrStopping
			}
			if stale, floor := h.shardCredStaleLocked(key); stale {
				h.mu.Unlock()
				return "", errShardCredStale(key, floor)
			}
			b = h.shards[key]
			if b != nil {
				h.touchShardBucketLocked(b)
				h.pruneShardBucketLocked(b)
				if h.shards[key] == nil {
					b = nil
				} else {
					for _, candidate := range b.instances {
						if !tried[candidate] {
							inst = candidate
							break
						}
					}
				}
			}
			if inst == nil {
				if b != nil && len(b.instances) >= maxShardsPerKey {
					h.mu.Unlock()
					if lastErr == nil {
						lastErr = errors.New("shard slot overflow capacity reached")
					}
					return "", lastErr
				}
				inst = &shardInstance{
					key:        key,
					instanceID: instanceID,
					manager:    mgr,
				}
				if b == nil {
					b = &shardBucket{key: key}
					h.shards[key] = b
					h.touchShardBucketLocked(b)
					h.evictShardBucketTailLocked()
				}
				b.instances = append([]*shardInstance{inst}, b.instances...)
				sk := shardSlotKey{harness: key.Harness, slot: key.Slot}
				slotSet := h.shardSlots[sk]
				if slotSet == nil {
					slotSet = map[*shardInstance]struct{}{}
					h.shardSlots[sk] = slotSet
				}
				slotSet[inst] = struct{}{}
				freshAttempts++
				createdHere = true
			}
		}
		inst.inflight++
		h.mu.Unlock()

		tried[inst] = true
		id, err := h.launchManaged(spec, inst.manager, "shard", inst)

		h.mu.Lock()
		inst.inflight--
		closed, stopping := h.closed, h.stopping
		stale, floor := h.shardCredStaleLocked(key)
		g := h.generations[inst.instanceID]
		retiring := g == nil || g.retiring
		if err == nil {
			if !closed && !stopping && !inst.draining && !inst.dead && !stale && !retiring {
				if cur := h.shards[key]; cur != nil {
					moveShardToFrontLocked(cur, inst)
					h.touchShardBucketLocked(cur)
				}
				h.mu.Unlock()
				return id, nil
			}
			inst.draining = true
			if cur := h.shards[key]; cur != nil {
				h.removeShardFromBucketLocked(cur, inst)
			}
			if inst.inflight == 0 && (!inst.adopted || g == nil) {
				h.removeShardSlotLocked(inst)
			}
			needDrain := !closed && inst.adopted && !inst.drainSent
			h.mu.Unlock()
			if !closed {
				h.abortReservedEntry(id)
			}
			if needDrain {
				h.drainShardInstance(inst)
			}
			if closed || stopping {
				return "", wsholder.ErrStopping
			}
			if stale {
				return "", errShardCredStale(key, floor)
			}
			lastErr = &core.ErrHolderDraining{HolderID: inst.instanceID}
			continue
		}

		retryable, drainedOrDead := isRetryableShardAdmissionError(err)
		needDrain := !closed && inst.draining && inst.adopted && !inst.drainSent
		if drainedOrDead {
			if isShardExitedCode(err) {
				inst.dead = true
			} else {
				inst.draining = true
			}
		}
		if drainedOrDead || !inst.adopted {
			if cur := h.shards[key]; cur != nil {
				h.removeShardFromBucketLocked(cur, inst)
			}
			if inst.inflight == 0 && (!inst.adopted || g == nil) {
				h.removeShardSlotLocked(inst)
			}
		} else if retryable {
			if cur := h.shards[key]; cur != nil {
				moveShardToBackLocked(cur, inst)
			}
		}
		h.mu.Unlock()

		if needDrain {
			h.drainShardInstance(inst)
		}
		if closed || stopping || errors.Is(err, wsholder.ErrStopping) {
			return "", err
		}
		if stale {
			return "", errShardCredStale(key, floor)
		}
		if !retryable {
			return "", err
		}
		lastErr = err
		if createdHere && !drainedOrDead && freshAttempts >= maxFreshShardAttempts {
			return "", lastErr
		}
	}
}

// DrainShards raises the credential-generation watermark for (harness, slot)
// (or force-drains all current shards when credGen == 0) and gracefully drains
// matching shard holders across all profiles via Client.Drain without holding
// Hub.mu, keeping active virtual children connected.
func (h *Hub) DrainShards(harness, slot string, credGen uint64) {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.initShardMapsLocked()
	sk := shardSlotKey{harness: harness, slot: slot}
	if credGen > 0 && credGen > h.shardFloor[sk] {
		h.shardFloor[sk] = credGen
	}
	floor := h.shardFloor[sk]
	var clients []*core.Client
	seenClients := map[*core.Client]bool{}
	if slotSet := h.shardSlots[sk]; slotSet != nil {
		for inst := range slotSet {
			g := h.generations[inst.instanceID]
			if inst.dead || (inst.adopted && g == nil && inst.inflight == 0) {
				delete(slotSet, inst)
				if b := h.shards[inst.key]; b != nil {
					h.removeShardFromBucketLocked(b, inst)
				}
				continue
			}
			if credGen != 0 && inst.key.CredGen >= floor {
				continue
			}
			inst.draining = true
			if b := h.shards[inst.key]; b != nil {
				h.removeShardFromBucketLocked(b, inst)
			}
			delete(slotSet, inst)
			if g != nil {
				if c := g.liveClientLocked(); c != nil {
					inst.drainSent = true
					if !seenClients[c] {
						seenClients[c] = true
						clients = append(clients, c)
					}
				}
			}
		}
		if len(slotSet) == 0 {
			delete(h.shardSlots, sk)
		}
	}
	h.mu.Unlock()
	if len(clients) == 0 {
		return
	}
	ctx, cancel := h.callContext()
	defer cancel()
	for _, c := range clients {
		_ = c.Drain(ctx)
	}
}

func (h *Hub) closeShards() {
	h.mu.Lock()
	var managers []*core.Manager
	seen := map[*core.Manager]bool{}
	for _, b := range h.shards {
		for _, inst := range b.instances {
			if inst.manager != nil && !seen[inst.manager] {
				seen[inst.manager] = true
				managers = append(managers, inst.manager)
			}
		}
	}
	for _, slotSet := range h.shardSlots {
		for inst := range slotSet {
			if inst.manager != nil && !seen[inst.manager] {
				seen[inst.manager] = true
				managers = append(managers, inst.manager)
			}
		}
	}
	h.shards = nil
	h.shardSlots = nil
	h.shardFloor = nil
	h.shardLRUHead = nil
	h.shardLRUTail = nil
	h.mu.Unlock()
	for _, m := range managers {
		_ = m.Close()
	}
}
