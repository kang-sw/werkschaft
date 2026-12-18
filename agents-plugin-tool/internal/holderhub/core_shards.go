package holderhub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"

	"github.com/kang-sw/devenv/internal/wsholder"
	core "github.com/kang-sw/devenv/internal/wsholdergo"
)

// CoreShardHost is an explicitly selected tenant adapter. Embedding Hub keeps
// child operations on the same physical Core clients and attachment owners.
// Constructing it does not change Hub.LaunchShard or production selection.
type CoreShardHost struct{ *Hub }

var _ wsholder.ShardHost = (*CoreShardHost)(nil)

func (h *Hub) CoreShardHost() *CoreShardHost {
	h.mu.Lock()
	h.coreShards = true
	h.mu.Unlock()
	return &CoreShardHost{Hub: h}
}

// Match Core's bounded candidate replay window. Keep the oldest outstanding
// candidate within that window even when later callers finish first. Refuse
// excess admission instead of serializing sibling RPCs behind a slow tenant.
const coreShardCandidateWindow = 1024

type coreShardAdmission struct {
	key     wsholder.ShardKey
	drained bool
}

// Caller holds Hub.mu. Incarnations are never reused, including on errors and
// across physical Core replacements. The nonce is shared with the Hub boot.
func (h *Hub) beginCoreShardCandidateLocked(key wsholder.ShardKey) (uint64, string, *coreShardAdmission, error) {
	if h.coreShardSequence == ^uint64(0) {
		return 0, "", nil, errors.New("Core shard incarnation exhausted")
	}
	next := h.coreShardSequence + 1
	if h.coreShardOldest != 0 && next-h.coreShardOldest >= coreShardCandidateWindow {
		return 0, "", nil, &core.Error{Code: "capacity", Message: "Core shard candidate window is full", PreAdmission: true}
	}
	h.coreShardSequence = next
	if h.coreShardOldest == 0 {
		h.coreShardOldest = next
	}
	pending := &coreShardAdmission{key: key}
	h.coreShardPending[next%coreShardCandidateWindow] = pending
	return next, fmt.Sprintf("%s%016x", h.ensureShardBootLocked(), next), pending, nil
}

func (h *Hub) endCoreShardCandidate(sequence uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.coreShardPending[sequence%coreShardCandidateWindow] = nil
	if sequence != h.coreShardOldest {
		return
	}
	for h.coreShardOldest < h.coreShardSequence {
		h.coreShardOldest++
		if h.coreShardPending[h.coreShardOldest%coreShardCandidateWindow] != nil {
			return
		}
	}
	h.coreShardOldest = 0
}

// applyCoreShardFloors replays a changed floor snapshot before admission to a
// replacement Core. Successful generations pay no repeated floor RPCs. Both the
// remote floor and the local completion version only move forward.
func (h *Hub) applyCoreShardFloors(ctx context.Context, g *generation, c *core.Client) error {
	h.mu.Lock()
	version := h.coreShardFloorVersion
	if g.coreShardFloorVersion == version {
		h.mu.Unlock()
		return nil
	}
	boot := h.ensureShardBootLocked()
	floors := make(map[shardSlotKey]uint64, len(h.coreShardFloors))
	for slot, floor := range h.coreShardFloors {
		floors[slot] = floor
	}
	h.mu.Unlock()
	for slot, floor := range floors {
		if err := c.ShardDrain(ctx, core.ShardDrainOptions{
			DaemonBootNonce: boot, Harness: slot.harness, Slot: slot.slot, CredGen: floor,
		}); err != nil {
			return err
		}
	}
	h.mu.Lock()
	if version > g.coreShardFloorVersion {
		g.coreShardFloorVersion = version
	}
	h.mu.Unlock()
	return nil
}

// LaunchShard reserves through Core's tenant registry, without a standalone
// fallback or replay of an ambiguous launch outcome.
func (a *CoreShardHost) LaunchShard(spec wsholder.LaunchSpec, key wsholder.ShardKey) (string, error) {
	h := a.Hub
	if len(spec.Session) == 0 {
		spec.Session = json.RawMessage(`{}`)
	}
	if len(spec.Session) > 16<<10 {
		return "", errors.New("session exceeds 16 KiB")
	}
	h.mu.Lock()
	if h.stopping || h.closed {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	h.selecting++
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.selecting--
		h.drained.Broadcast()
		h.mu.Unlock()
	}()
	ctx, cancel := h.callContext()
	defer cancel()
	g, err := h.ensure(ctx)
	if err != nil {
		return "", err
	}
	h.mu.Lock()
	if h.stopping || h.closed || g.retiring || h.generations[g.record.ID] != g {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	g.inflight++
	h.mu.Unlock()
	defer h.endAdmission(g)

	setup := h.beginSetup(g.record)
	c, err := h.roleClient(ctx, setup, childRole("core", spec.Session))
	h.endSetup(setup)
	if err != nil {
		return "", err
	}
	if err := h.applyCoreShardFloors(ctx, g, c); err != nil {
		return "", err
	}
	h.mu.Lock()
	if h.stopping || h.closed || g.retiring {
		h.mu.Unlock()
		return "", wsholder.ErrStopping
	}
	if floor := h.coreShardFloors[shardSlotKey{harness: key.Harness, slot: key.Slot}]; floor > key.CredGen {
		key.CredGen = floor
	}
	sequence, candidate, pending, err := h.beginCoreShardCandidateLocked(key)
	h.mu.Unlock()
	if err != nil {
		return "", err
	}
	defer h.endCoreShardCandidate(sequence)
	raw, err := c.ShardLaunch(ctx, core.ShardLaunchOptions{
		ShardKey:            core.ShardKey{Harness: key.Harness, Slot: key.Slot, Profile: key.Profile, CredGen: key.CredGen},
		CandidateInstanceID: candidate, Session: spec.Session,
		RingBytes: spec.RingBytes, RingCeilingBytes: spec.RingCeilingBytes,
		RingSkip: spec.RingSkip, RingPulse: spec.RingPulse, ExitCopy: spec.ExitCopy,
	})
	if err != nil {
		return "", err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping || h.closed || g.retiring || h.generations[g.record.ID] != g {
		return "", wsholder.ErrStopping
	}
	if pending.drained {
		// No Spawn was exposed. Leave the remote reservation to its ordinary
		// expiry, just as Hub.Stop does for an unspawned reservation.
		return "", &core.ErrHolderDraining{HolderID: candidate}
	}
	if h.rawIDs[raw] != "" || h.entries[mappedKind("shard", raw)] != nil {
		return "", errCoreShardInventory
	}
	// The authenticated launch reply supplies actual tenant membership.
	e := h.entryKindLocked(g, core.Status{ChildID: raw, State: "reserved", Session: spec.Session}, "shard")
	if e == nil {
		return "", errCoreShardInventory
	}
	e.launch = spec
	return e.id, nil
}

func (a *CoreShardHost) DrainShards(harness, slot string, credGen uint64) {
	a.drainCoreShards(harness, slot, credGen, nil)
}

func (a *CoreShardHost) DrainShardProfile(harness, slot, profile string) {
	a.drainCoreShards(harness, slot, 0, &profile)
}

func (a *CoreShardHost) drainCoreShards(harness, slot string, credGen uint64, profile *string) {
	h := a.Hub
	h.mu.Lock()
	if h.closed || h.stopping {
		h.mu.Unlock()
		return
	}
	sk := shardSlotKey{harness: harness, slot: slot}
	if credGen > h.coreShardFloors[sk] {
		if h.coreShardFloors == nil {
			h.coreShardFloors = make(map[shardSlotKey]uint64)
		}
		h.coreShardFloors[sk] = credGen
		h.coreShardFloorVersion++
	}
	floor := h.coreShardFloors[sk]
	for _, pending := range h.coreShardPending {
		if pending != nil && pending.key.Harness == harness && pending.key.Slot == slot &&
			(profile == nil || pending.key.Profile == *profile) &&
			(credGen == 0 || pending.key.CredGen < floor) {
			pending.drained = true
		}
	}
	boot := h.ensureShardBootLocked()
	var generations []*generation
	for _, g := range h.generations {
		if (g.record.Kind == "" || g.record.Kind == "core") && !g.retiring {
			g.inflight++
			generations = append(generations, g)
		}
	}
	h.mu.Unlock()
	// Each generation gets an independent call and budget. A stalled Core
	// cannot delay delivery of the fence to the remaining generations.
	var drained sync.WaitGroup
	for _, g := range generations {
		drained.Add(1)
		go func(g *generation) {
			defer drained.Done()
			a.drainCoreGeneration(g, core.ShardDrainOptions{
				DaemonBootNonce: boot, Harness: harness, Slot: slot, Profile: profile, CredGen: credGen,
			})
		}(g)
	}
	drained.Wait()
}

func (a *CoreShardHost) drainCoreGeneration(g *generation, o core.ShardDrainOptions) {
	h := a.Hub
	defer h.endAdmission(g)
	ctx, cancel := h.callContext()
	defer cancel()
	setup := h.beginSetup(g.record)
	c, err := h.roleClient(ctx, setup, harnessRole)
	h.endSetup(setup)
	if err == nil {
		err = c.ShardDrain(ctx, o)
	}
	if err != nil {
		h.logf("Core shard drain failed for %s: %v", g.record.ID, err)
	}
}
